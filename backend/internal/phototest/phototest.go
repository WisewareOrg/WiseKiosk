// Package phototest is what the tests of photo shaping share: encoders, a
// photograph with a photograph's detail, and the one check of a shaped answer
// (TST154, TST147). It is test plumbing (docs/TESTING.md, a non-test package
// named <thing>test).
package phototest

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/draw"
)

// Lossless asks Encode for a PNG.
const Lossless = 0

// The two figures of the shaped-answer check, each set on the fixture photograph at the boxes the
// check is shown to fail at.
const (
	// byteCeiling is the most bytes per device pixel an answer may take: above Go's JPEG of the
	// photograph at quality 92 and every answer of a green run, and below every source at quality 100.
	byteCeiling = 0.681
	// perceptualBound is the least mean SSIM an answer may score against its lossless reference:
	// above the photograph at quality 30 and halved then enlarged, and below the lowest score a
	// green run of the module measures.
	perceptualBound = 0.912
)

//go:embed testdata/photograph.jpg
var photograph []byte

// Photograph is the fixture photograph's bytes, a JPEG; testdata/photograph-licence.txt records its basis.
func Photograph(t testing.TB) []byte {
	t.Helper()
	if _, format := Decoded(photograph); format != "jpeg" {
		t.Fatalf("the fixture photograph reads as %q, want a JPEG", format)
	}
	return bytes.Clone(photograph)
}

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

// OverByteCeiling reports whether body, a photo of extent, takes more bytes per pixel than the
// check's ceiling.
func OverByteCeiling(body []byte, extent image.Point) bool {
	return bytesPerPixel(body, extent) > byteCeiling
}

// AssertShaped is the one check of a shaped answer: body decodes as a JPEG; its extent is the
// largest the source allows within box; its bytes per pixel are within the byte ceiling; and its
// similarity to the independently cut source is at least the perceptual bound. Each failing
// property is reported and the check goes on.
func AssertShaped(t testing.TB, body []byte, source image.Image, box image.Point) {
	t.Helper()
	photo, format := Decoded(body)
	if format != "jpeg" {
		t.Errorf("the photo decodes as %q, want a JPEG", format)
		return
	}
	got, want := photo.Bounds().Size(), largestWithin(source.Bounds().Size(), box)
	if got != want {
		t.Errorf("at %v the photo is %v, want exactly %v", box, got, want)
	}
	if bpp := bytesPerPixel(body, got); bpp > byteCeiling {
		t.Errorf("at %v the photo takes %.3f B/px, over the ceiling %v", box, bpp, byteCeiling)
	}
	if got != want {
		return
	}
	if similarity := ssim(photo, Cover(source, got)); similarity < perceptualBound {
		t.Errorf("at %v the photo scores %.3f against its lossless reference, under the bound %v", box, similarity, perceptualBound)
	}
}

// RequireCheckCanFail is the arrange showing the check can fail at each box: the fixture photograph
// as a JPEG at quality 92 is within the byte ceiling, and the photograph at quality 30 and halved
// then enlarged each score under the perceptual bound. It stops the test where the figures do not
// hold at a box.
func RequireCheckCanFail(t testing.TB, boxes []image.Point) {
	t.Helper()
	photograph, _ := Decoded(Photograph(t))
	for _, box := range boxes {
		exact := Cover(photograph, box)
		if got := bytesPerPixel(Encode(exact, 92), box); got > byteCeiling {
			t.Fatalf("at %v the photograph at quality 92 takes %.3f B/px, over the ceiling %v", box, got, byteCeiling)
		}
		for name, defect := range map[string]image.Image{"at quality 30": reencoded(exact, 30), "halved then enlarged": Cover(Cover(exact, box.Div(2)), box)} {
			if got := ssim(defect, exact); got >= perceptualBound {
				t.Fatalf("at %v the photograph %s scores %.3f, not under the bound %v", box, name, got, perceptualBound)
			}
		}
	}
}

// largestWithin is box where source covers it, or else the largest rectangle of box's proportions
// inside source, in integers, its cut side rounded down and at least 1.
func largestWithin(source, box image.Point) image.Point {
	if source.X >= box.X && source.Y >= box.Y {
		return box
	}
	if source.X*box.Y <= source.Y*box.X {
		return image.Pt(source.X, max(source.X*box.Y/box.X, 1))
	}
	return image.Pt(max(source.Y*box.X/box.Y, 1), source.Y)
}

// Cover is img cut about its centre to size's proportions and scaled to size, held without loss:
// the UI design spec's crop, done independently of the module's.
func Cover(img image.Image, size image.Point) image.Image {
	from := img.Bounds().Size()
	cut := image.Pt(from.X, from.X*size.Y/size.X)
	if from.X*size.Y > from.Y*size.X {
		cut = image.Pt(from.Y*size.X/size.Y, from.Y)
	}
	at := img.Bounds().Min.Add(from.Sub(cut).Div(2))
	out := image.NewRGBA(image.Rectangle{Max: size})
	draw.CatmullRom.Scale(out, out.Rect, img, image.Rectangle{Min: at, Max: at.Add(cut)}, draw.Src, nil)
	return out
}

// reencoded is img as Go's JPEG at quality, decoded again.
func reencoded(img image.Image, quality int) image.Image {
	again, _ := Decoded(Encode(img, quality))
	return again
}

// bytesPerPixel is body's length over the pixels of extent.
func bytesPerPixel(body []byte, extent image.Point) float64 {
	return float64(len(body)) / float64(extent.X*extent.Y)
}

// ssim is the mean structural similarity of a and b's luma (Wang et al. 2004), or 0 where no window
// fits, over 8 × 8 windows at a stride of 4 with the paper's constants: ffmpeg's ssim windowing.
func ssim(a, b image.Image) float64 {
	luma := [2]*image.Gray{image.NewGray(image.Rectangle{Max: a.Bounds().Size()}), image.NewGray(image.Rectangle{Max: a.Bounds().Size()})}
	draw.Draw(luma[0], luma[0].Rect, a, a.Bounds().Min, draw.Src)
	draw.Draw(luma[1], luma[1].Rect, b, b.Bounds().Min, draw.Src)
	const c1, c2 = 6.5025, 58.5225 // (0.01 × 255)² and (0.03 × 255)²
	var sum float64
	var windows int
	for y := 0; y+8 <= luma[0].Rect.Dy(); y += 4 {
		for x := 0; x+8 <= luma[0].Rect.Dx(); x += 4 {
			var ma, mb, va, vb, cov float64
			for j := y; j < y+8; j++ {
				for i := x; i < x+8; i++ {
					p, q := float64(luma[0].GrayAt(i, j).Y), float64(luma[1].GrayAt(i, j).Y)
					ma, mb, va, vb, cov = ma+p, mb+q, va+p*p, vb+q*q, cov+p*q
				}
			}
			ma, mb = ma/64, mb/64
			va, vb, cov = va/64-ma*ma, vb/64-mb*mb, cov/64-ma*mb
			sum += (2*ma*mb + c1) * (2*cov + c2) / ((ma*ma + mb*mb + c1) * (va + vb + c2))
			windows++
		}
	}
	return sum / float64(max(windows, 1))
}
