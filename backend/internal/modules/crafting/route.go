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

// NewRoute returns the module's route, answered through one supplier built from
// Config over transport, for the feeds and the photos alike. The source is
// keyless, so the policy names no secret.
func NewRoute(transport http.RoundTripper) CraftingRoute {
	source := upstream.NewSupplier(Config(), transport)
	return CraftingRoute{route: upstream.Route[boundary.CraftingRequest, boundary.CraftingPayload]{
		Module: Module,
		Fetch: func(ctx context.Context, request boundary.CraftingRequest) (boundary.CraftingPayload, error) {
			return fetch(ctx, source, request)
		},
	}}
}

// PostApiCrafting serves the schema's POST /api/crafting.
func (cr CraftingRoute) PostApiCrafting(w http.ResponseWriter, r *http.Request) {
	cr.route.ServeHTTP(w, r)
}

// fetch judges the request, then fills the read within fillBudget of its start:
// the three feeds concurrently, then the day's photos one at a time. A craft
// left with no project whose photo is held is carried as its feed's failure
// (SRS079<!-- The crafting module puts each craft's chosen projects, or that craft's failure, across the boundary -->),
// so a failed feed costs only its own craft
// (SRS081<!-- The crafting module confines a craft's feed failure to that craft -->).
func fetch(ctx context.Context, source *upstream.Supplier, request boundary.CraftingRequest) (boundary.CraftingPayload, error) {
	if err := validate(request); err != nil {
		return boundary.CraftingPayload{}, upstream.Invalid(err.Error())
	}

	ctx, cancel := context.WithTimeout(ctx, fillBudget)
	defer cancel()

	orders := readFeeds(ctx, source, request, backendDay(time.Now()))
	projects := (&walk{ctx: ctx, source: source, filling: true}).fill(request, orders)

	perCraft := make([][]boundary.CraftingEntry, len(craftFeeds))
	for i, c := range craftFeeds {
		perCraft[i] = projects[i]
		if len(perCraft[i]) == 0 {
			message := c.unavailable()
			perCraft[i] = []boundary.CraftingEntry{{Available: false, Message: &message}}
		}
	}
	return boundary.CraftingPayload{Entries: interleave(perCraft...)}, nil
}

// readFeeds reads every craft's feed concurrently and returns each craft's
// candidates in the day's order, in craftFeeds' order. A feed that failed has
// none.
func readFeeds(ctx context.Context, source *upstream.Supplier, request boundary.CraftingRequest, day time.Time) [][]candidate {
	orders := make([][]candidate, len(craftFeeds))
	var wg sync.WaitGroup
	for i, c := range craftFeeds {
		wg.Go(func() {
			listed, err := upstream.Get(ctx, source, c.url, candidates)
			if err != nil {
				return
			}
			orders[i] = dayOrder(listed, c.asked(request).FromNewest, day)
		})
	}
	wg.Wait()
	return orders
}

// walk fills one read's photo slots. While filling, a photo is asked of the
// source; once filling has ended, only what the cache already holds is taken
// and nothing is requested
// (SRS080<!-- The crafting module answers each read within the page's time for one read, however slowly its source answers -->).
type walk struct {
	ctx     context.Context
	source  *upstream.Supplier
	filling bool
}

// attempt is what became of one candidate.
type attempt int

const (
	// filled is a candidate whose photo the read carries.
	filled attempt = iota
	// passedOver is a candidate that failed, held or fresh, and gives way to the
	// next in the day's order
	// (SRS076<!-- The crafting module chooses each craft's projects afresh each day from the newest in its window -->).
	passedOver
	// heldBack is a candidate with no photo held once filling has ended: it
	// takes its slot, and a later read carries it once its photo is held.
	heldBack
)

// fill takes the day's slots in interleave order, one try per candidate, and
// returns each craft's projects in craftFeeds' order.
func (w *walk) fill(request boundary.CraftingRequest, orders [][]candidate) [][]boundary.CraftingEntry {
	projects := make([][]boundary.CraftingEntry, len(craftFeeds))
	next := make([]int, len(craftFeeds))
	for slot := range maxPerDay {
		for i, c := range craftFeeds {
			if slot >= c.asked(request).PerDay {
				continue
			}
			for next[i] < len(orders[i]) {
				chosen := orders[i][next[i]]
				next[i]++
				photo, outcome := w.try(chosen)
				if outcome == passedOver {
					continue
				}
				if outcome == filled {
					projects[i] = append(projects[i], boundary.CraftingEntry{Available: true, Title: &chosen.title, Photo: &photo})
				}
				break
			}
		}
	}
	return projects
}

// try asks for one candidate's photo. A photo addressed anywhere but the image
// host is passed over without a request
// (SRS073<!-- The crafting module takes its projects from one external craft-project source, and their photos only from that source's image host -->).
// Filling ends at the read's first fresh timeout, at a refusal by the rate limit,
// which is never a photo's failure, and once the filling time is spent.
func (w *walk) try(chosen candidate) (string, attempt) {
	target, ok := photoTarget(chosen.photo)
	if !ok {
		return "", passedOver
	}

	if w.filling && w.ctx.Err() == nil {
		photo, err := upstream.Get(w.ctx, w.source, target, photoData)
		if err == nil {
			return photo, filled
		}
		var failure *upstream.Error
		if !errors.As(err, &failure) {
			return "", passedOver
		}
		switch {
		case failure.Outcome == upstream.RateLimited, failure.Outcome == upstream.ShuttingDown:
			w.filling = false
			return "", heldBack
		case failure.Outcome == upstream.Timeout && !failure.Held:
			w.filling = false
		}
		return "", passedOver
	}

	w.filling = false
	photo, held, err := upstream.Held(w.source, target, photoData)
	switch {
	case !held:
		return "", heldBack
	case err != nil:
		return "", passedOver
	}
	return photo, filled
}
