package weather

import (
	"context"
	"errors"
	"math"
	"net/http"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// openMeteo is the supplier every weather request is answered through, one per
// process. Open-Meteo is keyless, so its policy names no secret. It is read at
// call time, so a test may swap it for one of its own.
var openMeteo = upstream.NewSupplier(Config())

// route is this module's data route. The request is pre-set to NaN: a
// coordinate still NaN after a decode is one the body did not carry, JSON
// having no NaN literal to write, which is distinct from a coordinate of
// nought.
var route = upstream.Route[boundary.WeatherRequest, boundary.WeatherPayload]{
	Module: Module,
	New:    func() boundary.WeatherRequest { return boundary.WeatherRequest{Lat: math.NaN(), Lon: math.NaN()} },
	Fetch:  fetch,
}

// WeatherRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the method below to exist. It is
// usable at its zero value.
type WeatherRoute struct{}

// PostApiWeather serves the schema's POST /api/weather. What a request carries
// is the generated request body, so the two names in it are the schema's and are
// spelled nowhere in this package; what this module judges is the point they
// stand for
// (SRS043<!-- The weather module declares the known-good constraint the location it is asked about must satisfy -->).
func (WeatherRoute) PostApiWeather(w http.ResponseWriter, r *http.Request) {
	route.ServeHTTP(w, r)
}

// errRequestMissingCoordinate is the rejection for a body that left a coordinate
// out. The NaN pre-fill is the load-bearing half of that judgement: validate
// refuses an omitted coordinate on its own, and this buys the message naming
// what the body left out rather than a range it never fell outside.
var errRequestMissingCoordinate = errors.New("the request must name both a latitude and a longitude")

// fetch judges the point a request names and asks the source about it. The
// answer is held under the URL, which writes the decoded point this module's
// one way, so two spellings of one place are one cache entry and one rate budget
// rather than two
// (SRS047<!-- The weather module asks an answering source at most four times an hour for a location -->).
func fetch(ctx context.Context, request boundary.WeatherRequest) (boundary.WeatherPayload, error) {
	if math.IsNaN(request.Lat) || math.IsNaN(request.Lon) {
		return boundary.WeatherPayload{}, upstream.Invalid(errRequestMissingCoordinate.Error())
	}
	if err := validate(request); err != nil {
		return boundary.WeatherPayload{}, upstream.Invalid(err.Error())
	}
	return upstream.Get(ctx, openMeteo, buildURL(request), Shape)
}
