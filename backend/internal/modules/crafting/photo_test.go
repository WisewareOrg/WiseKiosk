package crafting

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"runtime"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
)

// lossless asks encode for a PNG.
const lossless = 0

// encode is img as a PNG where quality is lossless, or else as a JPEG at quality, encoded with the
// standard library.
func encode(img image.Image, quality int) []byte {
	var out bytes.Buffer
	err := png.Encode(&out, img)
	if quality != lossless {
		out.Reset()
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		panic(err)
	}
	return out.Bytes()
}

// ramp is a w by h image whose red rises left to right and green top to bottom, at opacity alpha,
// so the colour at a served photo's middle says where its cut was taken.
func ramp(w, h int, alpha uint8) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(255 * x / w), G: uint8(255 * y / h), A: alpha})
		}
	}
	return img
}

// decoded is a photo's bytes decoded in full and the format they decode as, or an empty image and ""
// where they do not decode, so a photo whose pixels do not decode is caught where its header alone
// would pass.
func decoded(body []byte) (image.Image, string) {
	img, format, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return image.Rectangle{}, ""
	}
	return img, format
}

// middle is img's colour at its middle, composited over black.
func middle(img image.Image) color.RGBA {
	b := img.Bounds()
	return color.RGBAModel.Convert(img.At((b.Min.X+b.Max.X)/2, (b.Min.Y+b.Max.Y)/2)).(color.RGBA)
}

// quantisation is a JPEG's quantisation tables: what follows its opening marker up to its frame.
func quantisation(jpg []byte) []byte { return jpg[2:bytes.Index(jpg, []byte{0xFF, 0xC0})] }

// bytesAllocatedBy is the heap bytes allocated while f runs.
func bytesAllocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestTST122_APhotoIsDecodedOnlyWholeAndWithinTheDecodeBound(t *testing.T) {
	jpg, png := encode(ramp(160, 120, 255), 75), encode(ramp(160, 120, 255), lossless)
	for _, cut := range [][]byte{jpg[:len(jpg)/2], png[:len(png)/2]} {
		if _, _, err := image.DecodeConfig(bytes.NewReader(cut)); err != nil {
			t.Fatalf("a body cut in half no longer keeps its header: %v", err)
		}
	}
	for _, row := range []struct {
		name   string
		body   []byte
		pixels uint64 // the bytes the declared pixels would take, where the header passes the bound
	}{
		{"a JPEG cut off after its header", jpg[:len(jpg)/2], 0},
		{"a PNG cut off after its header", png[:len(png)/2], 0},
		{"a JPEG opening, unreadable header", []byte("\xFF\xD8\xFF\xE0 not a header"), 0},
		{"a PNG signature, unreadable header", []byte("\x89PNG\r\n\x1a\n not a header"), 0},
		{"a body shorter than a JPEG's opening", []byte("\xFF\xD8"), 0},
		{"an empty body", nil, 0},
		{"a GIF", []byte("GIF89a not a picture"), 0},
		{"a JPEG past the bound", encode(ramp(101, 19802, 255), 75), 2_000_002},
		{"a PNG one pixel past", encode(ramp(3, 666667, 255), lossless), 2_000_001},
	} {
		t.Run(row.name, func(t *testing.T) {
			var err error
			allocated := bytesAllocatedBy(func() { _, err = processPhoto(row.body, 1, 1) })

			if err == nil {
				t.Fatal("processPhoto err = nil, want a refusal")
			}
			if row.pixels == 0 {
				return
			}
			if !errors.Is(err, errPixelBound) {
				t.Errorf("processPhoto err = %v, want errPixelBound", err)
			}
			if allocated >= row.pixels {
				t.Errorf("allocated %d B, want fewer than the %d B the declared pixels would take", allocated, row.pixels)
			}
		})
	}
	if _, err := processPhoto(encode(ramp(2000, 1000, 255), lossless), 1, 1); err != nil {
		t.Errorf("a PNG declaring exactly the decode bound: processPhoto err = %v, want none", err)
	}
}

func TestTST122_ADeclarationWhosePixelsPassThirtyTwoBitsIsOverTheDecodeBound(t *testing.T) {
	if !overPixelBound(int64(65535), int64(65535)) {
		t.Error("overPixelBound(65535, 65535) = false, want true: the largest JPEG declaration is over the bound")
	}
}

// FuzzProcessPhoto drives processPhoto with bytes and a box (`check-fuzz`, docs/CI.md § Backend
// fuzz) and asserts it returns without panicking or hanging, for every box validatePlace admits.
func FuzzProcessPhoto(f *testing.F) {
	f.Add(encode(ramp(8, 8, 255), 75), 4, 4)
	f.Add(encode(ramp(8, 8, 255), lossless), 4, 4)

	f.Fuzz(func(t *testing.T, body []byte, width, height int) {
		if width < 1 || height < 1 {
			return
		}
		fuzztest.RunWithin(t, "FuzzProcessPhoto", func() error {
			_, _ = processPhoto(body, width, height)
			return nil
		})
	})
}

func TestProcessPhotoServesTheBoxCutFromTheCentreAtTheExtremesAsAJPEGAtQuality85OverBlack(t *testing.T) {
	atQuality85 := quantisation(encode(ramp(8, 8, 255), 85))
	for _, row := range []struct {
		name          string
		source        image.Image
		width, height int
		want          image.Point
	}{
		{"a box one pixel wide", ramp(400, 300, 255), 1, 100_000, image.Pt(1, 300)},
		{"a box one pixel high", ramp(400, 300, 255), 100_000, 1, image.Pt(400, 1)},
		{"a box larger than any photo", ramp(400, 300, 255), math.MaxInt, math.MaxInt, image.Pt(300, 300)},
		{"a transparent photo", ramp(16, 16, 0), 8, 8, image.Pt(8, 8)},
		{"a half-transparent photo", ramp(16, 16, 128), 8, 8, image.Pt(8, 8)},
	} {
		t.Run(row.name, func(t *testing.T) {
			served, err := processPhoto(encode(row.source, lossless), row.width, row.height)
			photo, format := decoded(served)

			if err != nil {
				t.Fatalf("processPhoto err = %v, want none", err)
			}
			if format != "jpeg" {
				t.Fatalf("the photo decodes as %q, want a JPEG", format)
			}
			if got := photo.Bounds().Size(); got != row.want {
				t.Errorf("the photo is %v, want %v", got, row.want)
			}
			if !bytes.Equal(quantisation(served), atQuality85) {
				t.Error("the photo's quantisation tables are not Go's at quality 85")
			}
			got, want := middle(photo), middle(row.source)
			for _, d := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
				if d < -10 || d > 10 {
					t.Errorf("the photo's middle is %v, want within 10 levels of the source's over black, %v", got, want)
					break
				}
			}
		})
	}
}
