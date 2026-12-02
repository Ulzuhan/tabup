// Package model holds the fixed lists that src/lib/types.ts shares between the
// browser and the server: emoji, currencies, categories and trip kinds.
//
// They are data the API validates against, so they must stay byte-for-byte the
// same as the TypeScript (the emoji include variation selectors). They were
// generated from src/lib/types.ts, not typed by hand.
package model

// Currency is one entry of CURRENCIES: only those Frankfurter (ECB) quotes.
type Currency struct {
	Code   string
	Name   string
	Symbol string
}

// Category is one entry of CATEGORIES.
type Category struct {
	ID    string
	Name  string
	Emoji string
}

// Emojis is EMOJIS: the faces a member or a profile can wear, in the order
// they are handed out by position.
var Emojis = []string{
	"😊",
	"😎",
	"🤠",
	"👻",
	"🦊",
	"🐱",
	"🐶",
	"🦄",
	"🐼",
	"🐨",
	"🐸",
	"🦋",
	"🌸",
	"⚡",
	"🔥",
	"💎",
	"🎮",
	"🎸",
	"🏖️",
	"✈️",
}

// Currencies is CURRENCIES.
var Currencies = []Currency{
	{Code: "EUR", Name: "Euro", Symbol: "€"},
	{Code: "USD", Name: "US Dollar", Symbol: "$"},
	{Code: "GBP", Name: "British Pound", Symbol: "£"},
	{Code: "JPY", Name: "Japanese Yen", Symbol: "¥"},
	{Code: "CNY", Name: "Chinese Yuan", Symbol: "¥"},
	{Code: "KRW", Name: "South Korean Won", Symbol: "₩"},
	{Code: "MXN", Name: "Mexican Peso", Symbol: "$"},
	{Code: "BRL", Name: "Brazilian Real", Symbol: "R$"},
	{Code: "THB", Name: "Thai Baht", Symbol: "฿"},
	{Code: "PHP", Name: "Philippine Peso", Symbol: "₱"},
	{Code: "TRY", Name: "Turkish Lira", Symbol: "₺"},
	{Code: "SEK", Name: "Swedish Krona", Symbol: "kr"},
	{Code: "CHF", Name: "Swiss Franc", Symbol: "CHF"},
	{Code: "CAD", Name: "Canadian Dollar", Symbol: "CA$"},
	{Code: "AUD", Name: "Australian Dollar", Symbol: "A$"},
	{Code: "NZD", Name: "New Zealand Dollar", Symbol: "NZ$"},
	{Code: "SGD", Name: "Singapore Dollar", Symbol: "S$"},
	{Code: "HKD", Name: "Hong Kong Dollar", Symbol: "HK$"},
	{Code: "NOK", Name: "Norwegian Krone", Symbol: "kr"},
	{Code: "DKK", Name: "Danish Krone", Symbol: "kr"},
	{Code: "PLN", Name: "Polish Zloty", Symbol: "zł"},
	{Code: "CZK", Name: "Czech Koruna", Symbol: "Kč"},
	{Code: "HUF", Name: "Hungarian Forint", Symbol: "Ft"},
	{Code: "ILS", Name: "Israeli Shekel", Symbol: "₪"},
	{Code: "ISK", Name: "Icelandic Krona", Symbol: "kr"},
	{Code: "INR", Name: "Indian Rupee", Symbol: "₹"},
	{Code: "IDR", Name: "Indonesian Rupiah", Symbol: "Rp"},
	{Code: "MYR", Name: "Malaysian Ringgit", Symbol: "RM"},
	{Code: "RON", Name: "Romanian Leu", Symbol: "lei"},
	{Code: "ZAR", Name: "South African Rand", Symbol: "R"},
}

// Categories is CATEGORIES.
var Categories = []Category{
	{ID: "food", Name: "Food & Drinks", Emoji: "🍕"},
	{ID: "transport", Name: "Transport", Emoji: "🚗"},
	{ID: "accommodation", Name: "Accommodation", Emoji: "🏨"},
	{ID: "activity", Name: "Activities", Emoji: "🎯"},
	{ID: "shopping", Name: "Shopping", Emoji: "🛍️"},
	{ID: "health", Name: "Health & Pharmacy", Emoji: "💊"},
	{ID: "other", Name: "Other", Emoji: "📦"},
}

// TripKinds is TRIP_KINDS: a label and an icon, not a rule.
var TripKinds = []string{"trip", "home", "couple", "other"}

// IsEmoji reports whether e is exactly one of Emojis.
func IsEmoji(e string) bool {
	for _, x := range Emojis {
		if x == e {
			return true
		}
	}
	return false
}

// IsCurrency reports whether code is one of Currencies.
func IsCurrency(code string) bool {
	for _, c := range Currencies {
		if c.Code == code {
			return true
		}
	}
	return false
}

// IsTripKind is isTripKind.
func IsTripKind(v string) bool {
	for _, k := range TripKinds {
		if k == v {
			return true
		}
	}
	return false
}
