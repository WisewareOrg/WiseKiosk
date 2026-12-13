package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
)

// fakeClock is the clock a supplier reads, advanced by a test rather than waited
// on: no test here sleeps for a TTL or for a refill.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// roundTrip is a transport written as a function.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeSource is the source the suppliers under test call. It counts the calls
// that reached it, which is how a test tells an answer that went upstream from
// one that did not, and keeps what the last call carried.
type fakeSource struct {
	mu      sync.Mutex
	calls   int
	urls    []string
	header  http.Header
	status  int
	body    string
	failure error
	release chan struct{}
	length  int64 // the declared length of the answer; 0 declares none
	read    int   // bytes of the answer's body the supplier took
}

// newFakeSource is a source answering 200 with a small JSON object.
func newFakeSource() *fakeSource {
	return &fakeSource{status: http.StatusOK, body: `{"reading":42}`}
}

func (s *fakeSource) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	s.calls++
	s.urls = append(s.urls, r.URL.String())
	s.header = r.Header.Clone()
	status, body, failure, release, length := s.status, s.body, s.failure, s.release, s.length
	s.mu.Unlock()

	// Counted before the wait, so a call that reached the source is counted
	// whether or not it has been let go.
	if release != nil {
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	if failure != nil {
		return nil, failure
	}
	return &http.Response{
		StatusCode:    status,
		Body:          io.NopCloser(&countingReader{r: strings.NewReader(body), source: s}),
		Header:        http.Header{},
		ContentLength: length,
	}, nil
}

// countingReader counts the bytes taken from a staged body.
type countingReader struct {
	r      io.Reader
	source *fakeSource
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.source.mu.Lock()
	c.source.read += n
	c.source.mu.Unlock()
	return n, err
}

// declares stages the length the answer declares, whatever its body holds.
func (s *fakeSource) declares(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.length = n
}

// bodyRead is how many bytes of the answers' bodies the supplier has taken.
func (s *fakeSource) bodyRead() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read
}

func (s *fakeSource) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *fakeSource) headerOf(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.header.Get(name)
}

func (s *fakeSource) answers(status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.body, s.failure = status, body, nil
}

func (s *fakeSource) fails(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failure = err
}

// hold stages a slow source: every call reaches it and then waits, until the
// returned function is called. Calling that function twice is harmless, so a
// test releases the source itself and registers the same call as its cleanup.
func (s *fakeSource) hold() func() {
	release := make(chan struct{})

	s.mu.Lock()
	s.release = release
	s.mu.Unlock()

	return sync.OnceFunc(func() { close(release) })
}

// testConfig is the policy these tests run against. Every value is a fixture
// and none is any module's, so a module changing its policy moves no test here.
func testConfig() Config {
	return Config{
		SuccessTTL:        10 * time.Minute,
		NegativeTTL:       time.Minute,
		RequestsPerMinute: 10,
		Burst:             10,
		Timeout:           5 * time.Second,
		MaxBytes:          1 << 20,
	}
}

const (
	// secretName is the logical name the keyed test supplier declares.
	secretName = "WISEKIOSK_TEST_SOURCE_KEY"
	// secretHeader is where the keyed test supplier places the value.
	secretHeader = "X-Test-Source-Key"
	// canary is the value planted through the delivery path and swept for.
	canary = canarytest.Value
)

// keyedConfig is testConfig for a source needing secretName, placed as a header.
func keyedConfig() Config {
	cfg := testConfig()
	cfg.Secret = secretName
	cfg.Inject = func(request *http.Request, secretValue string) {
		request.Header.Set(secretHeader, secretValue)
	}
	return cfg
}

// raw is the identity mapping: the body Get hands it is the body it returns.
func raw(body []byte) ([]byte, error) { return body, nil }

// object reads a body as a JSON object.
func object(body []byte) (map[string]any, error) {
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

// fetched runs one Get from a caller that stays.
func fetched(s *Supplier, url string) ([]byte, error) {
	return Get(context.Background(), s, url, raw)
}

// succeeded runs one Get from a caller that stays and fails the test where it
// did not succeed.
func succeeded(t *testing.T, s *Supplier, url string) []byte {
	t.Helper()
	body, err := fetched(s, url)
	if err != nil {
		t.Fatalf("Get(%q) returned %v, want a body", url, err)
	}
	return body
}

// failedWith runs one Get from a caller that stays and returns the failure Get
// answered, failing the test where it succeeded or answered something that is
// not an *Error.
func failedWith(t *testing.T, s *Supplier, url string) *Error {
	t.Helper()
	_, err := fetched(s, url)
	return asError(t, err)
}

func asError(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("Get returned no error, want a failure")
	}
	var failure *Error
	if !errors.As(err, &failure) {
		t.Fatalf("Get returned %T %v, want an *Error", err, err)
	}
	return failure
}

const source = "https://source.test/"

// errReadCloser is an io.ReadCloser whose Read always fails, the shape the
// body-read error path needs and a real response body cannot otherwise be made
// to produce.
type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) {
	return 0, errors.New("errReadCloser: synthetic read failure")
}

func (errReadCloser) Close() error { return nil }

// waitFor blocks until want holds, failing the test rather than hanging where it
// does not.
func waitFor(t *testing.T, what string, want func() bool) {
	t.Helper()

	const (
		bound = 5 * time.Second
		step  = time.Millisecond
	)

	deadline := time.Now().Add(bound)
	for !want() {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", bound, what)
		}
		time.Sleep(step)
	}
}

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

// queryOf returns the query parameter the last call carried.
func (s *fakeSource) queryOf(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.urls) == 0 {
		return ""
	}
	parsed, err := url.Parse(s.urls[len(s.urls)-1])
	if err != nil {
		return ""
	}
	return parsed.Query().Get(name)
}

// stationURL is the URL the fake keyed module asks for a station at.
func stationURL(station string) string {
	return source + "?station=" + url.QueryEscape(station)
}

// rig is a fixture supplier behind a fake module's route, on a clock the test
// advances and over a fake source it counts.
type rig struct {
	clock    *fakeClock
	fake     *fakeSource
	supplier *Supplier
	handler  http.Handler
}

func newRig(t *testing.T, cfg Config) *rig {
	t.Helper()

	clock := newFakeClock()
	fake := newFakeSource()
	supplier := newSupplier(cfg, fake, clock.now)
	return &rig{
		clock:    clock,
		fake:     fake,
		supplier: supplier,
		handler: assemble(map[string]http.Handler{
			"readings": asRoute(stationRoute("readings", supplier)),
		}),
	}
}

// askStation posts the station to the rig's module.
func (r *rig) askStation(station string) *httptest.ResponseRecorder {
	return askStation(r.handler, "readings", station)
}

// writeSecretFile writes contents to a named file under a fresh directory at
// the given mode and returns the path. The mode is the case's subject where it
// denies the read, so it is set on the write rather than after it.
func writeSecretFile(t *testing.T, name, contents string, mode os.FileMode) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
	return path
}

// plant writes the canary value to a file and points the delivery variable at
// that file.
func plant(t *testing.T) {
	t.Helper()

	t.Setenv(secretName+"_FILE", writeSecretFile(t, "source-key", canary+"\n", 0o600))
}

// logSink collects the standard logger's output behind a lock, so a reader of
// the collected text takes the same one every Write takes.
type logSink struct {
	mu        sync.Mutex
	collected strings.Builder
}

func (s *logSink) Write(line []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.collected.Write(line)
}

func (s *logSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.collected.String()
}

// captureLog points the standard logger at a sink for the test's duration and
// restores the writer it replaced, which is not necessarily os.Stderr: an outer
// harness redirecting the logger keeps its redirect.
func captureLog(t *testing.T) *logSink {
	t.Helper()

	sink := &logSink{}
	previous := log.Writer()
	log.SetOutput(sink)
	t.Cleanup(func() { log.SetOutput(previous) })
	return sink
}

// holdConfig is testConfig with the day hold a module with a day-long hold
// declares: every target is held until the next midnight of the clock the
// supplier reads, whatever the TTLs say.
func holdConfig() Config {
	cfg := testConfig()
	cfg.HoldUntil = func(_ string, stored time.Time) (time.Time, bool) {
		year, month, day := stored.Date()
		return time.Date(year, month, day+1, 0, 0, 0, 0, stored.Location()), true
	}
	return cfg
}
