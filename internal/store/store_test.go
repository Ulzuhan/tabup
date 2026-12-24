package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Ulzuhan/tabup/internal/db"
)

var ctx = context.Background()

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	return sqlDB
}

var userClock int64 = 1_000

// addUser inserts an account the way registration does, with a strictly
// increasing created_at so "the oldest account" is well defined.
func addUser(t *testing.T, sqlDB *sql.DB, name, email, role string) string {
	t.Helper()
	id := GenerateID()
	userClock++
	if _, err := sqlDB.Exec(`INSERT INTO users (id, email, name, password_hash, created_at, role, approved_at)
		VALUES (?, ?, ?, 'x', ?, ?, ?)`, id, email, name, userClock, role, userClock); err != nil {
		t.Fatal(err)
	}
	return id
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func newTrip(t *testing.T, sqlDB *sql.DB, ownerID, ownerName string, extra ...string) *Trip {
	t.Helper()
	var members []NewMember
	for _, n := range extra {
		members = append(members, NewMember{Name: n, Emoji: "😎"})
	}
	trip, err := CreateTrip(ctx, sqlDB, CreateTripInput{
		Name: "Rome", Kind: "trip", Currency: "EUR", Members: members, OwnerID: ownerID, OwnerName: ownerName,
	})
	if err != nil {
		t.Fatal(err)
	}
	return trip
}

func spend(t *testing.T, sqlDB *sql.DB, tripID, paidBy string, amount float64, among []string, by string) *Expense {
	t.Helper()
	e, err := AddExpense(ctx, sqlDB, tripID, ExpenseInput{
		Description: "x", Amount: amount, Currency: "EUR", AmountBase: amount, PaidBy: paidBy,
		SplitAmong: among, Category: "food", Date: db.NowMS(), RateAvailable: true, CreatedBy: by,
	})
	if err != nil || e == nil {
		t.Fatalf("add expense: %v %v", e, err)
	}
	return e
}

func TestCreateTripSeatsTheOwnerFirst(t *testing.T) {
	sqlDB := openDB(t)
	ana := addUser(t, sqlDB, "Ana", "ana@example.com", "user")
	trip := newTrip(t, sqlDB, ana, "Ana", "Bea", "Cris")

	if len(trip.Members) != 3 || trip.Members[0].Name != "Ana" || trip.Members[1].Name != "Bea" {
		t.Fatalf("members: %+v", trip.Members)
	}
	owner := trip.Members[0]
	if owner.UserID == nil || *owner.UserID != ana || owner.InTrip == nil || !*owner.InTrip ||
		owner.AccountName == nil || *owner.AccountName != "Ana" || owner.Emoji != "😊" {
		t.Errorf("owner seat: %+v", owner)
	}
	free := trip.Members[1]
	if free.UserID != nil || free.InTrip != nil || free.AccountName != nil {
		t.Errorf("free seat: %+v", free)
	}
	raw, _ := json.Marshal(free)
	if string(raw) != `{"id":"`+free.ID+`","name":"Bea","emoji":"😎","userId":null}` {
		t.Errorf("free seat JSON: %s", raw)
	}
	if trip.Version != 1 || trip.Budget != nil || trip.Kind != "trip" {
		t.Errorf("trip: %+v", trip)
	}
}

func TestAddExpenseIsIdempotentAndKeepsSplitOrder(t *testing.T) {
	sqlDB := openDB(t)
	ana := addUser(t, sqlDB, "Ana", "ana@example.com", "user")
	trip := newTrip(t, sqlDB, ana, "Ana", "Bea", "Cris")
	a, b, c := trip.Members[0].ID, trip.Members[1].ID, trip.Members[2].ID

	client := "offline-1"
	in := ExpenseInput{
		Description: "Hotel", Amount: 100, Currency: "EUR", AmountBase: 100, PaidBy: a,
		SplitAmong: []string{c, a, b}, SplitShares: map[string]float64{a: 3, b: 1}, Category: "accommodation",
		Date: 5, RateAvailable: true, ClientID: &client, CreatedBy: ana,
	}
	first := must[*Expense](t)(AddExpense(ctx, sqlDB, trip.ID, in))
	again := must[*Expense](t)(AddExpense(ctx, sqlDB, trip.ID, in))
	if first.ID != again.ID {
		t.Fatalf("a retry made a second expense: %s %s", first.ID, again.ID)
	}
	if got := must[*Trip](t)(GetTrip(ctx, sqlDB, trip.ID)); len(got.Expenses) != 1 || got.Version != 2 {
		t.Fatalf("expenses %d, version %d", len(got.Expenses), got.Version)
	}
	if first.SplitAmong[0] != c || first.SplitAmong[1] != a || first.SplitAmong[2] != b {
		t.Errorf("split order: %v", first.SplitAmong)
	}
	// c is in the split with no weight of their own: one.
	raw, _ := json.Marshal(first.SplitShares)
	if string(raw) != `{"`+c+`":1,"`+a+`":3,"`+b+`":1}` {
		t.Errorf("splitShares JSON: %s", raw)
	}

	even := spend(t, sqlDB, trip.ID, b, 30, []string{a, b}, ana)
	if even.SplitShares != nil {
		t.Errorf("an even split reports no weights: %v", even.SplitShares)
	}
}

func TestSharesJSONUsesJavaScriptPropertyOrder(t *testing.T) {
	raw, _ := json.Marshal(Shares{{"b", 1}, {"10", 2}, {"2", 3}, {"a", -0.0}})
	if string(raw) != `{"2":3,"10":2,"b":1,"a":0}` {
		t.Errorf("got %s", raw)
	}
}

func TestAuthorRule(t *testing.T) {
	sqlDB := openDB(t)
	ana := addUser(t, sqlDB, "Ana", "ana@example.com", "user")
	bea := addUser(t, sqlDB, "Bea", "bea@example.com", "user")
	cris := addUser(t, sqlDB, "Cris", "cris@example.com", "user")
	trip := newTrip(t, sqlDB, ana, "Ana")
	for _, u := range []struct{ id, name string }{{bea, "Bea"}, {cris, "Cris"}} {
		GrantAccess(ctx, sqlDB, trip.ID, u.id)
		must[*Seat](t)(SeatUser(ctx, sqlDB, trip.ID, u.id, u.name))
	}
	trip = must[*Trip](t)(GetTrip(ctx, sqlDB, trip.ID))
	a, b := trip.Members[0].ID, trip.Members[1].ID

	// Cris typed it, saying Bea paid.
	e := spend(t, sqlDB, trip.ID, b, 40, []string{a, b}, cris)
	other := newTrip(t, sqlDB, ana, "Ana")

	for _, c := range []struct {
		caller Caller
		trip   string
		want   AuthorCheck
	}{
		{Caller{ID: ana, IsOwner: true}, trip.ID, AuthorOK},
		{Caller{ID: cris}, trip.ID, AuthorOK}, // whoever typed it
		{Caller{ID: bea}, trip.ID, AuthorOK},  // whoever it says paid
		{Caller{ID: "nobody"}, trip.ID, AuthorForbidden},
		{Caller{ID: ana, IsOwner: true}, other.ID, AuthorMissing},
	} {
		if got := must[AuthorCheck](t)(AuthorRule(ctx, sqlDB, "expense", e.ID, c.trip, c.caller)); got != c.want {
			t.Errorf("%+v on %s: %s, want %s", c.caller, c.trip, got, c.want)
		}
	}

	p := must[*Payment](t)(AddPayment(ctx, sqlDB, trip.ID, PaymentInput{
		From: b, To: a, Amount: 5, Currency: "EUR", AmountBase: 5, RateAvailable: true, Date: 1, CreatedBy: cris,
	}))
	// Corrections and voids use the author or group owner, not either party.
	if got := must[AuthorCheck](t)(AuthorRule(ctx, sqlDB, "payment", p.ID, trip.ID, Caller{ID: ana, IsOwner: true})); got != AuthorOK {
		t.Fatal("owner must retain access", got)
	}
	if got := must[AuthorCheck](t)(AuthorRule(ctx, sqlDB, "payment", p.ID, other.ID, Caller{ID: ana, IsOwner: true})); got != AuthorMissing {
		t.Fatal("payment accessible outside its group", got)
	}
	for caller, want := range map[string]AuthorCheck{cris: AuthorOK, bea: AuthorForbidden, ana: AuthorForbidden, "x": AuthorForbidden} {
		if got := must[AuthorCheck](t)(AuthorRule(ctx, sqlDB, "payment", p.ID, trip.ID, Caller{ID: caller})); got != want {
			t.Errorf("payment by %s: %s, want %s", caller, got, want)
		}
	}
}

func TestRemoveMembers(t *testing.T) {
	sqlDB := openDB(t)
	ana := addUser(t, sqlDB, "Ana", "ana@example.com", "user")
	bea := addUser(t, sqlDB, "Bea", "bea@example.com", "user")
	trip := newTrip(t, sqlDB, ana, "Ana", "Free", "Owes")
	GrantAccess(ctx, sqlDB, trip.ID, bea)
	beaSeat := must[*Seat](t)(SeatUser(ctx, sqlDB, trip.ID, bea, "Bea"))
	a, free, owes := trip.Members[0].ID, trip.Members[1].ID, trip.Members[2].ID
	spend(t, sqlDB, trip.ID, a, 20, []string{a, owes}, ana)

	res := must[RemovalResult](t)(RemoveMembers(ctx, sqlDB, trip.ID, []string{free, a}))
	if res.Refused == nil || res.Refused.Reason != "owner" || res.Refused.Names[0] != "Ana" {
		t.Fatalf("the owner's seat: %+v", res)
	}
	res = must[RemovalResult](t)(RemoveMembers(ctx, sqlDB, trip.ID, []string{free, owes}))
	if res.Refused == nil || res.Refused.Reason != "balance" || len(res.Refused.Names) != 1 || res.Refused.Names[0] != "Owes" {
		t.Fatalf("somebody who owes: %+v", res)
	}
	if n := len(must[*Trip](t)(GetTrip(ctx, sqlDB, trip.ID)).Members); n != 4 {
		t.Fatalf("a refusal wrote something: %d members", n)
	}

	// Bea is in the trip: released, seat kept. Free is deleted.
	res = must[RemovalResult](t)(RemoveMembers(ctx, sqlDB, trip.ID, []string{beaSeat.ID, free, "nonsense"}))
	if res.Refused != nil || res.Released != 1 || res.Removed != 1 {
		t.Fatalf("got %+v", res)
	}
	after := must[*Trip](t)(GetTrip(ctx, sqlDB, trip.ID))
	if after.Member(free) != nil {
		t.Error("the free name is still there")
	}
	if m := after.Member(beaSeat.ID); m == nil || m.InTrip == nil || *m.InTrip {
		t.Errorf("Bea's seat: %+v", m)
	}
	if lvl := must[Access](t)(AccessLevel(ctx, sqlDB, trip.ID, bea)); lvl != AccessNone {
		t.Errorf("Bea can still open it: %s", lvl)
	}
}

func TestTransferOwnership(t *testing.T) {
	sqlDB := openDB(t)
	ana := addUser(t, sqlDB, "Ana", "ana@example.com", "user")
	bea := addUser(t, sqlDB, "Bea", "bea@example.com", "user")
	trip := newTrip(t, sqlDB, ana, "Ana", "Free")
	GrantAccess(ctx, sqlDB, trip.ID, bea)
	seat := must[*Seat](t)(SeatUser(ctx, sqlDB, trip.ID, bea, "Bea"))

	if got := must[TransferResult](t)(TransferOwnership(ctx, sqlDB, trip.ID, trip.Members[1].ID)); got != TransferNotAnAccount {
		t.Errorf("to a free name: %s", got)
	}
	if got := must[TransferResult](t)(TransferOwnership(ctx, sqlDB, trip.ID, "0123456789abcdef")); got != TransferMissing {
		t.Errorf("to nobody: %s", got)
	}
	if got := must[TransferResult](t)(TransferOwnership(ctx, sqlDB, trip.ID, seat.ID)); got != TransferOK {
		t.Fatalf("to Bea: %s", got)
	}
	if lvl := must[Access](t)(AccessLevel(ctx, sqlDB, trip.ID, bea)); lvl != AccessOwner {
		t.Errorf("Bea: %s", lvl)
	}
	if lvl := must[Access](t)(AccessLevel(ctx, sqlDB, trip.ID, ana)); lvl != AccessMember {
		t.Errorf("Ana stays in as a member: %s", lvl)
	}
}

func TestInvitations(t *testing.T) {
	sqlDB := openDB(t)
	ana := addUser(t, sqlDB, "Ana", "ana@example.com", "user")
	carla := addUser(t, sqlDB, "Carla Gómez", "carla@example.com", "user")
	dani := addUser(t, sqlDB, "Dani", "dani@example.com", "user")
	eva := addUser(t, sqlDB, "Eva", "eva@example.com", "user")
	trip := newTrip(t, sqlDB, ana, "Ana", "Libre")

	// A seat made for an address, reserved for whoever was sent that link.
	reservedSeat := must[*Seat](t)(AddMember(ctx, sqlDB, trip.ID, "carla", "🤠", ""))
	byEmail := must[*Invite](t)(CreateInvite(ctx, sqlDB, trip.ID, reservedSeat.ID, "carla@example.com"))
	again := must[*Invite](t)(CreateInvite(ctx, sqlDB, trip.ID, reservedSeat.ID, "carla@example.com"))
	if must[*InviteDetails](t)(ReadInvite(ctx, sqlDB, byEmail.Token)) != nil {
		t.Error("a second invitation for the same address must replace the first")
	}
	if p := must[*PendingInvite](t)(PendingInviteFor(ctx, sqlDB, trip.ID, "carla@example.com")); p == nil || p.Token != again.Token {
		t.Errorf("pending: %+v", p)
	}
	free := must[[]FreeMember](t)(UnlinkedMembers(ctx, sqlDB, trip.ID))
	if len(free) != 1 || free[0].Name != "Libre" {
		t.Errorf("a reserved seat is not offered: %+v", free)
	}
	details := must[*InviteDetails](t)(ReadInvite(ctx, sqlDB, again.Token))
	if details == nil || details.TripName != "Rome" || details.MemberName == nil || *details.MemberName != "carla" {
		t.Fatalf("details: %+v", details)
	}

	// Carla lands in her seat, renamed from the address to her name.
	joined := must[*Redeemed](t)(RedeemInvite(ctx, sqlDB, again.Token, Joiner{carla, "Carla Gómez", "carla@example.com"}))
	if joined == nil || joined.MemberID == nil || *joined.MemberID != reservedSeat.ID {
		t.Fatalf("Carla: %+v", joined)
	}
	if seat := must[*Seat](t)(MemberForUser(ctx, sqlDB, trip.ID, carla)); seat.Name != "Carla Gómez" {
		t.Errorf("Carla's seat is called %q", seat.Name)
	}

	// A general link with a free name left: the trip asks which one is theirs.
	general := must[*Invite](t)(CreateInvite(ctx, sqlDB, trip.ID, "", ""))
	joined = must[*Redeemed](t)(RedeemInvite(ctx, sqlDB, general.Token, Joiner{dani, "Dani", "dani@example.com"}))
	if joined == nil || joined.MemberID != nil {
		t.Fatalf("Dani: %+v", joined)
	}
	must[*Seat](t)(ClaimMember(ctx, sqlDB, trip.ID, free[0].ID, dani, false))

	// Nothing free: they join as themselves.
	joined = must[*Redeemed](t)(RedeemInvite(ctx, sqlDB, general.Token, Joiner{eva, "Eva", "eva@example.com"}))
	if joined == nil || joined.MemberID == nil {
		t.Fatalf("Eva: %+v", joined)
	}

	// Removed: the link they still have does not let them back in.
	must[RemovalResult](t)(RemoveMembers(ctx, sqlDB, trip.ID, []string{*joined.MemberID}))
	if again := must[*Redeemed](t)(RedeemInvite(ctx, sqlDB, general.Token, Joiner{eva, "Eva", "eva@example.com"})); again != nil {
		t.Errorf("Eva let herself back in: %+v", again)
	}

	if must[*InviteDetails](t)(ReadInvite(ctx, sqlDB, "")) != nil ||
		must[*InviteDetails](t)(ReadInvite(ctx, sqlDB, string(make([]byte, 65)))) != nil {
		t.Error("empty and over-long tokens are nobody's")
	}
	if _, err := sqlDB.Exec(`UPDATE invites SET expires_at = 1`); err != nil {
		t.Fatal(err)
	}
	if must[*InviteDetails](t)(ReadInvite(ctx, sqlDB, general.Token)) != nil {
		t.Error("an expired token reads as unknown")
	}
}

func TestDeleteAccount(t *testing.T) {
	sqlDB := openDB(t)
	admin := addUser(t, sqlDB, "Admin", "admin@example.com", "admin")
	bea := addUser(t, sqlDB, "Bea", "bea@example.com", "user")
	cris := addUser(t, sqlDB, "Cris", "cris@example.com", "user")

	shared := newTrip(t, sqlDB, admin, "Admin")
	for _, u := range []struct{ id, name string }{{cris, "Cris"}, {bea, "Bea"}} {
		GrantAccess(ctx, sqlDB, shared.ID, u.id)
		must[*Seat](t)(SeatUser(ctx, sqlDB, shared.ID, u.id, u.name))
	}
	// Bea's grant is older than Cris's: she inherits.
	if _, err := sqlDB.Exec(`UPDATE trip_access SET created_at = 1 WHERE user_id = ?`, bea); err != nil {
		t.Fatal(err)
	}
	alone := newTrip(t, sqlDB, admin, "Admin")
	theirs := newTrip(t, sqlDB, bea, "Bea")
	GrantAccess(ctx, sqlDB, theirs.ID, admin)
	must[*Seat](t)(SeatUser(ctx, sqlDB, theirs.ID, admin, "Admin"))

	out := must[AccountDeletion](t)(DeleteAccount(ctx, sqlDB, admin))
	if out != (AccountDeletion{HandedOver: 1, TripsDeleted: 1, SeatsKept: 2}) {
		t.Errorf("got %+v", out)
	}
	if lvl := must[Access](t)(AccessLevel(ctx, sqlDB, shared.ID, bea)); lvl != AccessOwner {
		t.Errorf("the longest-standing member runs it now: %s", lvl)
	}
	if must[*Trip](t)(GetTrip(ctx, sqlDB, alone.ID)) != nil {
		t.Error("a trip nobody else was in goes")
	}
	kept := must[*Trip](t)(GetTrip(ctx, sqlDB, theirs.ID))
	if len(kept.Members) != 2 || kept.Members[1].UserID != nil {
		t.Errorf("the seat stays, unlinked: %+v", kept.Members)
	}
	if free := must[[]FreeMember](t)(UnlinkedMembers(ctx, sqlDB, theirs.ID)); len(free) != 0 {
		t.Errorf("and is never offered to anybody: %+v", free)
	}
	var role string
	if err := sqlDB.QueryRow(`SELECT role FROM users WHERE id = ?`, bea).Scan(&role); err != nil || role != "admin" {
		t.Errorf("the oldest account left becomes admin: %q %v", role, err)
	}
}

func TestListTripsCarriesTheReadersBalance(t *testing.T) {
	sqlDB := openDB(t)
	ana := addUser(t, sqlDB, "Ana", "ana@example.com", "user")
	bea := addUser(t, sqlDB, "Bea", "bea@example.com", "user")
	first := newTrip(t, sqlDB, ana, "Ana", "Free")
	second := newTrip(t, sqlDB, bea, "Bea")
	GrantAccess(ctx, sqlDB, second.ID, ana)
	if _, err := sqlDB.Exec(`UPDATE trips SET created_at = created_at + 10 WHERE id = ?`, second.ID); err != nil {
		t.Fatal(err)
	}
	spend(t, sqlDB, first.ID, first.Members[1].ID, 10, []string{first.Members[0].ID, first.Members[1].ID}, ana)

	list := must[[]TripSummary](t)(ListTrips(ctx, sqlDB, ana))
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("newest first: %+v", list)
	}
	if list[0].Balance != nil || list[0].Owned {
		t.Errorf("no seat in the second, and not hers: %+v", list[0])
	}
	if list[1].Balance == nil || *list[1].Balance != -5 || !list[1].Owned || list[1].MemberCount != 2 || list[1].ExpenseCount != 1 {
		t.Errorf("first: %+v", list[1])
	}
}

func TestMutexIsOnePerDatabase(t *testing.T) {
	a, b := openDB(t), openDB(t)
	if Mutex(a) != Mutex(a) || Mutex(a) == Mutex(b) {
		t.Error("one lock per database handle")
	}
}
