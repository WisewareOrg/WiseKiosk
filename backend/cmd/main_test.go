package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/staticserve"
)

const indexBody = "<!doctype html><div id=\"app\"></div>"

// assembled returns a server over a temporary tree holding an index, with api
// at the /api/ seam.
func assembled(t *testing.T, api http.Handler) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(indexBody), 0o644); err != nil {
		t.Fatalf("writing the index: %v", err)
	}
	return newServer(staticserve.New(http.Dir(dir)), api)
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
	recorder := get(assembled(t, nil), healthPath)

	if recorder.Code != http.StatusOK {
		t.Errorf("GET %s: status = %d, want %d", healthPath, recorder.Code, http.StatusOK)
	}
}

func TestRoutesTheServedTree(t *testing.T) {
	handler := assembled(t, nil)

	recorder := get(handler, "/")
	if recorder.Code != http.StatusOK || recorder.Body.String() != indexBody {
		t.Errorf("GET /: status = %d body = %q, want %d and the index", recorder.Code, recorder.Body.String(), http.StatusOK)
	}
	if recorder := get(handler, "/no-such-asset.js"); recorder.Code != http.StatusNotFound {
		t.Errorf("GET /no-such-asset.js: status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func TestApiIsNotFoundUntilARouterIsSupplied(t *testing.T) {
	handler := assembled(t, nil)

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

	recorder := get(assembled(t, api), "/api/source")
	if recorder.Code != http.StatusTeapot {
		t.Errorf("status = %d, want the supplied handler's %d", recorder.Code, http.StatusTeapot)
	}
	if reached != "/api/source" {
		t.Errorf("the seam saw %q, want %q", reached, "/api/source")
	}
}

// An empty body is each module's own rejection, which neither the served tree
// nor the framework fallback can produce, so a request answered with it reached
// that module's route through the real assembly.
func TestEachModuleRouteIsReachedThroughTheAssembly(t *testing.T) {
	handler := assembled(t, nil)

	for _, path := range []string{"/api/weather", "/api/park-wait-times"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("POST %s: status = %d, want %d (%s)", path, recorder.Code, http.StatusBadRequest, recorder.Body)
			}
			if body := recorder.Body.String(); !strings.Contains(body, `"cause":"invalid-parameters"`) {
				t.Errorf("POST %s: body = %q, want the module's own rejection", path, body)
			}
		})
	}
}

// The framework's fallback tells a path no route serves from a route reached by
// the wrong method, through the mux the process builds.
func TestTheFallbackAnswersUnroutedApiRequestsThroughTheAssembly(t *testing.T) {
	handler := assembled(t, nil)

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
