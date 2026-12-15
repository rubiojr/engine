// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package imagecodec

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

// picture is a 3x2 image with a different colour in every pixel.
func picture() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(40 * (i + 1))
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0xFF
	}
	return img
}

func TestDecodeReadsEachFormat(t *testing.T) {
	src := picture()
	encoders := map[string]func(*bytes.Buffer) error{
		"png":  func(b *bytes.Buffer) error { return png.Encode(b, src) },
		"jpeg": func(b *bytes.Buffer) error { return jpeg.Encode(b, src, nil) },
		"gif":  func(b *bytes.Buffer) error { return gif.Encode(b, src, nil) },
		"bmp":  func(b *bytes.Buffer) error { return bmp.Encode(b, src) },
		"tiff": func(b *bytes.Buffer) error { return tiff.Encode(b, src, nil) },
	}
	for name, encode := range encoders {
		var buf bytes.Buffer
		if err := encode(&buf); err != nil {
			t.Fatalf("%s: encode: %v", name, err)
		}
		got, err := Decode(buf.Bytes(), 1000)
		if err != nil {
			t.Fatalf("%s: Decode: %v", name, err)
		}
		if got.W != 3 || got.H != 2 || len(got.Pix) != 24 {
			t.Fatalf("%s: decoded %dx%d with %d bytes, want 3x2 with 24", name, got.W, got.H, len(got.Pix))
		}
	}
}

// x/image has no WebP encoder, so the file is spelled out: one transparent
// pixel, lossless.
func TestDecodeReadsWebP(t *testing.T) {
	data, err := hex.DecodeString("524946461a000000574542505650384c0d0000002f00000010071011118888fe0700")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(data, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got.W != 1 || got.H != 1 || !bytes.Equal(got.Pix, []byte{0, 0, 0, 0}) {
		t.Fatalf("decoded %dx%d %v, want one transparent pixel", got.W, got.H, got.Pix)
	}
}

func TestDecodeKeepsLosslessPixels(t *testing.T) {
	src := picture()
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(buf.Bytes(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Pix, src.Pix) {
		t.Fatalf("pixels = %v, want %v", got.Pix, src.Pix)
	}
}

func TestDecodeRefusesMorePixelsThanAllowed(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, picture()); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(buf.Bytes(), 5); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a 6-pixel image with a ceiling of 5: err = %v, want ErrTooLarge", err)
	}
	if _, err := Decode(buf.Bytes(), 6); err != nil {
		t.Fatalf("a 6-pixel image with a ceiling of 6: %v", err)
	}
}

// Formats that are not decoded are refused by their leading bytes, before any
// decoder sees them. The three longer inputs are files that made the JBIG2 and
// JPEG 2000 decoders this package replaced panic.
func TestDecodeRefusesOtherFormats(t *testing.T) {
	inputs := map[string]string{
		"empty":          "",
		"text":           hex.EncodeToString([]byte("<html>")),
		"netpbm":         hex.EncodeToString([]byte("P6 1 1 255 abc")),
		"qoi":            hex.EncodeToString([]byte("qoif\x00\x00\x00\x01\x00\x00\x00\x01\x04\x00")),
		"icns":           hex.EncodeToString([]byte("icns\x00\x00\x00\x08")),
		"jbig2":          "974a42320d0a1a0a0000000001000000003000010000001300000064000000640000000000000000000000000000012600010000001800000001000000017fffffff00000000000203ff00000000",
		"jp2 palette":    "0000000c6a5020200d0a870a00000014667479706a703220000000006a703220000000366a703268000000166968647200000001000000010001070701000000000c70636c72000001070000000c636d617000000100000000596a703263ff4fff510029000000000001000000010000000000000000000000010000000100000000000000000001070101ff52000c00000001000000000001ff5c00040000ff90000a0000000000000001ff93ffd9",
		"jp2 channels":   "0000000c6a5020200d0a870a00000014667479706a703220000000006a7032200000003d6a703268000000166968647200000001000000010003070701000000000f636f6c720100000000001000000010636465660001000200000001000000606a703263ff4fff51002f000000000001000000010000000000000000000000010000000100000000000000000003070101070101070101ff52000c00000001010000000000ff5c0005020000ff90000a0000000000000001ff93ffd9",
		"j2k codestream": "ff4fff51",
	}
	for name, h := range inputs {
		data, err := hex.DecodeString(h)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := Decode(data, 1<<20); !errors.Is(err, ErrUnknownFormat) {
			t.Errorf("%s: err = %v, want ErrUnknownFormat", name, err)
		}
	}
}

func TestDecodeReportsACorruptFile(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, picture()); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(buf.Bytes()[:20], 1000); err == nil {
		t.Fatal("a PNG cut inside its header decoded without error")
	}
	if _, err := Decode(buf.Bytes()[:buf.Len()-20], 1000); err == nil {
		t.Fatal("a PNG cut inside its data decoded without error")
	}
}

// icoFile wraps representations in an .ico directory.
func icoFile(reps ...[]byte) []byte {
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, []uint16{0, 1, uint16(len(reps))})
	off := 6 + 16*len(reps)
	for _, r := range reps {
		out.Write([]byte{0, 0, 0, 0})
		binary.Write(&out, binary.LittleEndian, []uint16{1, 32})
		binary.Write(&out, binary.LittleEndian, []uint32{uint32(len(r)), uint32(off)})
		off += len(r)
	}
	for _, r := range reps {
		out.Write(r)
	}
	return out.Bytes()
}

// dib is a headerless bitmap as an .ico holds it: a 40-byte header whose height
// counts the colour rows and the mask rows, an optional colour table, the
// colour rows bottom-up, then the mask rows.
func dib(w, h, bpp int, palette, xor, and []byte) []byte {
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, uint32(40))
	binary.Write(&out, binary.LittleEndian, []int32{int32(w), int32(2 * h)})
	binary.Write(&out, binary.LittleEndian, []uint16{1, uint16(bpp)})
	binary.Write(&out, binary.LittleEndian, make([]uint32, 6))
	out.Write(palette)
	out.Write(xor)
	out.Write(and)
	return out.Bytes()
}

func pngOf(w, h int, c color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func TestICOGivesItsLargestRepresentation(t *testing.T) {
	small := pngOf(2, 2, color.NRGBA{255, 0, 0, 255})
	large := pngOf(5, 4, color.NRGBA{0, 0, 255, 255})
	got, err := Decode(icoFile(small, large, small), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got.W != 5 || got.H != 4 {
		t.Fatalf("decoded %dx%d, want the 5x4 representation", got.W, got.H)
	}
	if !bytes.Equal(got.Pix[:4], []byte{0, 0, 255, 255}) {
		t.Fatalf("first pixel = %v, want opaque blue", got.Pix[:4])
	}
	if _, err := Decode(icoFile(small, large), 19); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a 20-pixel representation with a ceiling of 19: err = %v, want ErrTooLarge", err)
	}
}

// A 32-bit bitmap with alpha in its fourth byte keeps that alpha and ignores
// the mask; rows are stored bottom-up and pixels as blue, green, red.
func TestICOBitmapWithAlpha(t *testing.T) {
	xor := []byte{
		1, 2, 3, 0x80, 4, 5, 6, 0xFF, // bottom row
		7, 8, 9, 0x40, 10, 11, 12, 0x00, // top row
	}
	and := []byte{0xC0, 0, 0, 0, 0xC0, 0, 0, 0} // every pixel masked: not used
	got, err := Decode(icoFile(dib(2, 2, 32, nil, xor, and)), 1000)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		9, 8, 7, 0x40, 12, 11, 10, 0x00,
		3, 2, 1, 0x80, 6, 5, 4, 0xFF,
	}
	if !bytes.Equal(got.Pix, want) {
		t.Fatalf("pixels = %v, want %v", got.Pix, want)
	}
}

// A 32-bit bitmap whose alpha bytes are all zero is opaque, and the mask cuts
// it; so is a paletted one.
func TestICOBitmapWithMask(t *testing.T) {
	xor := []byte{1, 2, 3, 0, 4, 5, 6, 0}
	and := []byte{0x40, 0, 0, 0} // the second pixel is transparent
	got, err := Decode(icoFile(dib(2, 1, 32, nil, xor, and)), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{3, 2, 1, 0xFF, 0, 0, 0, 0}; !bytes.Equal(got.Pix, want) {
		t.Fatalf("32-bit pixels = %v, want %v", got.Pix, want)
	}

	palette := []byte{10, 20, 30, 0, 40, 50, 60, 0}
	got, err = Decode(icoFile(dib(2, 1, 1, palette, []byte{0x40, 0, 0, 0}, []byte{0x80, 0, 0, 0})), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{0, 0, 0, 0, 60, 50, 40, 0xFF}; !bytes.Equal(got.Pix, want) {
		t.Fatalf("1-bit pixels = %v, want %v", got.Pix, want)
	}
}

func TestICORefusesWhatItsBytesDoNotHold(t *testing.T) {
	good := icoFile(dib(2, 1, 32, nil, []byte{1, 2, 3, 0, 4, 5, 6, 0}, []byte{0, 0, 0, 0}))
	cases := map[string][]byte{
		"no entries":           {0, 0, 1, 0, 0, 0},
		"directory cut":        good[:10],
		"entry past the file":  good[:len(good)-1],
		"bitmap rows missing":  icoFile(dib(2, 1, 32, nil, []byte{1, 2, 3, 0}, nil)),
		"odd combined height":  icoFile(append([]byte{40, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0, 1, 0, 32, 0}, make([]byte, 64)...)),
		"unknown depth":        icoFile(dib(2, 1, 16, nil, make([]byte, 8), make([]byte, 4))),
		"png without a header": icoFile(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 20)...)),
	}
	for name, data := range cases {
		if _, err := Decode(data, 1000); err == nil {
			t.Errorf("%s: decoded without error", name)
		}
	}
}
