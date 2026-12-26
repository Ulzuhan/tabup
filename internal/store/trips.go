package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"

	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/model"
)

// ─── Shapes ───────────────────────────────────────────────────────────
//
// The JSON of these types is the JSON the Node server sent: a field the
// TypeScript left `undefined` is omitted (omitempty on a pointer), one it set
// to `null` is a pointer without omitempty, and keys come in the order the
// object literals in src/lib/store.ts wrote them.

// Member is a participant as getTrip() returns it.
type Member struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
	// UserID is the account this seat is, or null for a free name.
	UserID *string `json:"userId"`
	// AccountName is the account's own name, when linked.
	AccountName *string `json:"accountName,omitempty"`
	// InTrip is whether the account behind the seat can still open the
	// trip; absent for a free member.
	InTrip *bool `json:"inTrip,omitempty"`
	// AccountEmail is attached by GET /api/trips/{id} for the owner only.
	AccountEmail *string `json:"accountEmail,omitempty"`
}

// Seat is memberForUser() and addMember(): {id, name, emoji, userId}, where
// addMember leaves userId out for a free name.
type Seat struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Emoji  string  `json:"emoji"`
	UserID *string `json:"userId,omitempty"`
}

// FreeMember is an entry of unlinkedMembers(): {id, name, emoji}.
type FreeMember struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
}

// Shares are an uneven split's weights, member id → weight, in the order
// Object.fromEntries() would list them.
type Shares []ShareEntry

// ShareEntry is one weight of an uneven split.
type ShareEntry struct {
	MemberID string
	Weight   float64
}

// Map is the weights as a lookup table.
func (s Shares) Map() map[string]float64 {
	if len(s) == 0 {
		return nil
	}
	m := make(map[string]float64, len(s))
	for _, e := range s {
		m[e.MemberID] = e.Weight
	}
	return m
}

// MarshalJSON writes the weights as an object, keys in JavaScript's property
// order (array-index keys first, ascending; then insertion order).
func (s Shares) MarshalJSON() ([]byte, error) {
	keys := make([]string, len(s))
	values := map[string]float64{}
	seen := map[string]bool{}
	n := 0
	for _, e := range s {
		if !seen[e.MemberID] {
			seen[e.MemberID] = true
			keys[n] = e.MemberID
			n++
		}
		values[e.MemberID] = e.Weight
	}
	keys = JSPropertyOrder(keys[:n])
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		vb, err := json.Marshal(values[k] + 0)
		if err != nil {
			return nil, err
		}
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// JSPropertyOrder orders keys as a JavaScript object lists its own string
// properties: canonical array indices (0 … 2³²−2) first, numerically, then
// every other key in insertion order.
func JSPropertyOrder(keys []string) []string {
	var indices []string
	var rest []string
	for _, k := range keys {
		if isArrayIndex(k) {
			indices = append(indices, k)
		} else {
			rest = append(rest, k)
		}
	}
	if len(indices) == 0 {
		return keys
	}
	sort.SliceStable(indices, func(i, j int) bool {
		a, _ := strconv.ParseUint(indices[i], 10, 64)
		b, _ := strconv.ParseUint(indices[j], 10, 64)
		return a < b
	})
	return append(indices, rest...)
}

func isArrayIndex(k string) bool {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < 1<<32-1
}

// Expense is an expense as getTrip() returns it. Mine, By and Comments are
// attached per reader by GET /api/trips/{id}.
type Expense struct {
	FromTripPanel bool     `json:"fromTripPanel,omitempty"`
	ID            string   `json:"id"`
	Description   string   `json:"description"`
	Amount        float64  `json:"amount"`
	Currency      string   `json:"currency"`
	AmountBase    float64  `json:"amountBase"`
	PaidBy        string   `json:"paidBy"`
	SplitAmong    []string `json:"splitAmong"`
	SplitShares   Shares   `json:"splitShares,omitempty"`
	SplitMode     string   `json:"splitMode,omitempty"`
	Category      string   `json:"category"`
	Date          int64    `json:"date"`
	ExchangeRate  *float64 `json:"exchangeRate,omitempty"`
	RateAvailable bool     `json:"rateAvailable"`
	Note          *string  `json:"note,omitempty"`
	Receipt       *string  `json:"receipt,omitempty"`

	ClientID string  `json:"clientId,omitempty"` // only returned to the original author
	Mine     *bool   `json:"mine,omitempty"`
	By       *string `json:"by,omitempty"`
	Comments *int    `json:"comments,omitempty"`
}

// Payment is a settle-up as getTrip() returns it. Mine is attached per reader
// by GET /api/trips/{id}.
type Payment struct {
	Method        string  `json:"method,omitempty"`
	ExchangeRate  float64 `json:"exchangeRate,omitempty"`
	logged        bool
	ID            string  `json:"id"`
	From          string  `json:"from"`
	To            string  `json:"to"`
	Amount        float64 `json:"amount"`
	Currency      string  `json:"currency"`
	AmountBase    float64 `json:"amountBase"`
	RateAvailable bool    `json:"rateAvailable"`
	Date          int64   `json:"date"`
	Note          *string `json:"note,omitempty"`

	ClientID string `json:"clientId,omitempty"`
	Mine     *bool  `json:"mine,omitempty"`
}

// Trip is getTrip(): a trip with everything in it nested.
type Trip struct {
	ClosedAt  int64             `json:"closedAt,omitempty"`
	History   []SettlementEvent `json:"settlementHistory,omitempty"`
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Currency  string            `json:"currency"`
	Budget    *float64          `json:"budget"`
	CreatedAt int64             `json:"createdAt"`
	Version   int64             `json:"version"`
	Members   []Member          `json:"members"`
	Expenses  []Expense         `json:"expenses"`
	Payments  []Payment         `json:"payments"`

	// OwnerID is not part of the JSON (getTrip() never sent it).
	OwnerID *string `json:"-"`
}

// Member returns the participant with that id, or nil.
func (t *Trip) Member(id string) *Member {
	for i := range t.Members {
		if t.Members[i].ID == id {
			return &t.Members[i]
		}
	}
	return nil
}

// Maths is the trip as the balance maths sees it.
func (t *Trip) Maths() balances.Trip {
	out := balances.Trip{
		Members:  make([]string, len(t.Members)),
		Expenses: make([]balances.Expense, len(t.Expenses)),
		Payments: make([]balances.Payment, len(t.Payments)),
	}
	for i, m := range t.Members {
		out.Members[i] = m.ID
	}
	for i, e := range t.Expenses {
		out.Expenses[i] = ExpenseMaths(e)
	}
	for i, p := range t.Payments {
		out.Payments[i] = balances.Payment{From: p.From, To: p.To, AmountBase: p.AmountBase}
	}
	return out
}

// ExpenseMaths is one expense as the balance maths sees it.
func ExpenseMaths(e Expense) balances.Expense {
	return balances.Expense{
		AmountBase:  e.AmountBase,
		PaidBy:      e.PaidBy,
		SplitAmong:  e.SplitAmong,
		SplitShares: e.SplitShares.Map(),
	}
}

func kindOrTrip(kind string) string {
	if model.IsTripKind(kind) {
		return kind
	}
	return "trip"
}

func strPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func floatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

// ─── Reads ────────────────────────────────────────────────────────────

type splitRow struct {
	memberID string
	share    float64
}

// buildExpense turns a row and its splits into the API shape. splitShares
// appears for uneven splits and explicit weighted methods.
func buildExpense(e Expense, splits []splitRow) Expense {
	e.SplitAmong = make([]string, len(splits))
	uneven := false
	sum := 0.0
	for i, s := range splits {
		sum += s.share
		e.SplitAmong[i] = s.memberID
		if s.share != splits[0].share {
			uneven = true
		}
	}
	// Ignore a stale hint after a downgrade or a legacy edit.
	if !validSplitMode(e.SplitMode, sum, e.Amount) {
		e.SplitMode = ""
	}
	if uneven || e.SplitMode != "" {
		e.SplitShares = make(Shares, len(splits))
		for i, s := range splits {
			e.SplitShares[i] = ShareEntry{s.memberID, s.share}
		}
	}
	return e
}

// expenseColumns are the columns scanExpense reads, in its order.
const expenseColumns = `"expenses"."id", "expenses"."description", "expenses"."amount", "expenses"."currency",
	"expenses"."amount_base", "expenses"."paid_by", "expenses"."category", "expenses"."date",
	"expenses"."exchange_rate", "expenses"."rate_available", "expenses"."note", "expenses"."receipt",
	COALESCE((SELECT value FROM app_settings WHERE key = '` + splitPrefix + `' || "expenses"."trip_id" || '.' || "expenses"."id"),''),
  EXISTS(SELECT 1 FROM app_settings WHERE key = '` + transferItem + `' || "expenses"."trip_id" || '.' || "expenses"."id")`

func scanExpense(row interface{ Scan(...any) error }) (Expense, error) {
	var e Expense
	var rate sql.NullFloat64
	var available int64
	var note, receipt sql.NullString
	if err := row.Scan(&e.ID, &e.Description, &e.Amount, &e.Currency, &e.AmountBase, &e.PaidBy,
		&e.Category, &e.Date, &rate, &available, &note, &receipt, &e.SplitMode, &e.FromTripPanel); err != nil {
		return e, err
	}
	e.ExchangeRate = floatPtr(rate)
	e.RateAvailable = available == 1
	e.Note = strPtr(note)
	e.Receipt = strPtr(receipt)
	return e, nil
}

// GetTrip is getTrip(): the full trip, or nil when there is none.
func GetTrip(ctx context.Context, q db.Querier, id string) (*Trip, error) {
	if !IsValidID(id) {
		return nil, nil
	}

	var t Trip
	var kind string
	var budget sql.NullFloat64
	var owner sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id, name, currency, created_at, version, owner_id, budget, kind
		FROM trips WHERE id = ? LIMIT 1`, id).
		Scan(&t.ID, &t.Name, &t.Currency, &t.CreatedAt, &t.Version, &owner, &budget, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.ClosedAt, err = ClosedAt(ctx, q, id)
	if err != nil {
		return nil, err
	}
	t.Kind = kindOrTrip(kind)
	t.Budget = floatPtr(budget)
	t.OwnerID = strPtr(owner)

	// The account's own name, and whether it can still open the trip, joined
	// in rather than fetched per member.
	rows, err := q.QueryContext(ctx, `SELECT "members"."id", "members"."name", "members"."emoji",
			"members"."user_id", "users"."name", "trip_access"."user_id"
		FROM "members"
		LEFT JOIN "users" ON "members"."user_id" = "users"."id"
		LEFT JOIN "trip_access" ON ("trip_access"."trip_id" = "members"."trip_id"
			AND "trip_access"."user_id" = "members"."user_id")
		WHERE "members"."trip_id" = ?
		ORDER BY "members"."position" ASC`, id)
	if err != nil {
		return nil, err
	}
	t.Members = []Member{}
	for rows.Next() {
		var m Member
		var userID, accountName, grant sql.NullString
		if err := rows.Scan(&m.ID, &m.Name, &m.Emoji, &userID, &accountName, &grant); err != nil {
			rows.Close()
			return nil, err
		}
		m.UserID = strPtr(userID)
		m.AccountName = strPtr(accountName)
		if userID.Valid && userID.String != "" {
			// The owner holds no grant row: the trip is theirs.
			in := grant.Valid || (t.OwnerID != nil && userID.String == *t.OwnerID)
			m.InTrip = &in
		}
		t.Members = append(t.Members, m)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	rows, err = q.QueryContext(ctx, `SELECT `+expenseColumns+` FROM "expenses"
		WHERE "expenses"."trip_id" = ? ORDER BY "expenses"."date" ASC`, id)
	if err != nil {
		return nil, err
	}
	var expenses []Expense
	for rows.Next() {
		e, err := scanExpense(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		expenses = append(expenses, e)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	// Use insertion order for tied shares, independent of the query plan.
	rows, err = q.QueryContext(ctx, `SELECT "expense_splits"."expense_id", "expense_splits"."member_id",
			"expense_splits"."share"
		FROM "expense_splits"
		INNER JOIN "expenses" ON "expense_splits"."expense_id" = "expenses"."id"
		WHERE "expenses"."trip_id" = ? ORDER BY "expense_splits".rowid`, id)
	if err != nil {
		return nil, err
	}
	splits := map[string][]splitRow{}
	for rows.Next() {
		var expenseID string
		var s splitRow
		if err := rows.Scan(&expenseID, &s.memberID, &s.share); err != nil {
			rows.Close()
			return nil, err
		}
		splits[expenseID] = append(splits[expenseID], s)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	t.Expenses = make([]Expense, len(expenses))
	for i, e := range expenses {
		t.Expenses[i] = buildExpense(e, splits[e.ID])
	}

	rows, err = q.QueryContext(ctx, `SELECT id, from_member, to_member, amount, currency, amount_base,
			rate_available, date, note
		FROM "payments" WHERE "payments"."trip_id" = ? ORDER BY "payments"."date" ASC`, id)
	if err != nil {
		return nil, err
	}
	t.Payments = []Payment{}
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		t.Payments = append(t.Payments, p)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	return &t, nil
}

func scanPayment(row interface{ Scan(...any) error }) (Payment, error) {
	var p Payment
	var currency sql.NullString
	var base sql.NullFloat64
	var available int64
	var note sql.NullString
	if err := row.Scan(&p.ID, &p.From, &p.To, &p.Amount, &currency, &base, &available, &p.Date, &note); err != nil {
		return p, err
	}
	// Both are backfilled by every start's migration; a null could only be a
	// row written between the column appearing and that repair.
	p.Currency = currency.String
	p.AmountBase = base.Float64
	p.RateAvailable = available == 1
	p.Note = strPtr(note)
	return p, nil
}

func closeRows(rows *sql.Rows) error {
	err := rows.Err()
	if cerr := rows.Close(); err == nil {
		err = cerr
	}
	return err
}

// TripSummary is an entry of listTrips().
type TripSummary struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Currency     string `json:"currency"`
	CreatedAt    int64  `json:"createdAt"`
	MemberCount  int    `json:"memberCount"`
	ExpenseCount int    `json:"expenseCount"`
	Owned        bool   `json:"owned"`
	// Balance is the reader's, in the trip's currency; null when they are in
	// nobody's split yet.
	Balance *float64 `json:"balance"`
}

type tripRow struct {
	id, name, kind, currency string
	createdAt                int64
	owner                    sql.NullString
}

func scanTripRows(rows *sql.Rows) ([]tripRow, error) {
	var out []tripRow
	for rows.Next() {
		var t tripRow
		if err := rows.Scan(&t.id, &t.name, &t.kind, &t.currency, &t.createdAt, &t.owner); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	return out, closeRows(rows)
}

// ListTrips is listTrips(): the trips an account is in, newest first, each
// with the reader's balance from the same maths as the trip itself.
func ListTrips(ctx context.Context, q db.Querier, userID string) ([]TripSummary, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, kind, currency, created_at, owner_id
		FROM "trips" WHERE "trips"."owner_id" = ?`, userID)
	if err != nil {
		return nil, err
	}
	owned, err := scanTripRows(rows)
	if err != nil {
		return nil, err
	}

	rows, err = q.QueryContext(ctx, `SELECT "trip_id" FROM "trip_access" WHERE "trip_access"."user_id" = ?`, userID)
	if err != nil {
		return nil, err
	}
	var sharedIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		sharedIDs = append(sharedIDs, id)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	for _, t := range owned {
		seen[t.id] = true
	}
	all := owned
	for _, id := range sharedIDs {
		if seen[id] {
			continue
		}
		rows, err := q.QueryContext(ctx, `SELECT id, name, kind, currency, created_at, owner_id
			FROM "trips" WHERE "trips"."id" = ?`, id)
		if err != nil {
			return nil, err
		}
		found, err := scanTripRows(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, found...)
	}

	out := make([]TripSummary, 0, len(all))
	for _, t := range all {
		trip, err := GetTrip(ctx, q, t.id)
		if err != nil {
			return nil, err
		}
		s := TripSummary{
			ID: t.id, Name: t.name, Kind: kindOrTrip(t.kind), Currency: t.currency,
			CreatedAt: t.createdAt, Owned: t.owner.Valid && t.owner.String == userID,
		}
		if trip != nil {
			s.MemberCount = len(trip.Members)
			s.ExpenseCount = len(trip.Expenses)
			for _, m := range trip.Members {
				if m.UserID != nil && *m.UserID == userID {
					balance := 0.0
					for _, b := range balances.CalculateBalances(trip.Maths()) {
						if b.MemberID == m.ID {
							balance = b.Balance
							break
						}
					}
					balance += 0
					s.Balance = &balance
					break
				}
			}
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

// MemberEmails is memberEmails(): the address behind each seat that has an
// account, by member id. For the owner only.
func MemberEmails(ctx context.Context, q db.Querier, tripID string) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT "members"."id", "users"."email" FROM "members"
		INNER JOIN "users" ON "members"."user_id" = "users"."id"
		WHERE "members"."trip_id" = ?`, tripID)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for rows.Next() {
		var id, email string
		if err := rows.Scan(&id, &email); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = email
	}
	return out, closeRows(rows)
}

// PayToFor is payToFor(): how a member of a trip wants to be paid, or nil.
func PayToFor(ctx context.Context, q db.Querier, tripID, memberID string) (*string, error) {
	if !IsValidID(tripID) || !IsValidID(memberID) {
		return nil, nil
	}
	var payTo sql.NullString
	err := q.QueryRowContext(ctx, `SELECT "users"."pay_to" FROM "members"
		INNER JOIN "users" ON "members"."user_id" = "users"."id"
		WHERE ("members"."id" = ? AND "members"."trip_id" = ?)`, memberID, tripID).Scan(&payTo)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return strPtr(payTo), nil
}

// AuthoredBy is authoredBy(): write IDs and retry keys for expenses and payments one
// account wrote.
func AuthoredBy(ctx context.Context, q db.Querier, tripID, userID string) (expenses, payments map[string]string, err error) {
	ids := func(table string) (map[string]string, error) {
		rows, err := q.QueryContext(ctx, `SELECT "id", coalesce("client_id", '') FROM "`+table+`" WHERE ("`+table+`"."trip_id" = ? AND "`+
			table+`"."created_by" = ?)`, tripID, userID)
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for rows.Next() {
			var id, key string
			if err := rows.Scan(&id, &key); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = key
		}
		return out, closeRows(rows)
	}
	if expenses, err = ids("expenses"); err != nil {
		return nil, nil, err
	}
	if payments, err = ids("payments"); err != nil {
		return nil, nil, err
	}
	return expenses, payments, nil
}

// ExpenseAuthors is expenseAuthors(): who entered each expense, by the name
// they go by in this trip (their seat's, else their account's).
func ExpenseAuthors(ctx context.Context, q db.Querier, tripID string) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT "expenses"."id", "members"."name", "users"."name"
		FROM "expenses"
		LEFT JOIN "users" ON "users"."id" = "expenses"."created_by"
		LEFT JOIN "members" ON ("members"."trip_id" = "expenses"."trip_id"
			AND "members"."user_id" = "expenses"."created_by")
		WHERE "expenses"."trip_id" = ?`, tripID)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for rows.Next() {
		var id string
		var seat, account sql.NullString
		if err := rows.Scan(&id, &seat, &account); err != nil {
			rows.Close()
			return nil, err
		}
		name := account
		if seat.Valid {
			name = seat
		}
		if name.Valid && name.String != "" {
			out[id] = name.String
		}
	}
	return out, closeRows(rows)
}

// CommentCounts is commentCounts(): how many comments each expense has.
func CommentCounts(ctx context.Context, q db.Querier, tripID string) (map[string]int, error) {
	rows, err := q.QueryContext(ctx, `SELECT "expense_id", count(*) FROM "comments"
		WHERE "comments"."trip_id" = ?1 AND "comments"."expense_id" IN
            (SELECT id FROM expenses WHERE trip_id=?1)
        GROUP BY "comments"."expense_id"`, tripID)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = n
	}
	return out, closeRows(rows)
}

// FindExpenseByClientID is findExpenseByClientId(): an expense already
// written under a client id, or nil.
func FindExpenseByClientID(ctx context.Context, q db.Querier, tripID, clientID string) (*Expense, error) {
	e, err := scanExpense(q.QueryRowContext(ctx, `SELECT `+expenseColumns+` FROM "expenses"
		WHERE ("expenses"."trip_id" = ? AND "expenses"."client_id" = ?)`, tripID, clientID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT "member_id", "share" FROM "expense_splits"
		WHERE "expense_splits"."expense_id" = ? ORDER BY rowid`, e.ID)
	if err != nil {
		return nil, err
	}
	var splits []splitRow
	for rows.Next() {
		var s splitRow
		if err := rows.Scan(&s.memberID, &s.share); err != nil {
			rows.Close()
			return nil, err
		}
		splits = append(splits, s)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	built := buildExpense(e, splits)
	return &built, nil
}
