package receipts

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // first frame only, as sharp
	_ "image/jpeg"
	_ "image/png"
	"math"
	"sync"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	// maxSide is the 1600×1600 box a photo is fitted inside: small print
	// stays legible for the model and a photo stays a few hundred KB.
	maxSide = 1600
	// jpegQuality is sharp's `.jpeg({ quality: 82 })`.
	jpegQuality = 82
	// decodeBudget bounds the memory all concurrent decodes may hold, by
	// estimate: decoding is what costs (a 48 MP photo is some 70 MiB as
	// YCbCr, nearly 200 MiB as RGBA). An image whose estimate alone is over
	// the budget is refused rather than allowed to take the machine down;
	// sharp's ceiling was 268 megapixels, which no 12 MiB receipt reaches
	// honestly.
	decodeBudget = 256 << 20
)

// ErrNotAnImage is what sharp failing to decode meant: not an image (or one
// too large to decode), whatever the request claimed.
var ErrNotAnImage = errors.New("not an image")

// budget is a weighted semaphore over decodeBudget.
type budget struct {
	mu    sync.Mutex
	cond  *sync.Cond
	inUse int64
}

func newBudget() *budget {
	b := &budget{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *budget) acquire(ctx context.Context, n int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	stop := context.AfterFunc(ctx, func() {
		b.mu.Lock()
		b.cond.Broadcast()
		b.mu.Unlock()
	})
	defer stop()
	for b.inUse+n > decodeBudget {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.cond.Wait()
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

// process is what storeReceipt asked of sharp: decode, turn upright by EXIF,
// fit inside 1600×1600 without enlarging, and write a JPEG at quality 82
// with no metadata at all (a phone photo's EXIF carries where it was taken).
func (s *Store) process(ctx context.Context, input []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, ErrNotAnImage
	}
	estimate := float64(cfg.Width) * float64(cfg.Height) * bytesPerPixel(cfg.ColorModel)
	if estimate > decodeBudget {
		return nil, ErrNotAnImage
	}
	weight := int64(estimate)
	if err := s.budget.acquire(ctx, weight); err != nil {
		return nil, err
	}
	defer s.budget.release(weight)

	src, _, err := image.Decode(bytes.NewReader(input))
	if err != nil {
		return nil, ErrNotAnImage
	}
	upright := orient(fit(src), orientation(format, input))
	var out bytes.Buffer
	if err := encodeJPEG(&out, upright, jpegQuality); err != nil {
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

// fit returns the image as RGBA at its fitted size (Catmull-Rom when it
// shrinks).
func fit(src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := fitSize(b.Dx(), b.Dy())
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
		return dst
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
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
