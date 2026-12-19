package crafting

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// CraftingRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the methods below to exist. Build
// one with NewRoute.
type CraftingRoute struct {
	card upstream.Route[boundary.CraftingRequest, *boundary.CraftingPayload]
}

// NewRoute returns the module's route, answered over transport through two
// suppliers built from Config: one for the feeds, and one for the photos that
// holds no failure.
func NewRoute(transport http.RoundTripper) CraftingRoute {
	p := &places{
		feeds:    upstream.NewSupplier(Config(), transport),
		photos:   upstream.NewSupplier(photoConfig(), transport),
		held:     make([][maxCount]heldCard, len(crafts)),
		lock:     make(chan struct{}, 1),
		answered: map[photoKey]time.Time{},
	}
	return CraftingRoute{card: upstream.Route[boundary.CraftingRequest, *boundary.CraftingPayload]{
		Module: Module,
		Fetch:  p.serve,
		Write: func(w http.ResponseWriter, card *boundary.CraftingPayload) {
			if card == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(card)
		},
	}}
}

// PostApiCrafting serves the schema's POST /api/crafting.
func (cr CraftingRoute) PostApiCrafting(w http.ResponseWriter, r *http.Request) {
	cr.card.ServeHTTP(w, r)
}

// photoTarget is the address of the photo at path on the image host.
func photoTarget(path string) string { return "https://" + imageHost + path }

// heldCard is a card kept in its place, with the box it was made for and the moment its photo answered.
type heldCard struct {
	width, height int
	card          boundary.CraftingPayload
	at            time.Time
}

// photoKey is a photo path with the box it was asked for.
type photoKey struct {
	photo         string
	width, height int
}

// places holds each craft's cards by position and fills an empty place from its feed and a photo.
type places struct {
	feeds, photos *upstream.Supplier

	// lock serialises serve and guards held and answered. It is a one-slot channel, not a
	// sync.Mutex: testing/synctest counts a goroutine blocked on a channel as durably blocked,
	// and not one blocked on a mutex, so a test cannot wait for a second request to queue on one.
	lock chan struct{}
	held [][maxCount]heldCard
	// answered is the moment each photo, at each box, last answered.
	answered map[photoKey]time.Time
}

// serve answers the request's place with its held card, or fills the place. A nil card means the
// place has no project.
func (p *places) serve(ctx context.Context, request boundary.CraftingRequest) (*boundary.CraftingPayload, error) {
	craftIndex, err := validatePlace(request)
	if err != nil {
		return nil, upstream.Invalid(err.Error())
	}

	p.lock <- struct{}{}
	defer func() { <-p.lock }()

	place := &p.held[craftIndex][request.Position-1]
	if place.width == request.Width && place.height == request.Height && time.Since(place.at) < photoHold {
		card := place.card
		return &card, nil
	}

	// A request queued behind an abandoned fill is not withdrawn, and a fill the page gives up on
	// finishes, so its photo is recorded and its card held.
	ctx = context.WithoutCancel(ctx)
	projects, err := upstream.Get(ctx, p.feeds, crafts[craftIndex].feedURL, parseFeed)
	if err != nil {
		return nil, err
	}

	maps.DeleteFunc(p.answered, func(_ photoKey, at time.Time) bool { return time.Since(at) >= photoHold })
	options := candidates(projects, request.FromNewest, func(photo string) bool {
		_, done := p.answered[photoKey{photo, request.Width, request.Height}]
		return done
	})
	if len(options) == 0 {
		return nil, nil
	}
	chosen := options[rand.IntN(len(options))]

	shaped, err := upstream.Get(ctx, p.photos, photoTarget(chosen.photo), func(body []byte) ([]byte, error) {
		return photo.Process(body, request.Width, request.Height)
	})
	at := time.Now()
	// SRS085<!-- The crafting module asks for any one photo at most once in twenty-four hours for one box while it answers -->:
	// the image host answered for this box with a body, a refused body, or one over the ceiling.
	var failure *upstream.Error
	if err == nil || errors.As(err, &failure) && (failure.Outcome == upstream.Malformed || failure.Outcome == upstream.Oversize) {
		p.answered[photoKey{chosen.photo, request.Width, request.Height}] = at
	}
	if err != nil {
		return nil, err
	}

	*place = heldCard{
		width: request.Width, height: request.Height, at: at,
		card: boundary.CraftingPayload{Title: chosen.title, MediaType: boundary.Imagejpeg, Photo: shaped},
	}
	card := place.card
	return &card, nil
}
