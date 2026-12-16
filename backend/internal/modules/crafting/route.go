package crafting

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"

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

// newCardRoute is the stub of the card route.
func newCardRoute(feeds, photos *upstream.Supplier) upstream.Route[boundary.CraftingCardRequest, *boundary.CraftingPayload] {
	return upstream.Route[boundary.CraftingCardRequest, *boundary.CraftingPayload]{
		Module: Module,
		Fetch: func(context.Context, boundary.CraftingCardRequest) (*boundary.CraftingPayload, error) {
			return &boundary.CraftingPayload{}, nil
		},
	}
}
