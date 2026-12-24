package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/db"
)

// Visibility comes from ownership or a grant, never from a seat or a
// preference left behind. Reuse this restriction on every projection.
const visibleGroups = `WITH visible(id) AS (
    SELECT id FROM trips WHERE owner_id = ?1
    UNION SELECT trip_id FROM trip_access WHERE user_id = ?1
) `

type Group struct {
	TripSummary
	GroupPreferences
	People       []string `json:"people"`
	PaymentCount int      `json:"paymentCount"`
	LastAt       int64    `json:"lastAt"`
	Estimated    bool     `json:"estimated"`
	ClosedAt     int64    `json:"closedAt,omitempty"`
	GroupOpen    bool     `json:"groupOpen"`
}

type GroupOverview struct {
	Groups   []*Group      `json:"groups"`
	Activity GroupActivity `json:"activity"`
}

type groupLedger struct {
	group  *Group
	reader string
	maths  balances.Trip
}

// LoadGroupOverview reads a single consistent snapshot. The number of queries
// is bounded independently of group count. No receipts, account details,
// comments, notes or recurring costs are loaded in the overview.
func LoadGroupOverview(ctx context.Context, sqlDB *sql.DB, userID string) (GroupOverview, error) {
	var out GroupOverview
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		groups, err := readGroups(ctx, tx, userID)
		if err != nil {
			return err
		}
		out.Groups = groups
		out.Activity, err = ReadGroupActivity(ctx, tx, userID, ActivityCursor{}, 5)
		return err
	})
	return out, err
}

func readGroups(ctx context.Context, q db.Querier, userID string) ([]*Group, error) {
	rows, err := q.QueryContext(ctx, visibleGroups+`
        SELECT t.id, t.name, t.kind, t.currency, t.created_at,
            COALESCE(t.owner_id = ?1, 0), p.value, COALESCE(c.value,0)
        FROM visible v JOIN trips t ON t.id = v.id
        LEFT JOIN app_settings p ON p.key = ?2 || t.id
        LEFT JOIN app_settings c ON c.key = ?3 || t.id || '.closed'
        ORDER BY t.created_at DESC, t.id`, userID, readerPrefix(userID), settlementPrefix)
	if err != nil {
		return nil, err
	}
	items := []*Group{}
	byID := make(map[string]*groupLedger)
	for rows.Next() {
		g := &Group{People: []string{}}
		var pref sql.NullString
		if err := rows.Scan(&g.ID, &g.Name, &g.Kind, &g.Currency, &g.CreatedAt, &g.Owned, &pref, &g.ClosedAt); err != nil {
			rows.Close()
			return nil, err
		}
		g.Kind = kindOrTrip(g.Kind)
		if pref.Valid {
			g.GroupPreferences = parsePreferences(pref.String)
		}
		items = append(items, g)
		byID[g.ID] = &groupLedger{group: g}
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}

	rows, err = q.QueryContext(ctx, visibleGroups+`
        SELECT m.trip_id, m.id, m.name, COALESCE(m.user_id = ?1,0)
        FROM visible v JOIN members m ON m.trip_id = v.id
        ORDER BY m.trip_id, m.position, m.rowid`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, seat, name string
		var mine bool
		if err := rows.Scan(&id, &seat, &name, &mine); err != nil {
			rows.Close()
			return nil, err
		}
		l := byID[id]
		l.maths.Members = append(l.maths.Members, seat)
		l.group.People = append(l.group.People, name)
		if mine && l.reader == "" {
			l.reader = seat
		}
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	if err := groupExpenses(ctx, q, userID, byID); err != nil {
		return nil, err
	}

	rows, err = q.QueryContext(ctx, visibleGroups+`
        SELECT p.trip_id, p.from_member, p.to_member, p.amount_base, p.date, p.rate_available
        FROM visible v JOIN payments p ON p.trip_id = v.id ORDER BY p.trip_id, p.date, p.rowid`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var date, available int64
		var p balances.Payment
		if err := rows.Scan(&id, &p.From, &p.To, &p.AmountBase, &date, &available); err != nil {
			rows.Close()
			return nil, err
		}
		l := byID[id]
		l.maths.Payments = append(l.maths.Payments, p)
		l.group.LastAt = max(l.group.LastAt, date)
		l.group.Estimated = l.group.Estimated || available != 1
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	for _, l := range byID {
		g := l.group
		g.MemberCount = len(g.People)
		g.ExpenseCount = len(l.maths.Expenses)
		g.PaymentCount = len(l.maths.Payments)
		if g.LastAt == 0 {
			g.LastAt = g.CreatedAt
		}
		// No seat is different from a zero balance. Other members can
		// still owe money even when the reader has settled their part.
		for _, b := range balances.CalculateBalances(l.maths) {
			if b.Balance != 0 {
				g.GroupOpen = true
			}
			if b.MemberID == l.reader && g.Balance == nil {
				g.Balance = &b.Balance
			}
		}
	}
	return items, nil
}

// The order of split rows matters for distributing remainder cents. Use the
// same split loader and cent maths as GetTrip, including legacy equal shares.
func groupExpenses(ctx context.Context, q db.Querier, userID string, byID map[string]*groupLedger) error {
	rows, err := q.QueryContext(ctx, visibleGroups+`
        SELECT e.trip_id, e.id, e.paid_by, e.amount_base, e.date, e.rate_available, s.member_id, s.share
        FROM visible v JOIN expenses e ON e.trip_id = v.id
        LEFT JOIN expense_splits s ON s.expense_id = e.id
        ORDER BY e.trip_id, e.date, e.rowid, s.rowid`, userID)
	if err != nil {
		return err
	}
	var ledger *groupLedger
	var last Expense
	var splits []splitRow
	flush := func() {
		if ledger != nil {
			ledger.maths.Expenses = append(ledger.maths.Expenses, ExpenseMaths(buildExpense(last, splits)))
		}
	}
	for rows.Next() {
		var id string
		var e Expense
		var available int64
		var member sql.NullString
		var share sql.NullFloat64
		if err := rows.Scan(&id, &e.ID, &e.PaidBy, &e.AmountBase, &e.Date, &available, &member, &share); err != nil {
			rows.Close()
			return err
		}
		if ledger == nil || last.ID != e.ID {
			flush()
			splits = splits[:0]
			last = e
			ledger = byID[id]
			ledger.group.LastAt = max(ledger.group.LastAt, e.Date)
			ledger.group.Estimated = ledger.group.Estimated || available != 1
		}
		if member.Valid {
			splits = append(splits, splitRow{member.String, share.Float64})
		}
	}
	flush()
	return closeRows(rows)
}

type GroupMovement struct {
	Key      string  `json:"key"`
	GroupID  string  `json:"groupId"`
	Date     int64   `json:"date"`
	Label    string  `json:"label"`
	Category string  `json:"category"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Payment  bool    `json:"payment"`
}
type GroupActivity struct {
	Items []GroupMovement `json:"items"`
	Next  string          `json:"next,omitempty"`
}

type ActivityCursor struct {
	date int64
	key  string
}

func ParseActivityCursor(s string) (ActivityCursor, bool) {
	date, key, ok := strings.Cut(s, ".")
	n, err := strconv.ParseInt(date, 10, 64)
	if !ok || err != nil || len(key) < 2 || len(key) > 128 || (key[0] != 'p' && key[0] != 'e') {
		return ActivityCursor{}, false
	}
	return ActivityCursor{n, key}, true
}

// Page by (date, kind+id) so a new payment does not shift the next page.
func ReadGroupActivity(ctx context.Context, q db.Querier, userID string, cursor ActivityCursor, limit int) (GroupActivity, error) {
	out := GroupActivity{Items: []GroupMovement{}}
	rows, err := q.QueryContext(ctx, visibleGroups+`, movements AS (
        SELECT 'e'||e.id AS k, e.trip_id AS gid,e.date AS at,e.description AS title,
               e.category AS cat,e.amount AS amount,e.currency AS code,0 AS payment
        FROM visible v JOIN expenses e ON e.trip_id=v.id
        UNION ALL
        SELECT 'p'||p.id,p.trip_id,p.date,f.name||' → '||t.name,'payment',p.amount,p.currency,1
        FROM visible v JOIN payments p ON p.trip_id=v.id
        JOIN members f ON f.id=p.from_member AND f.trip_id=p.trip_id
        JOIN members t ON t.id=p.to_member AND t.trip_id=p.trip_id
    )
    SELECT * FROM movements WHERE ?2='' OR (at,k)<(?3,?2)
    ORDER BY at DESC,k DESC LIMIT ?4`, userID, cursor.key, cursor.date, limit+1)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var a GroupMovement
		if err := rows.Scan(&a.Key, &a.GroupID, &a.Date, &a.Label, &a.Category, &a.Amount, &a.Currency, &a.Payment); err != nil {
			rows.Close()
			return out, err
		}
		if len(out.Items) == limit {
			last := out.Items[limit-1]
			out.Next = strconv.FormatInt(last.Date, 10) + "." + last.Key
			break
		}
		out.Items = append(out.Items, a)
	}
	return out, closeRows(rows)
}
