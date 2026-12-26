package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
)

// ─── One request at a time ────────────────────────────────────────────

var mutexes sync.Map // *sql.DB → *sync.RWMutex

// Mutex is the lock that makes a trip request atomic, one per database.
//
// Node runs every handler on one thread, and once a request's body has been
// read nothing else runs until the handler answers (every database call is
// synchronous). Several rules lean on that without saying so: adding the same
// address twice at once makes one seat, two hand-overs at once leave one
// owner, two claims of a seat give one 200 and one 409. Go serves requests in
// parallel, so the trip handlers take this lock — exclusively to write,
// shared to read — after reading the body and before authorising, which is
// the same ordering a Node handler saw.
func Mutex(sqlDB *sql.DB) *sync.RWMutex {
	if m, ok := mutexes.Load(sqlDB); ok {
		return m.(*sync.RWMutex)
	}
	m, _ := mutexes.LoadOrStore(sqlDB, &sync.RWMutex{})
	return m.(*sync.RWMutex)
}

// ─── Writes ───────────────────────────────────────────────────────────

// touchTrip marks a trip as changed: every write bumps the version.
func touchTrip(ctx context.Context, q db.Querier, tripID string) error {
	_, err := q.ExecContext(ctx, `UPDATE "trips" SET "updated_at" = ?, "version" = "trips"."version" + 1
		WHERE "trips"."id" = ?`, db.NowMS(), tripID)
	return err
}

// belongsToTrip is belongsToTrip(): whether a row of `table` is in the trip
// it is being changed through. The id arrives in a body; the authorisation
// came from the URL.
func belongsToTrip(ctx context.Context, q db.Querier, table, rowID, tripID string) (bool, error) {
	var one string
	err := q.QueryRowContext(ctx, `SELECT "id" FROM "`+table+`" WHERE ("`+table+`"."id" = ? AND "`+
		table+`"."trip_id" = ?)`, rowID, tripID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// AuthorCheck is the answer of AuthorRule.
type AuthorCheck string

const (
	AuthorOK        AuthorCheck = "ok"
	AuthorMissing   AuthorCheck = "missing"
	AuthorForbidden AuthorCheck = "forbidden"
)

// Caller is who is asking: the account (may be "") and whether it owns the
// trip.
type Caller struct {
	ID      string
	IsOwner bool
}

// AuthorRule binds the row to the requested group. Expense editing also
// allows the payer. A payment's parties are not necessarily its author.
func AuthorRule(ctx context.Context, q db.Querier, kind, rowID, tripID string, caller Caller) (AuthorCheck, error) {
	if !IsValidID(tripID) || !IsValidID(rowID) {
		return AuthorMissing, nil
	}
	var createdBy sql.NullString
	var err error
	var paidBy string
	switch kind {
	case "expense":
		err = q.QueryRowContext(ctx, `SELECT created_by,paid_by FROM expenses WHERE id=? AND trip_id=?`, rowID, tripID).Scan(&createdBy, &paidBy)
	case "payment":
		err = q.QueryRowContext(ctx, `SELECT created_by FROM payments WHERE id=? AND trip_id=?`, rowID, tripID).Scan(&createdBy)
	default:
		return AuthorMissing, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return AuthorMissing, nil
	}
	if err != nil {
		return "", err
	}
	if caller.IsOwner || (createdBy.Valid && caller.ID != "" && createdBy.String == caller.ID) {
		return AuthorOK, nil
	}
	if kind == "expense" && caller.ID != "" {
		seat, err := MemberForUser(ctx, q, tripID, caller.ID)
		if err != nil {
			return "", err
		}
		if seat != nil && paidBy == seat.ID {
			return AuthorOK, nil
		}
	}
	return AuthorForbidden, nil
}

// NewMember is a bare name to seat when a trip is created.
type NewMember struct {
	Name  string
	Emoji string
}

// CreateTripInput is CreateTripInput of src/lib/store.ts.
type CreateTripInput struct {
	Cover     string
	Name      string
	Kind      string
	Currency  string
	Members   []NewMember
	OwnerID   string
	OwnerName string
}

// CreateTrip is createTrip(): the trip and its first participants in one
// transaction, the owner first and linked to their account.
func CreateTrip(ctx context.Context, sqlDB *sql.DB, in CreateTripInput) (*Trip, error) {
	id := GenerateID()
	now := db.NowMS()

	// The owner's face: theirs if they chose one, otherwise the first.
	ownerEmoji := model.Emojis[0]
	if in.OwnerID != "" {
		var emoji sql.NullString
		err := sqlDB.QueryRowContext(ctx, `SELECT "emoji" FROM "users" WHERE "users"."id" = ?`, in.OwnerID).Scan(&emoji)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if emoji.Valid && emoji.String != "" {
			ownerEmoji = emoji.String
		}
	}

	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO "trips"
			("id", "name", "currency", "created_at", "updated_at", "version", "owner_id", "kind", "budget")
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
			id, in.Name, in.Currency, now, now, 1, in.OwnerID, in.Kind); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO "members"
			("id", "trip_id", "name", "emoji", "position", "user_id")
			VALUES (?, ?, ?, ?, ?, ?)`, GenerateID(), id, in.OwnerName, ownerEmoji, 0, in.OwnerID); err != nil {
			return err
		}
		if in.Cover != "" {
			if err := SaveGroupPreferences(ctx, tx, in.OwnerID, id, GroupPreferences{Cover: in.Cover}); err != nil {
				return err
			}
		}
		for i, m := range in.Members {
			if _, err := tx.ExecContext(ctx, `INSERT INTO "members"
				("id", "trip_id", "name", "emoji", "position", "user_id")
				VALUES (?, ?, ?, ?, ?, NULL)`, GenerateID(), id, m.Name, m.Emoji, i+1); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return GetTrip(ctx, sqlDB, id)
}

// DeleteTrip is deleteTrip(): members, expenses, splits and payments go with
// it through ON DELETE CASCADE.
func DeleteTrip(ctx context.Context, sqlDB *sql.DB, id string) (bool, error) {
	if !IsValidID(id) {
		return false, nil
	}
	var deleted bool
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM "trips" WHERE "trips"."id" = ?`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		deleted = n > 0
		if deleted {
			if err := forgetTransfer(ctx, tx, id, "*"); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key GLOB ?`, prefNamespace+"*."+id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key GLOB ?`, splitPrefix+id+".*")
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key GLOB ?`, settlementKey(id)+"*")
		return err
	})
	return deleted && err == nil, err
}

// TripMeta is the patch of updateTripMeta(): only the set fields change.
type TripMeta struct {
	Name     *string
	Kind     *string
	Currency *string
	// SetBudget says whether Budget (nil meaning null) is part of the patch.
	SetBudget bool
	Budget    *float64
}

// UpdateTripMeta is updateTripMeta().
func UpdateTripMeta(ctx context.Context, q db.Querier, id string, patch TripMeta) (bool, error) {
	if !IsValidID(id) {
		return false, nil
	}
	set := ""
	var args []any
	add := func(col string, v any) {
		set += `"` + col + `" = ?, `
		args = append(args, v)
	}
	if patch.Name != nil {
		add("name", *patch.Name)
	}
	if patch.Kind != nil {
		add("kind", *patch.Kind)
	}
	if patch.Currency != nil {
		add("currency", *patch.Currency)
	}
	if patch.SetBudget {
		if patch.Budget == nil {
			add("budget", nil)
		} else {
			add("budget", *patch.Budget)
		}
	}
	args = append(args, db.NowMS(), id)
	res, err := q.ExecContext(ctx, `UPDATE "trips" SET `+set+`"updated_at" = ?, "version" = "trips"."version" + 1
		WHERE "trips"."id" = ?`, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ExpenseInput is AddExpenseInput / UpdateExpenseInput.
type ExpenseInput struct {
	Transfer      *TripPanelIntent `json:"-"`
	Description   string
	Amount        float64
	Currency      string
	AmountBase    float64
	PaidBy        string
	SplitAmong    []string
	SplitShares   map[string]float64 // nil: one each
	SplitMode     string
	Category      string
	Date          int64
	ExchangeRate  *float64
	RateAvailable bool
	Note          *string
	Receipt       *string
	ClientID      *string
	CreatedBy     string
}

func shareOf(shares map[string]float64, memberID string) float64 {
	if w, ok := shares[memberID]; ok {
		return w
	}
	return 1
}

func nullable(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func nullableFloat(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// AddExpense is addExpense(): the expense and its splits in one transaction.
// A retry carrying a client id that already landed gets back what was
// stored instead of a second copy.
func AddExpense(ctx context.Context, sqlDB *sql.DB, tripID string, in ExpenseInput) (*Expense, error) {
	if !IsValidID(tripID) {
		return nil, nil
	}
	if in.ClientID != nil && *in.ClientID != "" {
		existing, err := FindExpenseByClientID(ctx, sqlDB, tripID, *in.ClientID)
		if err != nil || existing != nil {
			return existing, err
		}
	}

	expenseID := GenerateID()
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if in.Transfer != nil {
			if err := saveTransfer(ctx, tx, tripID, expenseID, in); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO "expenses"
			("id", "trip_id", "description", "amount", "currency", "amount_base", "paid_by", "category",
			 "date", "exchange_rate", "note", "receipt", "client_id", "rate_available", "created_by")
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			expenseID, tripID, in.Description, in.Amount, in.Currency, in.AmountBase, in.PaidBy, in.Category,
			in.Date, nullableFloat(in.ExchangeRate), nullable(in.Note), nullable(in.Receipt), nullable(in.ClientID),
			db.Bool(in.RateAvailable), nullIfEmpty(in.CreatedBy)); err != nil {
			return err
		}
		for _, memberID := range in.SplitAmong {
			if _, err := tx.ExecContext(ctx, `INSERT INTO "expense_splits" ("expense_id", "member_id", "share")
				VALUES (?, ?, ?)`, expenseID, memberID, shareOf(in.SplitShares, memberID)); err != nil {
				return err
			}
		}
		if err := saveSplitMode(ctx, tx, tripID, expenseID, in.SplitMode); err != nil {
			return err
		}
		return touchTrip(ctx, tx, tripID)
	})
	if err != nil {
		return nil, err
	}
	return findExpense(ctx, sqlDB, tripID, expenseID)
}

func findExpense(ctx context.Context, q db.Querier, tripID, expenseID string) (*Expense, error) {
	trip, err := GetTrip(ctx, q, tripID)
	if err != nil || trip == nil {
		return nil, err
	}
	for i := range trip.Expenses {
		if trip.Expenses[i].ID == expenseID {
			return &trip.Expenses[i], nil
		}
	}
	return nil, nil
}

// UpdateExpense atomically replaces the fields resolved by the handler and
// the split. The original author and client receipt are immutable.
func UpdateExpense(ctx context.Context, sqlDB *sql.DB, tripID, expenseID string, in ExpenseInput) (*Expense, error) {
	if !IsValidID(tripID) || !IsValidID(expenseID) {
		return nil, nil
	}
	ok, err := belongsToTrip(ctx, sqlDB, "expenses", expenseID, tripID)
	if err != nil || !ok {
		return nil, err
	}
	err = db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE "expenses" SET
            "description" = ?, "amount" = ?, "currency" = ?, "amount_base" = ?, "paid_by" = ?,
            "category" = ?, "date" = ?, "exchange_rate" = ?, "rate_available" = ?, "note" = ?, "receipt" = ?
            WHERE "id" = ? AND "trip_id" = ?`, in.Description, in.Amount, in.Currency, in.AmountBase, in.PaidBy,
			in.Category, in.Date, nullableFloat(in.ExchangeRate), db.Bool(in.RateAvailable),
			nullable(in.Note), nullable(in.Receipt), expenseID, tripID); err != nil {
			return err
		}
		if in.SplitAmong != nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM "expense_splits" WHERE "expense_splits"."expense_id" = ?`,
				expenseID); err != nil {
				return err
			}
			for _, memberID := range in.SplitAmong {
				if _, err := tx.ExecContext(ctx, `INSERT INTO "expense_splits" ("expense_id", "member_id", "share")
					VALUES (?, ?, ?)`, expenseID, memberID, shareOf(in.SplitShares, memberID)); err != nil {
					return err
				}
			}
		}
		// The sender can see that TabUp was edited independently. Keep the
		// original amount in the receipt and never copy edits back to the trip.
		if _, err := tx.ExecContext(ctx, `UPDATE app_settings SET value=json_set(value,'$.edited',json('true')) WHERE key=?`,
			transferItem+tripID+"."+expenseID); err != nil {
			return err
		}
		if err := saveSplitMode(ctx, tx, tripID, expenseID, in.SplitMode); err != nil {
			return err
		}
		return touchTrip(ctx, tx, tripID)
	})
	if err != nil {
		return nil, err
	}
	return findExpense(ctx, sqlDB, tripID, expenseID)
}

// DeleteExpense is deleteExpense().
func DeleteExpense(ctx context.Context, sqlDB *sql.DB, tripID, expenseID string) (bool, error) {
	var removed bool
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if err := retireExpense(ctx, tx, tripID, expenseID); err != nil {
			return err
		}
		var err error
		removed, err = deleteRow(ctx, tx, "expenses", tripID, expenseID)
		if err != nil || !removed {
			return err
		}
		if err := forgetTransfer(ctx, tx, tripID, expenseID); err != nil {
			return err
		}
		return saveSplitMode(ctx, tx, tripID, expenseID, "")
	})
	return removed && err == nil, err
}

func deleteRow(ctx context.Context, q db.Querier, table, tripID, rowID string) (bool, error) {
	if !IsValidID(tripID) || !IsValidID(rowID) {
		return false, nil
	}
	res, err := q.ExecContext(ctx, `DELETE FROM "`+table+`" WHERE ("`+table+`"."id" = ? AND "`+
		table+`"."trip_id" = ?)`, rowID, tripID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 {
		if err := touchTrip(ctx, q, tripID); err != nil {
			return false, err
		}
	}
	return n > 0, nil
}

// PaymentInput is AddPaymentInput.
type PaymentInput struct {
	Method          string
	ExchangeRate    float64
	ExpectedVersion int64
	ActorName       string
	ClientID        *string
	From            string
	To              string
	Amount          float64
	Currency        string
	AmountBase      float64
	RateAvailable   bool
	Date            int64
	Note            *string
	CreatedBy       string
}

// AddPayment is addPayment(). A client id that already landed returns the
// stored payment.
func AddPayment(ctx context.Context, sqlDB *sql.DB, tripID string, in PaymentInput) (*Payment, error) {
	if !IsValidID(tripID) {
		return nil, nil
	}
	if in.ClientID != nil && *in.ClientID != "" {
		p, err := scanPayment(sqlDB.QueryRowContext(ctx, `SELECT id, from_member, to_member, amount, currency,
				amount_base, rate_available, date, note
			FROM "payments" WHERE ("payments"."trip_id" = ? AND "payments"."client_id" = ?)`, tripID, *in.ClientID))
		if err == nil {
			return &p, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}

	id := GenerateID()
	payment := &Payment{
		ID: id, From: in.From, To: in.To, Amount: in.Amount, Currency: in.Currency,
		AmountBase: in.AmountBase, RateAvailable: in.RateAvailable, Date: in.Date, Note: in.Note,
		Method: in.Method, ExchangeRate: in.ExchangeRate,
	}
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if err := activeVersion(ctx, tx, tripID, in.ExpectedVersion, false); err != nil {
			return err
		}
		if in.ClientID != nil {
			if used, err := VoidedClient(ctx, tx, tripID, *in.ClientID); err != nil {
				return err
			} else if used {
				return ErrSettlementChanged
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO "payments"
			("id", "trip_id", "from_member", "to_member", "amount", "currency", "amount_base", "rate_available",
			 "date", "note", "client_id", "created_by")
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, tripID, in.From, in.To, in.Amount, in.Currency, in.AmountBase, db.Bool(in.RateAvailable),
			in.Date, nullable(in.Note), nullable(in.ClientID), nullIfEmpty(in.CreatedBy)); err != nil {
			return err
		}
		if err := touchTrip(ctx, tx, tripID); err != nil {
			return err
		}
		return appendSettlement(ctx, tx, tripID, Actor{ID: in.CreatedBy, Name: in.ActorName}, SettlementEvent{Action: "register", Value: payment})
	})
	if err != nil {
		return nil, err
	}
	return payment, nil
}

// ─── Activity ─────────────────────────────────────────────────────────

// Actor is who did something: the account and its own name.
type Actor struct {
	ID   string
	Name string
}

// LogActivity is logActivity(): a line in the trip's feed, under the name the
// actor goes by in this trip. Never fails the caller: the error is returned
// for the log only.
func LogActivity(ctx context.Context, q db.Querier, tripID string, user *Actor, action string, subject *string) error {
	actorName := "?"
	var userID any
	if user != nil {
		userID = user.ID
		seat, err := MemberForUser(ctx, q, tripID, user.ID)
		if err != nil {
			return err
		}
		if seat != nil {
			actorName = seat.Name
		} else {
			actorName = user.Name
		}
	}
	var subj any
	if subject != nil {
		subj = jsstr.Slice(*subject, 100)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO "activity"
		("id", "trip_id", "user_id", "actor_name", "action", "subject", "created_at")
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		GenerateID(), tripID, userID, jsstr.Slice(actorName, 50), action, subj, db.NowMS())
	return err
}

// ActivityEntry is ActivityEntry of src/lib/store.ts.
type ActivityEntry struct {
	ID        string  `json:"id"`
	ActorName string  `json:"actorName"`
	Action    string  `json:"action"`
	Subject   *string `json:"subject"`
	CreatedAt int64   `json:"createdAt"`
}

// ReadActivity is readActivity(): the feed, newest first, at most
// min(limit, 200) entries.
func ReadActivity(ctx context.Context, q db.Querier, tripID string, limit int) ([]ActivityEntry, error) {
	out := []ActivityEntry{}
	if !IsValidID(tripID) {
		return out, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT "id", "actor_name", "action", "subject", "created_at"
		FROM "activity" WHERE "activity"."trip_id" = ?
		ORDER BY "activity"."created_at" DESC LIMIT ?`, tripID, min(limit, 200))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e ActivityEntry
		var subject sql.NullString
		if err := rows.Scan(&e.ID, &e.ActorName, &e.Action, &subject, &e.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		e.Subject = strPtr(subject)
		out = append(out, e)
	}
	return out, closeRows(rows)
}

// ─── Comments ─────────────────────────────────────────────────────────

// Comment is Comment of src/lib/store.ts.
type Comment struct {
	ID         string `json:"id"`
	AuthorName string `json:"authorName"`
	Body       string `json:"body"`
	CreatedAt  int64  `json:"createdAt"`
	Mine       bool   `json:"mine"`
}

// ReadComments is readComments(): oldest first.
func ReadComments(ctx context.Context, q db.Querier, tripID, expenseID string, reader Caller) ([]Comment, error) {
	out := []Comment{}
	if !IsValidID(tripID) || !IsValidID(expenseID) {
		return out, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT "id", "user_id", "author_name", "body", "created_at"
		FROM "comments" WHERE ("comments"."trip_id" = ? AND "comments"."expense_id" = ?)
		ORDER BY "comments"."created_at" ASC`, tripID, expenseID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Comment
		var userID sql.NullString
		if err := rows.Scan(&c.ID, &userID, &c.AuthorName, &c.Body, &c.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		c.Mine = reader.IsOwner || (userID.Valid && userID.String != "" && userID.String == reader.ID)
		out = append(out, c)
	}
	return out, closeRows(rows)
}

// AddComment is addComment(): nil when the body is empty once trimmed or the
// expense is not in this trip.
func AddComment(ctx context.Context, q db.Querier, tripID, expenseID, userID, authorName, body string) (*Comment, error) {
	body = jsstr.Slice(jsstr.Trim(body), 500)
	if body == "" {
		return nil, nil
	}
	ok, err := belongsToTrip(ctx, q, "expenses", expenseID, tripID)
	if err != nil || !ok {
		return nil, err
	}
	id := GenerateID()
	createdAt := db.NowMS()
	if _, err := q.ExecContext(ctx, `INSERT INTO "comments"
		("id", "expense_id", "trip_id", "user_id", "author_name", "body", "created_at")
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, expenseID, tripID, userID, jsstr.Slice(authorName, 50), body, createdAt); err != nil {
		return nil, err
	}
	return &Comment{ID: id, AuthorName: authorName, Body: body, CreatedAt: createdAt, Mine: true}, nil
}

// DeleteComment is deleteComment(): its author's or the owner's to delete.
func DeleteComment(ctx context.Context, q db.Querier, tripID, commentID string, reader Caller) (AuthorCheck, error) {
	if !IsValidID(tripID) || !IsValidID(commentID) {
		return AuthorMissing, nil
	}
	var userID sql.NullString
	err := q.QueryRowContext(ctx, `SELECT "user_id" FROM "comments"
		WHERE ("comments"."id" = ? AND "comments"."trip_id" = ?)`, commentID, tripID).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return AuthorMissing, nil
	}
	if err != nil {
		return "", err
	}
	if !reader.IsOwner && !(userID.Valid && userID.String != "" && userID.String == reader.ID) {
		return AuthorForbidden, nil
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM "comments" WHERE "comments"."id" = ?`, commentID); err != nil {
		return "", err
	}
	return AuthorOK, nil
}

// ClientWrite returns only the receipt for a retry. The caller already holds the
// trip write lock and has checked access, including after any exchange-rate fetch.
func ClientWrite(ctx context.Context, q db.Querier, tripID, key string, payment bool) (id, author string, err error) {
	query := `SELECT id, coalesce(created_by, '') FROM expenses WHERE trip_id=? AND client_id=?`
	if payment {
		query = `SELECT id, coalesce(created_by, '') FROM payments WHERE trip_id=? AND client_id=?`
	}
	err = q.QueryRowContext(ctx, query, tripID, key).Scan(&id, &author)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return
}
