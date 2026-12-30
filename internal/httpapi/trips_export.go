package httpapi

// The trip as a spreadsheet (src/app/api/trips/[id]/export/route.ts), the
// whole account as JSON (src/app/api/account/export/route.ts), and closing
// the account (DELETE of src/app/api/auth/me/route.ts).

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/store"
)

// tripCSVFormulaRE: a leading =, +, -, @, tab or CR makes a spreadsheet read a
// cell as a formula.
var tripCSVFormulaRE = regexp.MustCompile(`^[\s\p{Z}\p{C}]*[=+\-@\t\r\n＝＋－＠]`)

// tripCSVCell is safe(): quoted, quotes doubled, and a would-be formula turned
// into text with a leading apostrophe.
func tripCSVCell(value string) string {
	escaped := strings.ReplaceAll(value, `"`, `""`)
	if tripCSVFormulaRE.MatchString(value) {
		return `"'` + escaped + `"`
	}
	return `"` + escaped + `"`
}

var tripFilenameRE = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// tripCSVFilename is the name the download is offered under.
func tripCSVFilename(tripName string) string {
	name := tripFilenameRE.ReplaceAllString(tripName, "_")
	name = strings.TrimSuffix(strings.TrimPrefix(name, "_"), "_")
	if name == "" {
		name = "trip"
	}
	return name + ".csv"
}

// GET /api/trips/{id}/export: every section — summary, expenses with one
// column per person, payments, balances, who pays whom.
func (s *Server) exportTrip(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	id := r.PathValue("id")
	if _, ok := s.authorizeTrip(w, r, id, NeedRead); !ok {
		return
	}
	trip, err := store.GetTrip(r.Context(), s.db, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if trip == nil {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}

	num := tripToFixed2
	memberName := func(memberID string) string {
		if m := trip.Member(memberID); m != nil && m.Name != "" {
			return m.Name
		}
		return memberID
	}
	maths := trip.Maths()
	// Existing integrations use the 0.9 CSV layout, where repayments net
	// against the paid/share columns. The interactive export separates them.
	statement := r.URL.Query().Get("view") == "statement"
	var list []balances.Balance
	if statement {
		list = balances.Statement(maths)
	} else {
		list = balances.CalculateBalances(maths)
	}
	settlements := balances.CalculateSettlements(maths)
	total := balances.Total(maths)

	var lines []string
	row := func(cells ...string) { lines = append(lines, strings.Join(cells, ",")) }
	section := func(title string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, tripCSVCell(title))
	}

	section("Trip")
	row(tripCSVCell("Name"), tripCSVCell(trip.Name))
	row(tripCSVCell("Currency"), tripCSVCell(trip.Currency))
	row(tripCSVCell("Total"), num(total))
	if trip.Budget != nil {
		row(tripCSVCell("Budget"), num(*trip.Budget))
		row(tripCSVCell("Remaining"), num(*trip.Budget-total))
	}
	row(tripCSVCell("People"), strconv.Itoa(len(trip.Members)))
	row(tripCSVCell("Expenses"), strconv.Itoa(len(trip.Expenses)))

	section("Expenses")
	header := []string{tripCSVCell("Date"), tripCSVCell("Description"), tripCSVCell("Category"), tripCSVCell("Amount"),
		tripCSVCell("Currency"), tripCSVCell("Amount (" + trip.Currency + ")"), tripCSVCell("Paid by"), tripCSVCell("Note")}
	for _, m := range trip.Members {
		header = append(header, tripCSVCell(m.Name))
	}
	row(header...)
	expenses := append([]store.Expense(nil), trip.Expenses...)
	sort.SliceStable(expenses, func(i, j int) bool { return expenses[i].Date < expenses[j].Date })
	for _, e := range expenses {
		shares := balances.ExpenseShares(store.ExpenseMaths(e))
		note := ""
		if e.Note != nil {
			note = *e.Note
		}
		cells := []string{tripCSVCell(tripISODay(e.Date)), tripCSVCell(e.Description), tripCSVCell(e.Category), num(e.Amount),
			tripCSVCell(e.Currency), num(e.AmountBase), tripCSVCell(memberName(e.PaidBy)), tripCSVCell(note)}
		for _, m := range trip.Members {
			// Blank for someone left out: "not involved", not "owes nothing".
			if share, included := shares[m.ID]; share != 0 || (statement && included) {
				cells = append(cells, num(share))
			} else {
				cells = append(cells, "")
			}
		}
		row(cells...)
	}

	if len(trip.Payments) > 0 {
		section("Payments")
		row(tripCSVCell("Date"), tripCSVCell("From"), tripCSVCell("To"), tripCSVCell("Amount"), tripCSVCell("Currency"),
			tripCSVCell("Amount ("+trip.Currency+")"), tripCSVCell("Note"))
		payments := append([]store.Payment(nil), trip.Payments...)
		sort.SliceStable(payments, func(i, j int) bool { return payments[i].Date < payments[j].Date })
		for _, p := range payments {
			note := ""
			if p.Note != nil {
				note = *p.Note
			}
			row(tripCSVCell(tripISODay(p.Date)), tripCSVCell(memberName(p.From)), tripCSVCell(memberName(p.To)), num(p.Amount),
				tripCSVCell(p.Currency), num(p.AmountBase), tripCSVCell(note))
		}
	}

	section("Balances")
	if statement {
		sent, received := map[string]float64{}, map[string]float64{}
		for _, p := range trip.Payments {
			sent[p.From] += balances.ToCents(p.AmountBase)
			received[p.To] += balances.ToCents(p.AmountBase)
		}
		row(tripCSVCell("Person"), tripCSVCell("Paid"), tripCSVCell("Share"), tripCSVCell("Sent"), tripCSVCell("Received"), tripCSVCell("Balance"))
		for _, b := range list {
			row(tripCSVCell(memberName(b.MemberID)), num(b.TotalPaid), num(b.TotalShare), num(sent[b.MemberID]/100), num(received[b.MemberID]/100), num(b.Balance))
		}
	} else {
		row(tripCSVCell("Person"), tripCSVCell("Paid"), tripCSVCell("Owes"), tripCSVCell("Balance"))
		for _, b := range list {
			row(tripCSVCell(memberName(b.MemberID)), num(b.TotalPaid), num(b.TotalShare), num(b.Balance))
		}
	}

	if len(settlements) > 0 {
		section("Who pays whom")
		row(tripCSVCell("From"), tripCSVCell("To"), tripCSVCell("Amount"))
		for _, st := range settlements {
			row(tripCSVCell(memberName(st.From)), tripCSVCell(memberName(st.To)), num(st.Amount))
		}
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+tripCSVFilename(trip.Name)+`"`)
	w.WriteHeader(http.StatusOK)
	// The BOM is what makes Excel open UTF-8 without mangling accents.
	_, _ = w.Write([]byte("\xef\xbb\xbf" + strings.Join(lines, "\r\n")))
}

// ─── GET /api/account/export ──────────────────────────────────────────

type accountExportTrip struct {
	Preferences *store.GroupPreferences `json:"preferences,omitempty"`
	store.Trip
	Activity []store.ActivityEntry `json:"activity"`
}

type accountExportAccount struct {
	Email           string  `json:"email"`
	Name            string  `json:"name"`
	Emoji           *string `json:"emoji"`
	DefaultCurrency string  `json:"defaultCurrency"`
	PayTo           *string `json:"payTo"`
	CreatedAt       string  `json:"createdAt"`
}

type accountExport struct {
	ExportedAt string                `json:"exportedAt"`
	Account    accountExportAccount  `json:"account"`
	Trips      []accountExportTrip   `json:"trips"`
	Recurring  []store.RecurringItem `json:"recurring"`
}

// GET /api/account/export: everything of yours, in one file — the trips you
// can open, whole, and your recurring costs. Not the receipt photos.
func (s *Server) exportAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	ctx := r.Context()
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if user == nil {
		fail(w, apierr.SigninRequired, http.StatusUnauthorized)
		return
	}
	s.tripCaught(w, r, "GET /api/account/export", func() error {
		summaries, err := store.ListTrips(ctx, s.db, user.ID)
		if err != nil {
			return err
		}
		out := accountExport{
			ExportedAt: tripISOString(db.NowMS()),
			Account: accountExportAccount{
				Email: user.Email, Name: user.Name, Emoji: user.Emoji, DefaultCurrency: user.DefaultCurrency,
				PayTo: user.PayTo, CreatedAt: tripISOString(user.CreatedAt),
			},
			Trips: []accountExportTrip{},
		}
		for _, t := range summaries {
			trip, err := store.GetTrip(ctx, s.db, t.ID)
			if err != nil {
				return err
			}
			if trip == nil {
				continue
			}
			if err := store.AttachHistory(ctx, s.db, trip); err != nil {
				return err
			}
			activity, err := store.ReadActivity(ctx, s.db, t.ID, 500)
			if err != nil {
				return err
			}
			pref, err := store.GroupPreference(ctx, s.db, user.ID, t.ID)
			if err != nil {
				return err
			}
			out.Trips = append(out.Trips, accountExportTrip{Trip: *trip, Activity: activity, Preferences: pref})
		}
		if out.Recurring, err = store.ListRecurring(ctx, s.db, user.ID); err != nil {
			return err
		}

		// JSON.stringify(salida, null, 2)
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="tabup-export.json"`)
		// A dump of personal data is cached nowhere along the way.
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
		return nil
	})
}

// ─── DELETE /api/auth/me ──────────────────────────────────────────────

// DELETE /api/auth/me: closing one's own account. Owned trips are handed
// over (or deleted when nobody else is in them), seats elsewhere stay.
func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if user == nil {
		fail(w, apierr.SigninRequired, http.StatusUnauthorized)
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	if s.cfg.OIDCConfigured() {
		typed := ""
		if confirm, ok := body.String("confirm"); ok {
			typed = jsstr.Lower(jsstr.Trim(confirm))
		}
		if typed != jsstr.Lower(user.Email) {
			fail(w, apierr.WrongConfirmation, http.StatusForbidden)
			return
		}
	} else if password, ok := body.String("password"); !ok || !s.auth.VerifyPassword(ctx, password, user.PasswordHash) {
		fail(w, apierr.WrongCredentials, http.StatusForbidden)
		return
	}

	// Only now the trip lock: the password check is slow on purpose.
	defer s.lockTrips(true)()
	s.tripCaught(w, r, "DELETE /api/auth/me", func() error {
		outcome, err := store.DeleteAccount(ctx, s.db, user.ID)
		if err != nil {
			return err
		}
		// The session row went with the account; this clears the cookie.
		if err := s.auth.DestroySession(w, r); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, orderedObject{
			{"ok", true}, {"handedOver", outcome.HandedOver}, {"tripsDeleted", outcome.TripsDeleted},
			{"seatsKept", outcome.SeatsKept},
		})
		return nil
	})
}
