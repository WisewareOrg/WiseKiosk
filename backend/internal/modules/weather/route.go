package weather

import (
	"context"
	"math"
	"net/http"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// WeatherRoute is this module's whole footprint in the shared tree: the
// generated server interface is what obliges the method below to exist. Build
// one with NewRoute.
type WeatherRoute struct {
	route upstream.Route[boundary.WeatherRequest, boundary.WeatherPayload]
}

// NewRoute returns the module's route, answered through a supplier built from
// Config over transport. Open-Meteo is keyless, so the policy names no secret.
// The request is pre-set to NaN: a coordinate still NaN after a decode is one
// the body did not carry, JSON having no NaN literal to write, which is
// distinct from a coordinate of nought.
func NewRoute(transport http.RoundTripper) WeatherRoute {
	openMeteo := upstream.NewSupplier(Config(), transport)
	return WeatherRoute{route: upstream.Route[boundary.WeatherRequest, boundary.WeatherPayload]{
		Module: Module,
		New:    func() boundary.WeatherRequest { return boundary.WeatherRequest{Lat: math.NaN(), Lon: math.NaN()} },
		Fetch: func(ctx context.Context, request boundary.WeatherRequest) (boundary.WeatherPayload, error) {
			return fetch(ctx, openMeteo, request)
		},
	}}
}

// PostApiWeather serves the schema's POST /api/weather. What a request carries
// is the generated request body, so the two names in it are the schema's and are
// spelled nowhere in this package; what this module judges is the point they
// stand for
// (SRS043<!-- The weather module declares the known-good constraint the location it is asked about must satisfy -->).
func (wr WeatherRoute) PostApiWeather(w http.ResponseWriter, r *http.Request) {
	wr.route.ServeHTTP(w, r)
}

// errRequestMissingCoordinate is the rejection for a body that left a
// coordinate out.
var errRequestMissingCoordinate = upstream.Invalid("the request must name both a latitude and a longitude")

// fetch judges the point a request names and asks the source about it. A
// coordinate still NaN is one the body left out, and is refused before validate
// so the rejection names what was omitted rather than a range it never fell
// outside. The
// answer is held under the URL, which writes the decoded point this module's
// one way, so two spellings of one place are one cache entry rather
// than two, and so one upstream call per TTL
// (SRS047<!-- The weather module asks an answering source at most four times an hour for a location -->).
func fetch(ctx context.Context, openMeteo *upstream.Supplier, request boundary.WeatherRequest) (boundary.WeatherPayload, error) {
	if math.IsNaN(request.Lat) || math.IsNaN(request.Lon) {
		return boundary.WeatherPayload{}, errRequestMissingCoordinate
	}
	if err := validate(request); err != nil {
		return boundary.WeatherPayload{}, upstream.Invalid(err.Error())
	}
	return upstream.Get(ctx, openMeteo, buildURL(request), Shape)
}
