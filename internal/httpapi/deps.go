package httpapi

import (
	"context"
	"errors"
	"math"

	"github.com/Ulzuhan/tabup/internal/auth"
)

// Cross-domain needs.
//
// Each domain of the port (trips, integrations, identity, pages) calls into
// another one only through these interfaces. The no-op implementations below
// are what cmd/tabup/main.go wires until the owning domain replaces its line
// there; they behave like the Node server would with that part switched off
// (no rates reachable, no push keys, no provider), never like a crash.
//
// Owners: Invites → trips; Rates, Notifier, Receipts → integrations;
// SessionEnder → identity.

// Deps are the implementations the server calls across domains.
type Deps struct {
	Invites      Invites
	Rates        Rates
	Notifier     Notifier
	Receipts     Receipts
	SessionEnder SessionEnder
}

// withDefaults fills every nil dependency with its no-op.
func (d Deps) withDefaults() Deps {
	if d.Invites == nil {
		d.Invites = NoInvites{}
	}
	if d.Rates == nil {
		d.Rates = NoRates{}
	}
	if d.Notifier == nil {
		d.Notifier = NoNotifier{}
	}
	if d.Receipts == nil {
		d.Receipts = NoReceipts{}
	}
	if d.SessionEnder == nil {
		d.SessionEnder = NoSessionEnder{}
	}
	return d
}

// ─── Invitations (owner: trips; src/lib/store.ts) ──────────────────────────

// InviteDetails is InviteDetails: what a live invitation token points at.
type InviteDetails struct {
	TripID   string
	TripName string
	// MemberID/MemberName are the seat the link was made for, when it names
	// one that is still free (nil otherwise).
	MemberID      *string
	MemberName    *string
	ExpiresAt     int64
	Balance       *float64
	Currency      string
	AlreadySeated bool
	targetEmail   string // Registration constraint only. Never rendered or serialised.
}

// RedeemedInvite is what redeemInvite() returns on success.
type RedeemedInvite struct {
	TripID string
	// MemberID is the seat they ended up in; nil when the trip still has free
	// names and asks which one is theirs.
	MemberID *string
}

// Invites reads and spends invitation tokens. Used by POST /api/auth/login
// and /api/auth/register (inviteToken), POST /api/join and the /join/{token}
// page.
type Invites interface {
	// Read is readInvite(token): nil for an unknown, expired or over-long
	// (> 64 UTF-16 units) token, or one whose trip is gone. Does not spend it.
	Read(ctx context.Context, token string) (*InviteDetails, error)
	// Redeem is redeemInvite(token, user): lets the account into the trip and
	// seats it (in the seat the link names, or as itself when nothing is free
	// to claim). Nil when the token is not live, or when the account was
	// removed from that trip (a seat with no access). Tokens are not consumed.
	Redeem(ctx context.Context, token string, user *auth.User) (*RedeemedInvite, error)
}

// NoInvites knows no invitation.
type NoInvites struct{}

func (NoInvites) Read(context.Context, string) (*InviteDetails, error) { return nil, nil }
func (NoInvites) Redeem(context.Context, string, *auth.User) (*RedeemedInvite, error) {
	return nil, nil
}

// ─── Exchange rates (owner: integrations; src/lib/rates.ts) ────────────────

// ErrNoRate is convertTo() throwing: no table at all, or a currency missing
// from it. Callers answer fail(rate_unavailable, 502, from, to). Wrap it, so
// errors.Is works.
var ErrNoRate = errors.New("no exchange rate available")

// Conversion is Conversion of src/lib/rates.ts.
type Conversion struct {
	// Amount is the converted amount rounded to cents.
	Amount float64
	// RateUsed is false when the rate was not the one that applied (stale
	// cache, or today's table standing in for a day that could not be
	// fetched); it becomes the row's rate_available.
	RateUsed bool
	Rate     float64 // source units per group unit, if available
}

// Rates converts between currencies as of a day.
type Rates interface {
	// Convert is convertTo(amount, from, to, on). on is when the money was
	// spent, in ms since the epoch; 0 means now. The day is the local
	// calendar day of `on` (isoDay). Same currency: rounded amount, RateUsed
	// true, no table consulted.
	Convert(ctx context.Context, amount float64, from, to string, on int64) (Conversion, error)
}

// NoRates is a server that cannot reach Frankfurter and has no cache: same
// currency converts, anything else is ErrNoRate.
type NoRates struct{}

func (NoRates) Convert(_ context.Context, amount float64, from, to string, _ int64) (Conversion, error) {
	if from == to {
		return Conversion{Amount: RoundCents(amount), RateUsed: true}, nil
	}
	return Conversion{}, ErrNoRate
}

// RoundCents is Math.round(n * 100) / 100, including JavaScript's rounding of
// halves towards +∞ (Math.round(-0.5) is -0, Math.round(2.5) is 3) and with a
// negative zero turned into zero, as JSON.stringify would print it.
func RoundCents(n float64) float64 {
	return JSRound(n*100)/100 + 0
}

// JSRound is Math.round: halves round towards +∞.
func JSRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	// Not Floor(x + 0.5): that addition rounds 0.49999999999999994 up to 1.
	r := math.Floor(x)
	if x-r >= 0.5 {
		r++
	}
	return r
}

// ─── Push notifications (owner: integrations; src/lib/push.ts) ─────────────

// Notification is Notification of src/lib/push.ts; it is the push payload,
// assembled into a sentence by the service worker.
type Notification struct {
	Action  string `json:"action"` // "expense" | "payment" | "comment" | "joined"
	Trip    string `json:"trip"`
	Actor   string `json:"actor"`
	Subject string `json:"subject"`
	URL     string `json:"url"`
}

// Notifier sends push notifications.
type Notifier interface {
	// Notify is notify(userIds, notification): every browser of every listed
	// account that has this class switched on (`joined` cannot be switched
	// off). Fire and forget: it returns at once and never fails the caller —
	// the money is already saved. Recipients usually come from
	// store.OthersInTrip.
	Notify(userIDs []string, n Notification)
}

// NoNotifier sends nothing.
type NoNotifier struct{}

func (NoNotifier) Notify([]string, Notification) {}

// ─── Receipt photos (owner: integrations; src/lib/receipts.ts) ─────────────

// Receipts manages stored receipt photos.
type Receipts interface {
	// Delete is deleteReceipt(tripId, filename): removes the photo of a
	// deleted expense. Best effort; a missing file is not an error.
	Delete(ctx context.Context, tripID, filename string) error
}

// NoReceipts stores nothing and deletes nothing.
type NoReceipts struct{}

func (NoReceipts) Delete(context.Context, string, string) error { return nil }

// ─── Identity provider (owner: identity; src/lib/oidc.ts) ──────────────────

// SessionEnder knows where the provider ends its own session.
type SessionEnder interface {
	// EndSessionURL is endSessionUrl(cfg): the provider's end_session_endpoint
	// from discovery, pointed at its public origin; "" when it advertises
	// none. Only called when OIDC is configured. POST /api/auth/logout falls
	// back to "/?signed_out=1" on "" or error.
	EndSessionURL(ctx context.Context) (string, error)
}

// NoSessionEnder knows no provider.
type NoSessionEnder struct{}

func (NoSessionEnder) EndSessionURL(context.Context) (string, error) { return "", nil }
