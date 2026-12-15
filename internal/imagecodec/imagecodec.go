// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

// Package imagecodec decodes the raster images a page names into the engine's
// straight-alpha RGBA buffer.
//
// It reads the formats a browser shows in an <img>: PNG, JPEG, GIF, WebP and
// BMP, plus TIFF and the Windows .ico container. The first three are decoded by
// the standard library, WebP, BMP and TIFF by golang.org/x/image, and an .ico
// by this package (ico.go). Anything else is refused with ErrUnknownFormat.
//
// The bytes come from a stranger, so the format is told from the file's own
// leading bytes and never from a name or a declared type, each format is handed
// to one named decoder rather than to whatever the image package has registered
// in this process, and the size a file declares is checked against a ceiling
// before its decoder allocates anything for it.
package imagecodec

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"

	"github.com/go-gfx/gfx/raster"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"
)

var (
	// ErrUnknownFormat reports bytes that are none of the formats decoded here.
	ErrUnknownFormat = errors.New("imagecodec: unrecognised image format")
	// ErrTooLarge reports an image declaring more pixels than the caller allows.
	ErrTooLarge = errors.New("imagecodec: image larger than the pixel ceiling")
)

// Decode decodes data, refusing an image that declares more than maxPixels
// pixels before any of it is decoded. A GIF gives its first frame, an .ico its
// largest representation.
func Decode(data []byte, maxPixels int64) (*raster.Image, error) {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return decode(png.Decode, png.DecodeConfig, data, maxPixels)
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return decode(jpeg.Decode, jpeg.DecodeConfig, data, maxPixels)
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return decode(gif.Decode, gif.DecodeConfig, data, maxPixels)
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return decode(webp.Decode, webp.DecodeConfig, data, maxPixels)
	case len(data) >= 4 && (string(data[:4]) == "II*\x00" || string(data[:4]) == "MM\x00*"):
		return decode(tiff.Decode, tiff.DecodeConfig, data, maxPixels)
	case len(data) >= 2 && data[0] == 'B' && data[1] == 'M':
		return decode(bmp.Decode, bmp.DecodeConfig, data, maxPixels)
	case len(data) >= 4 && string(data[:4]) == "\x00\x00\x01\x00":
		return decodeICO(data, maxPixels)
	default:
		return nil, ErrUnknownFormat
	}
}

// decode reads the size a file declares with cfg, checks it, and only then
// decodes the file with dec.
func decode(dec func(io.Reader) (image.Image, error), cfg func(io.Reader) (image.Config, error), data []byte, maxPixels int64) (*raster.Image, error) {
	c, err := cfg(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if err := checkPixels(c.Width, c.Height, maxPixels); err != nil {
		return nil, err
	}
	img, err := dec(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return raster.FromImage(img), nil
}

// checkPixels refuses a w by h image of more than maxPixels pixels.
func checkPixels(w, h int, maxPixels int64) error {
	if int64(w)*int64(h) > maxPixels {
		return ErrTooLarge
	}
	return nil
}
