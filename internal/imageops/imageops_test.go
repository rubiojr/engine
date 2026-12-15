// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package imageops

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"testing"
)

// noise is a w by h image of pseudo-random bytes, the same for a given seed
// on every run and platform.
func noise(w, h int, seed uint64) *image.RGBA {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.IntN(256))
	}
	return img
}

// checksum identifies an image by its bounds and bytes.
func checksum(img *image.RGBA) string {
	h := sha256.New()
	fmt.Fprintf(h, "%v|", img.Rect)
	h.Write(img.Pix)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// referenceCases are outputs of github.com/go-images/images at commit
// 4ac989d310a1 (AdjustContrast, GaussianBlur, Rotate with resize, Resize with
// Bilinear) on noise(w, h, seed), recorded before that dependency was removed:
// the operations here must keep giving the same bytes, since a page's
// rendering depends on them.
var referenceCases = []struct {
	op     string
	w, h   int
	seed   uint64
	arg    float64 // contrast factor, blur sigma, rotation angle
	dw, dh int     // resize target
	want   string
}{
	{"contrast", 37, 23, 1, 0.5, 0, 0, "ed0756b9fa8c1656"},
	{"contrast", 37, 23, 1, 1.75, 0, 0, "48decb84519cd6ca"},
	{"contrast", 200, 150, 2, 3, 0, 0, "c2bd39b34d51dfd2"},
	{"blur", 1, 1, 3, 2, 0, 0, "1ff684a298ab8077"},
	{"blur", 3, 5, 4, 2.5, 0, 0, "384f4d143dd833ac"},
	{"blur", 37, 23, 5, 0.4, 0, 0, "41c24ace9658d646"},
	{"blur", 37, 23, 5, 1, 0, 0, "901831eb6a41147f"},
	{"blur", 64, 48, 6, 4, 0, 0, "4bf41c425a92f8ab"},
	{"blur", 200, 150, 7, 8, 0, 0, "942837785d03683c"},
	{"rotate", 1, 1, 8, 30, 0, 0, "5e9dab497af05866"},
	{"rotate", 37, 23, 9, 0, 0, 0, "5236b299a00b0dbb"},
	{"rotate", 37, 23, 9, 30, 0, 0, "058b4fb5d4701d4d"},
	{"rotate", 37, 23, 9, -45, 0, 0, "010566064143a217"},
	{"rotate", 37, 23, 9, 90, 0, 0, "4ff5b84d6ce1ad5a"},
	{"rotate", 64, 48, 10, 180, 0, 0, "1aed0777593438a2"},
	{"rotate", 64, 48, 10, 12.5, 0, 0, "c4c7dc1d32bf0637"},
	{"resize", 1, 1, 11, 0, 5, 3, "fa291a07bedd4bda"},
	{"resize", 37, 23, 12, 0, 37, 23, "e9fd1d15ae91d35e"},
	{"resize", 37, 23, 12, 0, 74, 46, "1921df5b2c572c0b"},
	{"resize", 37, 23, 12, 0, 19, 12, "9bc182a54a5ab7bd"},
	{"resize", 64, 48, 13, 0, 100, 7, "1fe56dc8ed3dc0e6"},
	{"resize", 200, 150, 14, 0, 131, 211, "dab4daaba34e0842"},
}

func TestReferenceOutputs(t *testing.T) {
	for _, c := range referenceCases {
		img := noise(c.w, c.h, c.seed)
		before := checksum(img)
		var got *image.RGBA
		switch c.op {
		case "contrast":
			got = AdjustContrast(img, c.arg)
		case "blur":
			got = GaussianBlur(img, c.arg)
		case "rotate":
			got = Rotate(img, c.arg)
		case "resize":
			got = ResizeBilinear(img, c.dw, c.dh)
		}
		name := fmt.Sprintf("%s of %dx%d (seed %d) arg %v to %dx%d", c.op, c.w, c.h, c.seed, c.arg, c.dw, c.dh)
		if sum := checksum(got); sum != c.want {
			t.Errorf("%s: checksum %s, want %s", name, sum, c.want)
		}
		if checksum(img) != before {
			t.Errorf("%s: the input was modified", name)
		}
	}
}

func TestAdjustContrast(t *testing.T) {
	img := noise(9, 4, 20)
	if got := AdjustContrast(img, 1); !bytes.Equal(got.Pix, img.Pix) {
		t.Error("a factor of 1 changed the image")
	}
	flat := AdjustContrast(img, 0)
	for i := 0; i < len(flat.Pix); i += 4 {
		if flat.Pix[i] != 128 || flat.Pix[i+1] != 128 || flat.Pix[i+2] != 128 || flat.Pix[i+3] != img.Pix[i+3] {
			t.Fatalf("a factor of 0 gives %v at pixel %d, want mid-grey and alpha %d", flat.Pix[i:i+4], i/4, img.Pix[i+3])
		}
	}
	// (v-128)*2+128, clamped at both ends and rounded half up.
	px := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(px.Pix, []uint8{10, 200, 130, 77})
	if got := AdjustContrast(px, 2).Pix; !bytes.Equal(got, []uint8{0, 255, 132, 77}) {
		t.Errorf("contrast 2 of [10 200 130 77] = %v", got)
	}
	copy(px.Pix, []uint8{129, 127, 131, 1})
	if got := AdjustContrast(px, 0.5).Pix; !bytes.Equal(got, []uint8{129, 128, 130, 1}) {
		t.Errorf("contrast 0.5 of [129 127 131 1] = %v", got)
	}
}

func TestGaussianKernel(t *testing.T) {
	for _, sigma := range []float64{0.1, 0.5, 1, 2.5, 8} {
		k := gaussianKernel(sigma)
		if want := 2*int(math.Ceil(3*sigma)) + 1; len(k) != want {
			t.Errorf("sigma %v: %d weights, want %d", sigma, len(k), want)
		}
		var sum float64
		for i, w := range k {
			sum += w
			if w != k[len(k)-1-i] {
				t.Errorf("sigma %v: the kernel is not symmetric", sigma)
			}
		}
		if math.Abs(sum-1) > 1e-12 {
			t.Errorf("sigma %v: the weights sum to %v", sigma, sum)
		}
	}
}

func TestGaussianBlur(t *testing.T) {
	// A flat colour stays flat, whatever lies past the borders, and alpha is
	// carried through untouched.
	flat := image.NewRGBA(image.Rect(0, 0, 7, 5))
	for i := 0; i < len(flat.Pix); i += 4 {
		copy(flat.Pix[i:], []uint8{40, 90, 200, uint8(i)})
	}
	if got := GaussianBlur(flat, 3); !bytes.Equal(got.Pix, flat.Pix) {
		t.Error("a flat image changed under blur")
	}
	// One lit pixel spreads symmetrically and keeps its total, to rounding.
	dot := image.NewRGBA(image.Rect(0, 0, 21, 21))
	dot.Pix[dot.PixOffset(10, 10)] = 255
	got := GaussianBlur(dot, 2)
	var total int
	for y := 0; y < 21; y++ {
		for x := 0; x < 21; x++ {
			v := got.Pix[got.PixOffset(x, y)]
			total += int(v)
			if v != got.Pix[got.PixOffset(20-x, y)] || v != got.Pix[got.PixOffset(x, 20-y)] || v != got.Pix[got.PixOffset(y, x)] {
				t.Fatalf("the blur of a centred dot is not symmetric at (%d,%d)", x, y)
			}
		}
	}
	if c := got.Pix[got.PixOffset(10, 10)]; c == 0 || c >= 255 || total < 200 || total > 310 {
		t.Errorf("the dot's centre is %d and the total %d", c, total)
	}
	// No blur for a sigma that is not positive: a copy, not the input.
	img := noise(6, 3, 21)
	for _, sigma := range []float64{0, -2, math.NaN()} {
		out := GaussianBlur(img, sigma)
		if !bytes.Equal(out.Pix, img.Pix) || &out.Pix[0] == &img.Pix[0] {
			t.Errorf("sigma %v: want an unchanged copy", sigma)
		}
	}
}

// The rows of a large image are blurred on several goroutines, with the same
// result as on one.
func TestGaussianBlurParallelIsTheSame(t *testing.T) {
	img := noise(31, 17, 22)
	want := GaussianBlur(img, 2)
	old := parallelPixels
	defer func() { parallelPixels = old }()
	parallelPixels = 1
	if got := GaussianBlur(img, 2); !bytes.Equal(got.Pix, want.Pix) {
		t.Error("blurring in parallel gave other bytes")
	}
	// Every row is visited exactly once, however they are shared out.
	for _, n := range []int{1, 2, 3, 16, 17, 1000} {
		seen := make([]int32, n)
		forRows(n, 1, func(lo, hi int) {
			for i := lo; i < hi; i++ {
				seen[i]++ // each band is its own rows: no two goroutines share one
			}
		})
		for i, c := range seen {
			if c != 1 {
				t.Fatalf("%d rows: row %d visited %d times", n, i, c)
			}
		}
	}
}

func TestResizeBilinear(t *testing.T) {
	img := noise(8, 6, 23)
	if got := ResizeBilinear(img, 8, 6); !bytes.Equal(got.Pix, img.Pix) {
		t.Error("resizing to the same size changed the image")
	}
	if ResizeBilinear(img, 0, 6) != nil || ResizeBilinear(img, 8, -1) != nil {
		t.Error("a size that is not positive must give nil")
	}
	// One pixel fills any size.
	px := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(px.Pix, []uint8{1, 2, 3, 4})
	big := ResizeBilinear(px, 3, 2)
	if big.Rect != image.Rect(0, 0, 3, 2) {
		t.Fatalf("bounds %v", big.Rect)
	}
	for i := 0; i < len(big.Pix); i += 4 {
		if !bytes.Equal(big.Pix[i:i+4], []uint8{1, 2, 3, 4}) {
			t.Fatalf("pixel %d is %v", i/4, big.Pix[i:i+4])
		}
	}
	// Two pixels doubled: the ends keep their value (the edge is repeated),
	// the middle is the 3:1 blends, rounded half up.
	two := image.NewRGBA(image.Rect(0, 0, 2, 1))
	copy(two.Pix, []uint8{0, 0, 0, 255, 100, 200, 50, 255})
	got := ResizeBilinear(two, 4, 1).Pix
	want := []uint8{0, 0, 0, 255, 25, 50, 13, 255, 75, 150, 38, 255, 100, 200, 50, 255}
	if !bytes.Equal(got, want) {
		t.Errorf("doubling two pixels gives %v, want %v", got, want)
	}
}

func TestRotate(t *testing.T) {
	img := noise(5, 3, 24)
	if got := Rotate(img, 0); got.Rect != img.Rect || !bytes.Equal(got.Pix, img.Pix) {
		t.Error("a rotation of 0 changed the image")
	}
	// A quarter turn counter-clockwise swaps the sides and moves the top
	// right corner to the top left.
	q := Rotate(img, 90)
	if q.Rect != image.Rect(0, 0, 3, 5) {
		t.Fatalf("a quarter turn of 5x3 has bounds %v", q.Rect)
	}
	for y := 0; y < 3; y++ {
		for x := 0; x < 5; x++ {
			src := img.Pix[img.PixOffset(x, y):][:4]
			dst := q.Pix[q.PixOffset(y, 4-x):][:4]
			if !bytes.Equal(src, dst) {
				t.Fatalf("pixel (%d,%d) is %v after a quarter turn, want %v", x, y, dst, src)
			}
		}
	}
	// A slanted rotation grows to hold the corners, leaves what the input
	// does not cover transparent, and keeps the centre.
	sq := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for i := range sq.Pix {
		sq.Pix[i] = 255
	}
	d := Rotate(sq, 45)
	if d.Rect.Dx() != d.Rect.Dy() || d.Rect.Dx() < 27 || d.Rect.Dx() > 29 {
		t.Fatalf("a square of 20 turned 45 degrees has bounds %v", d.Rect)
	}
	if c := d.Pix[d.PixOffset(0, 0):][:4]; !bytes.Equal(c, []uint8{0, 0, 0, 0}) {
		t.Errorf("the corner is %v, want transparent", c)
	}
	mid := d.Rect.Dx() / 2
	if c := d.Pix[d.PixOffset(mid, mid):][:4]; !bytes.Equal(c, []uint8{255, 255, 255, 255}) {
		t.Errorf("the centre is %v, want opaque white", c)
	}
}

// An image whose bounds do not start at the origin, or whose rows are not
// packed, is read as its own pixels, and the result starts at the origin.
func TestSubImageInput(t *testing.T) {
	base := noise(40, 30, 25)
	r := image.Rect(5, 7, 33, 29)
	sub := base.SubImage(r).(*image.RGBA)
	packed := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		copy(packed.Pix[y*packed.Stride:(y+1)*packed.Stride], base.Pix[base.PixOffset(r.Min.X, r.Min.Y+y):])
	}
	// The same pixels at the origin but with the wide rows of the image they
	// were cut from.
	wide := base.SubImage(image.Rect(0, 0, 28, 22)).(*image.RGBA)
	widePacked := image.NewRGBA(image.Rect(0, 0, 28, 22))
	for y := 0; y < 22; y++ {
		copy(widePacked.Pix[y*widePacked.Stride:(y+1)*widePacked.Stride], base.Pix[base.PixOffset(0, y):])
	}
	for _, c := range []struct {
		name      string
		in, plain *image.RGBA
	}{{"moved", sub, packed}, {"wide rows", wide, widePacked}} {
		for name, op := range map[string]func(*image.RGBA) *image.RGBA{
			"contrast": func(i *image.RGBA) *image.RGBA { return AdjustContrast(i, 1.7) },
			"blur":     func(i *image.RGBA) *image.RGBA { return GaussianBlur(i, 2) },
			"resize":   func(i *image.RGBA) *image.RGBA { return ResizeBilinear(i, 50, 9) },
			"rotate":   func(i *image.RGBA) *image.RGBA { return Rotate(i, 33) },
		} {
			got, want := op(c.in), op(c.plain)
			if got.Rect != want.Rect || got.Rect.Min != (image.Point{}) || !bytes.Equal(got.Pix, want.Pix) {
				t.Errorf("%s, %s: differs from the same pixels packed at the origin (bounds %v, want %v)", c.name, name, got.Rect, want.Rect)
			}
		}
	}
}

func TestClamps(t *testing.T) {
	for _, c := range []struct {
		v    float64
		want uint8
	}{{-3, 0}, {0, 0}, {0.49, 0}, {0.5, 1}, {1.5, 2}, {254.4, 254}, {254.5, 255}, {255, 255}, {900, 255}} {
		if got := clampByte(c.v); got != c.want {
			t.Errorf("clampByte(%v) = %d, want %d", c.v, got, c.want)
		}
	}
	// Half to even here, where clampByte rounds half up.
	for _, c := range []struct {
		v    float64
		want uint8
	}{{-1, 0}, {0, 0}, {0.5 / 255, 0}, {1.5 / 255, 2}, {2.5 / 255, 2}, {1, 255}, {2, 255}} {
		if got := unitByte(c.v); got != c.want {
			t.Errorf("unitByte(%v) = %d, want %d", c.v, got, c.want)
		}
	}
	for _, c := range [][3]int{{-1, 4, 0}, {0, 4, 0}, {3, 4, 3}, {4, 4, 3}, {9, 4, 3}} {
		if got := clampIndex(c[0], c[1]); got != c[2] {
			t.Errorf("clampIndex(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
}
