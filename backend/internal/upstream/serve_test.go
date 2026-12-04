package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stationRequest is what a fake module's request names.
type stationRequest struct {
	Station string `json:"station"`
}

// stationRoute is a fake module: a request naming no station is the module's own
// rejection, and one that names a station is served under that station from the
// source the supplier calls.
func stationRoute(module string, s *Supplier) Route[stationRequest, map[string]any] {
	return Route[stationRequest, map[string]any]{
		Module: module,
		Fetch: func(ctx context.Context, request stationRequest) (map[string]any, error) {
			if request.Station == "" {
				return nil, Invalid("a station is required")
			}
			return Get(ctx, s, source+"?station="+url.QueryEscape(request.Station), object)
		},
	}
}

// assemble builds a mux the way the process builds one: a module data route per
// handler, registered under the method the boundary schema declares them with,
// and the framework's fallback over the rest of the API path space.
func assemble(routes map[string]http.Handler) http.Handler {
	mux := http.NewServeMux()
	for module, route := range routes {
		mux.Handle("POST /api/"+module, route)
	}
	mux.Handle("/api/", NewFallback(mux))
	return mux
}

// ask runs one request against a handler.
func ask(handler http.Handler, method, target, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, reader))
	return recorder
}

// askStation posts the station to the module at /api/<module>.
func askStation(handler http.Handler, module, station string) *httptest.ResponseRecorder {
	return ask(handler, http.MethodPost, "/api/"+module, `{"station":"`+station+`"}`)
}

// asRoute adapts a Route value to the handler a mux takes.
func asRoute[Req, Resp any](route Route[Req, Resp]) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { route.ServeHTTP(w, r) })
}

// decoded reads a response as a JSON object, so a test asserts on the fields
// that are there rather than on the type it expected.
func decoded(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}
	var fields map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &fields); err != nil {
		t.Fatalf("reading the body %q: %v", recorder.Body.String(), err)
	}
	return fields
}

// wantRejection asserts a client-rejection body: the cause, and the absence of
// the module field that would make it an upstream failure instead.
func wantRejection(t *testing.T, recorder *httptest.ResponseRecorder, status int, cause string) {
	t.Helper()

	if recorder.Code != status {
		t.Errorf("status = %d, want %d (%s)", recorder.Code, status, recorder.Body)
	}
	fields := decoded(t, recorder)
	if fields["cause"] != cause {
		t.Errorf("cause = %v, want %q", fields["cause"], cause)
	}
	if message, _ := fields["message"].(string); message == "" {
		t.Error("the rejection carries no message to render")
	}
	if _, carried := fields["module"]; carried {
		t.Errorf("the rejection carries a module field: %v", fields)
	}
}

// wantFailure asserts an upstream-failure body: the module it is contained to,
// and the cause.
func wantFailure(t *testing.T, recorder *httptest.ResponseRecorder, status int, module, cause string) map[string]any {
	t.Helper()

	if recorder.Code != status {
		t.Errorf("status = %d, want %d (%s)", recorder.Code, status, recorder.Body)
	}
	fields := decoded(t, recorder)
	if fields["module"] != module {
		t.Errorf("module = %v, want %q", fields["module"], module)
	}
	if fields["cause"] != cause {
		t.Errorf("cause = %v, want %q", fields["cause"], cause)
	}
	if message, _ := fields["message"].(string); message == "" {
		t.Error("the failure carries no message to render")
	}
	return fields
}

// TestNonConformingParametersAreRejectedWithNoUpstreamCall reads the rejection
// contract rather than any judgement: what the module makes of a request is the
// module's, and what this asserts is that the answer it is given to write is the
// client rejection the boundary declares and that nothing goes upstream behind
// it. Which values a source admits is that module's own item to fail.
// TST029
func TestNonConformingParametersAreRejectedWithNoUpstreamCall(t *testing.T) {
	fake := stageSource(t)
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))),
	})

	recorder := ask(handler, http.MethodPost, "/api/readings", `{}`)

	wantRejection(t, recorder, http.StatusBadRequest, "invalid-parameters")
	if got := decoded(t, recorder)["message"]; got != "a station is required" {
		t.Errorf("message = %v, want the module's own text verbatim", got)
	}
	if calls := fake.count(); calls != 0 {
		t.Errorf("upstream calls = %d, want none", calls)
	}

	// The accepted variant: the same route, a request that names a station.
	if served := askStation(handler, "readings", "one"); served.Code != http.StatusOK {
		t.Errorf("a request naming a station: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}
}

// The request body is read as this module's parameters, strictly: a body that is
// not one JSON value of the module's shape, an unknown field, or a body that
// cannot be read is the same 400, and a known-good body beside each is served.
func TestARequestBodyIsDecodedStrictlyIntoTheModulesOwnType(t *testing.T) {
	const rejection = `{"cause":"invalid-parameters","message":"the request body could not be read as this source's parameters"}`

	fake := stageSource(t)
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))),
	})

	for name, body := range map[string]string{
		"an unknown field":          `{"station":"one","altitude":10}`,
		"not JSON":                  `not json`,
		"an array":                  `["one"]`,
		"a field of the wrong type": `{"station":1}`,
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			recorder := ask(handler, http.MethodPost, "/api/readings", body)

			if recorder.Code != http.StatusBadRequest || recorder.Body.String() != rejection {
				t.Errorf("status = %d body = %q, want 400 and %q", recorder.Code, recorder.Body, rejection)
			}
		})
	}

	t.Run("rejects no body at all", func(t *testing.T) {
		recorder := ask(handler, http.MethodPost, "/api/readings", "")
		if recorder.Code != http.StatusBadRequest || recorder.Body.String() != rejection {
			t.Errorf("status = %d body = %q, want 400 and %q", recorder.Code, recorder.Body, rejection)
		}
	})

	t.Run("rejects a body that cannot be read", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/readings", errReadCloser{}))
		if recorder.Code != http.StatusBadRequest || recorder.Body.String() != rejection {
			t.Errorf("status = %d body = %q, want 400 and %q", recorder.Code, recorder.Body, rejection)
		}
	})

	if calls := fake.count(); calls != 0 {
		t.Errorf("the rejected requests made %d upstream calls, want none", calls)
	}

	// Each accepted variant: the known field alone, and bytes trailing one
	// complete JSON value, which are left unread rather than refused.
	for name, body := range map[string]string{
		"the known field":                      `{"station":"one"}`,
		"bytes trailing a complete JSON value": `{"station":"two"}trailing`,
	} {
		t.Run("admits "+name, func(t *testing.T) {
			if recorder := ask(handler, http.MethodPost, "/api/readings", body); recorder.Code != http.StatusOK {
				t.Errorf("status = %d, want %d (%s)", recorder.Code, http.StatusOK, recorder.Body)
			}
		})
	}
}

// A request value is made fresh for each request, and a nil New is the zero
// value: what a body omits is what New gave, and nothing one request decodes is
// there for the next.
func TestAnOmittedFieldTakesTheValueNewGaveAndNilNewIsTheZeroValue(t *testing.T) {
	stageSource(t)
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

	stageSource(t)
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))),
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

// TST029
func TestARouteAnswersTheModuleRouteMethodOnly(t *testing.T) {
	fake := stageSource(t)
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))),
	})

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
		recorder := ask(handler, method, "/api/readings", "")

		wantRejection(t, recorder, http.StatusMethodNotAllowed, "method-not-allowed")
		if allow := recorder.Header().Get("Allow"); allow != "POST" {
			t.Errorf("%s: Allow = %q, want %q", method, allow, "POST")
		}
	}

	if calls := fake.count(); calls != 0 {
		t.Errorf("upstream calls = %d, want none", calls)
	}

	// The method the 405 above advertises, so a route refusing it would be
	// refusing the one method it names.
	if served := askStation(handler, "readings", "one"); served.Code != http.StatusOK {
		t.Errorf("POST: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}
}

// TST029
func TestAPathNoEntryRegisteredIsUnknown(t *testing.T) {
	fake := stageSource(t)
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))),
	})

	for _, target := range []string{"/api/unknown", "/api/", "/api/readings/extra"} {
		wantRejection(t, ask(handler, http.MethodPost, target, ""), http.StatusNotFound, "unknown-source")
	}

	if calls := fake.count(); calls != 0 {
		t.Errorf("upstream calls = %d, want none", calls)
	}
}

// TestACallerWhoseContextEndedIsStillAnswered ends the context directly rather
// than through a server, so it covers the outcome both paths share: the 503
// where returning unwritten would emit an empty 200 and reusing an upstream
// cause would blame an upstream that was never answering.
func TestACallerWhoseContextEndedIsStillAnswered(t *testing.T) {
	fake := stageSource(t)

	// The staged source holds every call, so there is no answer to hand back and
	// the ended context is what decides the response.
	release := fake.hold()
	t.Cleanup(release)

	route := stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))
	ended, cancel := context.WithCancel(context.Background())
	cancel()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/readings", strings.NewReader(`{"station":"one"}`)).WithContext(ended)
	route.ServeHTTP(recorder, request)

	wantFailure(t, recorder, http.StatusServiceUnavailable, "readings", "shutting-down")

	// A flight the caller left behind reaches the source on its own goroutine;
	// given the moment to, so this test's cleanup has a call to wait for rather
	// than one still to start.
	for range 500 {
		if fake.count() >= 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
}
