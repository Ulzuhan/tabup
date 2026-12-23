// Package apierr is the table of refusals from src/lib/api-error.ts.
//
// The wire carries a `code`, which the client turns into a sentence in the
// reader's language, and an English `error`, which is what curl, the error log
// and the test suites read. Both must stay exactly as Node sends them.
package apierr

// Code is one key of ERROR_TEXT.
type Code string

const (
	// Who you are
	SigninRequired     Code = "signin_required"
	WrongCredentials   Code = "wrong_credentials"
	WrongConfirmation  Code = "wrong_confirmation"
	PendingApproval    Code = "pending_approval"
	RegistrationClosed Code = "registration_closed"
	EmailTaken         Code = "email_taken"
	InvalidEmail       Code = "invalid_email"
	NameLength         Code = "name_length"
	InvalidEmoji       Code = "invalid_emoji"
	PayToLong          Code = "pay_to_long"
	PasswordShort      Code = "password_short"
	PasswordLong       Code = "password_long"
	Throttled          Code = "throttled"
	NotAllowed         Code = "not_allowed"
	CrossOrigin        Code = "cross_origin"

	// What you may touch
	NotFound     Code = "not_found"
	OwnerOnly    Code = "owner_only"
	AuthorOnly   Code = "author_only"
	NameNotYours Code = "name_not_yours"

	// Members
	AlreadyInTrip Code = "already_in_trip"
	MemberTaken   Code = "member_taken"
	DuplicateName Code = "duplicate_name"
	NeedsOwner    Code = "needs_owner"
	NotAnAccount  Code = "not_an_account"
	SettleFirst   Code = "settle_first"

	// Money
	EntryChanged     Code = "entry_changed"
	TooSmall         Code = "conversion_too_small"
	AmountRange      Code = "amount_range"
	SplitEmpty       Code = "split_empty"
	AmountNotANumber Code = "amount_not_a_number"
	BudgetRange      Code = "budget_range"
	InvalidDate      Code = "invalid_date"
	SettleSelf       Code = "settle_self"
	RateUnavailable  Code = "rate_unavailable"
	TripLimit        Code = "trip_limit"
	NameRequired     Code = "name_required"
	MemberNameLength Code = "member_name_length"
	InvalidCurrency  Code = "invalid_currency"
	InvalidPeriod    Code = "invalid_period"

	// Photos
	PhotoTooLarge Code = "photo_too_large"
	NotAnImage    Code = "not_an_image"

	// Malformed requests
	BadJSON          Code = "bad_json"
	MissingField     Code = "missing_field"
	InvalidMember    Code = "invalid_member"
	NoFile           Code = "no_file"
	BadTripID        Code = "bad_trip_id"
	InviteExpired    Code = "invite_expired"
	NotASubscription Code = "not_a_subscription"
	BadPushEndpoint  Code = "bad_push_endpoint"
	NothingToSay     Code = "nothing_to_say"

	// When it is this end that broke
	SaveFailed Code = "save_failed"
)

var text = map[Code]string{
	SigninRequired:     "Sign in first",
	WrongCredentials:   "Wrong email or password",
	WrongConfirmation:  "That does not match the account's address",
	PendingApproval:    "This account is waiting to be approved",
	RegistrationClosed: "This server is not accepting new accounts. Use an invitation link.",
	EmailTaken:         "That email is already registered",
	InvalidEmail:       "Enter a valid email address",
	NameLength:         "Name must be 1-80 characters",
	InvalidEmoji:       "That is not one of the available emoji",
	PayToLong:          "Payment details must be at most 140 characters",
	PasswordShort:      "Password must be at least 8 characters",
	PasswordLong:       "Password must be at most 200 characters",
	Throttled:          "Too many attempts, try again later",
	NotAllowed:         "Not allowed",
	CrossOrigin:        "Cross-origin request refused",

	NotFound:     "Not found",
	OwnerOnly:    "Only the trip owner can do that",
	AuthorOnly:   "Only whoever added it, or the trip owner, can change that",
	NameNotYours: "Only they can change that name",

	AlreadyInTrip: "They are already in this trip",
	MemberTaken:   "That person is already taken",
	DuplicateName: "That name is already taken in this trip",
	NeedsOwner:    "A trip cannot be left without its owner",
	NotAnAccount:  "Only somebody with an account, still in the trip, can be given it",
	SettleFirst:   "Settle up before removing them",

	EntryChanged:     "The entry has changed. Refresh the group before trying again.",
	TooSmall:         "The converted amount rounds to zero in the group currency",
	AmountRange:      "Enter an amount from 0.01 to 1 billion with up to two decimals",
	SplitEmpty:       "An expense has to be split between at least one person",
	AmountNotANumber: "That amount is not a number. Use a dot for decimals: 12.50",
	BudgetRange:      "Budget must be a positive number up to 1 billion",
	InvalidDate:      "Invalid date",
	SettleSelf:       "Cannot settle with yourself",
	RateUnavailable:  "No exchange rate for that day",
	TripLimit:        "This account has reached its limit of trips",
	NameRequired:     "A name is required",
	MemberNameLength: "Each member name must be 1-50 characters",
	InvalidCurrency:  "That currency is not one this app can convert",
	InvalidPeriod:    "That is not a period this app knows",

	PhotoTooLarge: "That photo is too large",
	NotAnImage:    "That does not look like an image",

	BadJSON:          "The request body was not valid JSON",
	MissingField:     "A required field is missing",
	InvalidMember:    "That is not a member of this trip",
	NoFile:           "No file was sent",
	BadTripID:        "That trip ID is not valid",
	InviteExpired:    "This invitation is no longer valid",
	NotASubscription: "That is not a push subscription",
	BadPushEndpoint:  "That is not somewhere notifications can be sent",
	NothingToSay:     "Nothing to say, or no such expense",

	SaveFailed: "Could not save that",
}

// Text is ERROR_TEXT[code]. An unknown code (a programming error) returns the
// code itself rather than an empty sentence.
func Text(c Code) string {
	if t, ok := text[c]; ok {
		return t
	}
	return string(c)
}

// Known reports whether c is in the table.
func Known(c Code) bool {
	_, ok := text[c]
	return ok
}

// All lists every code, for tests.
func All() []Code {
	out := make([]Code, 0, len(text))
	for c := range text {
		out = append(out, c)
	}
	return out
}
