package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/staticserve"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/canarytest"
)

// roundTripFunc is a transport written as a function.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// refused is the transport of a server whose source these cases do not read: it
// answers every call with an error, which keeps the server off the network.
var refused = roundTripFunc(func(*http.Request) (*http.Response, error) {
	return nil, errors.New("no source in this test")
})

const indexBody = "<!doctype html><div id=\"app\"></div>"

// assembled returns a server over a temporary tree holding an index, with api
// at the /api/ seam.
func assembled(t *testing.T, transport http.RoundTripper, api http.Handler) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(indexBody), 0o600); err != nil {
		t.Fatalf("writing the index: %v", err)
	}
	return newServer(transport, staticserve.New(http.Dir(dir)), api)
}

// send runs one request against a handler.
func send(handler http.Handler, method, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

// get runs one GET against a handler, which is every served surface but a
// module data route.
func get(handler http.Handler, target string) *httptest.ResponseRecorder {
	return send(handler, http.MethodGet, target)
}

// healthPath is the path the boundary schema declares for liveness. It is
// asserted here rather than defined: newServer registers what the generated
// router registers, so a schema that moved the route fails this test.
const healthPath = "/healthz"

func TestRoutesHealth(t *testing.T) {
	recorder := get(assembled(t, refused, nil), healthPath)

	if recorder.Code != http.StatusOK {
		t.Errorf("GET %s: status = %d, want %d", healthPath, recorder.Code, http.StatusOK)
	}
}

func TestRoutesTheServedTree(t *testing.T) {
	handler := assembled(t, refused, nil)

	recorder := get(handler, "/")
	if recorder.Code != http.StatusOK || recorder.Body.String() != indexBody {
		t.Errorf("GET /: status = %d body = %q, want %d and the index", recorder.Code, recorder.Body.String(), http.StatusOK)
	}
	if recorder := get(handler, "/no-such-asset.js"); recorder.Code != http.StatusNotFound {
		t.Errorf("GET /no-such-asset.js: status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func TestApiIsNotFoundUntilARouterIsSupplied(t *testing.T) {
	handler := assembled(t, refused, nil)

	for _, target := range []string{"/api/", "/api/anything", "/api/a/b/c"} {
		recorder := get(handler, target)
		if recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want %d", target, recorder.Code, http.StatusNotFound)
		}
		if strings.Contains(recorder.Body.String(), indexBody) {
			t.Errorf("GET %s: body = %q, want no fallback to the index", target, recorder.Body.String())
		}
	}
}

func TestApiSeamReceivesEveryApiPath(t *testing.T) {
	var reached string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = r.URL.Path
		w.WriteHeader(http.StatusTeapot)
	})

	recorder := get(assembled(t, refused, api), "/api/source")
	if recorder.Code != http.StatusTeapot {
		t.Errorf("status = %d, want the supplied handler's %d", recorder.Code, http.StatusTeapot)
	}
	if reached != "/api/source" {
		t.Errorf("the seam saw %q, want %q", reached, "/api/source")
	}
}

// Each module route is reached by the body only its own module admits, and the
// body the other module admits is that module's own rejection. A response that
// names the module is the module's failure, which only a request admitted past
// its judgement can produce; a 400 is a rejection. Wiring either path to the
// other module's handler changes one of the two, so a swap fails here.
//
// The transport the server is built over counts the calls that reach it, and an
// admitted request is one that made a call: a server that built its modules
// over some other transport would leave the count where it was.
func TestEachModuleRouteIsReachedThroughTheAssembly(t *testing.T) {
	// An unresolved key fails camping's route before any call, so the key is planted.
	canarytest.Plant(t, "NPS_API_KEY")
	var calls atomic.Int64
	handler := assembled(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("no source in this test")
	}), nil)

	const (
		weatherBody = `{"lat":0,"lon":0}`
		parkBody    = `{"parks":["Magic Kingdom"]}`
		// craftingBody asks for knitting's first card from a window of one.
		craftingBody = `{"craft":"knitting","position":1,"fromNewest":1,"width":1,"height":1}`
		// campingBody asks for the first place's one photo.
		campingBody = `{"position":1,"photos":1,"width":1,"height":1}`
	)
	cases := []struct {
		name   string
		path   string
		body   string
		status int
		module string
		called bool
	}{
		{"weather path, the body weather admits", "/api/weather", weatherBody, http.StatusBadGateway, `"module":"weather"`, true},
		{"weather path, the body park admits", "/api/weather", parkBody, http.StatusBadRequest, "", false},
		{"park path, the body park admits", "/api/park-wait-times", parkBody, http.StatusOK, `"parks"`, true},
		{"park path, the body weather admits", "/api/park-wait-times", weatherBody, http.StatusBadRequest, "", false},
		{"crafting path, the body crafting admits", "/api/crafting", craftingBody, http.StatusBadGateway, `"module":"crafting"`, true},
		{"crafting path, a body naming no craft", "/api/crafting", `{}`, http.StatusBadRequest, "", false},
		{"camping path, the body camping admits", "/api/camping", campingBody, http.StatusBadGateway, `"module":"camping"`, true},
		{"camping path, a body naming no place", "/api/camping", `{}`, http.StatusBadRequest, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := calls.Load()
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body)))

			if reached := calls.Load() > before; reached != c.called {
				t.Errorf("POST %s: reached the source = %t, want %t", c.path, reached, c.called)
			}
			if recorder.Code != c.status {
				t.Fatalf("POST %s: status = %d, want %d (%s)", c.path, recorder.Code, c.status, recorder.Body)
			}
			if c.module != "" && !strings.Contains(recorder.Body.String(), c.module) {
				t.Errorf("POST %s: body = %q, want it to carry %s", c.path, recorder.Body, c.module)
			}
		})
	}
}

// registrations records the patterns the generated routes register, which the
// generator derives from the boundary schema.
type registrations struct {
	http.ServeMux
	patterns []string
}

func (r *registrations) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
	r.ServeMux.HandleFunc(pattern, handler)
}

// moduleDataRoutes is the path of every module data route the generated
// registration declares: the POST routes under /api/.
func moduleDataRoutes(t *testing.T) []string {
	t.Helper()

	var recorded registrations
	boundary.HandlerFromMux(schemaRoutes{}, &recorded)

	var paths []string
	for _, pattern := range recorded.patterns {
		if path, ok := strings.CutPrefix(pattern, http.MethodPost+" "); ok && strings.HasPrefix(path, "/api/") {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		t.Fatal("the generated registration declares no module data route")
	}
	return paths
}

// Every module data route the generated registration declares is served by a route the assembly
// built. A route the assembly left unbuilt answers with the zero value of its
// type, which has nothing to fetch with, so a request that no module rejects
// would panic or fail rather than be refused by the module. An empty object
// names no coordinate and no park, which is each module's own rejection.
func TestEveryModuleRouteTheSchemaDeclaresIsBuiltByTheAssembly(t *testing.T) {
	handler := assembled(t, refused, nil)

	for _, path := range moduleDataRoutes(t) {
		t.Run(path, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Errorf("POST %s panicked: %v, want the module's own rejection", path, recovered)
				}
			}()

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))

			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"cause":"invalid-parameters"`) {
				t.Errorf("POST %s: status = %d body = %q, want the module's rejection of a request naming nothing", path, recorder.Code, recorder.Body)
			}
		})
	}
}

// The framework's fallback tells a path no route serves from a route reached by
// the wrong method, through the mux the process builds.
func TestTheFallbackAnswersUnroutedApiRequestsThroughTheAssembly(t *testing.T) {
	handler := assembled(t, refused, nil)

	notFound := get(handler, "/api/nope")
	if notFound.Code != http.StatusNotFound || !strings.Contains(notFound.Body.String(), `"cause":"unknown-source"`) {
		t.Errorf("GET /api/nope: status = %d body = %q, want 404 unknown-source", notFound.Code, notFound.Body)
	}

	wrongMethod := get(handler, "/api/weather")
	if wrongMethod.Code != http.StatusMethodNotAllowed || !strings.Contains(wrongMethod.Body.String(), `"cause":"method-not-allowed"`) {
		t.Errorf("GET /api/weather: status = %d body = %q, want 405 method-not-allowed", wrongMethod.Code, wrongMethod.Body)
	}
	if allow := wrongMethod.Header().Get("Allow"); allow != http.MethodPost {
		t.Errorf("GET /api/weather: Allow = %q, want %q", allow, http.MethodPost)
	}
}

func TestRunReturnsTwoOnABadFlag(t *testing.T) {
	var stderr bytes.Buffer
	if code := run([]string{"-no-such-flag"}, &stderr); code != 2 {
		t.Errorf("run: code = %d, want 2", code)
	}
	if stderr.Len() == 0 {
		t.Error("run: no usage written to stderr for a bad flag")
	}
}

func TestRunServesUntilTheListenerFails(t *testing.T) {
	original := serve
	wantErr := errors.New("boom")
	var gotAddr string
	serve = func(a string, h http.Handler) error {
		gotAddr = a
		return wantErr
	}
	t.Cleanup(func() { serve = original })

	var stderr bytes.Buffer
	if code := run(nil, &stderr); code != 1 {
		t.Errorf("run: code = %d, want 1", code)
	}
	if gotAddr != addr {
		t.Errorf("run: serve called with addr = %q, want %q", gotAddr, addr)
	}
	if !strings.Contains(stderr.String(), wantErr.Error()) {
		t.Errorf("run: stderr = %q, want it to contain %q", stderr.String(), wantErr.Error())
	}
}

func TestMainExitsWithWhatRunReturnsOverTheProcessArgumentsAndStderr(t *testing.T) {
	originalExit, originalArgs, originalStderr := exit, os.Args, os.Stderr
	t.Cleanup(func() { exit, os.Args, os.Stderr = originalExit, originalArgs, originalStderr })
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stderr.Close(); err != nil {
			t.Error(err)
		}
	})
	exitCode := -1
	exit = func(code int) { exitCode = code }
	os.Args, os.Stderr = []string{"wisekiosk", "-no-such-flag"}, stderr

	main()

	if exitCode != 2 {
		t.Errorf("main exited with %d, want 2 for a flag run does not know", exitCode)
	}
	written, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatalf("reading stderr: %v", err)
	}
	if !strings.Contains(string(written), "no-such-flag") {
		t.Errorf("stderr = %q, want the flag named", written)
	}
}
