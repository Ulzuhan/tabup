package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/Ulzuhan/tabup/internal/db"
)

// GroupPreferences belong to the reader, never to the ledger. No table or
// trip version changes, so an older binary can still read and edit the group.
type GroupPreferences struct {
	Archived bool   `json:"archived"`
	Pinned   bool   `json:"pinned"`
	Cover    string `json:"cover"`
}

func ValidCover(name string) bool {
	switch name {
	case "", "tram", "pagoda", "loft", "york", "peaks", "cove", "tower", "forest", "aurora", "coast":
		return true
	}
	return false
}

const prefNamespace = "tabup.groups.v1."

func readerPrefix(userID string) string {
	return prefNamespace + hex.EncodeToString([]byte(userID)) + "."
}

func parsePreferences(raw string) GroupPreferences {
	var p GroupPreferences
	if json.Unmarshal([]byte(raw), &p) != nil {
		return GroupPreferences{}
	}
	if !ValidCover(p.Cover) {
		p.Cover = ""
	}
	if p.Archived {
		p.Pinned = false
	}
	return p
}

// GroupPreference returns nil for the default state, including old databases.
// Its callers already hold the trip lock and have verified read access.
func GroupPreference(ctx context.Context, q db.Querier, userID, tripID string) (*GroupPreferences, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, readerPrefix(userID)+tripID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := parsePreferences(raw)
	return &p, nil
}

func SaveGroupPreferences(ctx context.Context, q db.Querier, userID, tripID string, p GroupPreferences) error {
	if userID == "" || !IsValidID(tripID) || !ValidCover(p.Cover) || (p.Archived && p.Pinned) {
		return errors.New("invalid group preferences")
	}
	key := readerPrefix(userID) + tripID
	if p == (GroupPreferences{}) {
		_, err := q.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, key)
		return err
	}
	buf, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO app_settings (key,value) VALUES (?,?)
        ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(buf))
	return err
}
