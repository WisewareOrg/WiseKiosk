package crafting

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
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
	feeds := upstream.NewSupplier(Config(), transport)
	photos := upstream.NewSupplier(photoConfig(), transport)
	return CraftingRoute{card: newCardRoute(feeds, photos)}
}

// PostApiCrafting serves the schema's POST /api/crafting.
func (cr CraftingRoute) PostApiCrafting(w http.ResponseWriter, r *http.Request) {
	cr.card.ServeHTTP(w, r)
}

// photoTarget is the address of the photo at path on the image host.
func photoTarget(path string) string { return "https://" + imageHost + path }

// heldCard is a card kept in its place, with the path of the photo it was made from and the
// moment it stops being served.
type heldCard struct {
	card      boundary.CraftingPayload
	path      string
	expiresAt time.Time
}

// live reports whether the card is still served at now. A zero entry is never live.
func (h heldCard) live(now time.Time) bool { return now.Before(h.expiresAt) }

// places holds each craft's cards by position and fills an empty place from its feed and a photo.
// Fills run one at a time, so a post is carded at most once; a held card is answered without
// waiting for one.
type places struct {
	feeds, photos *upstream.Supplier

	storeMu sync.Mutex
	held    [][maxCount]heldCard

	fillMu sync.Mutex
	fills  singleflight.Group
}

func newPlaces(feeds, photos *upstream.Supplier) *places {
	return &places{feeds: feeds, photos: photos, held: make([][maxCount]heldCard, len(crafts))}
}

// newCardRoute returns the card route over the two suppliers. A nil card is answered 204.
func newCardRoute(feeds, photos *upstream.Supplier) upstream.Route[boundary.CraftingRequest, *boundary.CraftingPayload] {
	p := newPlaces(feeds, photos)
	return upstream.Route[boundary.CraftingRequest, *boundary.CraftingPayload]{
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
	}
}

// serve answers the request's place with its held card, or fills the place. A nil card means the
// place has no project.
func (p *places) serve(ctx context.Context, request boundary.CraftingRequest) (*boundary.CraftingPayload, error) {
	craftIndex, err := validatePlace(request)
	if err != nil {
		return nil, upstream.Invalid(err.Error())
	}

	if card, ok := p.heldAt(craftIndex, request.Position-1, time.Now()); ok {
		return card, nil
	}

	key := fmt.Sprintf("%d/%d", craftIndex, request.Position)
	filled := p.fills.DoChan(key, func() (any, error) {
		return p.fill(context.WithoutCancel(ctx), craftIndex, request)
	})
	select {
	case <-ctx.Done():
		return nil, &upstream.Error{Outcome: upstream.ShuttingDown}
	case result := <-filled:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.(*boundary.CraftingPayload), nil
	}
}

// heldAt returns a copy of the place's card while it is held.
func (p *places) heldAt(craftIndex, slot int, now time.Time) (*boundary.CraftingPayload, bool) {
	p.storeMu.Lock()
	held := p.held[craftIndex][slot]
	p.storeMu.Unlock()
	if !held.live(now) {
		return nil, false
	}
	card := held.card
	return &card, true
}

// fill draws a post for the place from the craft's newest, none of them carded elsewhere, fetches
// and processes its photo, and stores the card.
func (p *places) fill(ctx context.Context, craftIndex int, request boundary.CraftingRequest) (*boundary.CraftingPayload, error) {
	p.fillMu.Lock()
	defer p.fillMu.Unlock()

	slot := request.Position - 1
	if card, ok := p.heldAt(craftIndex, slot, time.Now()); ok {
		return card, nil
	}

	projects, err := upstream.Get(ctx, p.feeds, crafts[craftIndex].feedURL, parseFeed)
	if err != nil {
		return nil, err
	}

	var carded []string
	now := time.Now()
	p.storeMu.Lock()
	for _, row := range p.held {
		for _, h := range row {
			if h.live(now) {
				carded = append(carded, h.path)
			}
		}
	}
	p.storeMu.Unlock()
	options := candidates(projects, request.FromNewest, carded)
	if len(options) == 0 {
		return nil, nil
	}
	chosen := options[rand.IntN(len(options))]

	made, err := upstream.Get(ctx, p.photos, photoTarget(chosen.photo), func(body []byte) (photo, error) {
		return processPhoto(body, request.Size)
	})
	if err != nil {
		return nil, err
	}

	card := boundary.CraftingPayload{Title: chosen.title, MediaType: made.mediaType, Photo: made.body}
	p.storeMu.Lock()
	p.held[craftIndex][slot] = heldCard{card: card, path: chosen.photo, expiresAt: time.Now().Add(cardHold)}
	p.storeMu.Unlock()
	return &card, nil
}
