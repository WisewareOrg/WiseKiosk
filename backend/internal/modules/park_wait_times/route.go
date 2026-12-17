package park_wait_times

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// ParkWaitTimesRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the method below to exist. Build
// one with NewRoute.
type ParkWaitTimesRoute struct {
	route upstream.Route[boundary.ParkWaitTimesRequest, boundary.ParkWaitTimesPayload]
}

// NewRoute returns the module's route, answered through a supplier built from
// Config over transport. themeparks.wiki is keyless, so the policy names no
// secret.
func NewRoute(transport http.RoundTripper) ParkWaitTimesRoute {
	themeParksWiki := upstream.NewSupplier(Config(), transport)
	return ParkWaitTimesRoute{route: upstream.Route[boundary.ParkWaitTimesRequest, boundary.ParkWaitTimesPayload]{
		Module: Module,
		Fetch: func(ctx context.Context, request boundary.ParkWaitTimesRequest) (boundary.ParkWaitTimesPayload, error) {
			return fetch(ctx, themeParksWiki, request)
		},
	}}
}

// PostApiParkWaitTimes serves the schema's POST /api/park-wait-times. A
// request may name several parks
// (SRS054<!-- The park-wait-times module reports on the parks its
// configuration names -->), each fetched concurrently through its own pair of
// upstream.Get calls
// (SRS067<!-- The park-wait-times module confines a failure to the part of
// its own response the failure touches -->).
func (pr ParkWaitTimesRoute) PostApiParkWaitTimes(w http.ResponseWriter, r *http.Request) {
	pr.route.ServeHTTP(w, r)
}

// errRequestNamesNoPark is the rejection for a request naming no park.
var errRequestNamesNoPark = upstream.Invalid("the request must name at least one park")

// fetch answers one request: every park it names, in request order. A caller
// whose context ended is the one failure that is the whole request's rather
// than a park's.
func fetch(ctx context.Context, themeParksWiki *upstream.Supplier, request boundary.ParkWaitTimesRequest) (boundary.ParkWaitTimesPayload, error) {
	if len(request.Parks) == 0 {
		return boundary.ParkWaitTimesPayload{}, errRequestNamesNoPark
	}

	excluded := newExclusion(request)
	fetched := fetchParksConcurrently(ctx, themeParksWiki, request.Parks, excluded)

	payload := boundary.ParkWaitTimesPayload{Parks: make([]boundary.ParkWaitTimesPark, 0, len(fetched))}
	for _, result := range fetched {
		if result.err != nil {
			return boundary.ParkWaitTimesPayload{}, result.err
		}
		payload.Parks = append(payload.Parks, result.park)
	}
	return payload, nil
}

// fetchedPark is one park's fetchPark outcome, carried in request order.
type fetchedPark struct {
	park boundary.ParkWaitTimesPark
	err  error
}

// fetchParksConcurrently runs fetchPark per park concurrently, returns
// outcomes in request order; each goroutine writes its own pre-sized slice
// index (race-free, no mutex).
func fetchParksConcurrently(ctx context.Context, themeParksWiki *upstream.Supplier, configuredParks []string, excluded exclusion) []fetchedPark {
	results := make([]fetchedPark, len(configuredParks))
	var wg sync.WaitGroup
	for i, configured := range configuredParks {
		wg.Add(1)
		go func(i int, configured string) {
			defer wg.Done()
			park, err := fetchPark(ctx, themeParksWiki, configured, excluded)
			results[i] = fetchedPark{park: park, err: err}
		}(i, configured)
	}
	wg.Wait()
	return results
}

// fetchPark reads rides (live endpoint) and hours (schedule endpoint) through
// two Get calls, dropping any row excluded carries away. resolvePark gives the
// park's card name and fetch identifier; an unrecognized park is named from the
// schedule answer. A failed live read leaves the park unavailable, and a 404
// there is its permanent unsupported outcome; a failed schedule read costs only
// the hours
// (SRS067<!-- The park-wait-times module confines a failure to the part of
// its own response the failure touches -->). The error returned is only a
// caller whose context ended.
func fetchPark(ctx context.Context, themeParksWiki *upstream.Supplier, configured string, excluded exclusion) (boundary.ParkWaitTimesPark, error) {
	name, entityID, known := resolvePark(configured)
	// label is the name shown until the schedule answer can better it: a known
	// park's pretty name, or the configured string for a pass-through park.
	label := name
	if label == "" {
		label = configured
	}

	rides, err := upstream.Get(ctx, themeParksWiki, entityBaseURL+entityID+"/live", func(body []byte) ([]boundary.ParkWaitTimesRide, error) {
		return shapeRides(body, excluded)
	})
	if err != nil {
		if endedCaller(err) {
			return boundary.ParkWaitTimesPark{}, err
		}
		var failure *upstream.Error
		if errors.As(err, &failure) && failure.Outcome == upstream.UpstreamStatus && failure.Status == http.StatusNotFound {
			return unavailable(label, errUnsupportedPark.Error()), nil
		}
		return unavailable(label, err.Error()), nil
	}

	// scheduled is what the schedule answer gives: a name even where its hours
	// could not be shaped.
	type scheduled struct {
		name  string
		hours *boundary.ParkWaitTimesHours
	}
	schedule, err := upstream.Get(ctx, themeParksWiki, entityBaseURL+entityID+"/schedule", func(body []byte) (scheduled, error) {
		scheduleName, shapedHours, err := shapeSchedule(body, time.Now())
		if err != nil {
			return scheduled{name: scheduleName}, nil
		}
		return scheduled{name: scheduleName, hours: shapedHours}, nil
	})
	if endedCaller(err) {
		return boundary.ParkWaitTimesPark{}, err
	}

	var hours *boundary.ParkWaitTimesHours
	if err == nil {
		hours = schedule.hours
		// A pass-through park draws its name from the source's own; a
		// recognized one keeps the pretty name resolvePark gave it.
		if !known && schedule.name != "" {
			label = schedule.name
		}
	}

	return boundary.ParkWaitTimesPark{
		Name:      label,
		Available: true,
		Hours:     hours,
		Rides:     &rides,
	}, nil
}

func endedCaller(err error) bool {
	var failure *upstream.Error
	return errors.As(err, &failure) && failure.Outcome == upstream.ShuttingDown
}

// unavailable is a park's payload entry where its own upstream calls could
// not be read. name is the best identity in hand: a known park's pretty
// name, or the configured string for a park whose own name the source never
// got to supply.
func unavailable(name, message string) boundary.ParkWaitTimesPark {
	return boundary.ParkWaitTimesPark{Name: name, Available: false, Message: &message}
}

// errUnsupportedPark is a resolved-or-passed-through identifier the source
// itself does not recognise (a 404) — this park's own permanent failure,
// distinct from a transient one.
var errUnsupportedPark = errors.New("the source has no such park")
