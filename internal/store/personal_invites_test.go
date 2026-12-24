package store

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/balances"
)

func TestPersonalLinkKeepsTheStatementAndOnlySeatsOneAccount(t *testing.T) {
	db := openDB(t)
	a := addUser(t, db, "Alex", "alex@example.com", "user")
	n := addUser(t, db, "Noa", "noa@example.com", "user")
	b := addUser(t, db, "Bea", "bea@example.com", "user")
	trip := newTrip(t, db, a, "Alex", "Noa", "Other")
	id, seat := trip.ID, trip.Members[1].ID
	paid := trip.Members[0].ID
	spend(t, db, id, paid, 86.50, []string{paid, seat, trip.Members[2].ID}, a)
	must[*Payment](t)(AddPayment(ctx, db, id, PaymentInput{From: seat, To: paid, Amount: 6.17, Currency: "EUR", AmountBase: 6.17, Date: 2, RateAvailable: true, CreatedBy: a}))
	before := must[*Trip](t)(GetTrip(ctx, db, id))
	link := must[*PersonalInvite](t)(InviteSeat(ctx, db, id, seat, ""))
	if again := must[*PersonalInvite](t)(InviteSeat(ctx, db, id, seat, "")); *again != *link {
		t.Fatal("link changed on retry")
	}
	if got := must[*Redeemed](t)(RedeemInvite(ctx, db, link.Token, Joiner{ID: a})); got != nil {
		t.Fatal("owner consumed another seat")
	}
	if got := must[*Seat](t)(ClaimMember(ctx, db, id, seat, b, false)); got != nil {
		t.Fatal("reserved seat claimed without link")
	}
	type result struct {
		id    string
		value *Redeemed
		err   error
	}
	ch := make(chan result, 2)
	for _, user := range []string{n, b} {
		go func() {
			v, e := RedeemInvite(ctx, db, link.Token, Joiner{ID: user})
			ch <- result{user, v, e}
		}()
	}
	used := 0
	for range 2 {
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatal(r.err)
			}
			if r.value != nil {
				if r.value.MemberID == nil || *r.value.MemberID != seat {
					t.Fatal("joined the wrong seat")
				}
				used++
			} else if must[Access](t)(AccessLevel(ctx, db, id, r.id)) != AccessNone {
				t.Fatal("orphan grant")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("join stalled")
		}
	}
	if used != 1 || must[*InviteDetails](t)(ReadInvite(ctx, db, link.Token)) != nil {
		t.Fatal("link was not single-use")
	}
	after := must[*Trip](t)(GetTrip(ctx, db, id))
	if len(after.Members) != len(before.Members) || !reflect.DeepEqual(before.Expenses, after.Expenses) || !reflect.DeepEqual(before.Payments, after.Payments) || !reflect.DeepEqual(balances.Statement(before.Maths()), balances.Statement(after.Maths())) {
		t.Fatal("statement changed by claim")
	}
}

func TestSeatInviteLifecycle(t *testing.T) {
	db := openDB(t)
	owner := addUser(t, db, "Alex", "alex@example.com", "user")
	user := addUser(t, db, "New", "new@example.com", "user")
	trip := newTrip(t, db, owner, "Alex", "Guest", "Former")
	foreign := newTrip(t, db, owner, "Alex", "Foreign")
	id := trip.ID
	if _, err := db.Exec(`UPDATE members SET former_account=1 WHERE id=?`, trip.Members[2].ID); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{trip.Members[0].ID, trip.Members[2].ID, foreign.Members[1].ID} {
		if _, err := InviteSeat(ctx, db, id, m, ""); !errors.Is(err, ErrSeatUnavailable) {
			t.Fatalf("reserved wrong seat: %s %v", m, err)
		}
	}
	if _, err := InviteSeat(ctx, db, id, "", "  gUeSt "); !errors.Is(err, ErrDuplicateSeat) {
		t.Fatal("duplicate accepted")
	}
	link := must[*PersonalInvite](t)(InviteSeat(ctx, db, id, "", "New"))
	if err := RevokeSeatInvite(ctx, db, foreign.ID, link.Token); err != nil {
		t.Fatal(err)
	}
	if len(must[[]PersonalInvite](t)(PersonalInvites(ctx, db, id))) != 1 {
		t.Fatal("wrong group revoked link")
	}
	if err := RevokeSeatInvite(ctx, db, id, link.Token); err != nil {
		t.Fatal(err)
	}
	if must[*Redeemed](t)(RedeemInvite(ctx, db, link.Token, Joiner{ID: user})) != nil {
		t.Fatal("revoked link succeeded")
	}
	if got := must[*Trip](t)(GetTrip(ctx, db, id)); got.Member(link.MemberID) == nil {
		t.Fatal("revocation removed participant")
	}
	expired := must[*PersonalInvite](t)(InviteSeat(ctx, db, id, link.MemberID, ""))
	if _, err := db.Exec(`UPDATE invites SET expires_at=0 WHERE token=?`, expired.Token); err != nil {
		t.Fatal(err)
	}
	if must[*Redeemed](t)(RedeemInvite(ctx, db, expired.Token, Joiner{ID: user})) != nil {
		t.Fatal("expired link succeeded")
	}
	deleted := must[*PersonalInvite](t)(InviteSeat(ctx, db, id, link.MemberID, ""))
	must[RemovalResult](t)(RemoveMembers(ctx, db, id, []string{link.MemberID}))
	if must[*Redeemed](t)(RedeemInvite(ctx, db, deleted.Token, Joiner{ID: user})) != nil {
		t.Fatal("deleted participant became a general link")
	}
	if must[Access](t)(AccessLevel(ctx, db, id, user)) != AccessNone {
		t.Fatal("grant leaked")
	}
}

func TestAddressReservationCannotBeClaimedByAnotherAccount(t *testing.T) {
	db := openDB(t)
	a := addUser(t, db, "Alex", "alex-abc@example.com", "user")
	n := addUser(t, db, "Noa", "noa-abc@example.com", "user")
	b := addUser(t, db, "Bea", "bea-abc@example.com", "user")
	trip := newTrip(t, db, a, "Alex", "Noa")
	id, seat := trip.ID, trip.Members[1].ID
	invite := must[*Invite](t)(CreateInvite(ctx, db, id, seat, "noa-abc@example.com"))
	if must[*Redeemed](t)(RedeemInvite(ctx, db, invite.Token, Joiner{ID: b, Email: "bea-abc@example.com"})) != nil {
		t.Fatal("wrong account claimed a reservation")
	}
	if must[Access](t)(AccessLevel(ctx, db, id, b)) != AccessNone {
		t.Fatal("unexpected grant")
	}
	got := must[*Redeemed](t)(RedeemInvite(ctx, db, invite.Token, Joiner{ID: n, Email: "Noa-abc@example.com", Name: "Noa"}))
	if got == nil || got.MemberID == nil || *got.MemberID != seat {
		t.Fatal("intended account could not join")
	}
}
