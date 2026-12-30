package receipts

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // first frame only, as sharp
	_ "image/jpeg"
	_ "image/png"
	"math"
	"runtime/debug"
	"sync"

	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	// maxSide is the 1600×1600 box a photo is fitted inside: small print
	// stays legible for the model and a photo stays a few hundred KB.
	maxSide = 1600
	// jpegQuality is sharp's `.jpeg({ quality: 82 })`.
	jpegQuality = 82
	// Reject a decoded raster over 256 MiB as before. Share this budget
	// between jobs, accounting for resizing and JPEG work as well.
	decodeBudget = 256 << 20
	// Also bound per-line and convolution allocations on very thin images.
	maxSourceSide = 65535
)

// ErrNotAnImage is what sharp failing to decode meant: not an image (or one
// too large to decode), whatever the request claimed.
var ErrNotAnImage = errors.New("not an image")

// The weighted semaphore admits waiters in arrival order. Otherwise small
// uploads could continually consume just enough memory to starve a camera
// original that needs exclusive access.
type budget struct {
	mu      sync.Mutex
	cond    *sync.Cond
	inUse   int64
	waiters list.List
}

func newBudget() *budget {
	b := &budget{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *budget) acquire(ctx context.Context, n int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.waiters.Len() == 0 && b.inUse+n <= decodeBudget {
		b.inUse += n
		return nil
	}
	waiter := b.waiters.PushBack(nil)
	defer func() {
		b.waiters.Remove(waiter)
		b.cond.Broadcast()
	}()
	stop := context.AfterFunc(ctx, func() {
		b.mu.Lock()
		b.cond.Broadcast()
		b.mu.Unlock()
	})
	defer stop()
	for b.waiters.Front() != waiter || b.inUse+n > decodeBudget {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.cond.Wait()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b.inUse += n
	return nil
}

func (b *budget) release(n int64) {
	b.mu.Lock()
	b.inUse -= n
	b.cond.Broadcast()
	b.mu.Unlock()
}

// bytesPerPixel estimates what the decoder allocates for each pixel.
func bytesPerPixel(m color.Model) float64 {
	switch m {
	case color.YCbCrModel:
		return 3 // 4:4:4 at worst
	case color.GrayModel:
		return 1
	case color.Gray16Model:
		return 2
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	case color.CMYKModel, color.RGBAModel, color.NRGBAModel, color.NYCbCrAModel:
		return 4
	}
	if _, ok := m.(color.Palette); ok {
		return 1
	}
	return 8
}

// cost estimates simultaneous working memory, not total allocations. The
// 24 bytes per fitted pixel cover RGBA, a possible EXIF turn, colour planes,
// quantised coefficients and output. Filter weights, row conversion and the
// sliding window depend on the source dimensions, not just its pixel count.
func cost(cfg image.Config, format string, input []byte) (int64, error) {
	w, h := cfg.Width, cfg.Height
	if w <= 0 || h <= 0 || w > maxSourceSide || h > maxSourceSide {
		return 0, ErrNotAnImage
	}
	decoded := int64(w) * int64(h) * int64(bytesPerPixel(cfg.ColorModel))
	if decoded > decodeBudget {
		return 0, ErrNotAnImage
	}
	dw, dh := fitSize(w, h)
	work := int64(24*dw*dh+64*(w+h)) + (1 << 20)
	if w != dw || h != dh {
		depth := (4*h+dh-1)/dh + 2
		work += 32 * int64(dw) * int64(depth)
	}
	if format == "jpeg" {
		if _, frame := jpegHeaders(input); frame != nil {
			extra, ok := progressiveBytes(w, h, frame)
			if !ok {
				return 0, ErrNotAnImage
			}
			work += extra
		}
	}
	// Leave headroom in the 1 GiB deployment for uploads, the runtime,
	// SQLite and sessions, even for an exclusively admitted photo.
	if decoded+work > 768<<20 {
		return 0, ErrNotAnImage
	}
	return decoded + work, nil
}

// image/jpeg retains an int32 coefficient for each sample between scans
// of a progressive JPEG. The samples include the padding of complete MCUs.
// Honour the frame's component sampling factors (e.g. 4:2:0 vs 4:4:4).
func progressiveBytes(w, h int, frame []byte) (int64, bool) {
	if len(frame) < 6 || len(frame) != 6+3*int(frame[5]) {
		return 0, false
	}
	if frame[5] == 1 {
		return int64((w+7)/8) * int64((h+7)/8) * 64 * 4, true
	}
	if frame[5] != 3 && frame[5] != 4 {
		return 0, false
	}
	var mx, my, blocks int
	for i := 7; i < len(frame); i += 3 {
		x, y := int(frame[i]>>4), int(frame[i]&15)
		if x < 1 || y < 1 || x > 4 || y > 4 {
			return 0, false
		}
		mx, my = max(mx, x), max(my, y)
		blocks += x * y
	}
	cols, rows := (w+8*mx-1)/(8*mx), (h+8*my-1)/(8*my)
	return int64(cols) * int64(rows) * int64(blocks) * 64 * 4, true
}

// process is what storeReceipt asked of sharp: decode, turn upright by EXIF,
// fit inside 1600×1600 without enlarging, and write a JPEG at quality 82
// with no metadata at all (a phone photo's EXIF carries where it was taken).
func (s *Store) process(ctx context.Context, input []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil {
		return nil, ErrNotAnImage
	}
	working, err := cost(cfg, format, input)
	if err != nil {
		return nil, err
	}
	weight := min(working, int64(decodeBudget))
	if err := s.budget.acquire(ctx, weight); err != nil {
		return nil, err
	}
	defer s.budget.release(weight)
	// Exceptional frames can occupy most of a small server. Return their
	// pages before admitting a second decoder, even on native installations
	// without a Go memory target. Ordinary phone photos never take this path.
	if working > decodeBudget {
		defer debug.FreeOSMemory()
	}

	src, _, err := image.Decode(&decodeReader{ctx, bytes.NewReader(input)})
	if cancel := ctx.Err(); cancel != nil {
		return nil, cancel
	}
	if err != nil {
		return nil, ErrNotAnImage
	}
	small, err := fit(ctx, src)
	if err != nil {
		return nil, err
	}
	upright := orient(small, orientation(format, input))
	var out bytes.Buffer
	if err := encodeJPEG(ctx, &out, upright, jpegQuality); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// fitSize is sharp's `resize(1600, 1600, { fit: "inside",
// withoutEnlargement: true })`: the longer side scaled to 1600, the other
// rounded; nothing done to an image that already fits.
func fitSize(w, h int) (int, int) {
	if w <= maxSide && h <= maxSide {
		return w, h
	}
	xf := float64(w) / maxSide
	yf := float64(h) / maxSide
	if xf > yf {
		return maxSide, max(1, int(math.Round(float64(h)/xf)))
	}
	return max(1, int(math.Round(float64(w)/yf))), maxSide
}

// A cancelled upload should stop consuming CPU even if it is still
// inflating the image. Avoid exposing the underlying reader's fast paths.
type decodeReader struct {
	ctx context.Context
	src *bytes.Reader
}

func (r *decodeReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// orient applies an EXIF orientation, so the stored photo is the right way
// up with no tag to say otherwise.
func orient(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for dy := 0; dy < dh; dy++ {
		for dx := 0; dx < dw; dx++ {
			var sx, sy int
			switch o {
			case 2: // mirrored horizontally
				sx, sy = w-1-dx, dy
			case 3: // rotated 180°
				sx, sy = w-1-dx, h-1-dy
			case 4: // mirrored vertically
				sx, sy = dx, h-1-dy
			case 5: // transposed
				sx, sy = dy, dx
			case 6: // needs 90° clockwise
				sx, sy = dy, h-1-dx
			case 7: // transversed
				sx, sy = w-1-dy, h-1-dx
			case 8: // needs 90° counter-clockwise
				sx, sy = w-1-dy, dx
			}
			si := src.PixOffset(sx, sy)
			di := dst.PixOffset(dx, dy)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}
