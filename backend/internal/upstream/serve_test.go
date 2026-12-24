package upstream

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/errtest"
)

// TestNonConformingParametersAreRejectedWithNoUpstreamCall reads the rejection
// contract rather than any judgement: what the module makes of a request is the
// module's, and what this asserts is that the answer it is given to write is the
// client rejection the boundary declares and that nothing goes upstream behind
// it. Which values a source admits is that module's own item to fail.
func TestNonConformingParametersAreRejectedWithNoUpstreamCall(t *testing.T) {
	rig := newRig(t, testConfig())

	recorder := ask(rig.handler, http.MethodPost, "/api/readings", `{}`)

	wantRejection(t, recorder, http.StatusBadRequest, "invalid-parameters")
	if got := decoded(t, recorder)["message"]; got != "a station is required" {
		t.Errorf("message = %v, want the module's own text verbatim", got)
	}
	if calls := rig.mock.count(); calls != 0 {
		t.Errorf("upstream calls = %d, want none", calls)
	}

	// The accepted variant: the same route, a request that names a station.
	if served := rig.askStation("one"); served.Code != http.StatusOK {
		t.Errorf("a request naming a station: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}
}

// The request body is read as this module's parameters, strictly: a body that is
// not one JSON value of the module's shape, an unknown field, or a body that
// cannot be read is the same 400, and a known-good body beside each is served.
func TestARequestBodyIsDecodedStrictlyIntoTheModulesOwnType(t *testing.T) {
	const rejection = `{"cause":"invalid-parameters","message":"the request body could not be read as this source's parameters"}`

	rig := newRig(t, testConfig())

	for name, body := range map[string]string{
		"an unknown field":          `{"station":"one","altitude":10}`,
		"not JSON":                  `not json`,
		"an array":                  `["one"]`,
		"a field of the wrong type": `{"station":1}`,
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			recorder := ask(rig.handler, http.MethodPost, "/api/readings", body)

			if recorder.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if got := recorder.Body.String(); got != rejection {
				t.Errorf("body = %q, want %q", got, rejection)
			}
		})
	}

	t.Run("rejects no body at all", func(t *testing.T) {
		recorder := ask(rig.handler, http.MethodPost, "/api/readings", "")
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
		}
		if got := recorder.Body.String(); got != rejection {
			t.Errorf("body = %q, want %q", got, rejection)
		}
	})

	t.Run("rejects a body that cannot be read", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		rig.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/readings", errReadCloser{}))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
		}
		if got := recorder.Body.String(); got != rejection {
			t.Errorf("body = %q, want %q", got, rejection)
		}
	})

	if calls := rig.mock.count(); calls != 0 {
		t.Errorf("the rejected requests made %d upstream calls, want none", calls)
	}

	// Each accepted variant: the known field alone, and bytes trailing one
	// complete JSON value, which are left unread rather than refused.
	for name, body := range map[string]string{
		"the known field":                      `{"station":"one"}`,
		"bytes trailing a complete JSON value": `{"station":"two"}trailing`,
	} {
		t.Run("admits "+name, func(t *testing.T) {
			if recorder := ask(rig.handler, http.MethodPost, "/api/readings", body); recorder.Code != http.StatusOK {
				t.Errorf("status = %d, want %d (%s)", recorder.Code, http.StatusOK, recorder.Body)
			}
		})
	}
}

// A request value is made fresh for each request, and a nil New is the zero
// value: what a body omits is what New gave, and nothing one request decodes is
// there for the next.
func TestAnOmittedFieldTakesTheValueNewGaveAndNilNewIsTheZeroValue(t *testing.T) {
	var seen []string
	var made atomic.Int64
	route := Route[stationRequest, map[string]any]{
		Module: "readings",
		New: func() stationRequest {
			made.Add(1)
			return stationRequest{Station: "unnamed"}
		},
		Fetch: func(_ context.Context, request stationRequest) (map[string]any, error) {
			seen = append(seen, request.Station)
			return map[string]any{}, nil
		},
	}
	zero := Route[stationRequest, map[string]any]{
		Module: "readings",
		Fetch: func(_ context.Context, request stationRequest) (map[string]any, error) {
			seen = append(seen, "zero:"+request.Station)
			return map[string]any{}, nil
		},
	}

	for _, body := range []string{`{}`, `{"station":"named"}`, `{}`} {
		ask(asRoute(route), http.MethodPost, "/", body)
	}
	ask(asRoute(zero), http.MethodPost, "/", `{}`)

	want := []string{"unnamed", "named", "unnamed", "zero:"}
	if len(seen) != len(want) {
		t.Fatalf("Fetch saw %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("Fetch saw %v, want %v", seen, want)
			break
		}
	}
	if got := made.Load(); got != 3 {
		t.Errorf("New was called %d times for 3 requests, want one fresh value each", got)
	}
}

// A route with a Write answers a success with what Write writes, and a failure Fetch returns is
// still the framework's own body; a route with no Write answers JSON as before.
func TestARouteWithAWriteAnswersASuccessThroughItAndAFailureAsTheFrameworks(t *testing.T) {
	route := Route[stationRequest, string]{
		Module: "readings",
		Fetch: func(_ context.Context, request stationRequest) (string, error) {
			if request.Station == "" {
				return "", Invalid("a station is required")
			}
			return request.Station, nil
		},
		Write: func(w http.ResponseWriter, payload string) {
			w.Header().Set("Content-Type", "text/plain")
			errtest.Ignore(w.Write([]byte("wrote " + payload)))
		},
	}

	served := ask(asRoute(route), http.MethodPost, "/", `{"station":"one"}`)
	if served.Code != http.StatusOK || served.Header().Get("Content-Type") != "text/plain" || served.Body.String() != "wrote one" {
		t.Errorf("a success: status = %d type = %q body = %q, want 200 text/plain %q", served.Code, served.Header().Get("Content-Type"), served.Body, "wrote one")
	}

	refused := ask(asRoute(route), http.MethodPost, "/", `{}`)
	wantRejection(t, refused, http.StatusBadRequest, "invalid-parameters")
}

// drawn counts what a reader was asked for.
type drawn struct {
	total int
	left  int
}

func (d *drawn) Read(p []byte) (int, error) {
	if d.left <= 0 {
		return 0, io.EOF
	}
	n := min(len(p), d.left)
	for i := range n {
		p[i] = ' '
	}
	d.total += n
	d.left -= n
	return n, nil
}

// TestARequestBodyIsReadNoFurtherThanTheBound covers the cap on what a module
// route reads of a request: how much this process can be made to buffer is the
// framework's to decide, not a caller's. The body is a valid JSON value inside
// its first kilobyte followed by padding, so a bound that read only the first
// kilobyte of it, or none, would serve what this refuses.
func TestARequestBodyIsReadNoFurtherThanTheBound(t *testing.T) {
	const bound = 1 << 10

	mock := newMockSource()
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), mock, newMockClock().now))),
	})
	padded := func(size int) string {
		valid := `{"station":"one"}`
		return valid + strings.Repeat(" ", size-len(valid))
	}

	// Inside the bound first: without this the case below passes on a bound that
	// refuses every body there is, which reads as working and serves nothing.
	if recorder := ask(handler, http.MethodPost, "/api/readings", padded(bound)); recorder.Code != http.StatusOK {
		t.Errorf("a body of the %d bytes the bound allows: status = %d, want %d (%s)", bound, recorder.Code, http.StatusOK, recorder.Body)
	}

	if recorder := ask(handler, http.MethodPost, "/api/readings", padded(bound+1)); recorder.Code != http.StatusBadRequest {
		t.Errorf("a body one byte past the bound: status = %d, want %d (%s)", recorder.Code, http.StatusBadRequest, recorder.Body)
	}

	endless := &drawn{left: 1 << 20}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/readings", io.MultiReader(strings.NewReader(`{"station":"one"}`), endless))
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("a megabyte body: status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	// One byte past the bound is all it takes to know the body is over it.
	if endless.total > bound+1 {
		t.Errorf("%d bytes were drawn from a body far over the bound, want no more than the %d that show it is over", endless.total, bound+1)
	}
}

func TestARouteAnswersTheModuleRouteMethodOnly(t *testing.T) {
	rig := newRig(t, testConfig())

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
		recorder := ask(rig.handler, method, "/api/readings", "")

		wantRejection(t, recorder, http.StatusMethodNotAllowed, "method-not-allowed")
		if allow := recorder.Header().Get("Allow"); allow != "POST" {
			t.Errorf("%s: Allow = %q, want %q", method, allow, "POST")
		}
	}

	if calls := rig.mock.count(); calls != 0 {
		t.Errorf("upstream calls = %d, want none", calls)
	}

	// The method the 405 above advertises, so a route refusing it would be
	// refusing the one method it names.
	if served := rig.askStation("one"); served.Code != http.StatusOK {
		t.Errorf("POST: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}
}

func TestAPathNoEntryRegisteredIsUnknown(t *testing.T) {
	rig := newRig(t, testConfig())

	for _, target := range []string{"/api/unknown", "/api/", "/api/readings/extra"} {
		wantRejection(t, ask(rig.handler, http.MethodPost, target, ""), http.StatusNotFound, "unknown-source")
	}

	if calls := rig.mock.count(); calls != 0 {
		t.Errorf("upstream calls = %d, want none", calls)
	}
}

// TestACallerWhoseContextEndedIsStillAnswered ends the context directly rather
// than through a server, so it covers the outcome both paths share: the 503
// where returning unwritten would emit an empty 200 and reusing an upstream
// cause would blame an upstream that was never answering.
func TestACallerWhoseContextEndedIsStillAnswered(t *testing.T) {
	mock := newMockSource()

	// The mock source holds every call, so there is no answer to hand back and
	// the ended context is what decides the response.
	release := mock.hold()
	t.Cleanup(release)

	route := stationRoute("readings", newSupplier(testConfig(), mock, newMockClock().now))
	ended, cancel := context.WithCancel(context.Background())
	cancel()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/readings", strings.NewReader(`{"station":"one"}`)).WithContext(ended)
	route.ServeHTTP(recorder, request)

	wantFailure(t, recorder, http.StatusServiceUnavailable, "readings", "shutting-down")

	// The flight the caller left behind still reaches the source, on its own
	// goroutine.
	waitFor(t, "the abandoned flight to reach the source", func() bool { return mock.count() >= 1 })
}

// refusingWriter is a response writer whose body write fails.
type refusingWriter struct{ header http.Header }

func (w refusingWriter) Header() http.Header { return w.header }
func (refusingWriter) WriteHeader(int)       {}
func (refusingWriter) Write([]byte) (int, error) {
	return 0, errors.New("refusingWriter: the client is gone")
}

func TestAnAnswerTheClientWillNotTakeIsLoggedAndWritesNothingElse(t *testing.T) {
	logged := canarytest.CaptureLog(t)

	writeEncoded(refusingWriter{header: http.Header{}}, http.StatusOK, []byte(`{}`))

	if !strings.Contains(logged.String(), "writing the response") {
		t.Errorf("log = %q, want the failed write", logged)
	}
}

func TestAValueThatCannotBeEncodedAnswersInternalServerError(t *testing.T) {
	recorder := httptest.NewRecorder()

	writeJSON(recorder, http.StatusOK, make(chan int))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}
