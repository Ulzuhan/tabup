package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/model"
	"github.com/Ulzuhan/tabup/internal/store"
)

// This endpoint has its own narrowly scoped browser policy. Two sessions
// and a proof for this specific subject, origin and operation are required.
// Neither app exchanges cookies, bearer tokens or account addresses.
type tripPanelProof struct {
	Payload string `json:"payload"`
	Proof   string `json:"proof"`
}
type transferRequest struct {
	Others []string `json:"others"`
	store.TripPanelSnapshot
	Op     string   `json:"op"`
	Issued int64    `json:"issued"`
	Key    string   `json:"key"`
	Group  string   `json:"group"`
	Payer  string   `json:"payer"`
	People []string `json:"people"`
	Lang   string   `json:"lang"`
	Stamp  string   `json:"stamp"`
}

func transferMAC(secret []byte, value any) []byte {
	msg, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(msg)
	return mac.Sum(nil)
}
func transferError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (s *Server) transferAccount(w http.ResponseWriter, r *http.Request, envelope tripPanelProof) *auth.User {
	u, ok := s.currentUser(w, r)
	if !ok {
		return nil
	}
	if u == nil || !auth.IsApproved(u) || u.OIDCSub == nil || *u.OIDCSub == "" {
		transferError(w, 401, "login")
		return nil
	}
	cfg := s.cfg
	proof, err := hex.DecodeString(envelope.Proof)
	expected := transferMAC(cfg.TripPanelKey, []string{"trippanel-tabup-v1", cfg.TripPanelOrigin, config.Origin(cfg.OIDC.RedirectURI), cfg.OIDC.Issuer, *u.OIDCSub, envelope.Payload})
	if err != nil || !hmac.Equal(expected, proof) {
		transferError(w, 403, "account")
		return nil
	}
	return u
}

func (s *Server) tripPanel(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Add("Vary", "Origin")
	origins := r.Header.Values("Origin")
	if len(origins) != 1 || origins[0] != s.cfg.TripPanelOrigin || r.URL.RawQuery != "" {
		transferError(w, 403, "origin")
		return
	}
	h.Set("Access-Control-Allow-Origin", s.cfg.TripPanelOrigin)
	h.Set("Access-Control-Allow-Credentials", "true")
	if r.Method == "OPTIONS" {
		h.Set("Access-Control-Allow-Methods", "POST")
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		h.Set("Access-Control-Max-Age", "300")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		transferError(w, 415, "format")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 24<<10))
	var envelope tripPanelProof
	if err != nil || json.Unmarshal(data, &envelope) != nil {
		transferError(w, 400, "format")
		return
	}
	var req transferRequest
	if json.Unmarshal([]byte(envelope.Payload), &req) != nil || len(req.Key) != 64 {
		transferError(w, 400, "format")
		return
	}
	if _, err := hex.DecodeString(req.Key); err != nil {
		transferError(w, 400, "format")
		return
	}
	if !req.fresh() {
		transferError(w, 409, "expired")
		return
	}
	defer s.lockTrips(req.Op == "confirm" || req.Op == "quote")()
	u := s.transferAccount(w, r, envelope)
	if u == nil {
		return
	}
	if err := s.transferOperation(w, r, envelope, req, u); err != nil {
		s.internalError(w, r, err)
	}
}

func (a transferRequest) fresh() bool {
	t := time.Now().Unix()
	return a.Issued >= t-30 && a.Issued <= t+5
}

var transferLabels = map[string]struct {
	category string
	names    [4]string
}{
	"ferry":     {"transport", [4]string{"Ferry", "Ferry", "Ferry", "Fähre"}},
	"flight":    {"transport", [4]string{"Vuelo", "Flight", "Vol", "Flug"}},
	"stay":      {"accommodation", [4]string{"Alojamiento", "Accommodation", "Hébergement", "Unterkunft"}},
	"food":      {"food", [4]string{"Comida", "Meal", "Repas", "Essen"}},
	"activity":  {"activity", [4]string{"Actividad", "Activity", "Activité", "Aktivität"}},
	"transport": {"transport", [4]string{"Transporte", "Transport", "Transport", "Transport"}},
	"other":     {"other", [4]string{"Gasto de viaje", "Travel expense", "Frais de voyage", "Reiseausgabe"}},
}
var transferLang = map[string]int{"es": 0, "en": 1, "fr": 2, "de": 3}

func (s *Server) transferOperation(w http.ResponseWriter, r *http.Request, envelope tripPanelProof, req transferRequest, user *auth.User) error {
	ctx := r.Context()
	if req.Op == "check" {
		receipt, err := store.ReadTransfer(ctx, s.db, req.Key, user.ID)
		if err != nil {
			return err
		}
		indices, err := store.TransferBadges(ctx, s.db, req.Others, user.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"receipt": receipt, "linked": indices})
		return nil
	}
	replay := func() (bool, error) {
		receipt, err := store.ReadTransfer(ctx, s.db, req.Key, user.ID)
		if err != nil {
			return false, err
		}
		if receipt == nil {
			return false, nil
		}
		writeJSON(w, 200, map[string]any{"receipt": receipt})
		return true, nil
	}
	if done, err := replay(); done || err != nil {
		return err
	}
	switch req.Op {

	case "list":
		groups, err := store.TransferGroups(ctx, s.db, user.ID)
		if err != nil {
			return err
		}
		codes := make([]string, 0, len(model.Currencies))
		for _, c := range model.Currencies {
			codes = append(codes, c.Code)
		}
		writeJSON(w, 200, map[string]any{"groups": groups, "currencies": codes})
		return nil
	case "confirm", "quote":
	default:
		transferError(w, 400, "format")
		return nil
	}

	day, err := time.Parse("2006-01-02", req.Day)
	lang, known := transferLang[req.Lang]
	kind, allowed := transferLabels[req.Kind]
	if err != nil || !known || !allowed || req.Cents <= 0 || req.Cents > 1e11 || !model.IsCurrency(req.Currency) ||
		len(req.People) < 1 || len(req.People) > 256 || !store.IsValidID(req.Group) {
		transferError(w, 400, "input")
		return nil
	}
	// Spend dates are calendar days, not booking instants. Use noon UTC as
	// the existing rate provider groups dates by UTC day.
	date := day.Add(12 * time.Hour).UnixMilli()
	load := func() (*store.Trip, error) {
		level, err := store.AccessLevel(ctx, s.db, req.Group, user.ID)
		if err != nil {
			return nil, err
		}
		if !store.CanWrite(level) {
			transferError(w, 403, "access")
			return nil, nil
		}
		t, err := store.GetTrip(ctx, s.db, req.Group)
		if err != nil {
			return nil, err
		}
		if t == nil {
			transferError(w, 403, "access")
			return nil, nil
		}
		if t.ClosedAt != 0 {
			transferError(w, 409, "closed")
			return nil, nil
		}
		return t, nil
	}
	group, err := load()
	if err != nil || group == nil {
		return err
	}
	amount := float64(req.Cents) / 100
	conv, ok := s.tripConvert(ctx, amount, req.Currency, group.Currency, date)
	if req.Currency != group.Currency {
		// tripConvert yields the write lock while the provider is contacted.
		current := s.transferAccount(w, r, envelope)
		if current == nil {
			return nil
		}
		if current.ID != user.ID {
			transferError(w, 403, "account")
			return nil
		}
		if done, err := replay(); done || err != nil {
			return err
		}
		previous := group
		group, err = load()
		if err != nil || group == nil {
			return err
		}
		if previous.Currency != group.Currency || previous.Version != group.Version {
			transferError(w, 409, "changed")
			return nil
		}
	}
	if !req.fresh() {
		transferError(w, 409, "expired")
		return nil
	}
	if !ok || conv.Amount <= 0 || conv.Amount*100 > 9007199254740991 || math.IsNaN(conv.Amount) ||
		(group.Currency != req.Currency && (conv.Rate <= 0 || math.IsNaN(conv.Rate) || math.IsInf(conv.Rate, 0))) {
		transferError(w, 422, "rate")
		return nil
	}
	me := ""
	wanted := make(map[string]bool, len(req.People))
	for _, id := range req.People {
		wanted[id] = true
	}
	members := []store.TransferPerson{}
	ids := []string{}
	payerOK := false
	for _, person := range group.Members {
		if person.InTrip != nil && !*person.InTrip {
			continue
		}
		mine := person.UserID != nil && *person.UserID == user.ID
		if mine {
			me = person.ID
		}
		if person.ID == req.Payer {
			payerOK = true
		}
		if wanted[person.ID] {
			ids = append(ids, person.ID)
		}
		members = append(members, store.TransferPerson{ID: person.ID, Name: person.Name, Mine: mine})
	}
	if !payerOK || len(ids) != len(req.People) {
		transferError(w, 409, "people")
		return nil
	}
	// Use the same ledger as the group, including payments and its stable
	// cent allocation. The browser cannot supply a conversion or balance.
	if balances.ToCents(conv.Amount) < float64(len(ids)) {
		transferError(w, 422, "tooSmall")
		return nil
	}
	entry := balances.Expense{AmountBase: conv.Amount, PaidBy: req.Payer, SplitAmong: ids}
	maths := group.Maths()
	quote := map[string]any{"name": group.Name, "base": group.Currency, "baseCents": balances.ToCents(conv.Amount),
		"rate": conv.Rate, "exact": conv.RateUsed, "description": kind.names[lang], "members": members,
		"totalBefore": balances.ToCents(balances.Total(maths))}
	balance := func() float64 {
		for _, b := range balances.CalculateBalances(maths) {
			if b.MemberID == me {
				return balances.ToCents(b.Balance)
			}
		}
		return 0
	}
	if me != "" {
		quote["before"] = balance()
	}
	maths.Expenses = append(maths.Expenses, entry)
	if me != "" {
		quote["after"] = balance()
	}
	shares := balances.ExpenseShares(entry)
	for id, value := range shares {
		shares[id] = balances.ToCents(value)
	}
	quote["shares"] = shares
	req.BaseCents = int64(balances.ToCents(conv.Amount))
	stamp := transferMAC(s.cfg.TripPanelKey, []any{"tabup-preview-v1", user.ID, req.Key, req.TripPanelSnapshot, req.Lang, group.ID, group.Version, req.Payer, ids, quote})
	if req.Op == "quote" {
		quote["stamp"] = hex.EncodeToString(stamp)
		writeJSON(w, 200, map[string]any{"quote": quote})
		return nil
	}
	supplied, err := hex.DecodeString(req.Stamp)
	if err != nil || !hmac.Equal(stamp, supplied) {
		transferError(w, 409, "changed")
		return nil
	}

	in := store.ExpenseInput{
		Description: kind.names[lang], Category: kind.category, Date: date, CreatedBy: user.ID,
		Amount: amount, Currency: req.Currency, AmountBase: conv.Amount, RateAvailable: conv.RateUsed,
		PaidBy: req.Payer, SplitMode: "equal", SplitAmong: ids,
		Transfer: &store.TripPanelIntent{Key: req.Key, GroupVersion: group.Version, Snapshot: req.TripPanelSnapshot},
	}
	if req.Currency != group.Currency {
		in.ExchangeRate = &conv.Rate
	}
	expense, err := store.AddExpense(ctx, s.db, group.ID, in)
	if errors.Is(err, store.ErrTransferUsed) {
		if done, lookupErr := replay(); done || lookupErr != nil {
			return lookupErr
		}
	}
	if errors.Is(err, store.ErrSettlementChanged) {
		transferError(w, 409, "changed")
		return nil
	}
	if err != nil {
		return err
	}
	if expense == nil {
		transferError(w, 500, "unknown")
		return nil
	}
	s.logTripActivity(ctx, group.ID, user, "expenseAdded", tripPtr(in.Description))
	s.notifyTrip(ctx, group.ID, user.ID, Notification{Action: "expense", Trip: group.Name, Actor: tripActorName(user), Subject: in.Description, URL: "/trip/" + group.ID})
	writeJSON(w, 200, map[string]any{"receipt": store.TripPanelReceipt{TripPanelSnapshot: req.TripPanelSnapshot, Group: group.ID,
		Name: group.Name, Base: group.Currency, Expense: expense.ID}})
	return nil
}
