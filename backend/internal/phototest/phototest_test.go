package phototest

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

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

func TestPastDecodeBoundDeclaresOnePixelPastTheBound(t *testing.T) {
	config, _, err := image.DecodeConfig(bytes.NewReader(PastDecodeBound()))

	if err != nil {
		t.Fatalf("PastDecodeBound does not decode its header: %v", err)
	}
	if got := config.Width * config.Height; got != 2_000_001 {
		t.Errorf("PastDecodeBound declares %d pixels, want 2,000,001", got)
	}
}
