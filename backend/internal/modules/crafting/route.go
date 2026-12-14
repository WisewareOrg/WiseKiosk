package crafting

import (
	"context"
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
				return fetchPhoto(ctx, supplier, request.Path)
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
				message := c.name + " feed unavailable"
				perCraft[i] = []boundary.CraftingEntry{{Available: false, Message: &message}}
				return
			}
			for _, p := range chosen {
				perCraft[i] = append(perCraft[i], boundary.CraftingEntry{Available: true, Title: &p.title, Photo: &p.photo})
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

// fetchPhoto answers the photo at path on the image host where it is the photo of one of the newest
// maxFromNewest projects of a craft's feed, and refuses any other path.
func fetchPhoto(ctx context.Context, supplier *upstream.Supplier, path string) (photo, error) {
	for _, c := range crafts {
		projects, err := upstream.Get(ctx, supplier, c.feedURL, parseFeed)
		newest := projects[:min(len(projects), maxFromNewest)]
		if err == nil && slices.ContainsFunc(newest, func(p project) bool { return p.photo == path }) {
			return upstream.Get(ctx, supplier, "https://"+imageHost+path, loadPhoto)
		}
	}
	return photo{}, upstream.Invalid("the path names no photo this route fetches")
}
