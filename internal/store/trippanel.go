package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Ulzuhan/tabup/internal/db"
)

// Intentionally separate from client_id: it is client-supplied and unique
// within a group only. One TripPanel cost can be sent to at most one group.
const transferKey = "tabup.trippanel.v1.key."
const transferItem = "tabup.trippanel.v1.item."

var ErrTransferUsed = errors.New("transfer already processed")

type TripPanelIntent struct {
	Key          string
	GroupVersion int64
	Snapshot     TripPanelSnapshot
}
type TripPanelSnapshot struct {
	Version   int64  `json:"version"`
	Cents     int64  `json:"cents"`
	Currency  string `json:"currency"`
	BaseCents int64  `json:"baseCents"`
	Kind      string `json:"kind"`
	Day       string `json:"day"`
	Edited    bool   `json:"edited,omitempty"`
}
type TripPanelReceipt struct {
	TripPanelSnapshot
	Group   string `json:"group,omitempty"`
	Name    string `json:"name,omitempty"`
	Base    string `json:"base,omitempty"`
	Expense string `json:"expense,omitempty"`
	Retired bool   `json:"retired,omitempty"`
}

func saveTransfer(ctx context.Context, tx *sql.Tx, group, row string, in ExpenseInput) error {
	intent := in.Transfer
	if err := activeVersion(ctx, tx, group, intent.GroupVersion, false); err != nil {
		return err
	}
	access, err := AccessLevel(ctx, tx, group, in.CreatedBy)
	if err != nil {
		return err
	}
	if !CanWrite(access) {
		return ErrSettlementChanged
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?) ON CONFLICT(key) DO NOTHING`, transferKey+intent.Key, group+"."+row)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrTransferUsed
	}
	data, err := json.Marshal(intent.Snapshot)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)`, transferItem+group+"."+row, string(data))
	return err
}

// Keep only the opaque deduplication marker after a deletion. A stale,
// queued confirmation must never re-create a removed expense or group.
func forgetTransfer(ctx context.Context, tx *sql.Tx, group, row string) error {
	if !IsValidID(group) || (row != "*" && !IsValidID(row)) {
		return nil
	}
	match := group + "." + row
	result, err := tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key GLOB ?`, transferItem+match)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE app_settings SET value='retired' WHERE key GLOB ? AND value GLOB ?`, transferKey+"*", match)
	return err
}

func ReadTransfer(ctx context.Context, q db.Querier, key, user string) (*TripPanelReceipt, error) {
	var ref string
	err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, transferKey+key).Scan(&ref)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hidden := &TripPanelReceipt{Retired: true}
	id, row, ok := strings.Cut(ref, ".")
	if !ok || !IsValidID(id) || !IsValidID(row) {
		return hidden, nil
	}
	level, err := AccessLevel(ctx, q, id, user)
	if err != nil {
		return nil, err
	}
	if !CanRead(level) {
		return hidden, nil
	}
	result := &TripPanelReceipt{Group: id, Expense: row}
	var snapshot string
	err = q.QueryRowContext(ctx, `SELECT t.name,t.currency,s.value
    FROM expenses e JOIN trips t ON t.id=e.trip_id JOIN app_settings s ON s.key=?
    WHERE e.id=? AND e.trip_id=? AND e.created_by=?`, transferItem+ref, row, id, user).Scan(&result.Name, &result.Base, &snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return hidden, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(snapshot), &result.TripPanelSnapshot); err != nil {
		return nil, err
	}
	return result, nil
}

// Only the fields needed by the picker. Do not return user identifiers,
// email addresses, reservations, other expenses or even payment history.
type TransferPerson struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mine bool   `json:"mine"`
}
type TransferGroup struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Currency string           `json:"currency"`
	Closed   bool             `json:"closed"`
	Members  []TransferPerson `json:"members"`
}

func TransferGroups(ctx context.Context, q db.Querier, user string) ([]TransferGroup, error) {
	rows, err := q.QueryContext(ctx, visibleGroups+`
    SELECT t.id,t.name,t.currency,c.key IS NOT NULL,m.id,m.name,coalesce(m.user_id=?1,0)
    FROM visible v JOIN trips t ON t.id=v.id
    LEFT JOIN app_settings c ON c.key=?2 || t.id || '.closed'
    LEFT JOIN members m ON m.trip_id=t.id AND (
      m.user_id IS NULL OR m.user_id=t.owner_id OR EXISTS (
        SELECT 1 FROM trip_access a WHERE a.trip_id=t.id AND a.user_id=m.user_id))
    ORDER BY c.key IS NOT NULL, t.updated_at DESC,t.id,m.position,m.rowid`, user, settlementPrefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []TransferGroup{}
	for rows.Next() {
		var g TransferGroup
		var id, name sql.NullString
		var mine bool
		if err := rows.Scan(&g.ID, &g.Name, &g.Currency, &g.Closed, &id, &name, &mine); err != nil {
			return nil, err
		}
		if len(groups) == 0 || groups[len(groups)-1].ID != g.ID {
			g.Members = []TransferPerson{}
			groups = append(groups, g)
		}
		if id.Valid {
			current := &groups[len(groups)-1]
			current.Members = append(current.Members, TransferPerson{id.String, name.String, mine})
		}
	}
	return groups, rows.Err()
}

// Other badges need no group information. Return positions in the signed list
// so neither service needs to disclose its local costs or member identifiers.
func TransferBadges(ctx context.Context, q db.Querier, keys []string, user string) ([]int, error) {
	found := []int{}
	if len(keys) == 0 || len(keys) > 100 {
		return found, nil
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, visibleGroups+`
    SELECT i.key
    FROM json_each(?2) i
    JOIN app_settings a ON a.key=?3 || i.value
    JOIN expenses e ON e.id=substr(a.value,instr(a.value,'.')+1)
       AND a.value=e.trip_id || '.' || e.id AND e.created_by=?1
    JOIN visible v ON v.id=e.trip_id`, user, string(raw), transferKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var index int
		if err := rows.Scan(&index); err != nil {
			return nil, err
		}
		found = append(found, index)
	}
	return found, rows.Err()
}
