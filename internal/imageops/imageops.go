// Copyright (c) 2026, the go-images/images authors.
// Copyright (c) 2026, the go-gfx authors.
// SPDX-License-Identifier: BSD-3-Clause
//
// The four pixel operations the painter needs, taken from
// github.com/go-images/images (ops and internal/kernels, at commit
// 4ac989d310a1) and, for the bilinear resize it delegates,
// github.com/go-gfx/gfx v0.37.0 (resample), and kept in this module so the
// engine no longer depends on go-images/images. The arithmetic is theirs,
// operation for operation, so the bytes are the same; what is not kept is
// their SIMD kernels and every operation the painter does not call. The
// upstream licences are in LICENSE.go-images and LICENSE.go-gfx beside this
// file.

// Package imageops holds the pixel operations the painter applies to a
// rendered buffer: contrast, Gaussian blur, rotation and bilinear resize.
//
// Every function reads an *image.RGBA as four bytes a pixel, without regard
// to whether they are premultiplied, and returns a new image whose bounds
// start at the origin, as large as its input unless it says otherwise. The
// input is not modified.
//
// # The same bytes on every architecture
//
// Go may fuse x*y + z into one operation that rounds once where the
// processor has one (arm64, riscv64, ppc64le, s390x, and amd64 from
// GOAMD64=v3), and the last bit of the sum then decides, now and then,
// which byte a value rounds to: the same page would render to slightly
// different pixels from one machine to the next. An explicit conversion
// rounds, which rules the fusion out, so every product here that is added to
// something is written float64(x*y). Do not tidy the conversions away. The
// results are the ones an amd64 build without fusion gives, the build the
// engine's golden images are checked against in CI.
package imageops

import (
	"image"
	"math"
	"runtime"
	"sync"
)

// dense returns the pixels of img row by row with no gap between rows, and
// its width and height: img's own Pix when it is already laid out so, a copy
// otherwise (a sub-image, or bounds that do not start at the origin).
func dense(img *image.RGBA) (pix []uint8, w, h int) {
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	if b.Min.X == 0 && b.Min.Y == 0 && img.Stride == 4*w {
		return img.Pix[:4*w*h], w, h
	}
	pix = make([]uint8, 4*w*h)
	for y := 0; y < h; y++ {
		so := img.PixOffset(b.Min.X, b.Min.Y+y)
		copy(pix[y*w*4:(y+1)*w*4], img.Pix[so:so+w*4])
	}
	return pix, w, h
}

// clampByte rounds v half up to a byte, clamping to [0, 255].
func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// clampIndex clamps i to [0, n).
func clampIndex(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

// AdjustContrast returns a copy of img with the R, G and B channels scaled
// about the mid-point (128) by factor, clamped to [0, 255]. A factor of 1
// leaves the image unchanged; values above 1 increase contrast, values in
// [0, 1) reduce it. Alpha is preserved.
func AdjustContrast(img *image.RGBA, factor float64) *image.RGBA {
	src, w, h := dense(img)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(src); i += 4 {
		dst.Pix[i] = clampByte(float64((float64(src[i])-128)*factor) + 128)
		dst.Pix[i+1] = clampByte(float64((float64(src[i+1])-128)*factor) + 128)
		dst.Pix[i+2] = clampByte(float64((float64(src[i+2])-128)*factor) + 128)
		dst.Pix[i+3] = src[i+3]
	}
	return dst
}

// parallelPixels is the image size, in pixels, from which a blur's rows are
// shared out between goroutines; below it starting them costs more than they
// save. A variable so that a test can take either path with a small image.
var parallelPixels = 1 << 14

// forRows calls body on [0, n) rows of rowWork pixels each: once, or, for an
// image of parallelPixels or more, on one band of rows per processor at the
// same time. body writes only the rows it is given, so the result does not
// depend on how the rows were shared out.
func forRows(n, rowWork int, body func(lo, hi int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if n*rowWork < parallelPixels || workers <= 1 {
		body(0, n)
		return
	}
	chunk := (n + workers - 1) / workers
	var wg sync.WaitGroup
	for lo := 0; lo < n; lo += chunk {
		wg.Go(func() { body(lo, min(lo+chunk, n)) })
	}
	wg.Wait()
}

// gaussianKernel returns a normalised one-dimensional Gaussian kernel for a
// positive sigma. The radius is ceil(3*sigma), at least 1, so the kernel has
// 2*radius+1 weights.
func gaussianKernel(sigma float64) []float64 {
	radius := int(math.Ceil(3 * sigma))
	k := make([]float64, 2*radius+1)
	var sum float64
	twoSigmaSq := 2 * sigma * sigma
	for i := -radius; i <= radius; i++ {
		v := math.Exp(-float64(i*i) / twoSigmaSq)
		k[i+radius] = v
		sum += v
	}
	for i := range k {
		k[i] /= sum
	}
	return k
}

// GaussianBlur returns img blurred by a Gaussian of standard deviation sigma:
// a horizontal pass, rounded to bytes, then a vertical pass, each reading the
// nearest edge pixel past a border. The R, G and B channels are blurred and
// alpha is preserved, so a caller that wants alpha blurred passes it as a
// colour plane. A sigma that is not positive blurs nothing: the result is a
// copy of img.
func GaussianBlur(img *image.RGBA, sigma float64) *image.RGBA {
	src, w, h := dense(img)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if !(sigma > 0) {
		copy(dst.Pix, src)
		return dst
	}
	k := gaussianKernel(sigma)
	radius := len(k) / 2
	// Each sum starts at zero and takes the kernel's taps in order, first to
	// last: the order decides the last bit of the sum, and so, now and then,
	// the byte it rounds to.
	mid := make([]uint8, len(src))
	forRows(h, w, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := y * w * 4
			for x := 0; x < w; x++ {
				var r, g, b float64
				for t := -radius; t <= radius; t++ {
					wt := k[t+radius]
					p := row + clampIndex(x+t, w)*4
					r += float64(wt * float64(src[p]))
					g += float64(wt * float64(src[p+1]))
					b += float64(wt * float64(src[p+2]))
				}
				di := row + x*4
				mid[di] = clampByte(r)
				mid[di+1] = clampByte(g)
				mid[di+2] = clampByte(b)
				mid[di+3] = src[di+3]
			}
		}
	})
	forRows(h, w, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			for x := 0; x < w; x++ {
				var r, g, b float64
				for t := -radius; t <= radius; t++ {
					wt := k[t+radius]
					p := (clampIndex(y+t, h)*w + x) * 4
					r += float64(wt * float64(mid[p]))
					g += float64(wt * float64(mid[p+1]))
					b += float64(wt * float64(mid[p+2]))
				}
				di := (y*w + x) * 4
				dst.Pix[di] = clampByte(r)
				dst.Pix[di+1] = clampByte(g)
				dst.Pix[di+2] = clampByte(b)
				dst.Pix[di+3] = mid[di+3]
			}
		}
	})
	return dst
}

// ResizeBilinear returns img scaled to w by h pixels by bilinear
// interpolation: each destination pixel's centre is mapped back into the
// source and the four pixels around it are blended, every channel on its own,
// reading the nearest edge pixel past a border. It returns nil when w or h is
// not positive.
func ResizeBilinear(img *image.RGBA, w, h int) *image.RGBA {
	if w <= 0 || h <= 0 {
		return nil
	}
	src, srcW, srcH := dense(img)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	scaleX := float64(srcW) / float64(w)
	scaleY := float64(srcH) / float64(h)
	for y := 0; y < h; y++ {
		fy := float64((float64(y)+0.5)*scaleY) - 0.5
		y0 := int(math.Floor(fy))
		wy := fy - float64(y0)
		y0c := clampIndex(y0, srcH)
		y1c := clampIndex(y0+1, srcH)
		for x := 0; x < w; x++ {
			fx := float64((float64(x)+0.5)*scaleX) - 0.5
			x0 := int(math.Floor(fx))
			wx := fx - float64(x0)
			x0c := clampIndex(x0, srcW)
			x1c := clampIndex(x0+1, srcW)
			i00 := (y0c*srcW + x0c) * 4
			i01 := (y0c*srcW + x1c) * 4
			i10 := (y1c*srcW + x0c) * 4
			i11 := (y1c*srcW + x1c) * 4
			di := (y*w + x) * 4
			for c := 0; c < 4; c++ {
				top := float64(float64(src[i00+c])*(1-wx)) + float64(float64(src[i01+c])*wx)
				bot := float64(float64(src[i10+c])*(1-wx)) + float64(float64(src[i11+c])*wx)
				dst.Pix[di+c] = clampByte(float64(top*(1-wy)) + float64(bot*wy))
			}
		}
	}
	return dst
}

// affine is a 2-D affine transform. It maps a point (x, y), x the column and
// y the row, to
//
//	x' = a*x + b*y + c
//	y' = d*x + e*y + f
type affine struct {
	a, b, c, d, e, f float64
}

// translation shifts a point by (tx, ty).
func translation(tx, ty float64) affine { return affine{a: 1, e: 1, c: tx, f: ty} }

// rotation rotates a point about the origin by theta radians
// ([[cos, -sin], [sin, cos]] acting on (x, y)).
func rotation(theta float64) affine {
	s, c := math.Sincos(theta)
	return affine{a: c, b: -s, d: s, e: c}
}

// then applies t first and then u.
func (t affine) then(u affine) affine {
	return affine{
		a: float64(u.a*t.a) + float64(u.b*t.d),
		b: float64(u.a*t.b) + float64(u.b*t.e),
		c: float64(u.a*t.c) + float64(u.b*t.f) + u.c,
		d: float64(u.d*t.a) + float64(u.e*t.d),
		e: float64(u.d*t.b) + float64(u.e*t.e),
		f: float64(u.d*t.c) + float64(u.e*t.f) + u.f,
	}
}

// apply maps the point (x, y) through the transform.
func (t affine) apply(x, y float64) (float64, float64) {
	return float64(t.a*x) + float64(t.b*y) + t.c, float64(t.d*x) + float64(t.e*y) + t.f
}

// invert returns the inverse transform. A rotation and a translation always
// have one.
func (t affine) invert() affine {
	det := float64(t.a*t.e) - float64(t.b*t.d)
	inv := 1 / det
	return affine{
		a: t.e * inv,
		b: -t.b * inv,
		c: (float64(t.b*t.f) - float64(t.c*t.e)) * inv,
		d: -t.d * inv,
		e: t.a * inv,
		f: (float64(t.c*t.d) - float64(t.a*t.f)) * inv,
	}
}

// Rotate returns img rotated by angle degrees counter-clockwise about its
// centre, in an image grown to hold the whole rotated rectangle, as
// scikit-image's rotate(resize=True, clip=False) sizes and samples it:
// bilinear interpolation, and transparent black outside the input, which a
// border pixel fades towards.
func Rotate(img *image.RGBA, angle float64) *image.RGBA {
	src, cols, rows := dense(img)
	cx := float64(cols)/2 - 0.5
	cy := float64(rows)/2 - 0.5
	theta := angle * math.Pi / 180

	// tform maps an output (col, row) to the input (col, row) it samples:
	// translate by -centre, rotate, translate back.
	tform := translation(-cx, -cy).then(rotation(theta)).then(translation(cx, cy))

	// The output is the bounding box of the rotated input corners, and the
	// sampling window is shifted so that box starts at the origin.
	fwd := tform.invert()
	minc, minr := math.Inf(1), math.Inf(1)
	maxc, maxr := math.Inf(-1), math.Inf(-1)
	for _, corner := range [4][2]float64{
		{0, 0}, {0, float64(rows - 1)}, {float64(cols - 1), float64(rows - 1)}, {float64(cols - 1), 0},
	} {
		x, y := fwd.apply(corner[0], corner[1])
		minc, maxc = math.Min(minc, x), math.Max(maxc, x)
		minr, maxr = math.Min(minr, y), math.Max(maxr, y)
	}
	outW := int(math.RoundToEven(maxc - minc + 1))
	outH := int(math.RoundToEven(maxr - minr + 1))
	tform = translation(minc, minr).then(tform)

	dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for oy := 0; oy < outH; oy++ {
		for ox := 0; ox < outW; ox++ {
			sx, sy := tform.apply(float64(ox), float64(oy))
			sampleBilinear(dst.Pix[dst.PixOffset(ox, oy):], src, cols, rows, sx, sy)
		}
	}
	return dst
}

// sampleBilinear writes the bilinear sample of pix at (sx, sy) into out (four
// bytes), blending the four surrounding pixels. The channels are brought to
// [0, 1] before they are weighted and rounded half to even on the way back,
// as scikit-image does in its float pipeline, so the bytes match it.
func sampleBilinear(out, pix []uint8, w, h int, sx, sy float64) {
	x0 := int(math.Floor(sx))
	y0 := int(math.Floor(sy))
	dx := sx - float64(x0)
	dy := sy - float64(y0)
	for ch := 0; ch < 4; ch++ {
		p00 := pixelAt(pix, w, h, x0, y0, ch) / 255
		p01 := pixelAt(pix, w, h, x0+1, y0, ch) / 255
		p10 := pixelAt(pix, w, h, x0, y0+1, ch) / 255
		p11 := pixelAt(pix, w, h, x0+1, y0+1, ch) / 255
		top := float64(p00*(1-dx)) + float64(p01*dx)
		bot := float64(p10*(1-dx)) + float64(p11*dx)
		out[ch] = unitByte(float64(top*(1-dy)) + float64(bot*dy))
	}
}

// pixelAt returns channel ch of the pixel at (x, y), zero outside the image.
func pixelAt(pix []uint8, w, h, x, y, ch int) float64 {
	if x < 0 || x >= w || y < 0 || y >= h {
		return 0
	}
	return float64(pix[(y*w+x)*4+ch])
}

// unitByte brings a channel value in [0, 1] to a byte, rounding half to even
// and clamping what lies outside.
func unitByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.RoundToEven(v * 255))
}
