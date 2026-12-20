package photo

import (
	"bytes"
	_ "embed"
	"image"
	"testing"

	"golang.org/x/image/draw"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/failtest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
)

// The check of a shaped answer (TST154, TST147) and its own tests: the one place the shaping's
// extent, byte and perceptual figures are judged, used by photo_test.go.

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
var fixturePhotograph []byte

// photographBytes is the fixture photograph's bytes, a JPEG; testdata/photograph-licence.txt records its basis.
func photographBytes(t testing.TB) []byte {
	t.Helper()
	if _, format := phototest.Decoded(fixturePhotograph); format != "jpeg" {
		t.Fatalf("the fixture photograph reads as %q, want a JPEG", format)
	}
	return bytes.Clone(fixturePhotograph)
}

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

// requireCheckCanFail is the arrange showing the check can fail at each box: the fixture photograph
// as a JPEG at quality 92 is within the byte ceiling, and the photograph at quality 30 and halved
// then enlarged each score under the perceptual bound. It stops the test where the figures do not
// hold at a box.
func requireCheckCanFail(t testing.TB, boxes []image.Point) {
	t.Helper()
	photograph, _ := phototest.Decoded(photographBytes(t))
	for _, box := range boxes {
		exact := cover(photograph, box)
		if got := bytesPerPixel(phototest.Encode(exact, 92), box); got > byteCeiling {
			t.Fatalf("at %v the photograph at quality 92 takes %.3f B/px, over the ceiling %v", box, got, byteCeiling)
		}
		for name, defect := range map[string]image.Image{"at quality 30": reencoded(exact, 30), "halved then enlarged": cover(cover(exact, box.Div(2)), box)} {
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

// reencoded is img as Go's JPEG at quality, decoded again.
func reencoded(img image.Image, quality int) image.Image {
	again, _ := phototest.Decoded(phototest.Encode(img, quality))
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

// The two boxes the check's own tests run at.
var testBoxes = []image.Point{image.Pt(400, 300), image.Pt(600, 200)}

// shapedAnswer is what a module serves for source at box: the source cut to the box and encoded as
// a JPEG at quality 85.
func shapedAnswer(source image.Image, box image.Point) []byte {
	return phototest.Encode(cover(source, largestWithin(source.Bounds().Size(), box)), 85)
}

func TestAssertShapedPassesABodyCutAndEncodedAsAModuleServesIt(t *testing.T) {
	photograph, _ := phototest.Decoded(photographBytes(t))
	for _, row := range []struct {
		name   string
		source image.Point
		box    image.Point
	}{
		{"a source covering the first box", image.Pt(1400, 900), testBoxes[0]},
		{"a source covering the second box", image.Pt(1400, 900), testBoxes[1]},
		{"a source narrower than the box", image.Pt(399, 300), testBoxes[0]},
		{"a source shorter than the box", image.Pt(400, 299), testBoxes[0]},
	} {
		t.Run(row.name, func(t *testing.T) {
			source := cover(photograph, row.source)
			body := shapedAnswer(source, row.box)

			failed := failtest.Run(t, func(t testing.TB) { assertShaped(t, body, source, row.box) })

			if failed {
				t.Errorf("assertShaped failed a body cut and encoded as served at %v from a %v source, want it to pass", row.box, row.source)
			}
		})
	}
}

func TestAssertShapedFailsABodyThatIsNotShapedAsServed(t *testing.T) {
	photograph, _ := phototest.Decoded(photographBytes(t))
	box := testBoxes[0]
	source := cover(photograph, image.Pt(1400, 900))
	exact := cover(source, box)
	for _, row := range []struct {
		name         string
		body         []byte
		underCeiling bool // the body is within the byte ceiling, so a failure shows the perceptual bound
	}{
		{"reencoded at quality 30", phototest.Encode(exact, 30), true},
		{"halved then enlarged", phototest.Encode(cover(cover(exact, box.Div(2)), box), 92), true},
		{"of the wrong extent", shapedAnswer(source, image.Pt(box.X-26, box.Y)), false},
		{"a PNG", phototest.Encode(exact, phototest.Lossless), false},
	} {
		t.Run(row.name, func(t *testing.T) {
			if row.underCeiling && overByteCeiling(row.body, box) {
				t.Fatal("the degraded body takes more than the byte ceiling, so a failure would not show the perceptual bound")
			}

			failed := failtest.Run(t, func(t testing.TB) { assertShaped(t, row.body, source, box) })

			if !failed {
				t.Errorf("assertShaped passed a body %s, want it failed", row.name)
			}
		})
	}
}

func TestRequireCheckCanFailStopsWhereTheFiguresDoNotHold(t *testing.T) {
	photograph, _ := phototest.Decoded(photographBytes(t))
	for _, row := range []struct {
		name       string
		box        image.Point
		bytesFirst bool // the box passes the byte check, so the stop is the perceptual one
	}{
		{"the byte ceiling, at 8 × 8", image.Pt(8, 8), false},
		{"the perceptual bound, at 200 × 150 where quality 30 still scores above it", image.Pt(200, 150), true},
	} {
		t.Run(row.name, func(t *testing.T) {
			if row.bytesFirst && overByteCeiling(phototest.Encode(cover(photograph, row.box), 92), row.box) {
				t.Fatalf("the photograph at quality 92 is over the byte ceiling at %v, so a stop would not show the perceptual bound", row.box)
			}

			stopped := failtest.Run(t, func(t testing.TB) { requireCheckCanFail(t, []image.Point{row.box}) })

			if !stopped {
				t.Errorf("requireCheckCanFail passed at %v, want it to stop: %s does not hold", row.box, row.name)
			}
		})
	}
}

func TestOverByteCeilingIsTrueForThePhotographAtQualityHundredAndFalseAtEightyFive(t *testing.T) {
	box := testBoxes[0]
	photograph, _ := phototest.Decoded(photographBytes(t))
	covered := cover(photograph, box)

	atHundred, atEightyFive := overByteCeiling(phototest.Encode(covered, 100), box), overByteCeiling(phototest.Encode(covered, 85), box)

	if !atHundred {
		t.Error("overByteCeiling = false for the photograph at quality 100, want true")
	}
	if atEightyFive {
		t.Error("overByteCeiling = true for the photograph at quality 85, want false")
	}
}
