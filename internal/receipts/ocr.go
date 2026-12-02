package receipts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/jsval"
	"github.com/Ulzuhan/tabup/internal/model"
)

// prompt is PROMPT, verbatim.
const prompt = `Extract this receipt as strict JSON and nothing else. No prose, no markdown fence.
{"merchant":string,"total":number,"currency":"EUR"|"USD"|"GBP"|"PHP"|"THB"|"JPY"|"MXN"|"BRL"|...,"date":"YYYY-MM-DD","category":"food"|"transport"|"accommodation"|"activity"|"shopping"|"health"|"other"}
total is the final amount actually due — not the subtotal, and not the cash tendered.
If a field is unreadable, omit it. Never invent a value.`

// Reading is ReceiptReading: what the model suggested, each field checked.
// A field it got wrong is left out.
type Reading struct {
	Merchant *string  `json:"merchant,omitempty"`
	Total    *float64 `json:"total,omitempty"`
	Currency *string  `json:"currency,omitempty"`
	Date     *string  `json:"date,omitempty"`
	Category *string  `json:"category,omitempty"`
}

// Mode is ocrMode(): "off" without a model, "cloud" when Ollama forwards the
// photo to its service, "local" otherwise.
func (s *Store) Mode() string {
	if s.model == "" {
		return "off"
	}
	if m := s.model; strings.HasSuffix(m, "cloud") {
		rest := strings.TrimSuffix(m, "cloud")
		if rest == "" || strings.HasSuffix(rest, ":") || strings.HasSuffix(rest, "-") {
			return "cloud"
		}
	}
	return "local"
}

const ocrContext = "receipt OCR"

// ReadFields is readReceiptFields(): nil rather than an error on any
// failure, because reading is a convenience on top of a form the person can
// always fill in. Failures worth seeing (a model that stopped answering) go
// to the error log. image must be the sanitised copy.
func (s *Store) ReadFields(ctx context.Context, image []byte) *Reading {
	if s.Mode() == "off" {
		return nil
	}
	reading, err := s.readFields(ctx, image)
	if err != nil {
		// A request that went away (or a server stopping) is not the
		// model's failure, and Node, which never tied the call to the
		// request, would not have recorded one.
		if ctx.Err() == nil {
			s.logError(ctx, ocrContext, err)
		}
		return nil
	}
	return reading
}

func (s *Store) readFields(ctx context.Context, image []byte) (*Reading, error) {
	body, err := json.Marshal(map[string]any{
		"model":   s.model,
		"prompt":  prompt,
		"images":  []string{base64.StdEncoding.EncodeToString(image)},
		"stream":  false,
		"options": map[string]any{"temperature": 0},
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.ocrTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ollama+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("The operation was aborted due to timeout")
		}
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("Ollama replied %d for model %s", res.StatusCode, s.model)
	}
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	data, err := parseJSON(raw)
	if err != nil {
		return nil, err
	}
	obj, ok := data.(map[string]any)
	if !ok {
		// `data.error` on null throws; on a number or a string it is
		// undefined, and then there is no text either.
		if data == nil {
			return nil, errors.New("Cannot read properties of null (reading 'error')")
		}
		return nil, errors.New("Model returned no text")
	}
	// `data.error || typeof data.response !== "string"` →
	// new Error(String(data.error ?? "Model returned no text")).
	text, isString := obj["response"].(string)
	errVal, hasError := obj["error"]
	if (hasError && jsval.Truthy(errVal)) || !isString {
		msg := "Model returned no text"
		if hasError && errVal != nil {
			msg = jsval.String(errVal)
		}
		return nil, errors.New(msg)
	}

	// Models wrap JSON in a fence often enough that stripping it is cheaper
	// than fighting about it in the prompt.
	text = stripFence(jsstr.Trim(text))
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start == -1 || end <= start {
		return nil, nil
	}
	parsed, err := parseJSON([]byte(text[start : end+1]))
	if err != nil {
		return nil, err
	}
	fields, ok := parsed.(map[string]any)
	if !ok {
		return &Reading{}, nil
	}
	return sanitise(fields), nil
}

var (
	leadingFence  = regexp.MustCompile("^(?i)```(?:json)?")
	trailingFence = regexp.MustCompile("```$")
)

// stripFence is `.replace(/^```(?:json)?\s*/i, "").replace(/\s*```$/, "")`.
func stripFence(text string) string {
	if loc := leadingFence.FindStringIndex(text); loc != nil {
		text = strings.TrimLeftFunc(text[loc[1]:], jsstr.IsSpace)
	}
	if loc := trailingFence.FindStringIndex(text); loc != nil {
		text = strings.TrimRightFunc(text[:loc[0]], jsstr.IsSpace)
	}
	return text
}

// parseJSON is JSON.parse: numbers kept as written so that 1e400 is
// Infinity rather than a syntax error, and nothing allowed after the value.
func parseJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("Unexpected non-whitespace character after JSON")
	}
	return numbersToFloat(v), nil
}

func numbersToFloat(v any) any {
	switch t := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil {
			var ne *strconv.NumError
			if errors.As(err, &ne) && ne.Err == strconv.ErrRange {
				return f
			}
			return math.NaN()
		}
		return f
	case map[string]any:
		for k, e := range t {
			t[k] = numbersToFloat(e)
		}
	case []any:
		for i, e := range t {
			t[i] = numbersToFloat(e)
		}
	}
	return v
}

var (
	isoDayPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	categories    = []string{"food", "transport", "accommodation", "activity", "shopping", "health", "other"}
)

// sanitise is sanitise(): nothing from a model reaches the form unchecked.
func sanitise(raw map[string]any) *Reading {
	out := &Reading{}

	if m, ok := raw["merchant"].(string); ok && jsstr.Trim(m) != "" {
		v := jsstr.Slice(jsstr.Trim(m), 100)
		out.Merchant = &v
	}

	var total float64
	if f, ok := raw["total"].(float64); ok {
		total = f
	} else if v, present := raw["total"]; present {
		total = jsval.ParseFloat(jsval.String(v))
	} else {
		total = math.NaN() // String(undefined)
	}
	if !math.IsNaN(total) && !math.IsInf(total, 0) && total > 0 && total < 1e9 {
		v := roundCents(total)
		out.Total = &v
	}

	// Only a currency this app can convert: a code no rate exists for would
	// make the expense fail to save with a message about exchange rates.
	currency := ""
	if v, present := raw["currency"]; present && v != nil {
		currency = strings.ToUpper(jsstr.Trim(jsval.String(v)))
	}
	if model.IsCurrency(currency) {
		out.Currency = &currency
	}

	if d, ok := raw["date"].(string); ok && isoDayPattern.MatchString(jsstr.Trim(d)) {
		d = jsstr.Trim(d)
		// new Date(`${d}T12:00:00`) in V8: month 1–12 and day 1–31 (a day
		// past the month's end rolls over, never past December). A model
		// misreading the year is common; 1970 or 2150 is not a date.
		year, _ := strconv.Atoi(d[0:4])
		month, _ := strconv.Atoi(d[5:7])
		day, _ := strconv.Atoi(d[8:10])
		if month >= 1 && month <= 12 && day >= 1 && day <= 31 && year > 2000 && year < 2100 {
			out.Date = &d
		}
	}

	if c, ok := raw["category"].(string); ok {
		c = jsstr.Lower(jsstr.Trim(c))
		for _, known := range categories {
			if c == known {
				out.Category = &c
				break
			}
		}
	}
	return out
}

// roundCents is Math.round(n * 100) / 100.
func roundCents(n float64) float64 {
	x := n * 100
	r := math.Floor(x)
	if x-r >= 0.5 {
		r++
	}
	return r/100 + 0
}
