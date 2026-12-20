package camping

import (
	"context"
	"math/rand/v2"
	"net/http"
	"slices"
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
		board:   moodboard.New[heldCard](maxCount),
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
	board           *moodboard.Board[heldCard]
	pick            func(n int) int

	// eligible is the campgrounds of the list answered at listAt; both are read and written inside a fill,
	// which the board runs exclusively.
	eligible []campground
	listAt   time.Time
}

// heldCard is a campground kept in its place: its text, the address of each of its photos in list
// order, and the shaped photo of each position asked so far, nil where none is held. Board hands out
// shallow copies, so a slice is cloned before it is written.
type heldCard struct {
	name, park, state, parkDescription, description string
	paths                                           []string
	shaped                                          [][]byte
}

// serve answers the request's place with its held card and the photo asked, or fills the place. A nil
// card means the place has no campground.
func (p *places) serve(ctx context.Context, request boundary.CampingRequest) (*boundary.CampingPayload, error) {
	if err := validatePlace(request); err != nil {
		return nil, upstream.Invalid(err.Error())
	}
	card, err := p.board.Amend(ctx, request.Position-1, request.Width, request.Height,
		func(ctx context.Context, f moodboard.Fill, held *heldCard) (*heldCard, error) {
			return p.fill(ctx, f, held, request)
		})
	if card == nil {
		return nil, err
	}
	return &boundary.CampingPayload{
		Name: card.name, Park: card.park, State: card.state, ParkDescription: card.parkDescription,
		Description: card.description, MediaType: boundary.CampingMediaTypeImagejpeg,
		Photo: card.answer(photoIndex(request, card)), PhotoCount: len(card.paths),
	}, nil
}

// photoIndex is the index of the photo the request names, a position past the last wrapping to the first.
func photoIndex(request boundary.CampingRequest, card *heldCard) int {
	return (request.PhotoPosition - 1) % len(card.paths)
}

// answer is the photo at index i where one is held, else the lowest held; a card is held only with one.
func (c *heldCard) answer(i int) []byte {
	if c.shaped[i] != nil {
		return c.shaped[i]
	}
	return slices.DeleteFunc(slices.Clone(c.shaped), func(b []byte) bool { return b == nil })[0]
}

// fill reads the campground of an empty place, draws one no place holds, and asks for the one photo the
// request names where the place holds none of it; an error of that photo fails an empty place, and a held
// one answers with a photo it holds.
func (p *places) fill(ctx context.Context, f moodboard.Fill, held *heldCard, request boundary.CampingRequest) (*heldCard, error) {
	if held == nil {
		drawn, err := p.draw(ctx, f)
		if drawn == nil || err != nil {
			return nil, err
		}
		held = drawn
	}
	i := photoIndex(request, held)
	if held.shaped[i] != nil || f.Done(held.paths[i]) {
		return held, nil
	}
	path := held.paths[i]
	body, err := upstream.Get(ctx, p.photos, photoTarget(path, photoWidth), func(body []byte) ([]byte, error) {
		return photo.Process(body, request.Width, request.Height)
	})
	f.Record(path, err)
	if err != nil {
		if !slices.ContainsFunc(held.shaped, func(b []byte) bool { return b != nil }) {
			return nil, err
		}
		return held, nil
	}
	held.shaped = slices.Clone(held.shaped)
	held.shaped[i] = body
	return held, nil
}

// draw reads the list where it is not held, draws a campground no place holds, and reads its park. A nil
// card means none is left.
func (p *places) draw(ctx context.Context, f moodboard.Fill) (*heldCard, error) {
	if p.listAt.IsZero() || time.Since(p.listAt) >= listHold {
		eligible, err := upstream.Get(ctx, p.records, listURL, parseCampgrounds)
		if err != nil {
			return nil, err
		}
		p.eligible, p.listAt = eligible, time.Now()
	}
	options := candidates(p.eligible, f.Done)
	if len(options) == 0 {
		return nil, nil
	}
	chosen := options[p.pick(len(options))]

	about, err := upstream.Get(ctx, p.records, parkURL(chosen.parkCode), parsePark)
	if err != nil {
		return nil, err
	}
	return &heldCard{
		name: trimName(chosen.name), park: about.name, state: stateOf(chosen, about),
		parkDescription: about.description, description: chosen.description,
		paths: chosen.photos, shaped: make([][]byte, len(chosen.photos)),
	}, nil
}
