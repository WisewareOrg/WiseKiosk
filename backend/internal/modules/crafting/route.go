package crafting

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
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
	list  upstream.Route[boundary.CraftingRequest, boundary.CraftingEntries]
	photo upstream.Route[boundary.CraftingPhotoRequest, photo]
}

// NewRoute returns the module's route, answered over transport through two
// suppliers built from Config: one for the feeds, and one for the photos that
// holds no failure.
func NewRoute(transport http.RoundTripper) CraftingRoute {
	feeds := upstream.NewSupplier(Config(), transport)
	photos := upstream.NewSupplier(photoConfig(), transport)
	return CraftingRoute{
		list: upstream.Route[boundary.CraftingRequest, boundary.CraftingEntries]{
			Module: Module,
			Fetch: func(ctx context.Context, request boundary.CraftingRequest) (boundary.CraftingEntries, error) {
				return list(ctx, feeds, photos, request)
			},
		},
		photo: upstream.Route[boundary.CraftingPhotoRequest, photo]{
			Module: Module,
			Fetch: func(ctx context.Context, request boundary.CraftingPhotoRequest) (photo, error) {
				return fetchPhoto(ctx, feeds, photos, request)
			},
			Write: func(w http.ResponseWriter, p photo) {
				w.Header().Set("Content-Type", string(p.mediaType))
				_, _ = w.Write(p.body)
			},
		},
	}
}

// PostApiCrafting serves the schema's POST /api/crafting.
func (cr CraftingRoute) PostApiCrafting(w http.ResponseWriter, r *http.Request) {
	cr.list.ServeHTTP(w, r)
}

// PostApiCraftingPhoto serves the schema's POST /api/crafting/photo.
func (cr CraftingRoute) PostApiCraftingPhoto(w http.ResponseWriter, r *http.Request) {
	cr.photo.ServeHTTP(w, r)
}

// list is each craft's chosen projects, interleaved by position, with a craft whose feed fails or
// has nothing to show carried as its failure in its place.
func list(ctx context.Context, feeds, photos *upstream.Supplier, request boundary.CraftingRequest) (boundary.CraftingEntries, error) {
	if err := validate(request); err != nil {
		return boundary.CraftingEntries{}, upstream.Invalid(err.Error())
	}

	perCraft := make([][]boundary.CraftingEntry, len(crafts))
	var wg sync.WaitGroup
	for i, c := range crafts {
		wg.Go(func() {
			projects, err := upstream.Get(ctx, feeds, c.feedURL, parseFeed)
			chosen := choose(projects, c.asked(request), func(p project) bool {
				return upstream.Holds(photos, photoTarget(p.photo), loadPhoto)
			})
			if err != nil || len(chosen) == 0 {
				perCraft[i] = []boundary.CraftingEntry{{Available: false, Craft: c.key, Message: &c.failure}}
				return
			}
			for _, p := range chosen {
				perCraft[i] = append(perCraft[i], boundary.CraftingEntry{Available: true, Craft: c.key, Title: &p.title, Photo: &p.photo})
			}
		})
	}
	wg.Wait()

	entries := []boundary.CraftingEntry{}
	for position := range maxCount {
		for _, own := range perCraft {
			if position < len(own) {
				entries = append(entries, own[position])
			}
		}
	}
	return boundary.CraftingEntries{Entries: entries}, nil
}

// choose is up to asked.Count of the newest asked.FromNewest projects: first those whose photo
// held reports, newest first, then the rest of the window in random order.
func choose(projects []project, asked boundary.CraftingFeedRequest, held func(project) bool) []project {
	window := projects[:min(asked.FromNewest, len(projects))]
	var kept, rest []project
	for _, p := range window {
		if held(p) {
			kept = append(kept, p)
		} else {
			rest = append(rest, p)
		}
	}
	rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	return append(kept, rest...)[:min(asked.Count, len(window))]
}

// photoTarget is the address of the photo at path on the image host.
func photoTarget(path string) string { return "https://" + imageHost + path }

func loadPhoto(body []byte) (photo, error) {
	mediaType, err := photoType(body)
	return photo{mediaType: mediaType, body: body}, err
}

// fetchPhoto answers the photo at the request's path on the image host where it is the photo of one
// of the newest request.FromNewest projects of the request's craft's feed, reading that feed alone.
// A feed that fails answers with its own failure, and any other request is refused.
func fetchPhoto(ctx context.Context, feeds, photos *upstream.Supplier, request boundary.CraftingPhotoRequest) (photo, error) {
	at := slices.IndexFunc(crafts, func(c craft) bool { return c.key == request.Craft })
	if at < 0 || request.FromNewest < 1 || request.FromNewest > maxFromNewest {
		return photo{}, upstream.Invalid(fmt.Sprintf("the craft must be one the module carries and its window 1 to %d", maxFromNewest))
	}
	projects, err := upstream.Get(ctx, feeds, crafts[at].feedURL, parseFeed)
	if err != nil {
		return photo{}, err
	}
	newest := projects[:min(len(projects), request.FromNewest)]
	if !slices.ContainsFunc(newest, func(p project) bool { return p.photo == request.Path }) {
		return photo{}, upstream.Invalid("the path names no photo this route fetches")
	}
	return upstream.Get(ctx, photos, photoTarget(request.Path), loadPhoto)
}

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
func newCardRoute(feeds, photos *upstream.Supplier) upstream.Route[boundary.CraftingCardRequest, *boundary.CraftingPayload] {
	p := newPlaces(feeds, photos)
	return upstream.Route[boundary.CraftingCardRequest, *boundary.CraftingPayload]{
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
func (p *places) serve(ctx context.Context, request boundary.CraftingCardRequest) (*boundary.CraftingPayload, error) {
	craftIndex, err := validatePlace(request)
	if err != nil {
		return nil, upstream.Invalid(err.Error())
	}

	p.storeMu.Lock()
	held := p.held[craftIndex][request.Position-1]
	p.storeMu.Unlock()
	if held.live(time.Now()) {
		card := held.card
		return &card, nil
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
		card, _ := result.Val.(*boundary.CraftingPayload)
		if card == nil {
			return nil, nil
		}
		copied := *card
		return &copied, nil
	}
}

// fill draws a post for the place from the craft's newest, none of them carded elsewhere, fetches
// and processes its photo, and stores the card.
func (p *places) fill(ctx context.Context, craftIndex int, request boundary.CraftingCardRequest) (*boundary.CraftingPayload, error) {
	p.fillMu.Lock()
	defer p.fillMu.Unlock()

	slot := request.Position - 1
	p.storeMu.Lock()
	held := p.held[craftIndex][slot]
	p.storeMu.Unlock()
	if held.live(time.Now()) {
		card := held.card
		return &card, nil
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
