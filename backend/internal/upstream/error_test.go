package upstream

import (
	"bytes"
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// The outcome table is the one place a failure becomes a status and a wire body.
// Its literals are asserted here as the bytes the display reads, so a row that
// moved fails beside the row it moved from. They are not spelled through the
// code's own names: a name changed with its value would pass.

// failingWith is a fake module whose Fetch answers what a test sets.
func failingWith(module string, answer error) Route[stationRequest, map[string]any] {
	return Route[stationRequest, map[string]any]{
		Module: module,
		Fetch: func(context.Context, stationRequest) (map[string]any, error) {
			return nil, answer
		},
	}
}

// answered runs one request with an empty object for a body against the module
// route and returns what it wrote.
func answered(route Route[stationRequest, map[string]any]) *httptest.ResponseRecorder {
	return ask(asRoute(route), http.MethodPost, "/api/readings", `{}`)
}

// outcomeRow is one outcome as the wire carries it.
type outcomeRow struct {
	name   string
	err    func(t *testing.T) error
	status int
	body   string
}

func plain(failure *Error) func(*testing.T) error {
	return func(*testing.T) error { return failure }
}

// secretUnresolvable is the failure a keyed supplier answers where its secret's
// delivery path names a file that is not there. It is built the way a module
// meets it, through Get, since the name it carries is the supplier's.
func secretUnresolvable(t *testing.T) error {
	t.Helper()

	// The path the secret was looked for at, which the wire message must not
	// carry.
	t.Setenv(secretName+"_FILE", filepath.Join(t.TempDir(), "no-such-secret"))
	stageSource(t)
	_, err := Get(context.Background(), newSupplier(keyedConfig(), newFakeClock().now), source+"q", raw)
	if err == nil {
		t.Fatal("a keyed Get with no secret to read answered no error")
	}
	return err
}

func outcomeRows() []outcomeRow {
	return []outcomeRow{
		{"invalid parameters carries the module's own text verbatim",
			func(*testing.T) error { return Invalid("the station must be named") },
			http.StatusBadRequest,
			`{"cause":"invalid-parameters","message":"the station must be named"}`},
		{"rate limited",
			plain(&Error{Outcome: RateLimited}),
			http.StatusTooManyRequests,
			`{"cause":"rate-limited","message":"this source is being asked for more often than its limit allows"}`},
		{"shutting down",
			plain(&Error{Outcome: ShuttingDown}),
			http.StatusServiceUnavailable,
			`{"cause":"shutting-down","message":"this backend stopped serving before this source could answer","module":"readings"}`},
		{"unreachable",
			plain(&Error{Outcome: Unreachable}),
			http.StatusBadGateway,
			`{"cause":"unreachable","message":"the source could not be reached","module":"readings"}`},
		{"timeout",
			plain(&Error{Outcome: Timeout}),
			http.StatusGatewayTimeout,
			`{"cause":"timeout","message":"the source did not answer in time","module":"readings"}`},
		{"upstream status names the code",
			plain(&Error{Outcome: UpstreamStatus, Status: http.StatusServiceUnavailable}),
			http.StatusBadGateway,
			`{"cause":"upstream-status","message":"the source answered with status 503","module":"readings"}`},
		{"oversize",
			plain(&Error{Outcome: Oversize}),
			http.StatusBadGateway,
			`{"cause":"oversize","message":"the source's response was larger than this route accepts","module":"readings"}`},
		{"unresolvable secret names the secret and not the path",
			secretUnresolvable,
			http.StatusBadGateway,
			`{"cause":"secret-unresolvable","message":"the secret ` + secretName + ` this source needs is not available","module":"readings"}`},
		{"malformed",
			plain(&Error{Outcome: Malformed}),
			http.StatusBadGateway,
			`{"cause":"malformed-payload","message":"the source's response could not be read as this module's payload","module":"readings"}`},
	}
}

// TST029
func TestEveryOutcomeCarriesItsOwnStatusAndCause(t *testing.T) {
	for _, row := range outcomeRows() {
		t.Run(row.name, func(t *testing.T) {
			recorder := answered(failingWith("readings", row.err(t)))

			if recorder.Code != row.status {
				t.Errorf("status = %d, want %d", recorder.Code, row.status)
			}
			if got := recorder.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := recorder.Body.String(); got != row.body {
				t.Errorf("body = %s, want %s", got, row.body)
			}
		})
	}
}

// An outcome the module's own mapping found is the module's failure, and the
// payload it could not encode is the same one: a value JSON has no spelling for
// is answered as malformed rather than as a success.
func TestAPayloadThatCannotBeEncodedIsMalformed(t *testing.T) {
	route := Route[stationRequest, float64]{
		Module: "readings",
		Fetch:  func(context.Context, stationRequest) (float64, error) { return math.NaN(), nil },
	}

	recorder := ask(asRoute(route), http.MethodPost, "/api/readings", `{}`)

	const want = `{"cause":"malformed-payload","message":"the source's response could not be read as this module's payload","module":"readings"}`
	if recorder.Code != http.StatusBadGateway || recorder.Body.String() != want {
		t.Errorf("status = %d body = %s, want 502 and %s", recorder.Code, recorder.Body, want)
	}
}

// The payload is written as its encoding and nothing after it, which is what
// the display has always been sent.
func TestAPayloadIsWrittenAsItsEncodingAlone(t *testing.T) {
	route := Route[stationRequest, map[string]any]{
		Module: "readings",
		Fetch: func(context.Context, stationRequest) (map[string]any, error) {
			return map[string]any{"reading": 42}, nil
		},
	}

	recorder := ask(asRoute(route), http.MethodPost, "/api/readings", `{}`)

	if recorder.Code != http.StatusOK || recorder.Body.String() != `{"reading":42}` {
		t.Errorf("status = %d body = %q, want 200 and the payload's encoding alone", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
}

// TST029
func TestNoTwoCausesShareASpelling(t *testing.T) {
	// Every cause the server answers with, compared against every other, read off
	// the wire. A row consolidated onto another's spelling stays green in every
	// case that asserts a response against its own row, and fails here.
	spellings := make(map[string]string)
	note := func(t *testing.T, name string, recorder *httptest.ResponseRecorder) {
		t.Helper()
		cause, _ := decoded(t, recorder)["cause"].(string)
		if cause == "" {
			t.Errorf("%s answers no cause, so it names no outcome on the wire", name)
			return
		}
		if first, taken := spellings[cause]; taken {
			t.Errorf("%s and %s are both %q, so the two outcomes are not told apart", first, name, cause)
		}
		spellings[cause] = name
	}

	for _, row := range outcomeRows() {
		note(t, row.name, answered(failingWith("readings", row.err(t))))
	}

	handler := assemble(map[string]http.Handler{"readings": asRoute(failingWith("readings", nil))})
	note(t, "an unknown source", ask(handler, http.MethodPost, "/api/unknown", ""))
	note(t, "a method not allowed", ask(handler, http.MethodGet, "/api/readings", ""))
	note(t, "an error no row names", answered(failingWith("readings", errors.New("a module bug"))))
}

// A module returning an error no row names is a module bug. It is logged with the
// module named and answered as an undistinguished failure, not left unwritten.
// TST029
func TestAnOutcomeNoCaseNamesIsStillRenderable(t *testing.T) {
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })

	recorder := answered(failingWith("readings", errors.New("a module bug")))

	const want = `{"cause":"upstream-failure","message":"this source could not be served","module":"readings"}`
	if recorder.Code != http.StatusBadGateway || recorder.Body.String() != want {
		t.Errorf("status = %d body = %s, want 502 and %s", recorder.Code, recorder.Body, want)
	}
	if !strings.Contains(logged.String(), "readings") {
		t.Errorf("logged %q, want the module named", logged.String())
	}
}

func TestAFailedExchangeIsThisModulesFailure(t *testing.T) {
	fake := stageSource(t)
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))),
	})

	fake.answers(http.StatusServiceUnavailable, "upstream is down")
	fields := wantFailure(t, askStation(handler, "readings", "one"), http.StatusBadGateway, "readings", "upstream-status")
	if message, _ := fields["message"].(string); !strings.Contains(message, "503") {
		t.Errorf("message = %q, want the upstream status named", message)
	}

	fake.answers(http.StatusOK, "this is not JSON")
	wantFailure(t, askStation(handler, "readings", "two"), http.StatusBadGateway, "readings", "malformed-payload")
}

func TestASourceThatCannotBeReachedIsThisModulesFailure(t *testing.T) {
	fake := stageSource(t)
	fake.fails(errors.New("dial tcp: connection refused"))
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(testConfig(), newFakeClock().now))),
	})

	wantFailure(t, askStation(handler, "readings", "one"), http.StatusBadGateway, "readings", "unreachable")
}
