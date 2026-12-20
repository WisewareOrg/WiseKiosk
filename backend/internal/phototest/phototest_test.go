package phototest

import (
	"image"
	"image/color"
	"testing"
)

func TestEncodeMakesAPNGAtLosslessAndAJPEGAtAQualityAndDecodedReadsEachBack(t *testing.T) {
	for _, row := range []struct {
		name    string
		quality int
		want    string
	}{
		{"a PNG at Lossless", Lossless, "png"},
		{"a JPEG at a quality", 75, "jpeg"},
	} {
		t.Run(row.name, func(t *testing.T) {
			img, format := Decoded(Encode(Ramp(16, 12, 255), row.quality))

			if format != row.want {
				t.Errorf("Decoded reports %q, want %q", format, row.want)
			}
			if got := img.Bounds().Size(); got != image.Pt(16, 12) {
				t.Errorf("the image decodes at %v, want 16x12", got)
			}
		})
	}
}

func TestRampRisesInRedLeftToRightAndInGreenTopToBottomAtItsOpacity(t *testing.T) {
	img := Ramp(100, 50, 200)

	for _, row := range []struct {
		at   image.Point
		want color.NRGBA
	}{
		{image.Pt(0, 0), color.NRGBA{R: 0, G: 0, A: 200}},
		{image.Pt(50, 0), color.NRGBA{R: 127, G: 0, A: 200}},
		{image.Pt(0, 25), color.NRGBA{R: 0, G: 127, A: 200}},
	} {
		if got := color.NRGBAModel.Convert(img.At(row.at.X, row.at.Y)); got != row.want {
			t.Errorf("Ramp at %v = %v, want %v", row.at, got, row.want)
		}
	}
}

func TestDecodedReportsNoFormatForABodyWhoseHeaderPassesButWhosePixelsDoNotDecode(t *testing.T) {
	whole := Encode(Ramp(160, 120, 255), Lossless)

	img, format := Decoded(whole[:len(whole)/2])

	if format != "" || !img.Bounds().Empty() {
		t.Errorf("Decoded of a PNG cut in half reports %q and an image of %v, want no format and an empty image", format, img.Bounds())
	}
}
