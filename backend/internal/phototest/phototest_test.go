package phototest

import (
	"image"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/failtest"
)

// The two boxes crafting's TST154 case runs at: the bench's box, and the README's tallest third as
// the page asks it at device ratio 2.
var craftingBoxes = []image.Point{image.Pt(726, 490), image.Pt(1164, 509)}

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
	for _, box := range craftingBoxes {
		source := photographCoveringAbove(t, image.Pt(1400, 900))
		body := shapedAnswer(t, source, box)

		failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, body, source, box) })

		if failed {
			t.Errorf("AssertShaped failed a body cut and encoded as served at %v, want it to pass", box)
		}
	}
}

func TestAssertShapedFailsABodyReencodedAtQualityThirtyAndOneHalvedThenEnlarged(t *testing.T) {
	box := craftingBoxes[0]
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
	box := craftingBoxes[0]
	source := photographCoveringAbove(t, image.Pt(1400, 900))
	wrong := shapedAnswer(t, source, image.Pt(box.X-26, box.Y))

	failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, wrong, source, box) })

	if !failed {
		t.Errorf("AssertShaped passed a body of extent %v, want it failed: the extent at %v is %v", image.Pt(box.X-26, box.Y), box, box)
	}
}

func TestRequireCheckCanFailHoldsAtCraftingsBoxesAndStopsWhereTheFiguresDoNot(t *testing.T) {
	heldAtCrafting := !failtest.Run(t, func(t testing.TB) { RequireCheckCanFail(t, craftingBoxes) })

	stoppedAtASmallBox := failtest.Run(t, func(t testing.TB) { RequireCheckCanFail(t, []image.Point{image.Pt(8, 8)}) })

	if !heldAtCrafting {
		t.Error("RequireCheckCanFail failed at crafting's two boxes, want the calibration to hold where it was argued")
	}
	if !stoppedAtASmallBox {
		t.Error("RequireCheckCanFail passed at an 8 × 8 box, want it to stop where the figures do not hold")
	}
}

func TestOverByteCeilingIsTrueForThePhotographAtQualityHundredAndFalseAtEightyFive(t *testing.T) {
	box := craftingBoxes[0]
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
	box := craftingBoxes[0]
	source := photographCoveringAbove(t, image.Pt(1400, 900))
	png := Encode(Cover(source, box), Lossless)

	failed := failtest.Run(t, func(t testing.TB) { AssertShaped(t, png, source, box) })

	if !failed {
		t.Error("AssertShaped passed a PNG, want it failed: the answer must be a JPEG")
	}
}

func TestAssertShapedPassesASourceSmallerThanTheBoxAnsweredAtItsOwnLargestCut(t *testing.T) {
	box := craftingBoxes[0]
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
