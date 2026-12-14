package crafting

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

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

// NewRoute returns the module's route, answered through a supplier built from
// Config over transport.
func NewRoute(transport http.RoundTripper) CraftingRoute {
	supplier := upstream.NewSupplier(Config(), transport)
	return CraftingRoute{
		list: upstream.Route[boundary.CraftingRequest, boundary.CraftingEntries]{
			Module: Module,
			Fetch: func(ctx context.Context, request boundary.CraftingRequest) (boundary.CraftingEntries, error) {
				return list(ctx, supplier, request, time.Now())
			},
		},
		photo: upstream.Route[boundary.CraftingPhotoRequest, photo]{
			Module: Module,
			Fetch: func(ctx context.Context, request boundary.CraftingPhotoRequest) (photo, error) {
				return fetchPhoto(ctx, supplier, request)
			},
			Write: func(w http.ResponseWriter, p photo) {
				w.Header().Set("Content-Type", p.mediaType)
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

// list is each craft's sample for the interval at falls in, interleaved by position, with a craft
// whose feed fails or has nothing to show carried as its failure in its place.
func list(ctx context.Context, supplier *upstream.Supplier, request boundary.CraftingRequest, at time.Time) (boundary.CraftingEntries, error) {
	if err := validate(request); err != nil {
		return boundary.CraftingEntries{}, upstream.Invalid(err.Error())
	}

	perCraft := make([][]boundary.CraftingEntry, len(crafts))
	var wg sync.WaitGroup
	for i, c := range crafts {
		wg.Go(func() {
			projects, err := upstream.Get(ctx, supplier, c.feedURL, parseFeed)
			chosen := sample(projects, c.asked(request), at)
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

// photo is a photo's bytes with the media type they give.
type photo struct {
	mediaType string
	body      []byte
}

func loadPhoto(body []byte) (photo, error) {
	mediaType, err := photoType(body)
	return photo{mediaType: mediaType, body: body}, err
}

// fetchPhoto answers the photo at the request's path on the image host where it is the photo of one
// of the newest request.FromNewest projects of the request's craft's feed, reading that feed alone,
// and refuses any other request.
func fetchPhoto(ctx context.Context, supplier *upstream.Supplier, request boundary.CraftingPhotoRequest) (photo, error) {
	at := slices.IndexFunc(crafts, func(c craft) bool { return c.key == request.Craft })
	if at < 0 || request.FromNewest < 1 || request.FromNewest > maxFromNewest {
		return photo{}, upstream.Invalid(fmt.Sprintf("the craft must be one the module carries and its window 1 to %d", maxFromNewest))
	}
	projects, err := upstream.Get(ctx, supplier, crafts[at].feedURL, parseFeed)
	newest := projects[:min(len(projects), request.FromNewest)]
	if err != nil || !slices.ContainsFunc(newest, func(p project) bool { return p.photo == request.Path }) {
		return photo{}, upstream.Invalid("the path names no photo this route fetches")
	}
	return upstream.Get(ctx, supplier, "https://"+imageHost+request.Path, loadPhoto)
}
