package phototest

import (
	"image"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/failtest"
)

// The two boxes the element's own tests run at.
var testBoxes = []image.Point{image.Pt(400, 300), image.Pt(600, 200)}

// shapedAnswer is what a module serves for source at box: the source cut to the box and encoded as
// a JPEG at quality 85.
func shapedAnswer(t *testing.T, source image.Image, box image.Point) []byte {
	t.Helper()
	return Encode(Cover(source, largestWithin(source.Bounds().Size(), box)), 85)
}

func photographCoveringAbove(t *testing.T, size image.Point) image.Image {
	t.Helper()
	photograph, _ := Decoded(Photograph(t))
	return Cover(photograph, size)
}

func TestAssertShapedPassesABodyCutAndEncodedAsAModuleServesIt(t *testing.T) {
	for _, box := range testBoxes {
		source := photographCoveringAbove(t, image.Pt(1400, 900))
		body := shapedAnswer(t, source, box)

		failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, body, source, box) })

		if failed {
			t.Errorf("AssertShaped failed a body cut and encoded as served at %v, want it to pass", box)
		}
	}
}

func TestAssertShapedFailsABodyReencodedAtQualityThirtyAndOneHalvedThenEnlarged(t *testing.T) {
	box := testBoxes[0]
	source := photographCoveringAbove(t, image.Pt(1400, 900))
	exact := Cover(source, box)
	for name, body := range map[string][]byte{
		"at quality 30":        Encode(exact, 30),
		"halved then enlarged": Encode(Cover(Cover(exact, box.Div(2)), box), 92),
	} {
		t.Run(name, func(t *testing.T) {
			if OverByteCeiling(body, box) {
				t.Fatalf("the degraded body takes more than the byte ceiling, so a failure would not show the perceptual bound")
			}

			failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, body, source, box) })

			if !failed {
				t.Errorf("AssertShaped passed a body %s, want it failed under the perceptual bound", name)
			}
		})
	}
}

func TestAssertShapedFailsABodyOfTheWrongExtent(t *testing.T) {
	box := testBoxes[0]
	source := photographCoveringAbove(t, image.Pt(1400, 900))
	wrong := shapedAnswer(t, source, image.Pt(box.X-26, box.Y))

	failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, wrong, source, box) })

	if !failed {
		t.Errorf("AssertShaped passed a body of extent %v, want it failed: the extent at %v is %v", image.Pt(box.X-26, box.Y), box, box)
	}
}

func TestRequireCheckCanFailStopsWhereTheFiguresDoNotHold(t *testing.T) {
	for _, row := range []struct {
		name       string
		box        image.Point
		bytesFirst bool // the box passes the byte check, so the stop is the perceptual one
	}{
		{"the byte ceiling, at 8 × 8", image.Pt(8, 8), false},
		{"the perceptual bound, at 200 × 150 where quality 30 still scores above it", image.Pt(200, 150), true},
	} {
		t.Run(row.name, func(t *testing.T) {
			if row.bytesFirst {
				photograph, _ := Decoded(Photograph(t))
				if OverByteCeiling(Encode(Cover(photograph, row.box), 92), row.box) {
					t.Fatalf("the photograph at quality 92 is over the byte ceiling at %v, so a stop would not show the perceptual bound", row.box)
				}
			}
			stopped := failtest.Run(t, func(t testing.TB) { RequireCheckCanFail(t, []image.Point{row.box}) })

			if !stopped {
				t.Errorf("RequireCheckCanFail passed at %v, want it to stop: %s does not hold", row.box, row.name)
			}
		})
	}
}

func TestOverByteCeilingIsTrueForThePhotographAtQualityHundredAndFalseAtEightyFive(t *testing.T) {
	box := testBoxes[0]
	photograph := photographCoveringAbove(t, box)

	atHundred, atEightyFive := OverByteCeiling(Encode(photograph, 100), box), OverByteCeiling(Encode(photograph, 85), box)

	if !atHundred {
		t.Error("OverByteCeiling = false for the photograph at quality 100, want true")
	}
	if atEightyFive {
		t.Error("OverByteCeiling = true for the photograph at quality 85, want false")
	}
}

func TestAssertShapedFailsABodyThatIsNotAJPEG(t *testing.T) {
	box := testBoxes[0]
	source := photographCoveringAbove(t, image.Pt(1400, 900))
	png := Encode(Cover(source, box), Lossless)

	failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, png, source, box) })

	if !failed {
		t.Error("AssertShaped passed a PNG, want it failed: the answer must be a JPEG")
	}
}

func TestAssertShapedPassesASourceSmallerThanTheBoxAnsweredAtItsOwnLargestCut(t *testing.T) {
	box := testBoxes[0]
	for name, size := range map[string]image.Point{"narrower in proportion": {725, 600}, "wider in proportion": {600, 300}} {
		t.Run(name, func(t *testing.T) {
			source := photographCoveringAbove(t, size)
			body := shapedAnswer(t, source, box)

			failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, body, source, box) })

			if failed {
				t.Errorf("AssertShaped failed a %v source answered at its largest cut within %v, want it to pass", size, box)
			}
		})
	}
}
