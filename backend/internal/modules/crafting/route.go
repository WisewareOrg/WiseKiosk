package crafting

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// CraftingRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the method below to exist. Build
// one with NewRoute.
type CraftingRoute struct {
	route upstream.Route[boundary.CraftingRequest, boundary.CraftingPayload]
}

// NewRoute returns the module's route, answered through a supplier built from
// Config over transport.
func NewRoute(transport http.RoundTripper) CraftingRoute {
	return routeOver(upstream.NewSupplier(Config(), transport))
}

// routeOver builds the route over a supplier the caller keeps, which is how the
// tests share the route's own supplier to warm its holds and spend its tokens.
//
// Route.New is left unset: a field the body omits decodes to 0, which validate refuses.
func routeOver(supplier *upstream.Supplier) CraftingRoute {
	return CraftingRoute{route: upstream.Route[boundary.CraftingRequest, boundary.CraftingPayload]{
		Module: Module,
		Fetch: func(ctx context.Context, request boundary.CraftingRequest) (boundary.CraftingPayload, error) {
			return fetch(ctx, supplier, request)
		},
	}}
}

// PostApiCrafting serves the schema's POST /api/crafting.
func (cr CraftingRoute) PostApiCrafting(w http.ResponseWriter, r *http.Request) {
	cr.route.ServeHTTP(w, r)
}

// fetch answers one request: each craft's projects, or its failure, interleaved.
func fetch(ctx context.Context, supplier *upstream.Supplier, request boundary.CraftingRequest) (boundary.CraftingPayload, error) {
	if err := validate(request); err != nil {
		return boundary.CraftingPayload{}, upstream.Invalid(err.Error())
	}

	start := time.Now()
	asked := feedsAsked(request)
	orders, err := readFeeds(ctx, supplier, asked, start)
	if err != nil {
		return boundary.CraftingPayload{}, err
	}
	storedSince := func(photo string, since time.Time) (string, bool, error) {
		return upstream.HeldSince(supplier, photo, since, photoURI)
	}
	get := func(ctx context.Context, photo string) (string, error) {
		return upstream.Get(ctx, supplier, photo, photoURI)
	}
	carried, err := walk(ctx, start, storedSince, get, orders, asked)
	if err != nil {
		return boundary.CraftingPayload{}, err
	}
	return payloadOf(carried), nil
}

// readFeeds reads the three feeds concurrently and gives each craft's order for
// the day at. A feed that fails for any reason but the caller leaving gives its
// craft no order, which is the craft's failure (SRS081<!-- The crafting module
// confines a craft's feed failure to that craft -->).
func readFeeds(ctx context.Context, supplier *upstream.Supplier, asked [3]boundary.CraftingFeed, at time.Time) ([3][]project, error) {
	var orders [3][]project
	var errs [3]error
	var wg sync.WaitGroup
	for i, c := range crafts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			candidates, err := upstream.Get(ctx, supplier, c.feedURL, parseFeed)
			if err != nil {
				errs[i] = err
				return
			}
			orders[i] = todaysOrder(candidates, asked[i], at)
		}()
	}
	wg.Wait()

	for _, err := range errs {
		if endedCaller(err) {
			return orders, err
		}
	}
	return orders, nil
}

// walk fills each craft's day from its order, the three crafts concurrently.
// Within a craft, the photos stored since the start of the read's day are taken
// first, in day order, with no request. The slots still empty are then filled by
// fetching in day order, one photo at a time, and a candidate that fails is
// passed over for the craft's next. A craft's filling ends at the first of: the
// fill deadline, which every craft shares; the backend's own rate limit refusing
// one of its photos; and a caller who left. The one error is a caller who left.
func walk(
	ctx context.Context,
	start time.Time,
	storedSince func(photo string, since time.Time) (uri string, hit bool, err error),
	get func(ctx context.Context, photo string) (uri string, err error),
	orders [3][]project,
	asked [3]boundary.CraftingFeed,
) ([3][]boundary.CraftingEntry, error) {
	since := dayStart(start)
	fill, cancel := context.WithDeadline(ctx, start.Add(fillBudget))
	defer cancel()

	var out [3][]boundary.CraftingEntry
	var errs [3]error
	var wg sync.WaitGroup
	for i := range orders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i], errs[i] = fillCraft(ctx, fill, since, storedSince, get, orders[i], asked[i].PerDay)
		}()
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return [3][]boundary.CraftingEntry{}, err
		}
	}
	return out, nil
}

// fillCraft fills one craft's day from its order: what was stored today first,
// then fetches in day order until the day is full, the order runs out, or its
// filling ends.
func fillCraft(
	ctx, fill context.Context,
	since time.Time,
	storedSince func(photo string, since time.Time) (string, bool, error),
	get func(ctx context.Context, photo string) (string, error),
	order []project,
	perDay int,
) ([]boundary.CraftingEntry, error) {
	chosen := make([]*boundary.CraftingEntry, len(order))
	count := 0
	for pos, p := range order {
		if count == perDay {
			break
		}
		if entry := storedToday(storedSince, since, p); entry != nil {
			chosen[pos] = entry
			count++
		}
	}

fetching:
	for pos, p := range order {
		if count == perDay {
			break
		}
		if chosen[pos] != nil {
			continue
		}
		entry, ended, err := fillOne(ctx, fill, get, p)
		switch {
		case err != nil:
			return nil, err
		case ended:
			break fetching
		case entry != nil:
			chosen[pos] = entry
			count++
		}
	}

	var out []boundary.CraftingEntry
	for _, entry := range chosen {
		if entry != nil {
			out = append(out, *entry)
		}
	}
	return out, nil
}

// storedToday is the entry of a project whose photo was stored since the start of
// the day, or nil.
func storedToday(storedSince func(photo string, since time.Time) (string, bool, error), since time.Time, p project) *boundary.CraftingEntry {
	if !admitPhotoURL(p.photo) {
		return nil
	}
	photo, hit, err := storedSince(p.photo, since)
	if !hit || err != nil {
		return nil
	}
	entry := projectEntry(p, photo)
	return &entry
}

// fillOne fetches one project's photo under the fill deadline. ctx is the
// caller's context and fill its deadline-bounded child, and they must differ:
// a caller who left is told from a fill that ended by ctx alone. entry is nil where
// the project is passed over, ended says filling is over, and the error is only a
// caller who left.
func fillOne(ctx, fill context.Context, get func(ctx context.Context, photo string) (string, error), p project) (entry *boundary.CraftingEntry, ended bool, err error) {
	if !admitPhotoURL(p.photo) {
		return nil, false, nil
	}
	if fill.Err() != nil {
		return nil, true, nil
	}
	photo, err := get(fill, p.photo)
	if err == nil {
		carried := projectEntry(p, photo)
		return &carried, false, nil
	}
	var failure *upstream.Error
	if errors.As(err, &failure) {
		switch {
		case failure.Outcome == upstream.ShuttingDown && ctx.Err() != nil:
			return nil, false, err
		case failure.Outcome == upstream.ShuttingDown, failure.Outcome == upstream.RateLimited:
			return nil, true, nil
		}
	}
	return nil, false, nil
}

// endedCaller reports whether err is the caller's own context ending.
func endedCaller(err error) bool {
	var failure *upstream.Error
	return errors.As(err, &failure) && failure.Outcome == upstream.ShuttingDown
}
