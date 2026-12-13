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
	carried, err := walk(ctx, start.Add(fillBudget), supplier, orders, asked)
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

// lane is one craft's progress through its order.
type lane struct {
	order       []project
	perDay      int
	next, taken int
	carried     []boundary.CraftingEntry
}

// walk fills each craft's day from its order, one slot per craft in turn, so a
// slow fill is shared across the crafts rather than spent on the first. A
// candidate that cannot be carried gives its slot to the craft's next. Filling
// ends, and the candidates left are judged from the hold alone, at the first of:
// the fill context ending, the read's own rate limit refusing a photo, and a
// photo failing on a call made for this read, rather than read from the hold,
// that says the image host is unwell (see imageHostUnwell). A photo refused on
// its own account is stepped past and the walk goes on.
// The one error is a caller who left.
func walk(ctx context.Context, deadline time.Time, supplier *upstream.Supplier, orders [3][]project, asked [3]boundary.CraftingFeed) ([3][]boundary.CraftingEntry, error) {
	fill, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	w := &walker{ctx: ctx, fill: fill, supplier: supplier, filling: true}

	var lanes [3]lane
	for i := range lanes {
		lanes[i] = lane{order: orders[i], perDay: asked[i].PerDay}
	}
	for {
		judged := false
		for i := range lanes {
			laneJudged, err := lanes[i].fillSlot(w)
			if err != nil {
				return [3][]boundary.CraftingEntry{}, err
			}
			judged = judged || laneJudged
		}
		if !judged {
			break
		}
	}

	var out [3][]boundary.CraftingEntry
	for i := range lanes {
		out[i] = lanes[i].carried
	}
	return out, nil
}

// fillSlot judges the lane's candidates in order until one settles its slot or
// the order ends, and reports whether it judged any. A candidate that does not
// settle gives the slot to the next.
func (l *lane) fillSlot(w *walker) (judged bool, err error) {
	for l.taken < l.perDay && l.next < len(l.order) {
		judged = true
		p := l.order[l.next]
		l.next++
		carried, settles, err := w.judge(p)
		if err != nil {
			return judged, err
		}
		if carried != nil {
			l.carried = append(l.carried, *carried)
		}
		if settles {
			l.taken++
			break
		}
	}
	return judged, nil
}

// walker is what every judgement of a walk reads: the caller's context, the
// fill context under the budget, the supplier, and whether photos are still
// being fetched or only read from the hold. filling starts true and judge sets
// it false, once, at any of the three ends named on walk.
type walker struct {
	ctx, fill context.Context
	supplier  *upstream.Supplier
	filling   bool
}

// judge decides one candidate. carried is its entry where it is shown, and
// settles is whether it takes its craft's slot, shown or not. A candidate stepped
// past is (nil, false, nil). The error is only a caller who left.
func (w *walker) judge(p project) (carried *boundary.CraftingEntry, settles bool, err error) {
	if !admitPhotoURL(p.photo) {
		return nil, false, nil
	}

	if w.filling && w.fill.Err() != nil {
		w.filling = false
	}

	if w.filling {
		// Get reports a held body that photoURI refuses as a fresh Malformed, so the
		// hold is read first: what it holds is never a failure of this read.
		if photo, hit, err := upstream.Held(w.supplier, p.photo, photoURI); hit {
			return held(p, photo, err)
		}
		photo, err := upstream.Get(w.fill, w.supplier, p.photo, photoURI)
		if err == nil {
			entry := projectEntry(p, photo)
			return &entry, true, nil
		}
		var failure *upstream.Error
		if !errors.As(err, &failure) {
			w.filling = false
			return nil, false, nil
		}
		if failure.Outcome == upstream.ShuttingDown && w.ctx.Err() != nil {
			return nil, false, err
		}
		if failure.Outcome == upstream.ShuttingDown || failure.Outcome == upstream.RateLimited {
			w.filling = false
			return nil, true, nil
		}
		if !failure.Held && imageHostUnwell(failure) { // another read's call can land between the hold read and Get
			w.filling = false
		}
		return nil, false, nil
	}

	photo, hit, err := upstream.Held(w.supplier, p.photo, photoURI)
	if !hit {
		return nil, true, nil
	}
	return held(p, photo, err)
}

// held judges a candidate whose photo the supplier holds: carried where the
// hold is a photo, stepped past where it is a failure.
func held(p project, photo string, err error) (carried *boundary.CraftingEntry, settles bool, e error) {
	if err != nil {
		return nil, false, nil
	}
	entry := projectEntry(p, photo)
	return &entry, true, nil
}

// imageHostUnwell reports whether a fresh photo failure says the image host
// itself is unwell: a wait that ran out, an unreachable host, a server error, or
// the host asking the caller to slow down or having timed out the request (429, 408).
// Any other failure is the photo's own and says nothing of the host.
func imageHostUnwell(failure *upstream.Error) bool {
	switch failure.Outcome {
	case upstream.Timeout, upstream.Unreachable:
		return true
	case upstream.UpstreamStatus:
		return failure.Status >= 500 || failure.Status == 408 || failure.Status == 429
	}
	return false
}

// endedCaller reports whether err is the caller's own context ending.
func endedCaller(err error) bool {
	var failure *upstream.Error
	return errors.As(err, &failure) && failure.Outcome == upstream.ShuttingDown
}
