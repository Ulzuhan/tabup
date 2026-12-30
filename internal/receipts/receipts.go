// Package receipts is src/lib/receipts.ts: receipt photos on disk, and
// reading them with a vision model through Ollama.
//
// Photos live under TABUP_DATA_DIR/receipts/<tripId>/<32 hex>.jpg, never in
// the database, exactly where Node put them. Every upload is re-encoded,
// which both strips EXIF (a phone photo carries GPS coordinates) and refuses
// anything that is not an image. JPEG, PNG, GIF (first frame), WebP and TIFF
// are read; AVIF and SVG, which sharp also took, are not.
package receipts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MaxUploadBytes is MAX_UPLOAD_BYTES: bigger than any phone photo needs to
// be for this, small enough to bound abuse.
const MaxUploadBytes = 12 * 1024 * 1024

var (
	tripIDPattern   = regexp.MustCompile(`^[0-9a-f]{8,32}$`)
	filenamePattern = regexp.MustCompile(`^[0-9a-f]{8,40}\.(?i:jpe?g|png|webp)$`)
)

// Options configures a Store.
type Options struct {
	// Dir is the receipts directory (TABUP_DATA_DIR/receipts, or
	// data/receipts), absolute.
	Dir string
	// OllamaURL is TABUP_OLLAMA_URL (default http://127.0.0.1:11434).
	OllamaURL string
	// OCRModel is TABUP_OCR_MODEL; "" switches reading off.
	OCRModel string
	// OCRTimeout is TABUP_OCR_TIMEOUT.
	OCRTimeout time.Duration
	// LogError records a failure for the admin (logError of errors.ts).
	LogError func(ctx context.Context, context string, failure any)
	// Client talks to Ollama (a plain http.Client when nil).
	Client *http.Client
}

// Store keeps, serves and reads receipt photos.
type Store struct {
	dir        string
	ollama     string
	model      string
	ocrTimeout time.Duration
	logError   func(ctx context.Context, context string, failure any)
	client     *http.Client
	budget     *budget
}

// New returns a Store.
func New(o Options) *Store {
	if o.OllamaURL == "" {
		o.OllamaURL = "http://127.0.0.1:11434"
	}
	if o.LogError == nil {
		o.LogError = func(context.Context, string, any) {}
	}
	if o.Client == nil {
		o.Client = &http.Client{}
	}
	return &Store{
		dir:        o.Dir,
		ollama:     o.OllamaURL,
		model:      o.OCRModel,
		ocrTimeout: o.OCRTimeout,
		logError:   o.LogError,
		client:     o.Client,
		budget:     newBudget(),
	}
}

// Dir is the receipts directory, for housekeeping.
func (s *Store) Dir() string { return s.dir }

// path is receiptPath(): both parts come from a URL, so they are checked
// against their shapes and the result must stay inside the directory.
func (s *Store) path(tripID, filename string) (string, bool) {
	if !tripIDPattern.MatchString(tripID) || !filenamePattern.MatchString(filename) {
		return "", false
	}
	p := s.dir + string(filepath.Separator) + tripID + string(filepath.Separator) + filename
	return p, strings.HasPrefix(p, s.dir+string(filepath.Separator))
}

// Read is readReceipt(): the photo, or nil when there is no such file.
func (s *Store) Read(tripID, filename string) ([]byte, error) {
	p, ok := s.path(tripID, filename)
	if !ok {
		return nil, nil
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// Delete is deleteReceipt(): best effort, a missing file is not an error.
func (s *Store) Delete(_ context.Context, tripID, filename string) error {
	if p, ok := s.path(tripID, filename); ok {
		_ = os.Remove(p)
	}
	return nil
}

// ErrWrite is a photo that decoded but could not be written. Node caught it
// together with the decoding failures (400 not_an_image); the directory
// failing to exist was not caught (500).
var ErrWrite = errors.New("could not write the photo")

// Stored is what storeReceipt returns.
type Stored struct {
	Filename string
	// Sanitised is the re-encoded copy: whatever else looks at this photo
	// (the model) must look at it, never at the upload.
	Sanitised []byte
}

// Prepared holds only the re-encoded JPEG. The original upload cannot be
// committed or passed to OCR through this type.
type Prepared struct{ jpeg []byte }

// Prepare does the expensive work before the caller takes the trips lock.
func (s *Store) Prepare(ctx context.Context, input []byte) (*Prepared, error) {
	out, err := s.process(ctx, input)
	if err != nil {
		return nil, err
	}
	return &Prepared{jpeg: out}, nil
}

// Save is the single-step version for callers with an already trusted trip.
func (s *Store) Save(ctx context.Context, tripID string, input []byte) (*Stored, error) {
	if !tripIDPattern.MatchString(tripID) {
		return nil, ErrNotAnImage
	}
	p, err := s.Prepare(ctx, input)
	if err != nil {
		return nil, err
	}
	return s.Commit(ctx, tripID, p)
}

// Commit publishes a complete JPEG only after the caller rechecks access.
// A partial file is never addressable through the receipt URL. The regular
// orphan sweep also covers interrupted writes after an abrupt process exit.
func (s *Store) Commit(ctx context.Context, tripID string, photo *Prepared) (*Stored, error) {
	if !tripIDPattern.MatchString(tripID) || photo == nil || len(photo.jpeg) == 0 {
		return nil, ErrNotAnImage
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var name [16]byte
	if _, err := rand.Read(name[:]); err != nil {
		return nil, err
	}
	filename := hex.EncodeToString(name[:]) + ".jpg"
	dir := filepath.Join(s.dir, tripID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, filename)
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWrite, err)
	}
	defer os.Remove(tmp)
	_, writeErr := f.Write(photo.jpeg)
	if err := f.Close(); err != nil || writeErr != nil {
		return nil, fmt.Errorf("%w: %v", ErrWrite, errors.Join(writeErr, err))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWrite, err)
	}
	return &Stored{Filename: filename, Sanitised: photo.jpeg}, nil
}
