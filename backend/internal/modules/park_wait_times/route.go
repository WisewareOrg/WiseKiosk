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

// themeParksWiki is the supplier every park request is answered through, one per
// process. themeparks.wiki is keyless, so its policy names no secret. It is read
// at call time.
var themeParksWiki = upstream.NewSupplier(Config())

// route is this module's data route.
var route = upstream.Route[boundary.ParkWaitTimesRequest, boundary.ParkWaitTimesPayload]{
	Module: Module,
	Fetch:  fetch,
}

// ParkWaitTimesRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the method below to exist. It is
// usable at its zero value.
type ParkWaitTimesRoute struct{}

// PostApiParkWaitTimes serves the schema's POST /api/park-wait-times. A
// request may name several parks
// (SRS054<!-- The park-wait-times module reports on the parks its
// configuration names -->), each fetched concurrently through its own pair of
// upstream.Get calls
// (SRS067<!-- The park-wait-times module confines a failure to the part of
// its own response the failure touches -->).
func (ParkWaitTimesRoute) PostApiParkWaitTimes(w http.ResponseWriter, r *http.Request) {
	route.ServeHTTP(w, r)
}

// errRequestNamesNoPark is the rejection for a request naming no park.
var errRequestNamesNoPark = errors.New("the request must name at least one park")

// fetch answers one request: every park it names, in request order. A caller
// whose context ended is the one failure that is the whole request's rather
// than a park's.
func fetch(ctx context.Context, request boundary.ParkWaitTimesRequest) (boundary.ParkWaitTimesPayload, error) {
	if len(request.Parks) == 0 {
		return boundary.ParkWaitTimesPayload{}, upstream.Invalid(errRequestNamesNoPark.Error())
	}

	excluded := newExclusion(request)
	fetched := fetchParksConcurrently(ctx, request.Parks, excluded)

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
func fetchParksConcurrently(ctx context.Context, configuredParks []string, excluded exclusion) []fetchedPark {
	results := make([]fetchedPark, len(configuredParks))
	var wg sync.WaitGroup
	for i, configured := range configuredParks {
		wg.Add(1)
		go func(i int, configured string) {
			defer wg.Done()
			park, err := fetchPark(ctx, configured, excluded)
			results[i] = fetchedPark{park: park, err: err}
		}(i, configured)
	}
	wg.Wait()
	return results
}

// fetchPark reads rides (live endpoint) and hours (schedule endpoint),
// cached under distinct URLs, dropping any row excluded carries away. It
// resolves the configured park to what its card shows and what its requests
// fetch (resolvePark): a recognized park keeps its pretty name throughout;
// an unrecognized one is fetched as configured and named from the schedule
// answer's own park name, falling back to the configured string until that
// answer arrives. See
// SRS067<!-- The park-wait-times module confines a failure to the part of
// its own response the failure touches --> for why hours failing costs this
// park only its hours, not its rides. A 404 against the fetched identifier
// is this park's own unsupported outcome — permanent, distinct from every
// other failure, which stays transient/retryable (#309 wait-times module implementation, build spec decisions
// 1-2). The error returned is only a caller whose context ended.
func fetchPark(ctx context.Context, configured string, excluded exclusion) (boundary.ParkWaitTimesPark, error) {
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

// endedCaller reports whether err is a caller whose context ended.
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
// distinct from a transient one (#309 wait-times module implementation, build spec decisions 1-2).
var errUnsupportedPark = errors.New("the source has no such park")
