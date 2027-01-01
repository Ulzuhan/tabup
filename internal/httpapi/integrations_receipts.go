package httpapi

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/receipts"
)

// receiptUploadSlack is room for the multipart framing around a photo of the
// maximum size; the photo itself is still held to MaxUploadBytes.
const receiptUploadSlack = 1 << 20

// receiptUploadBody is the body of POST /api/trips/{id}/receipt.
type receiptUploadBody struct {
	Receipt string `json:"receipt"`
	Bytes   int    `json:"bytes"`
	// Fields is null when reading is off, the model was slow, absent or
	// unsure: the form stays as it was.
	Fields *receipts.Reading `json:"fields"`
}

// errPhotoTooLarge is a photo over MaxUploadBytes.
var errPhotoTooLarge = errors.New("photo too large")

// readReceiptPhoto is `(await request.formData()).get("photo")` as a File: the
// first entry named photo, which must be a file. The whole body is read, as
// formData() did, so a malformed body is refused even after the photo.
func readReceiptPhoto(r *http.Request) ([]byte, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	var photo []byte
	found, isFile := false, false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if !found && part.FormName() == "photo" {
			found = true
			_, params, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
			_, isFile = params["filename"]
			photo, err = io.ReadAll(io.LimitReader(part, receipts.MaxUploadBytes+1))
			if err != nil {
				return nil, err
			}
			if len(photo) > receipts.MaxUploadBytes {
				return nil, errPhotoTooLarge
			}
			continue
		}
		if _, err := io.Copy(io.Discard, part); err != nil {
			return nil, err
		}
	}
	if !found || !isFile {
		return nil, errors.New("no photo in the form")
	}
	return photo, nil
}

// POST /api/trips/{id}/receipt (src/app/api/trips/[id]/receipt/route.ts):
// stores the photo, re-encoded, and returns what the model read from it so
// the form can fill itself in one round trip. The expense does not exist
// yet; it carries the returned filename when it is created.
func (s *Server) uploadReceipt(w http.ResponseWriter, r *http.Request) {
	if !s.isSameOriginMutation(r) {
		fail(w, apierr.CrossOrigin, http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	authz, ok := s.authorizeOpenTrip(w, r, id, NeedWrite)
	if !ok {
		return
	}
	if raw := r.Header.Get("Content-Length"); raw != "" && jsstr.Number(raw) > receipts.MaxUploadBytes {
		fail(w, apierr.PhotoTooLarge, http.StatusRequestEntityTooLarge)
		return
	}

	stored := s.storeReceipt(w, r, id, authz.User.ID)
	if stored == nil {
		return
	}
	// The model gets the stripped copy, never the upload.
	var fields *receipts.Reading
	if r.URL.Query().Get("scan") != "false" {
		fields = s.integrations.receipts.ReadFields(r.Context(), stored.Sanitised)
	}
	writeJSON(w, http.StatusOK, receiptUploadBody{Receipt: stored.Filename, Bytes: len(stored.Sanitised), Fields: fields})
}

// storeReceipt releases the upload slot before any external OCR request.
func (s *Server) storeReceipt(w http.ResponseWriter, r *http.Request, id, userID string) *receipts.Stored {
	select {
	case s.integrations.uploadSlots <- struct{}{}:
		defer func() { <-s.integrations.uploadSlots }()
	case <-r.Context().Done():
		return nil
	}

	r.Body = http.MaxBytesReader(w, r.Body, receipts.MaxUploadBytes+receiptUploadSlack)
	photo, err := readReceiptPhoto(r)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.Is(err, errPhotoTooLarge) || errors.As(err, &tooBig) {
			fail(w, apierr.PhotoTooLarge, http.StatusRequestEntityTooLarge)
			return nil
		}
		fail(w, apierr.NotAnImage, http.StatusBadRequest)
		return nil
	}

	// Do not block changes to any group while waiting, decoding or resizing.
	prepared, err := s.integrations.receipts.Prepare(r.Context(), photo)
	if r.Context().Err() != nil {
		return nil
	}

	// Revalidate after processing and immediately before publishing. A logout,
	// revocation or group closure during processing must leave no file.
	r = s.auth.BeforeTripLock(r)
	unlock := s.lockTrips(false)
	defer unlock()
	current, ok := s.authorizeOpenTrip(w, r, id, NeedWrite)
	if !ok {
		return nil
	}
	if current.User.ID != userID {
		fail(w, apierr.SigninRequired, 401)
		return nil
	}
	var stored *receipts.Stored
	if err == nil {
		stored, err = s.integrations.receipts.Commit(r.Context(), id, prepared)
	}
	if r.Context().Err() != nil {
		return nil
	}
	switch {
	case errors.Is(err, receipts.ErrNotAnImage):
		fail(w, apierr.NotAnImage, http.StatusBadRequest)
		return nil
	case errors.Is(err, receipts.ErrWrite):
		s.logger.Printf("[tabup] %s %s: %v", r.Method, r.URL.Path, err)
		fail(w, apierr.NotAnImage, http.StatusBadRequest)
		return nil
	case err != nil:
		s.internalError(w, r, err)
		return nil
	}

	return stored
}

// GET /api/trips/{id}/receipt?file=: a stored photo, behind the same access
// rules as the trip. Immutable because the name is random and the content
// never changes; private because a shared cache must not hand someone
// else's receipt to a stranger.
func (s *Server) getReceipt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.authorizeTrip(w, r, id, NeedRead); !ok {
		return
	}
	filename := r.URL.Query().Get("file")
	if filename == "" {
		fail(w, apierr.NoFile, http.StatusBadRequest)
		return
	}
	image, err := s.integrations.receipts.Read(id, filename)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if image == nil {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	if r.URL.Query().Get("private") == "1" {
		h.Set("Cache-Control", "private, no-store")
	} else {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	h.Set("Content-Length", strconv.Itoa(len(image)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(image)
}

// releaseReceipt runs only after a successful edit/delete while holding the
// trip write lock. Old clients could duplicate a photo reference, so check
// the committed rows and keep the file on any doubt or database error.
func (s *Server) releaseReceipt(ctx context.Context, id string, name *string) {
	if name == nil || *name == "" {
		return
	}
	var used bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM expenses WHERE trip_id=? AND receipt=? COLLATE NOCASE)`, id, *name).Scan(&used); err != nil {
		s.logger.Printf("[tabup] receipt reference check: %v", err)
		return
	}
	if !used {
		if err := s.deps.Receipts.Delete(ctx, id, *name); err != nil {
			s.logger.Printf("[tabup] receipt cleanup: %v", err)
		}
	}
}
