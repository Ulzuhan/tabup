package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// Keep the active payments table readable by every existing client. Versioned
// snapshots and the closure marker are scoped to the trip and deleted with it.
const settlementPrefix = "tabup.settle.v1."

func settlementKey(id string) string { return settlementPrefix + id + "." }

var ErrSettlementChanged = errors.New("group or payment has changed")
var ErrStillOwed = errors.New("not every balance is zero")
var ErrPaymentLimit = errors.New("payment exceeds the outstanding balance")

type SettlementEvent struct {
	Action    string   `json:"action"`
	At        int64    `json:"at"`
	Actor     string   `json:"actor"`
	Reason    string   `json:"reason,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	Value     *Payment `json:"value,omitempty"`
	Sender    string   `json:"sender,omitempty"`
	Recipient string   `json:"recipient,omitempty"`
	// Existing rows have no creation log. Keep the actual row on its first
	// edit, without fabricating a registration date, actor or exchange rate.
	Original          *Payment `json:"original,omitempty"`
	OriginalSender    string   `json:"originalSender,omitempty"`
	OriginalRecipient string   `json:"originalRecipient,omitempty"`
}

func ClosedAt(ctx context.Context, q db.Querier, id string) (int64, error) {
	var closed int64
	err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, settlementKey(id)+"closed").Scan(&closed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err == nil && closed <= 0 {
		return 0, ErrSettlementChanged
	}
	return closed, err
}

// AttachHistory is only needed on detailed reads and corrections, never on
// every expense, group card or permission check. No client IDs are exposed.
func AttachHistory(ctx context.Context, q db.Querier, t *Trip) error {
	rows, err := q.QueryContext(ctx, `SELECT value FROM app_settings WHERE key GLOB ? ORDER BY key`, settlementKey(t.ID)+"event.*")
	if err != nil {
		return err
	}
	defer rows.Close()
	latest := make(map[string]*Payment)
	t.History = nil
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return err
		}
		var e SettlementEvent
		if err := json.Unmarshal([]byte(b), &e); err != nil {
			return err
		}
		if e.Value != nil {
			latest[e.Value.ID] = e.Value
		}
		t.History = append(t.History, e)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range t.Payments {
		p := &t.Payments[i]
		if saved := latest[p.ID]; saved != nil {
			p.Method = saved.Method
			p.ExchangeRate = saved.ExchangeRate
			p.logged = true
		}
	}
	return nil
}

func appendSettlement(ctx context.Context, tx *sql.Tx, tripID string, actor Actor, event SettlementEvent) error {
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM trips WHERE id=?`, tripID).Scan(&version); err != nil {
		return err
	}
	seat, err := MemberForUser(ctx, tx, tripID, actor.ID)
	if err != nil {
		return err
	}
	event.Actor = jsstr.Slice(actor.Name, 50)
	if seat != nil {
		event.Actor = seat.Name
	}
	if event.At == 0 {
		event.At = db.NowMS()
	}
	if event.Value != nil {
		if err := tx.QueryRowContext(ctx, `SELECT a.name,b.name FROM members a JOIN members b ON b.trip_id=a.trip_id WHERE a.trip_id=? AND a.id=? AND b.id=?`,
			tripID, event.Value.From, event.Value.To).Scan(&event.Sender, &event.Recipient); err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)`, fmt.Sprintf("%sevent.%020d", settlementKey(tripID), version), string(encoded))
	return err
}

func activeVersion(ctx context.Context, tx *sql.Tx, id string, expected int64, closed bool) error {
	var actual int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM trips WHERE id=?`, id).Scan(&actual); err != nil {
		return err
	}
	at, err := ClosedAt(ctx, tx, id)
	if err != nil {
		return err
	}
	if (expected != 0 && actual != expected) || closed != (at != 0) {
		return ErrSettlementChanged
	}
	return nil
}

func PendingInvites(ctx context.Context, q db.Querier, id string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM invites WHERE trip_id=? AND expires_at>?`, id, db.NowMS()).Scan(&n)
	return n, err
}

// ChangeStage validates the entire statement under the same transaction as
// invitation retirement, the audit event and the monotone version change.
func ChangeStage(ctx context.Context, d *sql.DB, t *Trip, actor Actor, closing bool, confirmedInvites int) error {
	return db.InTx(ctx, d, func(tx *sql.Tx) error {
		if err := activeVersion(ctx, tx, t.ID, t.Version, !closing); err != nil {
			return err
		}
		if level, err := AccessLevel(ctx, tx, t.ID, actor.ID); err != nil {
			return err
		} else if level != AccessOwner {
			return ErrSettlementChanged
		}
		action := "reopen"
		at := db.NowMS()
		key := settlementKey(t.ID) + "closed"
		if closing {
			current, err := GetTrip(ctx, tx, t.ID)
			if err != nil {
				return err
			}
			if current == nil {
				return ErrSettlementChanged
			}
			for _, entry := range balances.Statement(current.Maths()) {
				if entry.Balance != 0 {
					return ErrStillOwed
				}
			}
			n, err := PendingInvites(ctx, tx, t.ID)
			if err != nil {
				return err
			}
			if n != confirmedInvites {
				return ErrSettlementChanged
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM invites WHERE trip_id=?`, t.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)`, key, strconv.FormatInt(at, 10)); err != nil {
				return err
			}
			action = "closeGroup"
		} else if _, err := tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key=?`, key); err != nil {
			return err
		}
		if err := touchTrip(ctx, tx, t.ID); err != nil {
			return err
		}
		return appendSettlement(ctx, tx, t.ID, actor, SettlementEvent{Action: action, At: at})
	})
}

// Client IDs survive a void so an old device cannot resurrect a cancelled
// transfer when replaying its offline queue. Their presence is never exported.
func voidKey(tripID, clientID string) string {
	return settlementKey(tripID) + "void." + hex.EncodeToString([]byte(clientID))
}
func VoidedClient(ctx context.Context, q db.Querier, tripID, clientID string) (bool, error) {
	if clientID == "" {
		return false, nil
	}
	var present bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM app_settings WHERE key=?)`, voidKey(tripID, clientID)).Scan(&present)
	return present, err
}

func PaymentLimit(t *Trip, from, to, replace string) float64 {
	maths := t.Maths()
	kept := maths.Payments[:0]
	var before float64
	for i, p := range t.Payments {
		if replace != "" && p.ID == replace {
			if p.From == from && p.To == to {
				before = p.AmountBase
			}
			continue
		}
		kept = append(kept, maths.Payments[i])
	}
	maths.Payments = kept
	var debt, credit float64
	for _, b := range balances.Statement(maths) {
		if b.MemberID == from {
			debt = -b.Balance
		}
		if b.MemberID == to {
			credit = b.Balance
		}
	}
	// Allow a note-only correction after an expense changed the old balance.
	return math.Max(before, math.Min(debt, credit))
}

func (t *Trip) PaymentByID(id string) *Payment {
	for i := range t.Payments {
		if t.Payments[i].ID == id {
			return &t.Payments[i]
		}
	}
	return nil
}

// RevisePayment updates in place. A void retires the active projection only.
// Both operations keep the exact past currency, base amount and participant names.
func RevisePayment(ctx context.Context, d *sql.DB, t *Trip, actor Actor, event SettlementEvent) error {
	p := event.Value
	old := t.PaymentByID(p.ID)
	if old == nil {
		return ErrSettlementChanged
	}
	if !old.logged {
		event.Original = old
		if m := t.Member(old.From); m != nil {
			event.OriginalSender = m.Name
		}
		if m := t.Member(old.To); m != nil {
			event.OriginalRecipient = m.Name
		}
	}
	return db.InTx(ctx, d, func(tx *sql.Tx) error {
		if err := activeVersion(ctx, tx, t.ID, t.Version, false); err != nil {
			return err
		}
		level, err := AccessLevel(ctx, tx, t.ID, actor.ID)
		if err != nil {
			return err
		}
		check, err := AuthorRule(ctx, tx, "payment", p.ID, t.ID, Caller{ID: actor.ID, IsOwner: level == AccessOwner})
		if err != nil {
			return err
		}
		if check != AuthorOK || !CanWrite(level) {
			return ErrSettlementChanged
		}
		var result sql.Result
		if event.Action == "void" {
			var client sql.NullString
			if err := tx.QueryRowContext(ctx, `SELECT client_id FROM payments WHERE id=? AND trip_id=?`, p.ID, t.ID).Scan(&client); err != nil {
				return err
			}
			if client.String != "" {
				if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)`, voidKey(t.ID, client.String), p.ID); err != nil {
					return err
				}
			}
			result, err = tx.ExecContext(ctx, `DELETE FROM payments WHERE trip_id=? AND id=?`, t.ID, p.ID)
		} else if event.Action == "correct" {
			if p.AmountBase > PaymentLimit(t, p.From, p.To, p.ID) {
				return ErrPaymentLimit
			}
			result, err = tx.ExecContext(ctx, `UPDATE payments SET from_member=?,to_member=?,amount=?,currency=?,amount_base=?,rate_available=?,date=?,note=? WHERE trip_id=? AND id=?`,
				p.From, p.To, p.Amount, p.Currency, p.AmountBase, db.Bool(p.RateAvailable), p.Date, nullable(p.Note), t.ID, p.ID)
		} else {
			return ErrSettlementChanged
		}
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrSettlementChanged
		}
		if err := touchTrip(ctx, tx, t.ID); err != nil {
			return err
		}
		return appendSettlement(ctx, tx, t.ID, actor, event)
	})
}
