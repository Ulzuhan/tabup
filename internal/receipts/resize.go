package receipts

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
)

// We only need to shrink onto an empty RGBA image. The general purpose
// CatmullRom.Scale keeps a float64 RGBA intermediate as tall as the input
// (293 MiB for an 8000 x 6000 photo). Use the same kernel, in the same order,
// but recycle each horizontal row once it leaves the vertical filter.
type pixel [4]float64

type taps struct {
	first   int
	weights []float64
	norm    float64
}

// Each destination pixel samples the neighbourhood of its centre. When a
// footprint crosses the edge, normalise over just the available pixels.
func filters(src, dst int) ([]taps, int) {
	k := xdraw.CatmullRom
	step := float64(src) / float64(dst)
	radius := k.Support * step
	inv := 1 / step
	rows := make([]taps, dst)
	widest := 0
	for i := range rows {
		center := float64((float64(i)+0.5)*step) - 0.5
		left := max(0, int(math.Floor(center-radius)))
		right := min(src, int(math.Ceil(center+radius)))
		w := make([]float64, right-left)
		sum := 0.0
		for j := range w {
			x := math.Abs((float64(left+j) - center) * inv)
			if x < k.Support {
				w[j] = k.At(x)
				sum += w[j]
			}
		}
		rows[i] = taps{left, w, 1 / sum}
		widest = max(widest, len(w))
	}
	return rows, widest
}

func horizontal(dst []pixel, row []color.RGBA64, xs []taps) {
	for x, f := range xs {
		var p pixel
		samples := row[f.first : f.first+len(f.weights)]
		for i, w := range f.weights {
			c := samples[i]
			// Keep the rounding of the two-pass filter even on FMA targets.
			p[0] += float64(float64(c.R) * w)
			p[1] += float64(float64(c.G) * w)
			p[2] += float64(float64(c.B) * w)
			p[3] += float64(float64(c.A) * w)
		}
		scale := f.norm / 65535
		dst[x] = pixel{p[0] * scale, p[1] * scale, p[2] * scale, p[3] * scale}
	}
}

func channel(v float64) byte {
	return byte(min(65535, max(0, int(float64(v*65535)+0.5))) >> 8)
}

func fit(ctx context.Context, src image.Image) (*image.RGBA, error) {
	b := src.Bounds()
	w, h := fitSize(b.Dx(), b.Dy())
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
		return dst, ctx.Err()
	}
	xs, _ := filters(b.Dx(), w)
	ys, depth := filters(b.Dy(), h)
	ring := make([]pixel, w*depth)
	row := make([]color.RGBA64, b.Dx())
	sum := make([]pixel, w)
	im, fast := src.(image.RGBA64Image)
	next := 0
	for y, f := range ys {
		clear(sum)
		for j, weight := range f.weights {
			sy := f.first + j
			start := sy % depth * w
			tmp := ring[start : start+w]
			// Both edges of the filter advance monotonically. At most
			// depth consecutive source rows contribute to any output row.
			if sy >= next {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				for x := range row {
					if fast {
						row[x] = im.RGBA64At(b.Min.X+x, b.Min.Y+sy)
					} else {
						r, g, bv, a := src.At(b.Min.X+x, b.Min.Y+sy).RGBA()
						row[x] = color.RGBA64{R: uint16(r), G: uint16(g), B: uint16(bv), A: uint16(a)}
					}
				}
				horizontal(tmp, row, xs)
				next = sy + 1
			}
			for x, p := range tmp {
				sum[x][0] += float64(p[0] * weight)
				sum[x][1] += float64(p[1] * weight)
				sum[x][2] += float64(p[2] * weight)
				sum[x][3] += float64(p[3] * weight)
			}
		}
		for x, p := range sum {
			a := p[3]
			dst.SetRGBA(x, y, color.RGBA{
				R: channel(min(a, p[0]) * f.norm),
				G: channel(min(a, p[1]) * f.norm),
				B: channel(min(a, p[2]) * f.norm),
				A: channel(a * f.norm),
			})
		}
	}
	return dst, nil
}
