package receipts

import (
	"bufio"
	"context"
	"errors"
	"image"
	"io"
	"math"
)

// A baseline JPEG encoder with optimised Huffman tables.
//
// image/jpeg writes the example tables of Annex K, which cost two to three
// times more bits per block than tables built for the image: a flat receipt
// background comes out larger than the phone's own file. sharp wrote
// optimised (mozjpeg) output, and a re-encoded photo is expected to be
// smaller than what was uploaded, so this builds the tables from the image
// (Annex K.2, the procedure libjpeg uses) in two passes over the quantised
// coefficients. YCbCr 4:2:0, quality scaled as libjpeg scales it, no
// metadata of any kind.

// Annex K quantisation tables, in natural (row-major) order.
var baseQuant = [2][64]int{
	{
		16, 11, 10, 16, 24, 40, 51, 61,
		12, 12, 14, 19, 26, 58, 60, 55,
		14, 13, 16, 24, 40, 57, 69, 56,
		14, 17, 22, 29, 51, 87, 80, 62,
		18, 22, 37, 56, 68, 109, 103, 77,
		24, 35, 55, 64, 81, 104, 113, 92,
		49, 64, 78, 87, 103, 121, 120, 101,
		72, 92, 95, 98, 112, 100, 103, 99,
	},
	{
		17, 18, 24, 47, 99, 99, 99, 99,
		18, 21, 26, 66, 99, 99, 99, 99,
		24, 26, 56, 99, 99, 99, 99, 99,
		47, 66, 99, 99, 99, 99, 99, 99,
		99, 99, 99, 99, 99, 99, 99, 99,
		99, 99, 99, 99, 99, 99, 99, 99,
		99, 99, 99, 99, 99, 99, 99, 99,
		99, 99, 99, 99, 99, 99, 99, 99,
	},
}

// zigzag[k] is the natural index of the k-th coefficient in zigzag order.
var zigzag = [64]int{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// dctCos[u][x] = C(u)/2 · cos((2x+1)uπ/16), so that a separable pass in each
// direction gives the 2-D DCT-II of the JPEG standard.
var dctCos = func() (c [8][8]float64) {
	for u := 0; u < 8; u++ {
		cu := 1.0
		if u == 0 {
			cu = 1 / math.Sqrt2
		}
		for x := 0; x < 8; x++ {
			c[u][x] = cu / 2 * math.Cos(float64(2*x+1)*float64(u)*math.Pi/16)
		}
	}
	return c
}()

// scaledQuant is jpeg_set_quality(quality, force_baseline=TRUE).
func scaledQuant(quality int) (q [2][64]int) {
	quality = min(100, max(1, quality))
	scale := 200 - 2*quality
	if quality < 50 {
		scale = 5000 / quality
	}
	for t := 0; t < 2; t++ {
		for i, v := range baseQuant[t] {
			x := (v*scale + 50) / 100
			q[t][i] = min(255, max(1, x))
		}
	}
	return q
}

// fdct quantises one 8×8 block of level-shifted samples into zigzag order.
func fdct(block *[64]float64, quant *[64]int, out []int16) {
	var tmp [64]float64
	for y := 0; y < 8; y++ {
		row := block[y*8 : y*8+8]
		for u := 0; u < 8; u++ {
			var s float64
			for x := 0; x < 8; x++ {
				s += dctCos[u][x] * row[x]
			}
			tmp[y*8+u] = s
		}
	}
	var coef [64]float64
	for u := 0; u < 8; u++ {
		for v := 0; v < 8; v++ {
			var s float64
			for y := 0; y < 8; y++ {
				s += dctCos[v][y] * tmp[y*8+u]
			}
			coef[v*8+u] = s
		}
	}
	for k := 0; k < 64; k++ {
		n := zigzag[k]
		out[k] = int16(math.Round(coef[n] / float64(quant[n])))
	}
}

// planes holds the image as YCbCr samples, padded by edge replication to
// whole 16×16 MCUs, chroma subsampled 2×2.
type planes struct {
	w, h             int // image size
	mcuX, mcuY       int // MCUs across and down
	y                []uint8
	cb, cr           []uint8
	yStride, cStride int
}

func toPlanes(img *image.RGBA) *planes {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	p := &planes{w: w, h: h, mcuX: (w + 15) / 16, mcuY: (h + 15) / 16}
	pw, ph := p.mcuX*16, p.mcuY*16
	p.yStride, p.cStride = pw, pw/2
	p.y = make([]uint8, pw*ph)
	cbFull := make([]uint8, pw*ph)
	crFull := make([]uint8, pw*ph)
	for yy := 0; yy < ph; yy++ {
		sy := min(yy, h-1)
		for xx := 0; xx < pw; xx++ {
			sx := min(xx, w-1)
			i := img.PixOffset(b.Min.X+sx, b.Min.Y+sy)
			r, g, bl := float64(img.Pix[i]), float64(img.Pix[i+1]), float64(img.Pix[i+2])
			o := yy*pw + xx
			p.y[o] = clamp8(0.299*r + 0.587*g + 0.114*bl)
			cbFull[o] = clamp8(-0.168736*r - 0.331264*g + 0.5*bl + 128)
			crFull[o] = clamp8(0.5*r - 0.418688*g - 0.081312*bl + 128)
		}
	}
	cw, ch := pw/2, ph/2
	p.cb = make([]uint8, cw*ch)
	p.cr = make([]uint8, cw*ch)
	for yy := 0; yy < ch; yy++ {
		for xx := 0; xx < cw; xx++ {
			a := 2*yy*pw + 2*xx
			// libjpeg's h2v2 downsampling: the average with an alternating
			// bias of 1 and 2, so rounding does not drift one way.
			bias := 1 + xx&1
			p.cb[yy*cw+xx] = uint8((int(cbFull[a]) + int(cbFull[a+1]) + int(cbFull[a+pw]) + int(cbFull[a+pw+1]) + bias) >> 2)
			p.cr[yy*cw+xx] = uint8((int(crFull[a]) + int(crFull[a+1]) + int(crFull[a+pw]) + int(crFull[a+pw+1]) + bias) >> 2)
		}
	}
	return p
}

func clamp8(v float64) uint8 {
	v = math.Round(v)
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// huffTable is a table as written in DHT (bits, values) and its codes.
type huffTable struct {
	bits   [17]int // bits[i]: number of codes of length i
	values []byte
	code   [256]uint16
	size   [256]uint8
}

// optimalTable is jpeg_gen_optimal_table (Annex K.2): code lengths from the
// symbol frequencies, limited to 16 bits, with no code of all ones.
func optimalTable(freq *[257]int64) *huffTable {
	var f [257]int64
	copy(f[:], freq[:])
	f[256] = 1 // reserved: guarantees no symbol gets the all-ones code
	var codesize [257]int
	var others [257]int
	for i := range others {
		others[i] = -1
	}
	for {
		// The least and second least frequent; ties go to the larger value.
		c1, c2 := -1, -1
		var v1, v2 int64 = math.MaxInt64, math.MaxInt64
		for i := 0; i <= 256; i++ {
			if f[i] != 0 && f[i] <= v1 {
				v1, c1 = f[i], i
			}
		}
		for i := 0; i <= 256; i++ {
			if f[i] != 0 && f[i] <= v2 && i != c1 {
				v2, c2 = f[i], i
			}
		}
		if c2 < 0 {
			break
		}
		f[c1] += f[c2]
		f[c2] = 0
		codesize[c1]++
		for others[c1] >= 0 {
			c1 = others[c1]
			codesize[c1]++
		}
		others[c1] = c2
		codesize[c2]++
		for others[c2] >= 0 {
			c2 = others[c2]
			codesize[c2]++
		}
	}
	bits := make([]int, 258)
	for i := 0; i <= 256; i++ {
		if codesize[i] > 0 {
			bits[codesize[i]]++
		}
	}
	// Limit the lengths to 16 bits (Annex K.3 / libjpeg).
	for i := len(bits) - 1; i > 16; i-- {
		for bits[i] > 0 {
			j := i - 2
			for bits[j] == 0 {
				j--
			}
			bits[i] -= 2
			bits[i-1]++
			bits[j+1] += 2
			bits[j]--
		}
	}
	// Take the reserved code point back off the longest length.
	i := 16
	for bits[i] == 0 {
		i--
	}
	bits[i]--

	t := &huffTable{}
	copy(t.bits[:], bits[:17])
	for length := 1; length <= len(codesize); length++ {
		for sym := 0; sym < 256; sym++ {
			if codesize[sym] == length {
				t.values = append(t.values, byte(sym))
			}
		}
	}
	// Canonical codes (Annex C) in the order of values, lengths per bits.
	code, k := uint16(0), 0
	for length := 1; length <= 16; length++ {
		for n := 0; n < t.bits[length]; n++ {
			sym := t.values[k]
			t.code[sym] = code
			t.size[sym] = uint8(length)
			code++
			k++
		}
		code <<= 1
	}
	return t
}

// bitLength is the magnitude category of v (SSSS).
func bitLength(v int) int {
	if v < 0 {
		v = -v
	}
	n := 0
	for v > 0 {
		n++
		v >>= 1
	}
	return n
}

// encodeJPEG writes img as a baseline JPEG at quality.
func encodeJPEG(ctx context.Context, w io.Writer, img *image.RGBA, quality int) error {
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 65535 || b.Dy() > 65535 {
		return errors.New("jpeg: image size out of range")
	}
	quant := scaledQuant(quality)
	p := toPlanes(img)

	// Pass 1: quantised coefficients of every block in scan order (four Y,
	// one Cb, one Cr per MCU), and the symbol frequencies.
	nBlocks := p.mcuX * p.mcuY * 6
	coefs := make([]int16, nBlocks*64)
	var dcFreq, acFreq [2][257]int64
	var block [64]float64
	pred := [3]int{}
	bi := 0
	for my := 0; my < p.mcuY; my++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		for mx := 0; mx < p.mcuX; mx++ {
			for c := 0; c < 6; c++ {
				comp, table := 0, 0
				switch {
				case c < 4:
					x0, y0 := mx*16+(c&1)*8, my*16+(c>>1)*8
					fill(&block, p.y, p.yStride, x0, y0)
				case c == 4:
					comp, table = 1, 1
					fill(&block, p.cb, p.cStride, mx*8, my*8)
				default:
					comp, table = 2, 1
					fill(&block, p.cr, p.cStride, mx*8, my*8)
				}
				out := coefs[bi*64 : bi*64+64]
				fdct(&block, &quant[table], out)
				dc := int(out[0])
				dcFreq[table][bitLength(dc-pred[comp])]++
				pred[comp] = dc
				run := 0
				for k := 1; k < 64; k++ {
					v := int(out[k])
					if v == 0 {
						run++
						continue
					}
					for run > 15 {
						acFreq[table][0xF0]++
						run -= 16
					}
					acFreq[table][run<<4|bitLength(v)]++
					run = 0
				}
				if run > 0 {
					acFreq[table][0x00]++
				}
				bi++
			}
		}
	}
	dcTab := [2]*huffTable{optimalTable(&dcFreq[0]), optimalTable(&dcFreq[1])}
	acTab := [2]*huffTable{optimalTable(&acFreq[0]), optimalTable(&acFreq[1])}

	bw := bufio.NewWriterSize(w, 64<<10)
	writeHeaders(bw, b.Dx(), b.Dy(), &quant, dcTab, acTab)

	// Pass 2: the entropy-coded scan.
	e := &bitWriter{w: bw}
	pred = [3]int{}
	for i := 0; i < nBlocks; i++ {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		c := i % 6
		comp, table := 0, 0
		if c == 4 {
			comp, table = 1, 1
		} else if c == 5 {
			comp, table = 2, 1
		}
		out := coefs[i*64 : i*64+64]
		dc := int(out[0])
		diff := dc - pred[comp]
		pred[comp] = dc
		n := bitLength(diff)
		e.emit(uint32(dcTab[table].code[n]), int(dcTab[table].size[n]))
		if n > 0 {
			e.emit(magnitude(diff, n), n)
		}
		run := 0
		ac := acTab[table]
		for k := 1; k < 64; k++ {
			v := int(out[k])
			if v == 0 {
				run++
				continue
			}
			for run > 15 {
				e.emit(uint32(ac.code[0xF0]), int(ac.size[0xF0]))
				run -= 16
			}
			s := bitLength(v)
			sym := run<<4 | s
			e.emit(uint32(ac.code[sym]), int(ac.size[sym]))
			e.emit(magnitude(v, s), s)
			run = 0
		}
		if run > 0 {
			e.emit(uint32(ac.code[0]), int(ac.size[0]))
		}
	}
	e.flush()
	bw.Write([]byte{0xFF, 0xD9})
	if e.err != nil {
		return e.err
	}
	return bw.Flush()
}

// magnitude is the additional bits of a value of category n (one's
// complement for negatives).
func magnitude(v, n int) uint32 {
	if v < 0 {
		v += 1<<n - 1
	}
	return uint32(v)
}

// fill copies one 8×8 block of a plane, level-shifted by 128.
func fill(block *[64]float64, plane []uint8, stride, x0, y0 int) {
	for y := 0; y < 8; y++ {
		row := plane[(y0+y)*stride+x0:]
		for x := 0; x < 8; x++ {
			block[y*8+x] = float64(row[x]) - 128
		}
	}
}

func writeHeaders(w *bufio.Writer, width, height int, quant *[2][64]int, dc, ac [2]*huffTable) {
	w.Write([]byte{0xFF, 0xD8}) // SOI

	// DQT: both tables, 8-bit precision, zigzag order.
	w.Write([]byte{0xFF, 0xDB, 0, 2 + 2*65})
	for t := 0; t < 2; t++ {
		w.WriteByte(byte(t))
		for k := 0; k < 64; k++ {
			w.WriteByte(byte(quant[t][zigzag[k]]))
		}
	}

	// SOF0: baseline, 3 components, Y 2×2, Cb and Cr 1×1.
	w.Write([]byte{0xFF, 0xC0, 0, 17, 8,
		byte(height >> 8), byte(height), byte(width >> 8), byte(width), 3,
		1, 0x22, 0,
		2, 0x11, 1,
		3, 0x11, 1,
	})

	// DHT: the four optimised tables.
	length := 2
	tables := []struct {
		class, id byte
		t         *huffTable
	}{{0, 0, dc[0]}, {1, 0, ac[0]}, {0, 1, dc[1]}, {1, 1, ac[1]}}
	for _, x := range tables {
		length += 17 + len(x.t.values)
	}
	w.Write([]byte{0xFF, 0xC4, byte(length >> 8), byte(length)})
	for _, x := range tables {
		w.WriteByte(x.class<<4 | x.id)
		for i := 1; i <= 16; i++ {
			w.WriteByte(byte(x.t.bits[i]))
		}
		w.Write(x.t.values)
	}

	// SOS: all three components, full spectrum.
	w.Write([]byte{0xFF, 0xDA, 0, 12, 3, 1, 0x00, 2, 0x11, 3, 0x11, 0, 63, 0})
}

// bitWriter packs bits MSB first, stuffing a zero after every 0xFF.
type bitWriter struct {
	w     *bufio.Writer
	acc   uint32
	nbits int
	err   error
}

func (b *bitWriter) emit(bits uint32, n int) {
	if n == 0 {
		return
	}
	b.acc = b.acc<<n | bits&(1<<n-1)
	b.nbits += n
	for b.nbits >= 8 {
		c := byte(b.acc >> (b.nbits - 8))
		if err := b.w.WriteByte(c); err != nil && b.err == nil {
			b.err = err
		}
		if c == 0xFF {
			_ = b.w.WriteByte(0)
		}
		b.nbits -= 8
	}
	b.acc &= 1<<b.nbits - 1
}

// flush pads the last byte with ones.
func (b *bitWriter) flush() {
	if b.nbits > 0 {
		b.emit(1<<(8-b.nbits)-1, 8-b.nbits)
	}
}
