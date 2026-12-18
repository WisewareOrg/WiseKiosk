package crafting

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
)

// The figures photo processing runs under: the most pixels a photo may declare (a free choice
// recorded in docs/contracts/module-contract.md § Writing the module's requirements), and the
// quality a scaled JPEG is encoded at.
const (
	maxPixels   = 2_000_000
	jpegQuality = 85
)

// errPixelBound is the refusal of a photo whose header declares more than maxPixels.
var errPixelBound = errors.New("the photo declares more pixels than the module decodes")

// photo is a photo's bytes with the media type they give.
type photo struct {
	mediaType boundary.CraftingMediaType
	body      []byte
}

// overPixelBound reports whether a declared width by height exceeds maxPixels. The product is int64
// by signature, so it cannot wrap on a 32-bit host.
func overPixelBound(width, height int64) bool { return width*height > maxPixels }

// processPhoto admits body as a JPEG or a PNG that decodes in full within maxPixels. A photo whose
// shorter side is at most size is returned as fetched; otherwise it is scaled so the shorter side
// is size, its aspect kept, and encoded in its own type. A photo is never enlarged.
func processPhoto(body []byte, boxWidth, boxHeight int) (photo, error) {
	size := min(boxWidth, boxHeight)
	mediaType, err := photoType(body)
	if err != nil {
		return photo{}, err
	}
	decodeConfig, decode := jpeg.DecodeConfig, jpeg.Decode
	if mediaType == boundary.Imagepng {
		decodeConfig, decode = png.DecodeConfig, png.Decode
	}

	config, err := decodeConfig(bytes.NewReader(body))
	if err != nil {
		return photo{}, fmt.Errorf("the photo's header cannot be read: %w", err)
	}
	if overPixelBound(int64(config.Width), int64(config.Height)) {
		return photo{}, errPixelBound
	}
	img, err := decode(bytes.NewReader(body))
	if err != nil {
		return photo{}, fmt.Errorf("the photo cannot be decoded: %w", err)
	}

	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	short, long := min(width, height), max(width, height)
	if short <= size {
		return photo{mediaType: mediaType, body: body}, nil
	}

	// short > size here, so long*size < long*short <= maxPixels and the product fits a 32-bit int.
	scaled := (long*size + short/2) / short
	target := image.Rect(0, 0, size, scaled)
	if width > height {
		target = image.Rect(0, 0, scaled, size)
	}
	out := image.NewRGBA(target)
	draw.BiLinear.Scale(out, target, img, bounds, draw.Src, nil)

	var encoded bytes.Buffer
	if mediaType == boundary.Imagepng {
		err = png.Encode(&encoded, out)
	} else {
		err = jpeg.Encode(&encoded, out, &jpeg.Options{Quality: jpegQuality})
	}
	if err != nil {
		return photo{}, fmt.Errorf("the scaled photo cannot be encoded: %w", err)
	}
	return photo{mediaType: mediaType, body: encoded.Bytes()}, nil
}
