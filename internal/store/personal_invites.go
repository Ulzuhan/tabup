package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
)

type PersonalInvite struct {
	Invite
	MemberID string `json:"memberId"`
}

// PersonalInvites is for the owner only. Addresses are neither needed nor
// returned. The join link is a bearer credential and never part of GetTrip.
func PersonalInvites(ctx context.Context, q db.Querier, tripID string) ([]PersonalInvite, error) {
	rows, err := q.QueryContext(ctx, `SELECT i.token, i.expires_at, m.id
		FROM invites i JOIN members m ON m.id=i.member_id AND m.trip_id=i.trip_id
		WHERE i.trip_id=? AND i.expires_at>? AND m.user_id IS NULL AND m.former_account=0
		ORDER BY m.position, i.created_at DESC`, tripID, db.NowMS())
	if err != nil {
		return nil, err
	}
	out := []PersonalInvite{}
	for rows.Next() {
		var i PersonalInvite
		if err := rows.Scan(&i.Token, &i.ExpiresAt, &i.MemberID); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, i)
	}
	return out, closeRows(rows)
}

var ErrDuplicateSeat = errors.New("participant already exists")
var ErrSeatUnavailable = errors.New("participant unavailable")

// InviteSeat reserves a free name or adds a new person. Retrying for the
// same seat returns the current invitation. No existing split is updated.
func InviteSeat(ctx context.Context, sqlDB *sql.DB, tripID, memberID, name string) (*PersonalInvite, error) {
	var result PersonalInvite
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if name != "" {
			name = jsstr.Trim(name)
			if memberID != "" || name == "" || jsstr.Len(name) > 50 {
				return ErrSeatUnavailable
			}
			taken, err := MemberNameTaken(ctx, tx, tripID, name, "")
			if err != nil {
				return err
			}
			if taken {
				return ErrDuplicateSeat
			}
			n, err := memberCount(ctx, tx, tripID)
			if err != nil {
				return err
			}
			m, err := AddMember(ctx, tx, tripID, name, model.Emojis[n%len(model.Emojis)], "")
			if err != nil {
				return err
			}
			if m == nil {
				return ErrSeatUnavailable
			}
			memberID = m.ID
		} else {
			active, err := PersonalInvites(ctx, tx, tripID)
			if err != nil {
				return err
			}
			for _, link := range active {
				if link.MemberID == memberID {
					result = link
					return nil
				}
			}
			var available int
			err = tx.QueryRowContext(ctx, `SELECT 1 FROM members WHERE trip_id=? AND id=? AND user_id IS NULL AND former_account=0`, tripID, memberID).Scan(&available)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrSeatUnavailable
			}
			if err != nil {
				return err
			}
		}
		i, err := CreateInvite(ctx, tx, tripID, memberID, "")
		if err != nil {
			return err
		}
		if i == nil {
			return ErrSeatUnavailable
		}
		result = PersonalInvite{Invite: *i, MemberID: memberID}
		// Connected clients must stop offering this seat for general claims.
		if name == "" {
			return touchTrip(ctx, tx, tripID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func RevokeSeatInvite(ctx context.Context, sqlDB *sql.DB, tripID, token string) error {
	return db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM invites WHERE trip_id=? AND token=? AND member_id IS NOT NULL`, tripID, token)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		return touchTrip(ctx, tx, tripID)
	})
}
