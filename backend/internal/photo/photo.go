// Package photo shapes a photograph for a mood board: the box cut and scale, and the address check.
package photo

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	// The decoders registered here are the source types admitted, recorded in
	// docs/contracts/module-contract.md § Writing the module's requirements.
	_ "image/png"
	"math/bits"
	"net/url"
	"strings"

	"golang.org/x/image/draw"
)

// The figures photo processing runs under: the most pixels a photo may declare (a free choice
// recorded in docs/contracts/module-contract.md § Writing the module's requirements), and the
// quality a scaled JPEG is encoded at (a free choice, recorded in the same section).
const (
	maxPixels   = 2_000_000
	jpegQuality = 85
)

// errPixelBound is the refusal of a photo whose header declares more than maxPixels.
var errPixelBound = errors.New("the photo declares more pixels than the module decodes")

// overPixelBound reports whether a declared width by height exceeds maxPixels. The product is int64
// by signature, so it cannot wrap on a 32-bit host.
func overPixelBound(width, height int64) bool { return width*height > maxPixels }

// Process admits body as an image the registered decoders read, a JPEG or a PNG, that decodes
// in full within maxPixels, cuts the largest centred part with the box's proportions, scales it
// down to the box, and returns it as a JPEG. A photo is never enlarged: a cut smaller than the box
// is served at its own size. The caller guarantees both sides of the box are at least 1.
//
// The scaled image holds colour premultiplied by alpha, which is the photo composited over black, and
// a JPEG keeps no alpha, so a transparent area is served black.
func Process(body []byte, boxWidth, boxHeight int) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("the photo's header cannot be read: %w", err)
	}
	if overPixelBound(int64(config.Width), int64(config.Height)) {
		return nil, errPixelBound
	}
	img, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("the photo cannot be decoded: %w", err)
	}

	// The photo is wider than the box when W*boxHeight > H*boxWidth. The products are exact in 128
	// bits, because the box has no upper bound. Each quotient is at most the photo's own side.
	bounds := img.Bounds()
	photoWidth, photoHeight := uint64(bounds.Dx()), uint64(bounds.Dy()) // #nosec G115 -- a decoded image has non-negative extents
	hiWide, loWide := bits.Mul64(photoWidth, uint64(boxHeight))         // #nosec G115 -- the caller validates each box side at least 1
	hiTall, loTall := bits.Mul64(photoHeight, uint64(boxWidth))         // #nosec G115 -- the caller validates each box side at least 1
	cutWidth, cutHeight := bounds.Dx(), bounds.Dy()
	if hiWide > hiTall || hiWide == hiTall && loWide > loTall {
		quotient, _ := bits.Div64(hiTall, loTall, uint64(boxHeight)) // #nosec G115 -- the caller validates each box side at least 1
		cutWidth = int(max(quotient, 1))                             // #nosec G115 -- the quotient is at most the photo's own width
	} else {
		quotient, _ := bits.Div64(hiWide, loWide, uint64(boxWidth)) // #nosec G115 -- the caller validates each box side at least 1
		cutHeight = int(max(quotient, 1))                           // #nosec G115 -- the quotient is at most the photo's own height
	}
	left := bounds.Min.X + (bounds.Dx()-cutWidth)/2
	top := bounds.Min.Y + (bounds.Dy()-cutHeight)/2
	cut := image.Rect(left, top, left+cutWidth, top+cutHeight)

	// The served rectangle is never larger than the cut, which the pixel bound limits, so the
	// allocation is bounded whatever the box.
	served := image.Rect(0, 0, boxWidth, boxHeight)
	if cutWidth < boxWidth || cutHeight < boxHeight {
		served = image.Rect(0, 0, cutWidth, cutHeight)
	}
	out := image.NewRGBA(served)
	draw.BiLinear.Scale(out, served, img, cut, draw.Src, nil)

	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, out, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("the scaled photo cannot be encoded: %w", err)
	}
	return encoded.Bytes(), nil
}

// HostPath is the path, with any query, of an https address on host with no userinfo and no
// explicit port; it reports false for any other address.
func HostPath(raw, host string) (string, bool) {
	address, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || address.Scheme != "https" || address.User != nil || address.Port() != "" ||
		!strings.EqualFold(address.Hostname(), host) {
		return "", false
	}
	return address.RequestURI(), true
}
