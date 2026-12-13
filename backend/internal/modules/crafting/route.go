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
	return boundary.CraftingSlot{}, errors.New("unimplemented")
}

// walkEnds reports whether the walk ends at err, and the error to answer with.
func walkEnds(ctx, walk context.Context, err error) (bool, error) {
	return true, errors.New("unimplemented")
}
