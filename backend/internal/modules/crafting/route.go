package crafting

import (
	"context"
	"errors"
	"net/http"
	"slices"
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

// fetch answers one request: the project at its slot of the craft's day, and at slot 0 the craft's
// failure where it has none.
func fetch(ctx context.Context, supplier *upstream.Supplier, request boundary.CraftingRequest) (boundary.CraftingSlot, error) {
	if err := validate(request); err != nil {
		return boundary.CraftingSlot{}, upstream.Invalid(err.Error())
	}
	walk, cancel := context.WithTimeout(ctx, walkBudget)
	defer cancel()

	entry := pick(walk, supplier, request, time.Now())
	if entry == nil && request.Slot == 0 {
		entry = failureEntry(crafts[request.Craft])
	}
	return boundary.CraftingSlot{Entry: entry}, nil
}

// pick returns the slot-th project of the craft's day whose photo loads, or nil. Photos the supplier
// already holds come first, in the day's order, so a slot keeps the photo it got; the rest follow in
// the day's order, a photo that fails passed over. The walk's end or a refusal by the rate limit
// stops the walk (SRS076<!-- The crafting module chooses each craft's projects afresh each day from
// the newest in its window -->).
func pick(walk context.Context, supplier *upstream.Supplier, request boundary.CraftingRequest, at time.Time) *boundary.CraftingEntry {
	candidates, err := upstream.Get(walk, supplier, crafts[request.Craft].feedURL, parseFeed)
	if err != nil {
		return nil
	}
	var held, unheld []project
	for _, p := range todaysOrder(candidates, request, at) {
		switch {
		case !admitPhotoURL(p.photo):
		case upstream.Holds(supplier, p.photo):
			held = append(held, p)
		default:
			unheld = append(unheld, p)
		}
	}

	loaded := 0
	for _, p := range slices.Concat(held, unheld) {
		photo, err := upstream.Get(walk, supplier, p.photo, photoURI)
		switch {
		case err == nil && loaded == request.Slot:
			return projectEntry(p, photo)
		case err == nil:
			loaded++
		case walk.Err() != nil || rateLimited(err):
			return nil
		}
	}
	return nil
}

// rateLimited reports whether err is the supplier's own rate limit refusing a call.
func rateLimited(err error) bool {
	var failure *upstream.Error
	return errors.As(err, &failure) && failure.Outcome == upstream.RateLimited
}
