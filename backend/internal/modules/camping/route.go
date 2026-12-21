package camping

import (
	"cmp"
	"context"
	"errors"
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
		board:   moodboard.New[held](maxCount),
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
	board           *moodboard.Board[held]
	pick            func(n int) int

	// eligible is the campgrounds of the list answered at listAt; both are read and written inside a fill,
	// which the board runs exclusively.
	eligible []campground
	listAt   time.Time
}

// held is a campground kept in its place: its card without photos, its photos' paths in the source's
// list order, and each path's shaped photo, nil until it lands.
type held struct {
	card   boundary.CampingPayload
	paths  []string
	shaped [][]byte
}

// serve answers the request's place with its held card, asking again for any photo it names that has
// not landed, or fills the place. A nil card means the place has no campground.
func (p *places) serve(ctx context.Context, request boundary.CampingRequest) (*boundary.CampingPayload, error) {
	if err := validatePlace(request); err != nil {
		return nil, upstream.Invalid(err.Error())
	}
	waiting := func() bool { return ctx.Err() == nil }
	h, err := p.board.Amend(ctx, request.Position-1, request.Width, request.Height,
		func(ctx context.Context, f moodboard.Fill, h *held) (*held, error) {
			return p.fill(ctx, f, h, request, waiting)
		})
	if h == nil {
		return nil, err
	}
	card := h.card
	for _, body := range h.shaped {
		if body != nil && len(card.Photos) < request.Photos {
			card.Photos = append(card.Photos, body)
		}
	}
	return &card, nil
}

// fill draws a campground no place holds when h is nil, and otherwise takes h; then asks, in list
// order, for each photo the request names that has not landed and the mood board's record does not
// hold. A held card's failed retry leaves it as it was. waiting reports whether the page still waits
// for the place; it stands in for the request's context, which fill must not be handed.
func (p *places) fill(ctx context.Context, f moodboard.Fill, h *held, request boundary.CampingRequest, waiting func() bool) (*held, error) {
	if h == nil {
		var err error
		if h, err = p.draw(ctx, f, request); h == nil {
			return nil, err
		}
	} else {
		// Answers already handed out read the held slice outside the board's lock.
		h.shaped = slices.Clone(h.shaped)
	}

	var first error
	for i, path := range h.paths[:min(request.Photos, len(h.paths))] {
		if h.shaped[i] != nil {
			continue
		}
		if f.Done(path) {
			continue
		}
		body, err := upstream.Get(ctx, p.photos, photoTarget(path), func(body []byte) ([]byte, error) {
			return photo.Process(body, request.Width, request.Height)
		})
		f.Record(path, err)
		if err != nil {
			first = cmp.Or(first, err)
			// A place with a photo in hand returns it, and the photos not asked for are asked for on the
			// place's next request; with none in hand, and the page still waiting, the next photo may land.
			var failure *upstream.Error
			if errors.As(err, &failure) && failure.Outcome == upstream.Timeout &&
				(slices.ContainsFunc(h.shaped, landed) || !waiting()) {
				break
			}
			continue
		}
		h.shaped[i] = body
	}
	if !slices.ContainsFunc(h.shaped, landed) {
		return nil, first
	}
	return h, nil
}

// landed reports whether a photo has landed.
func landed(body []byte) bool { return body != nil }

// draw picks a campground no place holds and shapes its card without photos.
func (p *places) draw(ctx context.Context, f moodboard.Fill, request boundary.CampingRequest) (*held, error) {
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
	return &held{
		card: boundary.CampingPayload{
			Name: trimName(chosen.name), Park: about.name, State: stateOf(chosen, about),
			ParkDescription: about.description, Description: chosen.description,
			MediaType: boundary.CampingMediaTypeImagejpeg,
		},
		paths:  chosen.photos,
		shaped: make([][]byte, len(chosen.photos)),
	}, nil
}
