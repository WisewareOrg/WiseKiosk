package crafting

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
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

// shorter is the length of the photo's shorter side.
func (e extent) shorter() int { return min(e.width, e.height) }

// decodedImage is what decoding a photo's bytes in full measured.
type decodedImage struct {
	format string
	extent
	err error
}

// decode decodes a photo's bytes in full, so a photo whose pixels do not decode is caught where
// reading its header alone would pass it.
func decode(body []byte) decodedImage {
	img, format, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return decodedImage{err: err}
	}
	bounds := img.Bounds()
	return decodedImage{format: format, extent: extent{bounds.Dx(), bounds.Dy()}}
}

// encoded is a real JPEG or PNG of w by h, encoded with the standard library.
func encoded(mediaType string, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 7), G: uint8(y * 5), B: uint8(x + y), A: 255})
		}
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

// declaring rewrites a small encoded image's header to declare w by h: a PNG's IHDR with its CRC
// recomputed, or a JPEG's SOF0. It is a decompression bomb: few bytes, large dimensions.
func declaring(body []byte, w, h int) []byte {
	out := bytes.Clone(body)
	if bytes.HasPrefix(out, []byte("\x89PNG\r\n\x1a\n")) {
		const ihdr = 8 + 8
		binary.BigEndian.PutUint32(out[ihdr:], uint32(w))
		binary.BigEndian.PutUint32(out[ihdr+4:], uint32(h))
		binary.BigEndian.PutUint32(out[ihdr+13:], crc32.ChecksumIEEE(out[ihdr-4:ihdr+13]))
		return out
	}
	for at := 2; at+9 <= len(out); at += 2 + int(binary.BigEndian.Uint16(out[at+2:])) {
		if out[at+1] == 0xC0 {
			binary.BigEndian.PutUint16(out[at+5:], uint16(h))
			binary.BigEndian.PutUint16(out[at+7:], uint16(w))
			return out
		}
	}
	panic("declaring: no SOF0 in the JPEG")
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
		{"a JPEG declaring past the bound", declaring(encoded("image/jpeg", 8, 8), 101, 19802), 2_000_002},
		{"a PNG declaring one pixel past", declaring(encoded("image/png", 8, 8), 3, 666667), 2_000_001},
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

// FuzzProcessPhoto drives processPhoto with bytes and a size (`check-fuzz`, docs/CI.md § Backend
// fuzz) and asserts it returns without panicking or hanging.
func FuzzProcessPhoto(f *testing.F) {
	f.Add(encoded("image/jpeg", 8, 8), 4)
	f.Add(encoded("image/png", 8, 8), 4)
	f.Add(declaring(encoded("image/png", 8, 8), 3, 666667), 4)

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
		format     string
		w, h, size int
		want       extent
	}{
		{"a JPEG portrait, shorter side one over the size", "image/jpeg", "jpeg", 61, 90, 60, extent{60, 89}},
		{"a JPEG landscape, several times the size", "image/jpeg", "jpeg", 361, 240, 60, extent{90, 60}},
		{"a JPEG portrait shorter than the size", "image/jpeg", "jpeg", 40, 70, 60, extent{40, 70}},
		{"a PNG landscape, shorter side one over the size", "image/png", "png", 90, 61, 60, extent{89, 60}},
		{"a PNG square, several times the size", "image/png", "png", 240, 240, 60, extent{60, 60}},
		{"a PNG declaring exactly the decode bound", "image/png", "png", 2000, 1000, ownSize, extent{2000, 1000}},
	} {
		t.Run(row.name, func(t *testing.T) {
			got, err := processPhoto(encoded(row.mediaType, row.w, row.h), row.size)

			if err != nil {
				t.Fatalf("processPhoto err = %v, want none", err)
			}
			if string(got.mediaType) != row.mediaType {
				t.Errorf("mediaType = %q, want %q", got.mediaType, row.mediaType)
			}
			decoded := decode(got.body)
			if decoded.err != nil {
				t.Fatalf("decoding the processed photo: err = %v, want none", decoded.err)
			}
			if decoded.format != row.format {
				t.Fatalf("decoded format = %q, want %q", decoded.format, row.format)
			}
			if decoded.extent != row.want {
				t.Errorf("decoded extent = %+v, want %+v", decoded.extent, row.want)
			}
		})
	}
}
