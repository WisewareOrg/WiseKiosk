// The WiseKiosk backend: one origin serving the frontend bundle, whatever an
// operator has mounted beside it, and the API.
package main

import (
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/headers"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/health"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/modules/camping"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/modules/crafting"
	parkwaittimes "github.com/WisewareOrg/WiseKiosk/backend/internal/modules/park_wait_times"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/modules/weather"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/staticserve"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

const (
	// addr is the service port, fixed by ADR 0020 rev 7.
	addr = ":8080"
	// defaultStaticRoot is the bundle location for a run from the repository
	// root; a container points -static-root at its own.
	defaultStaticRoot = "frontend/dist"
	// readHeaderTimeout bounds how long a connection may take to send its request
	// headers. It is a free choice, recorded in docs/ARCHITECTURE.md § Backend.
	readHeaderTimeout = 10 * time.Second
)

// exit is the seam a test overrides to end the process without ending the test binary.
var exit = os.Exit

func main() {
	exit(run(os.Args[1:], os.Stderr))
}

// run parses flags out of args and serves, returning the process exit code.
// It is kept apart from main so it can run under test with its own flag set and
// injected stderr — main() itself cannot: it either blocks serving or exits the
// test binary.
//
// serve below is the seam a test overrides to serve without binding the fixed
// port.
func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("wisekiosk", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("static-root", defaultStaticRoot, "directory served as the frontend bundle")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	err := serve(addr, newServer(upstream.NewTransport(), staticserve.New(http.Dir(*root)), nil))
	log.New(stderr, "", 0).Println(err)
	return 1
}

// serve is the seam a test overrides to avoid binding the fixed port.
var serve = func(addr string, h http.Handler) error {
	return (&http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: readHeaderTimeout}).ListenAndServe()
}

// newServer assembles the routes: the boundary schema's own, the seam over the
// rest of the API path space, and the served tree for everything else. A nil
// seam is the framework's own, which answers for every API path the schema
// declares no route at. The schema's paths are registered by the generated
// router, so no path it declares is written here (ADR 0008 rev 9).
//
// A module data route's generated pattern is more specific than the /api/ seam,
// so it takes that path — the schema decides where a route is and the module
// embedded in schemaRoutes decides what it does. The generated wrapper reads
// nothing of the request on the way: a module route's inputs are its JSON body,
// which the module's upstream.Route decodes, so the wrapper binds nothing and
// has no rejection of its own to write.
//
// Every module's route calls its source over transport.
//
// headers.Wrap sits over the whole mux, so every response — the served tree,
// the seam and every schema route alike — carries the same response headers.
func newServer(transport http.RoundTripper, static, seam http.Handler) http.Handler {
	// Unkeyed, so a field schemaRoutes gains without its route here fails to compile.
	routes := schemaRoutes{
		health.Route{},
		weather.NewRoute(transport),
		parkwaittimes.NewRoute(transport),
		crafting.NewRoute(transport),
		camping.NewRoute(transport),
	}
	mux := http.NewServeMux()
	boundary.HandlerFromMux(routes, mux)
	if seam == nil {
		seam = upstream.NewFallback(mux)
	}
	mux.Handle("/api/", seam)
	mux.Handle("/", static)
	return headers.Wrap(mux)
}

// schemaRoutes is the whole of the boundary schema's server interface, and the
// explicit list of the modules the backend serves: the infrastructure route and
// each module's route embedded here (ADR 0008 rev 9).
type schemaRoutes struct {
	healthRoute
	weatherRoute
	parkWaitTimesRoute
	craftingRoute
	campingRoute
}

// Each module's route is named Route, so embedding them under their own names would give the composite
// five fields of one name; an alias gives each its own.
type (
	healthRoute        = health.Route
	weatherRoute       = weather.Route
	parkWaitTimesRoute = parkwaittimes.Route
	craftingRoute      = crafting.Route
	campingRoute       = camping.Route
)

// The tie the composite exists for, asserted where it is read rather than at the
// call above: a schema route no embedded type serves is a missing method here.
var _ boundary.ServerInterface = schemaRoutes{}
