package crafting

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// CraftingRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the method below to exist. Build
// one with NewRoute.
type CraftingRoute struct {
	route upstream.Route[boundary.CraftingRequest, boundary.CraftingSlot]
}

// NewRoute returns the module's route, answered through a supplier built from
// Config over transport.
func NewRoute(transport http.RoundTripper) CraftingRoute {
	return routeOver(upstream.NewSupplier(Config(), transport))
}

// routeOver builds the route over a supplier the caller keeps, which is how the
// tests share the route's own supplier to warm its holds and spend its tokens.
//
// A slot the body omits stays -1, which validate refuses; an omitted craft decodes to "" and an
// omitted count or window to 0, which validate refuses too.
func routeOver(supplier *upstream.Supplier) CraftingRoute {
	return CraftingRoute{route: upstream.Route[boundary.CraftingRequest, boundary.CraftingSlot]{
		Module: Module,
		New:    func() boundary.CraftingRequest { return boundary.CraftingRequest{Slot: -1} },
		Fetch: func(ctx context.Context, request boundary.CraftingRequest) (boundary.CraftingSlot, error) {
			return fetch(ctx, supplier, request)
		},
	}}
}

// PostApiCrafting serves the schema's POST /api/crafting.
func (cr CraftingRoute) PostApiCrafting(w http.ResponseWriter, r *http.Request) {
	cr.route.ServeHTTP(w, r)
}

// fetch answers one request: the project at its slot, or none.
func fetch(ctx context.Context, supplier *upstream.Supplier, request boundary.CraftingRequest) (boundary.CraftingSlot, error) {
	if err := validate(request); err != nil {
		return boundary.CraftingSlot{}, upstream.Invalid(err.Error())
	}
	return pick(ctx, supplier, request, time.Now())
}

// pick walks today's order for the request's craft and returns the project at its slot among the
// loadable ones, or none.
func pick(ctx context.Context, supplier *upstream.Supplier, request boundary.CraftingRequest, at time.Time) (boundary.CraftingSlot, error) {
	walk, cancel := context.WithTimeout(ctx, walkBudget)
	defer cancel()

	candidates, err := upstream.Get(walk, supplier, crafts[request.Craft], parseFeed)
	if err != nil {
		_, failure := walkEnds(ctx, walk, err)
		return boundary.CraftingSlot{}, failure
	}
	loaded := 0
	for _, p := range todaysOrder(candidates, request, at) {
		if !admitPhotoURL(p.photo) {
			continue
		}
		uri, err := upstream.Get(walk, supplier, p.photo, photoURI)
		if err != nil {
			if end, failure := walkEnds(ctx, walk, err); end {
				return boundary.CraftingSlot{}, failure
			}
			continue
		}
		if loaded == request.Slot {
			return boundary.CraftingSlot{Project: &boundary.CraftingProject{Title: p.title, Photo: uri}}, nil
		}
		loaded++
	}
	return boundary.CraftingSlot{}, nil
}

// walkEnds reports whether the walk ends at err, and the error to answer with. A walk that is not
// over leaves the choice to its caller: a feed answers no project and a photo is skipped.
func walkEnds(ctx, walk context.Context, err error) (bool, error) {
	var failure *upstream.Error
	switch {
	case errors.As(err, &failure) && failure.Outcome == upstream.RateLimited:
		return true, err
	case walk.Err() != nil && ctx.Err() != nil:
		// The caller left, so the answer is the shutting-down one whatever Get returned.
		return true, &upstream.Error{Outcome: upstream.ShuttingDown}
	case walk.Err() != nil:
		return true, nil
	}
	return false, nil
}
