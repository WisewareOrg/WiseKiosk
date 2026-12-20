package photo

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
)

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

func TestTST155_APhotoIsDecodedOnlyWholeAndWithinTheDecodeBound(t *testing.T) {
	jpg, png := phototest.Encode(phototest.Ramp(160, 120, 255), 75), phototest.Encode(phototest.Ramp(160, 120, 255), phototest.Lossless)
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
		{"a JPEG past the bound", phototest.Encode(phototest.Ramp(101, 19802, 255), 75), 2_000_002},
		{"a PNG one pixel past", phototest.Encode(phototest.Ramp(3, 666667, 255), phototest.Lossless), 2_000_001},
	} {
		t.Run(row.name, func(t *testing.T) {
			var err error
			allocated := bytesAllocatedBy(func() { _, err = Process(row.body, 1, 1) })

			if err == nil {
				t.Fatal("Process err = nil, want a refusal")
			}
			if row.pixels == 0 {
				return
			}
			if !errors.Is(err, errPixelBound) {
				t.Errorf("Process err = %v, want errPixelBound", err)
			}
			if allocated >= row.pixels {
				t.Errorf("allocated %d B, want fewer than the %d B the declared pixels would take", allocated, row.pixels)
			}
		})
	}
	if _, err := Process(phototest.Encode(phototest.Ramp(2000, 1000, 255), phototest.Lossless), 1, 1); err != nil {
		t.Errorf("a PNG declaring exactly the decode bound: Process err = %v, want none", err)
	}
}

func TestTST155_ADeclarationWhosePixelsPassThirtyTwoBitsIsOverTheDecodeBound(t *testing.T) {
	if !overPixelBound(int64(65535), int64(65535)) {
		t.Error("overPixelBound(65535, 65535) = false, want true: the largest JPEG declaration is over the bound")
	}
}

// FuzzProcessPhoto drives Process with bytes and a box (`check-fuzz`, docs/CI.md § Backend
// fuzz) and asserts it returns without panicking or hanging, for every box a module admits.
func FuzzProcessPhoto(f *testing.F) {
	f.Add(phototest.Encode(phototest.Ramp(8, 8, 255), 75), 4, 4)
	f.Add(phototest.Encode(phototest.Ramp(8, 8, 255), phototest.Lossless), 4, 4)

	f.Fuzz(func(t *testing.T, body []byte, width, height int) {
		if width < 1 || height < 1 {
			return
		}
		fuzztest.RunWithin(t, "FuzzProcessPhoto", func() error {
			_, _ = Process(body, width, height)
			return nil
		})
	})
}

func TestProcessPhotoServesTheBoxCutFromTheCentreAtTheExtremesAsAJPEGAtQuality85OverBlack(t *testing.T) {
	atQuality85 := quantisation(phototest.Encode(phototest.Ramp(8, 8, 255), 85))
	for _, row := range []struct {
		name          string
		source        image.Image
		width, height int
		want          image.Point
	}{
		{"a box one pixel wide", phototest.Ramp(400, 300, 255), 1, 100_000, image.Pt(1, 300)},
		{"a box one pixel high", phototest.Ramp(400, 300, 255), 100_000, 1, image.Pt(400, 1)},
		{"a box larger than any photo", phototest.Ramp(400, 300, 255), math.MaxInt, math.MaxInt, image.Pt(300, 300)},
		{"a transparent photo", phototest.Ramp(16, 16, 0), 8, 8, image.Pt(8, 8)},
		{"a half-transparent photo", phototest.Ramp(16, 16, 128), 8, 8, image.Pt(8, 8)},
	} {
		t.Run(row.name, func(t *testing.T) {
			served, err := Process(phototest.Encode(row.source, phototest.Lossless), row.width, row.height)
			photo, format := phototest.Decoded(served)

			if err != nil {
				t.Fatalf("Process err = %v, want none", err)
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

// host is the image host the HostPath table is run against.
const host = "images.example"

// TST093<!-- A photo is fetched only for a post in its craft's window, at an https address on the source's image host -->
func TestHostPathAdmitsOnlyAnHTTPSAddressOnItsHostWithNoUserinfoOrPort(t *testing.T) {
	for _, address := range []string{
		"http://" + host + "/a.jpg",
		"https://127.0.0.1/a.jpg",
		"https://10.0.0.5/a.jpg",
		"https://" + host + "@evil.example/a.jpg",
		"https://" + host + ".evil.example/a.jpg",
		"https://" + host + ":8443/a.jpg",
		"https://" + host + ":443/a.jpg",
		"https://example.com/a.jpg",
		"https://93.184.216.34/a.jpg",
		"",
	} {
		if path, admitted := HostPath(address, host); admitted {
			t.Errorf("HostPath(%q, %q) admitted %q, want it refused", address, host, path)
		}
	}

	path, admitted := HostPath("https://IMAGES.Example/a.jpg?w=1", host)

	if !admitted || path != "/a.jpg?w=1" {
		t.Errorf("the host in another letter case: HostPath = %q, %t, want /a.jpg?w=1 admitted, its query kept", path, admitted)
	}
}

// TestEachPhotoIsServedAtItsBoxOrAsLargeAsItsSourceAllowsWithinThePerceptualBoundAndTheByteCeiling
// runs Process at two boxes of unlike shape, each over a photograph larger than the box on both sides,
// on one side only, one pixel larger, exactly its size and one pixel narrower or shorter, as a lossless
// image and as a JPEG over the byte ceiling.
func TestEachPhotoIsServedAtItsBoxOrAsLargeAsItsSourceAllowsWithinThePerceptualBoundAndTheByteCeiling(t *testing.T) {
	photograph, _ := phototest.Decoded(photographBytes(t))
	a, b := image.Pt(400, 300), image.Pt(600, 200)
	requireCheckCanFail(t, []image.Point{a, b})
	for _, box := range []struct {
		at      image.Point
		sources map[string]image.Point
	}{
		{a, map[string]image.Point{"larger on both sides": {600, 450}, "larger on one side only": {400, 500},
			"one pixel larger on one side": {401, 300}, "exactly its size": a, "one pixel narrower": {399, 300}, "one pixel shorter": {400, 299}}},
		{b, map[string]image.Point{"larger on both sides": {900, 300}, "larger on one side only": {600, 400},
			"one pixel larger on one side": {601, 200}, "exactly its size": b, "one pixel narrower": {599, 200}, "one pixel shorter": {600, 199}}},
	} {
		for class, size := range box.sources {
			source := cover(photograph, size)
			for encoding, body := range map[string][]byte{"lossless": phototest.Encode(source, phototest.Lossless), "a JPEG over the ceiling": phototest.Encode(source, 100)} {
				t.Run(fmt.Sprintf("%v, %s, %s", box.at, class, encoding), func(t *testing.T) {
					if encoding != "lossless" && !overByteCeiling(body, size) {
						t.Fatal("the source at quality 100 is not over the ceiling")
					}

					served, err := Process(body, box.at.X, box.at.Y)

					if err != nil {
						t.Fatalf("Process err = %v, want none", err)
					}
					assertShaped(t, served, source, box.at)
				})
			}
		}
	}
}
