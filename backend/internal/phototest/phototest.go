// Package phototest is what the tests of photo shaping share: encoders, a ramp image and a decoder
// that reports what a body decodes as. It is test plumbing (docs/TESTING.md, a non-test package
// named <thing>test).
package phototest

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
)

// Lossless asks Encode for a PNG.
const Lossless = 0

// Encode is img as a PNG where quality is Lossless, or else as a JPEG at quality, encoded with the
// standard library.
func Encode(img image.Image, quality int) []byte {
	var out bytes.Buffer
	err := png.Encode(&out, img)
	if quality != Lossless {
		out.Reset()
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		panic(err)
	}
	return out.Bytes()
}

// PastDecodeBound is a lossless photo declaring 3 × 666,667 = 2,000,001 pixels, one past the decode
// bound.
func PastDecodeBound() []byte { return Encode(Ramp(3, 666667, 255), Lossless) }

// Padded is body followed by fill up to size bytes.
func Padded(body []byte, size int, fill byte) []byte {
	return slices.Concat(body, bytes.Repeat([]byte{fill}, size-len(body)))
}

// Ramp is a w by h image whose red rises left to right and green top to bottom, at opacity alpha,
// so the colour at a served photo's middle says where its cut was taken.
func Ramp(w, h int, alpha uint8) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(255 * x / w), G: uint8(255 * y / h), A: alpha})
		}
	}
	return img
}

// Decoded is a photo's bytes decoded in full and the format they decode as, or an empty image and ""
// where they do not decode, so a photo whose pixels do not decode is caught where its header alone
// would pass.
func Decoded(body []byte) (image.Image, string) {
	img, format, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return image.Rectangle{}, ""
	}
	return img, format
}
