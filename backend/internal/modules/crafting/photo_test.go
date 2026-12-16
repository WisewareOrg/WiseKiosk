package crafting

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"runtime"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
)

// ownSize is a size above every staged photo's shorter side, so a photo comes out at its own
// dimensions.
const ownSize = 1 << 30

// extent names a photo's dimensions.
type extent struct{ width, height int }

// decoded is the format and dimensions of a photo's bytes decoded in full, or zero values where they
// do not decode, so a photo whose pixels do not decode is caught where its header alone would pass.
func decoded(body []byte) (string, extent) {
	img, format, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return "", extent{}
	}
	return format, extent{img.Bounds().Dx(), img.Bounds().Dy()}
}

// encoded is a real JPEG or PNG of w by h, encoded with the standard library.
func encoded(mediaType string, w, h int) []byte {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	var out bytes.Buffer
	var err error
	if mediaType == "image/png" {
		err = png.Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, nil)
	}
	if err != nil {
		panic(err)
	}
	return out.Bytes()
}

// bytesAllocatedBy is the heap bytes allocated while f runs.
func bytesAllocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestTST121_APhotoIsRefusedWhereItsBytesDoNotDecodeWholeOrItsHeaderPassesTheDecodeBound(t *testing.T) {
	jpg, png := encoded("image/jpeg", 80, 60), encoded("image/png", 80, 60)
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
		{"a JPEG past the bound", encoded("image/jpeg", 101, 19802), 2_000_002},
		{"a PNG one pixel past", encoded("image/png", 3, 666667), 2_000_001},
	} {
		t.Run(row.name, func(t *testing.T) {
			var err error
			allocated := bytesAllocatedBy(func() { _, err = processPhoto(row.body, ownSize) })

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
}

func TestTST122_ADeclarationWhosePixelsPassThirtyTwoBitsIsOverTheDecodeBound(t *testing.T) {
	if !overPixelBound(int64(65535), int64(65535)) {
		t.Error("overPixelBound(65535, 65535) = false, want true: the largest JPEG declaration is over the bound")
	}
}

// FuzzProcessPhoto drives processPhoto with bytes and a size (`check-fuzz`, docs/CI.md § Backend
// fuzz) and asserts it returns without panicking or hanging.
func FuzzProcessPhoto(f *testing.F) {
	f.Add(encoded("image/jpeg", 8, 8), 4)
	f.Add(encoded("image/png", 8, 8), 4)

	f.Fuzz(func(t *testing.T, body []byte, size int) {
		fuzztest.RunWithin(t, "FuzzProcessPhoto", func() error {
			_, _ = processPhoto(body, size)
			return nil
		})
	})
}

func TestTST120_APhotoComesOutWithItsShorterSideTheSizeAskedNeverEnlarged(t *testing.T) {
	for _, row := range []struct {
		name       string
		mediaType  string
		w, h, size int
		want       extent
	}{
		{"a JPEG portrait, shorter side one over the size", "image/jpeg", 61, 90, 60, extent{60, 89}},
		{"a JPEG landscape, several times the size", "image/jpeg", 361, 240, 60, extent{90, 60}},
		{"a JPEG portrait shorter than the size", "image/jpeg", 40, 70, 60, extent{40, 70}},
		{"a PNG landscape, shorter side one over the size", "image/png", 90, 61, 60, extent{89, 60}},
		{"a PNG square, several times the size", "image/png", 240, 240, 60, extent{60, 60}},
		{"a PNG declaring exactly the decode bound", "image/png", 2000, 1000, ownSize, extent{2000, 1000}},
	} {
		t.Run(row.name, func(t *testing.T) {
			got, err := processPhoto(encoded(row.mediaType, row.w, row.h), row.size)

			if err != nil {
				t.Fatalf("processPhoto err = %v, want none", err)
			}
			if string(got.mediaType) != row.mediaType {
				t.Errorf("mediaType = %q, want %q", got.mediaType, row.mediaType)
			}
			format, size := decoded(got.body)
			if "image/"+format != row.mediaType {
				t.Fatalf("decoded as %q, want %q", format, row.mediaType)
			}
			if size != row.want {
				t.Errorf("decoded extent = %+v, want %+v", size, row.want)
			}
		})
	}
}
