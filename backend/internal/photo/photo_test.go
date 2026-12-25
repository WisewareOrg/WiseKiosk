package photo

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"slices"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/phototest"
)

// bytesAllocatedBy is the heap bytes allocated while f runs.
func bytesAllocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestProcessDecodesAtThePixelBoundAndRefusesPastItAndPastThirtyTwoBits(t *testing.T) {
	jpg, png := phototest.Encode(t, phototest.Ramp(160, 120, 255), 75), phototest.Encode(t, phototest.Ramp(160, 120, 255), phototest.Lossless)
	widest := slices.Clone(jpg)
	frame := bytes.Index(widest, []byte{0xFF, 0xC0})
	copy(widest[frame+5:], []byte{0xFF, 0xFF, 0xFF, 0xFF})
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
		{"a JPEG past the bound", phototest.Encode(t, phototest.Ramp(101, 19802, 255), 75), 2_000_002},
		{"a PNG one pixel past", phototest.Encode(t, phototest.Ramp(1, maxPixels+1, 255), phototest.Lossless), maxPixels + 1},
		{"a JPEG declaring 65535 × 65535, the most its header holds", widest, 65535 * 65535},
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
	if _, err := Process(phototest.Encode(t, phototest.Ramp(1, maxPixels, 255), phototest.Lossless), 1, 1); err != nil {
		t.Errorf("a PNG declaring exactly the decode bound: Process err = %v, want none", err)
	}
}

func TestProcessRefusesAPhotoTooWideForAJPEGToHold(t *testing.T) {
	const jpegWidthLimit = 65535
	body := phototest.Encode(t, phototest.Ramp(jpegWidthLimit+1, 1, 255), phototest.Lossless)

	served, err := Process(body, jpegWidthLimit+1, 1)

	if err == nil {
		t.Fatalf("Process served %d bytes, want a refusal of a photo wider than a JPEG holds", len(served))
	}
}

// FuzzProcessPhoto drives Process with bytes and a box (`check-fuzz`, docs/CI.md § Backend
// fuzz) and asserts it returns without panicking or hanging, for every box a module admits.
func FuzzProcessPhoto(f *testing.F) {
	f.Add(phototest.Encode(f, phototest.Ramp(8, 8, 255), 75), 4, 4)
	f.Add(phototest.Encode(f, phototest.Ramp(8, 8, 255), phototest.Lossless), 4, 4)

	f.Fuzz(func(t *testing.T, body []byte, width, height int) {
		if width < 1 || height < 1 {
			return
		}
		fuzztest.RunWithin(t, "FuzzProcessPhoto", func() error {
			_, _ = Process(body, width, height) //nolint:errcheck // the target is judged by hang or panic, and Process refuses most inputs
			return nil
		})
	})
}

func TestProcessServesTheCentredCutAtTheBoxOrAsLargeAsTheSourceAllows(t *testing.T) {
	boxes := []image.Point{image.Pt(400, 300), image.Pt(600, 200)}
	for _, box := range boxes {
		for class, size := range map[string]image.Point{
			"wider than the box":              image.Pt(box.X*3/2, box.Y),
			"taller than the box":             image.Pt(box.X, box.Y*3/2),
			"of the box's ratio":              image.Pt(box.X*3/2, box.Y*3/2),
			"smaller than the box":            image.Pt(box.X*3/4, box.Y*3/4),
			"exactly the box":                 box,
			"one pixel wider than the box":    image.Pt(box.X+1, box.Y),
			"one pixel taller than the box":   image.Pt(box.X, box.Y+1),
			"one pixel narrower than the box": image.Pt(box.X-1, box.Y),
			"one pixel shorter than the box":  image.Pt(box.X, box.Y-1),
		} {
			source := cover(photograph(), size)
			for encoding, body := range map[string][]byte{"lossless": phototest.Encode(t, source, phototest.Lossless), "a JPEG over the ceiling": phototest.Encode(t, source, 100)} {
				t.Run(fmt.Sprintf("%v, %s, %s", box, class, encoding), func(t *testing.T) {
					if encoding != "lossless" && !overByteCeiling(body, size) {
						t.Fatal("the source at quality 100 is not over the ceiling")
					}

					served, err := Process(body, box.X, box.Y)

					if err != nil {
						t.Fatalf("Process err = %v, want none", err)
					}
					assertShaped(t, served, source, box)
				})
			}
		}
	}

	t.Run("a ramp keeps its centre band", func(t *testing.T) {
		box := boxes[0]
		source := phototest.Ramp(900, 300, 255)

		served, err := Process(phototest.Encode(t, source, phototest.Lossless), box.X, box.Y)
		photo, _ := phototest.Decoded(served)

		if err != nil {
			t.Fatalf("Process err = %v, want none", err)
		}
		// The cut spans columns 250 to 650 of 900, so its red runs from about 71 to about 184.
		left, right := color.RGBAModel.Convert(photo.At(0, 150)).(color.RGBA), color.RGBAModel.Convert(photo.At(box.X-1, 150)).(color.RGBA)
		if d := int(left.R) - 71; d < -12 || d > 12 {
			t.Errorf("the photo's left edge is red %d, want about 71: the cut is not the centre", left.R)
		}
		if d := int(right.R) - 184; d < -12 || d > 12 {
			t.Errorf("the photo's right edge is red %d, want about 184: the cut is not the centre", right.R)
		}
	})
}

// host is the image host the HostPath table is run against.
const host = "images.example"

func TestHostPathRefusesUserinfoAndAPortAndKeepsThePathsQuery(t *testing.T) {
	for _, address := range []string{
		"https://" + host + "@evil.example/a.jpg",
		"https://" + host + ":443/a.jpg",
		"http://" + host + "/a.jpg",
		"https://example.com/a.jpg",
		"https://evil.example/" + host + "/a.jpg",
		"https://" + host + ".evil.example/a.jpg",
		"https://127.0.0.1/a.jpg",
		"https://10.0.0.5/a.jpg",
		"https://93.184.216.34/a.jpg",
		"",
	} {
		if path, admitted := HostPath(address, host); admitted {
			t.Errorf("HostPath(%q, %q) admitted %q, want it refused", address, host, path)
		}
	}

	path, admitted := HostPath("https://IMAGES.Example/a.jpg?w=1", host)

	if !admitted {
		t.Error("the host in another letter case: HostPath refused it, want it admitted")
	}
	if path != "/a.jpg?w=1" {
		t.Errorf("the host in another letter case: HostPath = %q, want /a.jpg?w=1, its query kept", path)
	}
}
