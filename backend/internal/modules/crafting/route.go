package crafting

import (
	"cmp"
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
	list     upstream.Route[boundary.CraftingRequest, boundary.CraftingEntries]
	photo    upstream.Route[boundary.CraftingPhotoRequest, loadedPhoto]
	supplier *upstream.Supplier
}

// NewRoute returns the module's route, answered through a supplier built from
// Config over transport.
func NewRoute(transport http.RoundTripper) CraftingRoute {
	return routeOver(upstream.NewSupplier(Config(), transport))
}

// routeOver builds the route over a supplier the caller keeps, which is how the
// tests share the route's own supplier to warm its cache and spend its tokens.
//
// An omitted craft decodes to a count and window of 0, which validate refuses; an omitted path
// decodes to "", which no photo has.
func routeOver(supplier *upstream.Supplier) CraftingRoute {
	return CraftingRoute{
		supplier: supplier,
		list: upstream.Route[boundary.CraftingRequest, boundary.CraftingEntries]{
			Module: Module,
			Fetch: func(ctx context.Context, request boundary.CraftingRequest) (boundary.CraftingEntries, error) {
				return fetch(ctx, supplier, request, time.Now())
			},
		},
		photo: upstream.Route[boundary.CraftingPhotoRequest, loadedPhoto]{
			Module: Module,
			Fetch: func(ctx context.Context, request boundary.CraftingPhotoRequest) (loadedPhoto, error) {
				return fetchPhoto(ctx, supplier, request.Path)
			},
			Write: func(w http.ResponseWriter, photo loadedPhoto) {
				w.Header().Set("Content-Type", photo.mediaType)
				_, _ = w.Write(photo.body)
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

// loadedPhoto is a photo's bytes with the media type they give.
type loadedPhoto struct {
	mediaType string
	body      []byte
}

func loadPhoto(body []byte) (loadedPhoto, error) {
	mediaType, err := photoType(body)
	return loadedPhoto{mediaType: mediaType, body: body}, err
}

// fetchPhoto answers the photo at path on the image host, where that address is admitted and is
// the photo of one of the newest maxFromNewest projects of a craft's feed. The feeds are read
// through the supplier. Where none that answered names the photo, a feed that failed is the answer,
// the first in display order, and otherwise the path is refused.
func fetchPhoto(ctx context.Context, supplier *upstream.Supplier, path string) (loadedPhoto, error) {
	address, admitted := photoAddress(path)
	if !admitted {
		return loadedPhoto{}, upstream.Invalid("the path names no photo this route fetches")
	}

	var failure error
	for _, craft := range craftOrder {
		candidates, err := upstream.Get(ctx, supplier, crafts[craft].feedURL, parseFeed)
		if err != nil {
			failure = cmp.Or(failure, err)
			continue
		}
		newest := candidates[:min(len(candidates), maxFromNewest)]
		if slices.ContainsFunc(newest, func(p project) bool { named, _ := photoPath(p.photo); return named == path }) {
			return upstream.Get(ctx, supplier, address, loadPhoto)
		}
	}
	if failure != nil {
		return loadedPhoto{}, failure
	}
	return loadedPhoto{}, upstream.Invalid("the path names no photo this route fetches")
}

// craftOrder is the order the crafts are shown in.
var craftOrder = []boundary.CraftingCraft{boundary.Knitting, boundary.Sewing, boundary.Quilting}

// askedOf is what the request asks of craft. A craft it does not name is a programming error.
func askedOf(request boundary.CraftingRequest, craft boundary.CraftingCraft) boundary.CraftingFeedRequest {
	switch craft {
	case boundary.Knitting:
		return request.Knitting
	case boundary.Sewing:
		return request.Sewing
	case boundary.Quilting:
		return request.Quilting
	}
	panic("crafting: the request names no pair for craft " + string(craft))
}

// fetch answers one request: each craft's projects of the interval at falls in, interleaved by
// position, with a craft's failure in its place.
func fetch(ctx context.Context, supplier *upstream.Supplier, request boundary.CraftingRequest, at time.Time) (boundary.CraftingEntries, error) {
	if err := validate(request); err != nil {
		return boundary.CraftingEntries{}, upstream.Invalid(err.Error())
	}

	perCraft := make([][]boundary.CraftingEntry, len(craftOrder))
	var wg sync.WaitGroup
	for i, craft := range craftOrder {
		wg.Go(func() { perCraft[i] = craftEntries(ctx, supplier, craft, askedOf(request, craft), at) })
	}
	wg.Wait()

	entries := []boundary.CraftingEntry{}
	for position := 0; ; position++ {
		taken := false
		for _, own := range perCraft {
			if position < len(own) {
				entries = append(entries, own[position])
				taken = true
			}
		}
		if !taken {
			return boundary.CraftingEntries{Entries: entries}, nil
		}
	}
}

// craftEntries is one craft's projects of the interval: the first asked.Count of the interval's
// order whose photos load, each photo that fails replaced by the next candidate. A craft whose feed
// fails, or has no photo that loads, is its failure alone.
func craftEntries(ctx context.Context, supplier *upstream.Supplier, craft boundary.CraftingCraft, asked boundary.CraftingFeedRequest, at time.Time) []boundary.CraftingEntry {
	own := crafts[craft]
	candidates, err := upstream.Get(ctx, supplier, own.feedURL, parseFeed)
	if err != nil {
		return []boundary.CraftingEntry{failureEntry(own)}
	}

	type source struct {
		project project
		path    string
	}
	var order []source
	for _, p := range sampleOrder(candidates, asked, at) {
		if path, admitted := photoPath(p.photo); admitted {
			order = append(order, source{p, path})
		}
	}

	var shown []boundary.CraftingEntry
	for next := 0; len(shown) < asked.Count && next < len(order) && ctx.Err() == nil; {
		batch := order[next:min(len(order), next+asked.Count-len(shown))]
		next += len(batch)

		loads := make([]bool, len(batch))
		var wg sync.WaitGroup
		for i, s := range batch {
			wg.Go(func() {
				address, _ := photoAddress(s.path)
				_, err := upstream.Get(ctx, supplier, address, loadPhoto)
				loads[i] = err == nil
			})
		}
		wg.Wait()

		for i, s := range batch {
			if loads[i] {
				shown = append(shown, projectEntry(s.project, s.path))
			}
		}
	}
	if len(shown) == 0 {
		return []boundary.CraftingEntry{failureEntry(own)}
	}
	return shown
}
