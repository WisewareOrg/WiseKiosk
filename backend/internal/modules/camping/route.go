package camping

import (
	"cmp"
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/moodboard"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// CampingRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the methods below to exist. Build
// one with NewRoute.
type CampingRoute struct {
	card upstream.Route[boundary.CampingRequest, *boundary.CampingPayload]
}

// NewRoute returns the module's route, answered over transport through two
// suppliers built from Config: one for the list and the parks, and one for the
// photos that holds no failure.
func NewRoute(transport http.RoundTripper) CampingRoute { return newRoute(transport, rand.IntN) }

// newRoute is NewRoute with the draw of a campground from the options left given.
func newRoute(transport http.RoundTripper, pick func(n int) int) CampingRoute {
	p := &places{
		records: upstream.NewSupplier(Config(), transport),
		photos:  upstream.NewSupplier(photoConfig(), transport),
		board:   moodboard.New[boundary.CampingPayload](maxCount),
		pick:    pick,
	}
	return CampingRoute{card: upstream.Route[boundary.CampingRequest, *boundary.CampingPayload]{
		Module: Module,
		Fetch:  p.serve,
		Write:  moodboard.Write[boundary.CampingPayload],
	}}
}

// PostApiCamping serves the schema's POST /api/camping.
func (cr CampingRoute) PostApiCamping(w http.ResponseWriter, r *http.Request) {
	cr.card.ServeHTTP(w, r)
}

// places fills an empty place with a campground drawn from those no place holds.
type places struct {
	records, photos *upstream.Supplier
	board           *moodboard.Board[boundary.CampingPayload]
	pick            func(n int) int

	// eligible is the campgrounds of the list answered at listAt; both are read and written inside a fill,
	// which the board runs exclusively.
	eligible []campground
	listAt   time.Time
}

// serve answers the request's place with its held card, or fills the place. A nil card means the
// place has no campground.
func (p *places) serve(ctx context.Context, request boundary.CampingRequest) (*boundary.CampingPayload, error) {
	if err := validatePlace(request); err != nil {
		return nil, upstream.Invalid(err.Error())
	}
	card, err := p.board.Serve(ctx, request.Position-1, request.Width, request.Height,
		func(ctx context.Context, f moodboard.Fill) (*boundary.CampingPayload, error) {
			return p.fill(ctx, f, request)
		})
	if card != nil {
		card.Photos = card.Photos[:min(request.Photos, len(card.Photos))]
	}
	return card, err
}

// fill draws a campground no place holds and shapes its card.
func (p *places) fill(ctx context.Context, f moodboard.Fill, request boundary.CampingRequest) (*boundary.CampingPayload, error) {
	if p.listAt.IsZero() || time.Since(p.listAt) >= listHold {
		eligible, err := upstream.Get(ctx, p.records, listURL, parseCampgrounds)
		if err != nil {
			return nil, err
		}
		p.eligible, p.listAt = eligible, time.Now()
	}
	options := candidates(p.eligible, request.Photos, f.Done)
	if len(options) == 0 {
		return nil, nil
	}
	chosen := options[p.pick(len(options))]

	about, err := upstream.Get(ctx, p.records, parkURL(chosen.parkCode), parsePark)
	if err != nil {
		return nil, err
	}

	var shaped [][]byte
	var first error
	for _, path := range chosen.photos[:min(request.Photos, len(chosen.photos))] {
		body, err := upstream.Get(ctx, p.photos, photoTarget(path, photoWidth), func(body []byte) ([]byte, error) {
			return photo.Process(body, request.Width, request.Height)
		})
		f.Record(path, err)
		if err != nil {
			first = cmp.Or(first, err)
			// A timeout has cost the supplier's whole deadline with the board's lock held, so the fill
			// stops rather than spend another deadline on the next photo.
			var failure *upstream.Error
			if errors.As(err, &failure) && failure.Outcome == upstream.Timeout {
				break
			}
			continue
		}
		shaped = append(shaped, body)
	}
	if len(shaped) == 0 {
		return nil, first
	}
	return &boundary.CampingPayload{
		Name: trimName(chosen.name), Park: about.name, State: stateOf(chosen, about),
		ParkDescription: about.description, Description: chosen.description,
		MediaType: boundary.CampingMediaTypeImagejpeg, Photos: shaped,
	}, nil
}
