package photo

import (
	_ "embed"
	"image"
	"sync"
	"testing"

	"golang.org/x/image/draw"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
)

// The check of a shaped answer (TST154, TST147): the one place the shaping's extent, byte and
// perceptual figures are judged, used by photo_test.go.

// The two figures of the shaped-answer check, each set on the fixture photograph at the two boxes
// TestProcessServesTheCentredCutAtTheBoxOrAsLargeAsTheSourceAllows runs at.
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
var fixturePhotograph []byte

// photograph is the fixture photograph decoded once; testdata/photograph-licence.txt records its basis.
var photograph = sync.OnceValue(func() image.Image {
	img, format := phototest.Decoded(fixturePhotograph)
	if format != "jpeg" {
		panic("the fixture photograph reads as " + format + ", want a JPEG")
	}
	return img
})

// overByteCeiling reports whether body, a photo of extent, takes more bytes per pixel than the
// check's ceiling.
func overByteCeiling(body []byte, extent image.Point) bool {
	return bytesPerPixel(body, extent) > byteCeiling
}

// assertShaped is the one check of a shaped answer: body decodes as a JPEG; its extent is the
// largest the source allows within box; its bytes per pixel are within the byte ceiling; and its
// similarity to the independently cut source is at least the perceptual bound. Each failing
// property is reported and the check goes on.
func assertShaped(t testing.TB, body []byte, source image.Image, box image.Point) {
	t.Helper()
	photo, format := phototest.Decoded(body)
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
	if similarity := ssim(photo, cover(source, got)); similarity < perceptualBound {
		t.Errorf("at %v the photo scores %.3f against its lossless reference, under the bound %v", box, similarity, perceptualBound)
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

// cover is img cut about its centre to size's proportions and scaled to size, held without loss:
// the UI design spec's crop, done independently of the module's.
func cover(img image.Image, size image.Point) image.Image {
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
