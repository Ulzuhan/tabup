package receipts

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	xdraw "golang.org/x/image/draw"
)

// Use the original implementation as a pixel oracle on modest fixtures. The
// odd sizes exercise rounding at the edges, including the first recycled row.
func TestStreamingResizeMatchesCatmullRom(t *testing.T) {
	b := image.Rect(5, 7, 2212, 76)
	rgb := image.NewRGBA(b)
	nrgb := image.NewNRGBA(b)
	deep := image.NewNRGBA64(b)
	gray := image.NewGray(b)
	palette := image.NewPaletted(b, color.Palette{color.Black, color.White, color.Transparent})
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := color.NRGBA{R: byte(x*81 + y), G: byte(x + y*53), B: byte(x * y), A: byte(x + 2*y)}
			rgb.Set(x, y, p)
			nrgb.SetNRGBA(x, y, p)
			deep.SetNRGBA64(x, y, color.NRGBA64{R: uint16(x * y), G: uint16(x * 60), B: 42000, A: uint16(x * 110)})
			gray.SetGray(x, y, color.Gray{Y: byte(x*21 + y)})
			palette.SetColorIndex(x, y, uint8((x+y)%3))
		}
	}
	photo, err := jpeg.Decode(bytes.NewReader(encodeJPEGStd(t, rgb)))
	if err != nil {
		t.Fatal(err)
	}
	portrait := image.NewNRGBA(image.Rect(0, 0, 107, 6307))
	for i := range portrait.Pix {
		portrait.Pix[i] = byte(i*73 + i/71)
	}
	for name, src := range map[string]image.Image{
		"rgba": rgb, "transparent": nrgb, "16-bit": deep, "gray": gray,
		"indexed": palette, "jpeg": photo, "portrait": portrait,
		"oneRow": gray.SubImage(image.Rect(9, 8, 1754, 9)),
	} {
		t.Run(name, func(t *testing.T) {
			b := src.Bounds()
			w, h := fitSize(b.Dx(), b.Dy())
			want := image.NewRGBA(image.Rect(0, 0, w, h))
			xdraw.CatmullRom.Scale(want, want.Bounds(), src, b, xdraw.Src, nil)
			got, err := fit(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if got.Bounds() != want.Bounds() {
				t.Fatal(got.Bounds())
			}
			for i, c := range got.Pix {
				if c != want.Pix[i] {
					t.Fatalf("byte %d: %d, want %d", i, c, want.Pix[i])
				}
			}
		})
	}
}

func TestWorkingSetIncludesResizeAndJPEG(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		m    color.Model
		min  int64
	}{
		{8000, 6000, color.NRGBAModel, 192000000},
		{6000, 8000, color.YCbCrModel, 144000000},
		{4000, 3000, color.YCbCrModel, 36000000},
	} {
		n, err := cost(image.Config{Width: tc.w, Height: tc.h, ColorModel: tc.m}, "png", nil)
		if err != nil || n <= tc.min+1600*1200*4 || n > decodeBudget {
			t.Fatalf("cost=%d err=%v", n, err)
		}
	}
	for _, dims := range [][2]int{{1, 1 << 26}, {1 << 27, 1}, {1 << 30, 1 << 30}, {0, 500}, {7000, 10000}} {
		_, err := cost(image.Config{Width: dims[0], Height: dims[1], ColorModel: color.NRGBAModel}, "png", nil)
		if !errors.Is(err, ErrNotAnImage) {
			t.Errorf("accepted %v", dims)
		}
	}
}

type cancelImage struct {
	image.Image
	cancel context.CancelFunc
}

func (c cancelImage) At(x, y int) color.Color { c.cancel(); return c.Image.At(x, y) }

func TestInterruptedPhotoFreesTheSlotAndPublishesNothing(t *testing.T) {
	root := t.TempDir()
	store := New(Options{Dir: root})
	raw := encodeJPEGStd(t, redCorner())
	trip := "0123456789"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := fit(ctx, cancelImage{image.NewRGBA(image.Rect(0, 0, 41, 3000)), cancel})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := store.budget.acquire(ctx, 1); !errors.Is(err, context.Canceled) || store.budget.inUse != 0 {
		t.Fatal("cancelled waiter took memory")
	}
	if _, err = store.Save(ctx, trip, raw); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	p, err := store.Prepare(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, trip, p); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = store.Commit(context.Background(), trip, &Prepared{}); !errors.Is(err, ErrNotAnImage) {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, trip)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected files")
	}
	ok, err := store.Commit(context.Background(), trip, p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Read(trip, ok.Filename)
	if err != nil || !bytes.Equal(got, ok.Sanitised) {
		t.Fatal("retry failed")
	}
	entries, err := os.ReadDir(filepath.Join(root, trip))
	if err != nil || len(entries) != 1 || entries[0].Name() != ok.Filename {
		t.Fatal("partial file left behind")
	}
}

func TestLargeWaiterKeepsItsPlaceAndCancellationWakesNext(t *testing.T) {
	b := newBudget()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := b.acquire(ctx, 1); err != nil {
		t.Fatal(err)
	}
	defer b.release(1)
	queued := func(n int) {
		t.Helper()
		for {
			b.mu.Lock()
			waiting := b.waiters.Len()
			b.mu.Unlock()
			if waiting == n {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("expected %d waiters, saw %d", n, waiting)
			case <-time.After(time.Millisecond):
			}
		}
	}
	first, cancel := context.WithCancel(ctx)
	defer cancel()
	large, small := make(chan error, 1), make(chan error, 1)
	go func() { large <- b.acquire(first, decodeBudget) }()
	queued(1)
	go func() { small <- b.acquire(ctx, 1) }()
	queued(2)
	cancel()
	if err := <-large; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := <-small; err != nil {
		t.Fatal(err)
	}
	b.release(1)
	queued(0)
}

func TestProgressiveJPEGMemory(t *testing.T) {
	cfg := image.Config{Width: 8000, Height: 6000, ColorModel: color.YCbCrModel}
	base, err := cost(cfg, "jpeg", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A SOF2 marker inside an APP payload is not a progressive frame.
	app := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 6, 0xff, 0xc2, 0, 2}
	if n, err := cost(cfg, "jpeg", app); err != nil || n != base {
		t.Fatal(n, err)
	}
	for sample, extra := range map[byte]int64{0x22: 288000000, 0x11: 576000000} {
		raw := append(bytes.Clone(app), 0xff, 0xc2, 0, 17, 8, 23, 112, 31, 64, 3, 1, sample, 0, 2, 17, 1, 3, 17, 1, 0xff, 0xda, 0, 2)
		n, err := cost(cfg, "jpeg", raw)
		if err != nil || n != base+extra || n <= decodeBudget {
			t.Errorf("sample %x cost %d, base %d: %v", sample, n, base, err)
		}
	}
	// One extra pixel in each direction needs another row and column of MCUs.
	n, ok := progressiveBytes(17, 17, []byte{8, 0, 17, 0, 17, 3, 1, 34, 0, 2, 17, 1, 3, 17, 1})
	if !ok || n != 4*6*64*4 {
		t.Fatal(n, ok)
	}
	large := image.Config{Width: 9000, Height: 7000, ColorModel: color.YCbCrModel}
	high := []byte{0xff, 0xd8, 0xff, 0xc2, 0, 17, 8, 27, 88, 35, 40, 3, 1, 17, 0, 2, 17, 1, 3, 17, 1}
	if _, err := cost(large, "jpeg", high); !errors.Is(err, ErrNotAnImage) {
		t.Fatal("oversize progressive frame accepted")
	}
	if _, ok := progressiveBytes(1, 1, []byte{8, 0, 1, 0, 1, 3, 1, 17, 0}); ok {
		t.Fatal("truncated frame")
	}
}
