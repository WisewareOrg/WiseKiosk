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
	"math"
	"slices"
)

// TB is the part of [testing.TB] the helpers use; a *testing.T and a *testing.F satisfy it. It is declared
// here because a file not named *_test.go does not import the testing package.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

// Lossless asks Encode for a PNG.
const Lossless = 0

// Encode is img as a PNG where quality is Lossless, or else as a JPEG at quality, encoded with the
// standard library.
func Encode(t TB, img image.Image, quality int) []byte {
	t.Helper()
	var out bytes.Buffer
	var err error
	if quality == Lossless {
		err = png.Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		t.Fatalf("encoding the photo: %v", err)
	}
	return out.Bytes()
}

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
			img.SetNRGBA(x, y, color.NRGBA{R: ramp(x, w), G: ramp(y, h), A: alpha})
		}
	}
	return img
}

// ramp is how far along an extent of length n the position at is, from 0 to 255.
func ramp(at, n int) uint8 { return uint8(max(min(255*at/n, math.MaxUint8), 0)) }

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
