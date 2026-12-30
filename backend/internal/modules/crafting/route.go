package crafting

import (
	"context"
	"math/rand/v2"
	"net/http"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/moodboard"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// Route is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the methods below to exist. Build
// one with NewRoute.
type Route struct {
	card upstream.Route[boundary.CraftingRequest, *boundary.CraftingPayload]
}

// NewRoute returns the module's route, answered over transport through two
// suppliers built from Config: one for the feeds, and one for the photos that
// holds no failure.
func NewRoute(transport http.RoundTripper) Route {
	p := &places{
		feeds:  upstream.NewSupplier(Config(), transport),
		photos: upstream.NewSupplier(photoConfig(), transport),
		board:  moodboard.New[boundary.CraftingPayload](len(crafts) * maxCount),
	}
	return Route{card: upstream.Route[boundary.CraftingRequest, *boundary.CraftingPayload]{
		Module: Module,
		Fetch:  p.serve,
		Write:  moodboard.Write[boundary.CraftingPayload],
	}}
}

// PostAPICrafting serves the schema's POST /api/crafting.
func (cr Route) PostAPICrafting(w http.ResponseWriter, r *http.Request) {
	cr.card.ServeHTTP(w, r)
}

// photoTarget is the address of the photo at path on the image host.
func photoTarget(path string) string { return "https://" + imageHost + path }

// places fills an empty place of a craft from its feed and a photo.
type places struct {
	feeds, photos *upstream.Supplier
	board         *moodboard.Board[boundary.CraftingPayload]
}

// serve answers the request's place with its held card, or fills the place. A nil card means the
// place has no project.
func (p *places) serve(ctx context.Context, request boundary.CraftingRequest) (*boundary.CraftingPayload, error) {
	craftIndex, err := validatePlace(request)
	if err != nil {
		return nil, upstream.Invalid(err.Error())
	}
	return p.board.Serve(ctx, craftIndex*maxCount+request.Position-1, request.Width, request.Height,
		func(ctx context.Context, f moodboard.Fill) (*boundary.CraftingPayload, error) {
			projects, err := upstream.Get(ctx, p.feeds, crafts[craftIndex].feedURL, parseFeed)
			if err != nil {
				return nil, err
			}
			options := candidates(projects, request.FromNewest, f.Done)
			if len(options) == 0 {
				return nil, nil
			}
			chosen := options[rand.IntN(len(options))] // #nosec G404 -- varies which project a display shows; no guess of it gains anything.

			shaped, err := upstream.Get(ctx, p.photos, photoTarget(chosen.photo), func(body []byte) ([]byte, error) {
				return photo.Process(body, request.Width, request.Height)
			})
			f.Record(chosen.photo, err)
			if err != nil {
				return nil, err
			}
			return &boundary.CraftingPayload{Title: chosen.title, MediaType: boundary.CraftingMediaTypeImageJpeg, Photo: shaped}, nil
		})
}
