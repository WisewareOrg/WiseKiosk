package crafting

import (
	"context"
	"encoding/json"
	"errors"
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
	p := &places{
		feeds:    upstream.NewSupplier(Config(), transport),
		photos:   upstream.NewSupplier(photoConfig(), transport),
		held:     make([][maxCount]heldCard, len(crafts)),
		answered: map[string]time.Time{},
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

// servedPhoto is a processed photo's bytes with the media type they give.
type servedPhoto struct {
	mediaType boundary.CraftingMediaType
	body      []byte
}

// photoTarget is the address of the photo at path on the image host.
func photoTarget(path string) string { return "https://" + imageHost + path }

// heldCard is a card kept in its place, with the moment the feed read it was chosen from began.
type heldCard struct {
	card     boundary.CraftingPayload
	chosenAt time.Time
}

// live reports whether the card is still served at now. A zero entry is never live.
func (h heldCard) live(now time.Time) bool { return now.Before(h.chosenAt.Add(cardHold)) }

// places holds each craft's cards by position and fills an empty place from its feed and a photo.
// Fills run one at a time, so the photo record is read and written by one fill at a time; a held
// card is answered without waiting for one.
type places struct {
	feeds, photos *upstream.Supplier

	storeMu sync.Mutex
	held    [][maxCount]heldCard

	// fillMu serialises fills and guards answered.
	fillMu sync.Mutex
	// answered is each photo path's last answered request.
	answered map[string]time.Time
	fills    singleflight.Group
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

// fill draws a post for the place from the craft's newest, none whose photo answered within photoHold, fetches
// and processes its photo, and stores the card.
func (p *places) fill(ctx context.Context, craftIndex int, request boundary.CraftingRequest) (*boundary.CraftingPayload, error) {
	p.fillMu.Lock()
	defer p.fillMu.Unlock()

	slot := request.Position - 1
	if card, ok := p.heldAt(craftIndex, slot, time.Now()); ok {
		return card, nil
	}

	chosenAt := time.Now()
	projects, err := upstream.Get(ctx, p.feeds, crafts[craftIndex].feedURL, parseFeed)
	if err != nil {
		return nil, err
	}

	options := candidates(projects, request.FromNewest, p.recentPhotos(time.Now()))
	if len(options) == 0 {
		return nil, nil
	}
	chosen := options[rand.IntN(len(options))]

	made, err := upstream.Get(ctx, p.photos, photoTarget(chosen.photo), func(body []byte) (servedPhoto, error) {
		served, err := processPhoto(body, request.Width, request.Height)
		if err != nil {
			return servedPhoto{}, err
		}
		mediaType, err := photoType(served)
		return servedPhoto{mediaType: mediaType, body: served}, err
	})
	if !photoAnswered(err) {
		// SRS088<!-- The crafting module draws a craft's failure as a turn of its own, in that craft's place -->:
		// a photo the host did not answer is the place's failure, so the turn says the source failed.
		return nil, err
	}
	p.answered[chosen.photo] = time.Now()
	if err != nil {
		// SRS076<!-- The crafting module keeps a held project in its place until its hold ends, and fills an empty place from the newest in its craft's window -->:
		// a project whose photo the host answered but does not admit is left out.
		return nil, nil
	}

	card := boundary.CraftingPayload{Title: chosen.title, MediaType: made.mediaType, Photo: made.body}
	p.storeMu.Lock()
	p.held[craftIndex][slot] = heldCard{card: card, chosenAt: chosenAt}
	p.storeMu.Unlock()
	return &card, nil
}

// recentPhotos returns the photo paths answered within photoHold of now and forgets the rest, which
// bounds the record. Called under fillMu.
func (p *places) recentPhotos(now time.Time) []string {
	var recent []string
	for path, at := range p.answered {
		if now.Sub(at) < photoHold {
			recent = append(recent, path)
		} else {
			delete(p.answered, path)
		}
	}
	return recent
}

// photoAnswered reports whether the image host answered the request: with a body, one the mapping
// refused, or one over the ceiling (SRS085<!-- The crafting module asks for a photo only among the newest posts its craft samples from, at most once in twenty-four hours while it answers -->).
// A status or transport failure is not an answer.
func photoAnswered(err error) bool {
	if err == nil {
		return true
	}
	var failure *upstream.Error
	return errors.As(err, &failure) && (failure.Outcome == upstream.Malformed || failure.Outcome == upstream.Oversize)
}
