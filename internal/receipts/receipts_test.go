package receipts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/tiff"
)

// redCorner is 64×32, blue, with a red 16×16 square at the top left: where
// the square ends up says how the image was turned.
func redCorner() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			c := color.RGBA{0, 0, 255, 255}
			if x < 16 && y < 16 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// exifTIFF is a little-endian TIFF structure with an Orientation tag and,
// optionally, an Artist string (a stand-in for GPS coordinates).
func exifTIFF(o uint16, artist string) []byte {
	var b bytes.Buffer
	b.WriteString("II*\x00")
	binary.Write(&b, binary.LittleEndian, uint32(8))
	entries := uint16(1)
	if artist != "" {
		entries = 2
	}
	binary.Write(&b, binary.LittleEndian, entries)
	binary.Write(&b, binary.LittleEndian, []uint16{0x0112, 3})
	binary.Write(&b, binary.LittleEndian, uint32(1))
	binary.Write(&b, binary.LittleEndian, []uint16{o, 0})
	if artist != "" {
		off := uint32(8 + 2 + 12*2 + 4)
		binary.Write(&b, binary.LittleEndian, []uint16{0x013B, 2})
		binary.Write(&b, binary.LittleEndian, uint32(len(artist)+1))
		binary.Write(&b, binary.LittleEndian, off)
	}
	binary.Write(&b, binary.LittleEndian, uint32(0))
	if artist != "" {
		b.WriteString(artist + "\x00")
	}
	return b.Bytes()
}

// withEXIF inserts an APP1 Exif segment right after the SOI of a JPEG.
func withEXIF(jpg, tiffData []byte) []byte {
	seg := append([]byte("Exif\x00\x00"), tiffData...)
	app1 := []byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}
	out := append([]byte{}, jpg[:2]...)
	out = append(out, app1...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func encodeJPEGStd(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// corner finds the centre of the red square in a decoded result.
func corner(t *testing.T, out []byte) (w, h, cx, cy int) {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("output is not a JPEG: %v", err)
	}
	b := img.Bounds()
	var sx, sy, n int
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, _, bl, _ := img.At(x, y).RGBA()
			if r>>8 > 200 && bl>>8 < 60 {
				sx, sy, n = sx+x, sy+y, n+1
			}
		}
	}
	if n == 0 {
		t.Fatal("no red square in the output")
	}
	return b.Dx(), b.Dy(), (2*sx + n) / (2 * n), (2*sy + n) / (2 * n)
}

// What sharp's rotate() made of the same image with each orientation
// (printed by sharp 0.34 on this fixture).
var sharpTurns = map[int][4]int{
	1: {64, 32, 7, 7}, 2: {64, 32, 56, 7}, 3: {64, 32, 56, 24}, 4: {64, 32, 7, 24},
	5: {32, 64, 7, 7}, 6: {32, 64, 24, 7}, 7: {32, 64, 24, 56}, 8: {32, 64, 7, 56},
}

func near(a, b int) bool { return a-b <= 1 && b-a <= 1 }

func TestEveryOrientationLikeSharp(t *testing.T) {
	s := New(Options{Dir: t.TempDir()})
	base := encodeJPEGStd(t, redCorner())
	for o, want := range sharpTurns {
		out, err := s.process(context.Background(), withEXIF(base, exifTIFF(uint16(o), "")))
		if err != nil {
			t.Fatal(err)
		}
		w, h, cx, cy := corner(t, out)
		if w != want[0] || h != want[1] || !near(cx, want[2]) || !near(cy, want[3]) {
			t.Errorf("orientation %d: %dx%d square at (%d,%d), sharp %v", o, w, h, cx, cy, want)
		}
	}
}

func TestMetadataIsStripped(t *testing.T) {
	s := New(Options{Dir: t.TempDir()})
	marker := "TABUP-EXIF-LEAK-MARKER"
	in := withEXIF(encodeJPEGStd(t, redCorner()), exifTIFF(1, marker))
	out, err := s.process(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(marker)) || bytes.Contains(out, []byte("Exif")) {
		t.Error("EXIF survived")
	}
	// A flat page re-encodes smaller than the camera's file, as the suite
	// checks (sharp's fixture: 900×1200 white with EXIF, 7438 bytes).
	white := image.NewRGBA(image.Rect(0, 0, 900, 1200))
	for i := range white.Pix {
		white.Pix[i] = 255
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, white, nil)
	out, err = s.process(context.Background(), b.Bytes())
	if err != nil || len(out) >= 7000 {
		t.Errorf("white page: %d bytes, %v", len(out), err)
	}
}

func TestFitsInsideTheBoxWithoutEnlarging(t *testing.T) {
	cases := map[[2]int][2]int{
		{4000, 3000}: {1600, 1200}, {3000, 4000}: {1200, 1600}, {1000, 800}: {1000, 800},
		{1600, 1600}: {1600, 1600}, {1601, 10}: {1600, 10}, {5000, 5000}: {1600, 1600},
		{1700, 1}: {1600, 1}, {4032, 3024}: {1600, 1200}, {3264, 2448}: {1600, 1200},
	}
	for in, want := range cases {
		if w, h := fitSize(in[0], in[1]); w != want[0] || h != want[1] {
			t.Errorf("%v → %dx%d, want %v", in, w, h, want)
		}
	}
	s := New(Options{Dir: t.TempDir()})
	big := image.NewRGBA(image.Rect(0, 0, 2400, 1800))
	out, err := s.process(context.Background(), encodeJPEGStd(t, big))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 1600 || cfg.Height != 1200 {
		t.Fatalf("2400×1800 → %+v %v", cfg, err)
	}
}

func pngWithEXIF(t *testing.T, img image.Image, exif []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	raw := b.Bytes()
	// Insert eXIf right after IHDR (8 signature + 25 IHDR).
	var chunk bytes.Buffer
	binary.Write(&chunk, binary.BigEndian, uint32(len(exif)))
	chunk.WriteString("eXIf")
	chunk.Write(exif)
	binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(append([]byte("eXIf"), exif...)))
	out := append([]byte{}, raw[:33]...)
	out = append(out, chunk.Bytes()...)
	return append(out, raw[33:]...)
}

func TestFormats(t *testing.T) {
	s := New(Options{Dir: t.TempDir()})
	src := redCorner()
	var gifBuf, tiffBuf, plain bytes.Buffer
	_ = png.Encode(&plain, src)
	_ = gif.Encode(&gifBuf, src, nil)
	_ = tiff.Encode(&tiffBuf, src, nil)
	webpO6, _ := os.ReadFile("testdata/red-corner-o6.webp")
	webpLossless, _ := os.ReadFile("testdata/red-corner-lossless.webp")
	upright := sharpTurns[1]
	turned := sharpTurns[6]
	cases := map[string]struct {
		in   []byte
		want [4]int
	}{
		"png":           {plain.Bytes(), upright},
		"png eXIf 6":    {pngWithEXIF(t, src, exifTIFF(6, "")), turned},
		"gif":           {gifBuf.Bytes(), upright},
		"tiff":          {tiffBuf.Bytes(), upright},
		"webp lossy 6":  {webpO6, turned},
		"webp lossless": {webpLossless, upright},
	}
	for name, c := range cases {
		out, err := s.process(context.Background(), c.in)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		w, h, cx, cy := corner(t, out)
		if w != c.want[0] || h != c.want[1] || !near(cx, c.want[2]) || !near(cy, c.want[3]) {
			t.Errorf("%s: %dx%d square at (%d,%d), want %v", name, w, h, cx, cy, c.want)
		}
	}
}

func TestWhatIsNotAPhotoIsRefused(t *testing.T) {
	s := New(Options{Dir: t.TempDir()})
	avif, _ := os.ReadFile("testdata/red-corner.avif")
	// A PNG header claiming 30000×30000: refused before decoding a byte.
	var huge bytes.Buffer
	_ = png.Encode(&huge, image.NewGray(image.Rect(0, 0, 1, 1)))
	bomb := append([]byte{}, huge.Bytes()...)
	binary.BigEndian.PutUint32(bomb[16:], 30000)
	binary.BigEndian.PutUint32(bomb[20:], 30000)
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29]))
	for name, in := range map[string][]byte{
		"html":        []byte("<script>alert(1)</script>"),
		"empty":       {},
		"svg":         []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`),
		"avif":        avif,
		"bomb":        bomb,
		"half a jpeg": encodeJPEGStd(t, redCorner())[:300],
	} {
		if _, err := s.Save(context.Background(), "0123456789abcdef", in); !errors.Is(err, ErrNotAnImage) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStoredWhereNodeStoredThem(t *testing.T) {
	dir := t.TempDir()
	s := New(Options{Dir: dir})
	trip := "0123456789abcdef0123456789abcdef"
	stored, err := s.Save(context.Background(), trip, encodeJPEGStd(t, redCorner()))
	if err != nil {
		t.Fatal(err)
	}
	if !filenamePattern.MatchString(stored.Filename) || len(stored.Filename) != 36 || !strings.HasSuffix(stored.Filename, ".jpg") {
		t.Fatalf("filename %q", stored.Filename)
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, trip, stored.Filename))
	if err != nil || !bytes.Equal(onDisk, stored.Sanitised) {
		t.Fatalf("on disk: %v", err)
	}
	if got, _ := s.Read(trip, stored.Filename); !bytes.Equal(got, onDisk) {
		t.Error("read back differs")
	}
	if got, _ := s.Read(trip, strings.ToUpper(stored.Filename[:32])+".jpg"); got != nil {
		t.Error("uppercase hex is not a receipt name")
	}
	for _, crafted := range []string{"../../../etc/passwd", "..%2f..%2fsecret.jpg", "not-a-filename", "../" + stored.Filename} {
		if got, _ := s.Read(trip, crafted); got != nil {
			t.Errorf("%q read something", crafted)
		}
	}
	if got, _ := s.Read("../"+trip, stored.Filename); got != nil {
		t.Error("crafted trip id")
	}
	_ = s.Delete(context.Background(), trip, stored.Filename)
	if _, err := os.Stat(filepath.Join(dir, trip, stored.Filename)); !os.IsNotExist(err) {
		t.Error("not deleted")
	}
	if err := s.Delete(context.Background(), trip, stored.Filename); err != nil {
		t.Error("deleting twice is not an error")
	}
}

func TestConcurrentDecodesShareTheBudget(t *testing.T) {
	s := New(Options{Dir: t.TempDir()})
	in := encodeJPEGStd(t, image.NewRGBA(image.Rect(0, 0, 2000, 1500)))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.process(context.Background(), in); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if s.budget.inUse != 0 {
		t.Errorf("budget leaked: %d", s.budget.inUse)
	}
	// Waiting for budget gives up with the request.
	s.budget.inUse = decodeBudget
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.process(ctx, in); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waited past the request: %v", err)
	}
}

// ─── Reading with a model ───────────────────────────────────────────

type fakeOllama struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls int
	image []byte
	body  map[string]any
	reply string
	code  int
	delay time.Duration
}

func newOllama(t *testing.T) *fakeOllama {
	f := &fakeOllama{code: 200}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls++
		_ = json.Unmarshal(raw, &f.body)
		if imgs, ok := f.body["images"].([]any); ok && len(imgs) > 0 {
			f.image, _ = base64.StdEncoding.DecodeString(imgs[0].(string))
		}
		reply, code, delay := f.reply, f.code, f.delay
		f.mu.Unlock()
		time.Sleep(delay)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type logged struct {
	mu   sync.Mutex
	msgs []string
}

func (l *logged) record(_ context.Context, ctx string, failure any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs = append(l.msgs, ctx+": "+failure.(error).Error())
}

func reply(fields map[string]any) string {
	inner, _ := json.Marshal(fields)
	outer, _ := json.Marshal(map[string]string{"response": string(inner)})
	return string(outer)
}

func asJSON(r *Reading) string {
	if r == nil {
		return "null"
	}
	b, _ := json.Marshal(r)
	return string(b)
}

func TestReadingWhatTheModelSays(t *testing.T) {
	f := newOllama(t)
	log := &logged{}
	s := New(Options{Dir: t.TempDir(), OllamaURL: f.srv.URL, OCRModel: "modelo-de-pruebas", OCRTimeout: time.Second, LogError: log.record})
	ctx := context.Background()
	img := []byte("the sanitised copy")

	f.reply = reply(map[string]any{"merchant": "Bar Pepe", "total": 12.5, "currency": "eur", "category": " Food ", "date": "2026-02-30"})
	got := asJSON(s.ReadFields(ctx, img))
	if got != `{"merchant":"Bar Pepe","total":12.5,"currency":"EUR","date":"2026-02-30","category":"food"}` {
		t.Errorf("plain reading: %s", got)
	}
	if !bytes.Equal(f.image, img) || f.body["model"] != "modelo-de-pruebas" || f.body["stream"] != false ||
		f.body["prompt"] != prompt || f.body["options"].(map[string]any)["temperature"] != 0.0 {
		t.Errorf("request: %v", f.body)
	}

	cases := []struct{ reply, want string }{
		{reply(map[string]any{"merchant": strings.Repeat("x", 500), "total": 1e12, "currency": "XYZ", "date": "1899-01-01", "category": "'; DROP TABLE expenses; --"}),
			`{"merchant":"` + strings.Repeat("x", 100) + `"}`},
		{`{"response":"Sure! Here is the receipt:\n` + "```json" + `\n{\"total\": 9.99}\n` + "```" + `"}`, `{"total":9.99}`},
		{`{"response":"` + "```JSON" + `\n{\"total\": \"12,50 €\"}\n` + "```" + `"}`, `{"total":12}`},
		{`{"response":"{\"total\": \"€12\", \"currency\": [\"usd\"], \"date\": \"2026-13-01\"}"}`, `{"currency":"USD"}`},
		{`{"response":"{\"total\": 1e400, \"date\": \" 2026-01-31 \"}"}`, `{"date":"2026-01-31"}`},
		{`{"response":"{\"total\": 0.005}"}`, `{"total":0.01}`},
		{`{"response":"I could not read that, sorry."}`, `null`},
		{`{"response":"} nothing {"}`, `null`},
	}
	for _, c := range cases {
		f.reply = c.reply
		if got := asJSON(s.ReadFields(ctx, img)); got != c.want {
			t.Errorf("%s\n  → %s, want %s", c.reply, got, c.want)
		}
	}
	if len(log.msgs) != 0 {
		t.Errorf("logged: %v", log.msgs)
	}

	// Failures: null, and each recorded under "receipt OCR".
	failures := []struct {
		reply string
		code  int
		msg   string
	}{
		{`{"error":"model not found"}`, 200, "receipt OCR: model not found"},
		{`{"done":true}`, 200, "receipt OCR: Model returned no text"},
		{`{"error":null,"response":5}`, 200, "receipt OCR: Model returned no text"},
		{`null`, 200, "receipt OCR: Cannot read properties of null (reading 'error')"},
		{`oops`, 500, "receipt OCR: Ollama replied 500 for model modelo-de-pruebas"},
		{`{"response":"{\"total\": 5,}"}`, 200, ""},
	}
	for _, c := range failures {
		log.msgs = nil
		f.reply, f.code = c.reply, c.code
		if got := s.ReadFields(ctx, img); got != nil {
			t.Errorf("%s: %s", c.reply, asJSON(got))
		}
		if len(log.msgs) != 1 || (c.msg != "" && log.msgs[0] != c.msg) {
			t.Errorf("%s logged %v", c.reply, log.msgs)
		}
	}

	log.msgs = nil
	f.code, f.reply, f.delay = 200, reply(map[string]any{"total": 1}), 300*time.Millisecond
	slow := New(Options{Dir: t.TempDir(), OllamaURL: f.srv.URL, OCRModel: "m", OCRTimeout: 20 * time.Millisecond, LogError: log.record})
	if got := slow.ReadFields(ctx, img); got != nil || len(log.msgs) != 1 ||
		log.msgs[0] != "receipt OCR: The operation was aborted due to timeout" {
		t.Errorf("timeout: %s %v", asJSON(got), log.msgs)
	}
}

func TestReadingIsOffWithoutAModel(t *testing.T) {
	f := newOllama(t)
	s := New(Options{Dir: t.TempDir(), OllamaURL: f.srv.URL})
	if got := s.ReadFields(context.Background(), []byte("x")); got != nil || f.calls != 0 {
		t.Errorf("off: %v, %d calls", got, f.calls)
	}
	for model, mode := range map[string]string{"": "off", "llava": "local", "qwen3.5:397b-cloud": "cloud", "x:cloud": "cloud", "cloud": "cloud", "mycloud": "local"} {
		if got := New(Options{OCRModel: model}).Mode(); got != mode {
			t.Errorf("%q: %s, want %s", model, got, mode)
		}
	}
}
