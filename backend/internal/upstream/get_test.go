package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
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

// swapTransport puts rt in front of every outbound call for the length of the
// test. The outbound client names no Transport, so each call resolves
// http.DefaultTransport as it is made.
func swapTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()

	held := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = held })
}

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
	active  int
}

// stageSource swaps in a source answering 200 with a small JSON object.
func stageSource(t *testing.T) *fakeSource {
	t.Helper()

	source := &fakeSource{status: http.StatusOK, body: `{"reading":42}`}
	swapTransport(t, source)
	// Registered after the swap, so it runs before the swap is undone: a flight a
	// caller left behind is let finish rather than read the transport as it is
	// restored.
	t.Cleanup(func() {
		waitFor(t, "the calls still in the source to return", func() bool {
			source.mu.Lock()
			defer source.mu.Unlock()
			return source.active == 0
		})
	})
	return source
}

func (s *fakeSource) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	s.calls++
	s.active++
	defer func() {
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
	}()
	s.urls = append(s.urls, r.URL.String())
	s.header = r.Header.Clone()
	status, body, failure, release := s.status, s.body, s.failure, s.release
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
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{},
	}, nil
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

// The standing liveness canary: an identical request inside the TTL costs
// nothing upstream, and the first one after it costs exactly one call.
// TST025
func TestCachedResultIsServedWithoutAnUpstreamCallAndRefetchesAfterTheTTL(t *testing.T) {
	clock := newFakeClock()
	fake := stageSource(t)
	cfg := testConfig()
	s := newSupplier(cfg, clock.now)

	if got := succeeded(t, s, source+"q"); string(got) != `{"reading":42}` {
		t.Fatalf("first request: got %q, want the source's body", got)
	}
	if fake.count() != 1 {
		t.Fatalf("first request made %d upstream calls, want 1", fake.count())
	}

	clock.advance(cfg.SuccessTTL - time.Nanosecond)
	if got := succeeded(t, s, source+"q"); string(got) != `{"reading":42}` {
		t.Errorf("request within the TTL: got %q, want the source's body", got)
	}
	if fake.count() != 1 {
		t.Errorf("request within the TTL brought the total to %d upstream calls, want 1", fake.count())
	}

	clock.advance(time.Nanosecond)
	if got := succeeded(t, s, source+"q"); string(got) != `{"reading":42}` {
		t.Errorf("request after the TTL: got %q, want the source's body", got)
	}
	if fake.count() != 2 {
		t.Errorf("request after the TTL brought the total to %d upstream calls, want 2", fake.count())
	}
}

// A sustained outage costs one upstream call per negative TTL rather than one
// per incoming request.
// TST031
func TestFailureIsServedFromCacheForTheNegativeTTL(t *testing.T) {
	clock := newFakeClock()
	fake := stageSource(t)
	fake.fails(errors.New("dial: no route to host"))
	cfg := testConfig()
	s := newSupplier(cfg, clock.now)

	if first := failedWith(t, s, source+"q"); first.Outcome != Unreachable {
		t.Fatalf("failed request: got outcome %v, want unreachable", first.Outcome)
	}
	if fake.count() != 1 {
		t.Fatalf("failed request made %d upstream calls, want 1", fake.count())
	}

	clock.advance(cfg.NegativeTTL - time.Nanosecond)
	if within := failedWith(t, s, source+"q"); within.Outcome != Unreachable {
		t.Errorf("request within the negative TTL: got %v, want unreachable", within.Outcome)
	}
	if fake.count() != 1 {
		t.Errorf("request within the negative TTL brought the total to %d upstream calls, want 1", fake.count())
	}

	clock.advance(time.Nanosecond)
	if after := failedWith(t, s, source+"q"); after.Outcome != Unreachable {
		t.Errorf("request after the negative TTL: got %v, want unreachable", after.Outcome)
	}
	if fake.count() != 2 {
		t.Errorf("request after the negative TTL brought the total to %d upstream calls, want 2", fake.count())
	}
}

// A refused status is an outcome of its own, and carries the code a caller
// needs to tell it from a source that could not be reached at all.
func TestNonSuccessStatusIsItsOwnOutcomeAndCarriesTheCode(t *testing.T) {
	fake := stageSource(t)
	fake.answers(503, "upstream is down")
	s := newSupplier(testConfig(), newFakeClock().now)

	failure := failedWith(t, s, source+"q")
	if failure.Outcome != UpstreamStatus {
		t.Fatalf("non-success response: got %v, want upstream-status", failure.Outcome)
	}
	if failure.Status != 503 {
		t.Errorf("non-success response carried status %d, want 503", failure.Status)
	}

	again := failedWith(t, s, source+"q")
	if again.Outcome != UpstreamStatus || fake.count() != 1 {
		t.Errorf("repeat request: got %v after %d upstream calls, want upstream-status after 1", again.Outcome, fake.count())
	}
}

// Callers that miss together are one upstream call, not one each, and every one
// of them gets that call's answer.
func TestConcurrentIdenticalMissesShareOneUpstreamCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := stageSource(t)
		release := fake.hold()
		s := newSupplier(testConfig(), newFakeClock().now)

		// Deliberately more callers than the bucket holds: the one flight spends
		// one token, so no caller here is refused for want of budget.
		const callers = 200
		bodies := make([][]byte, callers)
		errs := make([]error, callers)
		var finished sync.WaitGroup
		finished.Add(callers)
		for i := range callers {
			go func() {
				defer finished.Done()
				bodies[i], errs[i] = fetched(s, source+"q")
			}()
		}

		// Wait returns once every caller is durably blocked on the flight and the
		// source is blocked on release, so release fires with no caller still
		// mid-join to start a second flight after the first has ended.
		synctest.Wait()
		release()
		finished.Wait()

		if fake.count() != 1 {
			t.Errorf("%d concurrent identical misses made %d upstream calls, want 1", callers, fake.count())
		}
		for i := range callers {
			if errs[i] != nil {
				t.Errorf("caller %d returned error %v, want a body", i, errs[i])
				continue
			}
			if string(bodies[i]) != `{"reading":42}` {
				t.Errorf("caller %d: got %q, want the source's body", i, bodies[i])
			}
		}
	})
}

// The bound is per supplier and is spent only by what reaches upstream.
// TST027
func TestEachSourceHasItsOwnBudget(t *testing.T) {
	clock := newFakeClock()
	fake := stageSource(t)
	cfg := testConfig()
	s := newSupplier(cfg, clock.now)

	// A distinct URL each time, so every one of these reaches upstream.
	for i := range cfg.Burst {
		succeeded(t, s, fmt.Sprintf("%sq%d", source, i))
	}
	if fake.count() != cfg.Burst {
		t.Fatalf("spending the bucket made %d upstream calls, want %d", fake.count(), cfg.Burst)
	}

	if over := failedWith(t, s, source+"spent"); over.Outcome != RateLimited {
		t.Errorf("request past the bucket: got %v, want rate-limited", over.Outcome)
	}
	if fake.count() != cfg.Burst {
		t.Errorf("request past the bucket made an upstream call: %d in total, want %d", fake.count(), cfg.Burst)
	}

	// A cache hit is neither counted against the bucket nor refused by it.
	succeeded(t, s, source+"q0")
	if fake.count() != cfg.Burst {
		t.Errorf("cache hit on a spent bucket made an upstream call: %d in total, want %d", fake.count(), cfg.Burst)
	}

	// Another supplier's bucket is untouched by the first one's traffic.
	other := newSupplier(cfg, clock.now)
	succeeded(t, other, source+"q0")
	if fake.count() != cfg.Burst+1 {
		t.Errorf("second supplier brought the total to %d upstream calls, want %d", fake.count(), cfg.Burst+1)
	}

	// One refill interval and a millisecond: the interval alone sits on the
	// arithmetic's own rounding, and a millisecond is far short of a second token.
	clock.advance(time.Minute/time.Duration(cfg.RequestsPerMinute) + time.Millisecond)
	succeeded(t, s, source+"refilled")
	if fake.count() != cfg.Burst+2 {
		t.Errorf("request after one token refilled brought the total to %d upstream calls, want %d", fake.count(), cfg.Burst+2)
	}

	// Exactly one token came back. A rate read per second rather than per minute
	// refills the whole bucket in that interval and lets this one through.
	if again := failedWith(t, s, source+"one-too-many"); again.Outcome != RateLimited {
		t.Errorf("a second distinct request after one token refilled: got %v, want rate-limited", again.Outcome)
	}
	if fake.count() != cfg.Burst+2 {
		t.Errorf("a second distinct request after one token refilled made an upstream call: %d in total, want %d", fake.count(), cfg.Burst+2)
	}
}

// A refusal is a fact about this moment's budget rather than about the source,
// so it is not held: the refused URL, asked again once a token is back, goes
// upstream.
func TestARateLimitedAnswerIsNeverStored(t *testing.T) {
	clock := newFakeClock()
	fake := stageSource(t)
	cfg := testConfig()
	cfg.RequestsPerMinute, cfg.Burst = 60, 1
	s := newSupplier(cfg, clock.now)

	succeeded(t, s, source+"first")

	if refused := failedWith(t, s, source+"refused"); refused.Outcome != RateLimited {
		t.Fatalf("the request past the bucket: got %v, want rate-limited", refused.Outcome)
	}
	if fake.count() != 1 {
		t.Fatalf("the refused request made an upstream call: %d in total, want 1", fake.count())
	}

	// Inside the negative TTL, so a refusal held as a failure would still be
	// served here; a second is one token.
	clock.advance(2 * time.Second)
	if got := succeeded(t, s, source+"refused"); string(got) != `{"reading":42}` {
		t.Errorf("the refused URL once a token is back: got %q, want the source's body", got)
	}
	if fake.count() != 2 {
		t.Errorf("the refused URL once a token is back made %d upstream calls in total, want 2", fake.count())
	}
}

// The exchange belongs to the supplier rather than to any caller, so one caller
// leaving neither cancels it nor denies its answer to the callers still waiting,
// and the answer is held for whoever asks next.
func TestALeavingCallerDoesNotCancelTheFlight(t *testing.T) {
	fake := stageSource(t)
	release := fake.hold()
	t.Cleanup(release)
	s := newSupplier(testConfig(), newFakeClock().now)

	leaving, leave := context.WithCancel(context.Background())
	left := make(chan error, 1)
	go func() {
		_, err := Get(leaving, s, source+"q", raw)
		left <- err
	}()
	waitFor(t, "the first caller's flight to reach the source", func() bool { return fake.count() >= 1 })

	staying := make(chan error, 1)
	var stayed []byte
	go func() {
		var err error
		stayed, err = fetched(s, source+"q")
		staying <- err
	}()

	leave()
	if outcome := asError(t, <-left).Outcome; outcome != ShuttingDown {
		t.Errorf("the caller whose context ended: got %v, want shutting-down", outcome)
	}

	release()
	if err := <-staying; err != nil {
		t.Fatalf("the caller that stayed returned %v, want the flight's answer", err)
	}
	if string(stayed) != `{"reading":42}` {
		t.Errorf("the caller that stayed: got %q, want the source's body", stayed)
	}

	// Held for the next caller: the flight completed and stored.
	succeeded(t, s, source+"q")
	if fake.count() != 1 {
		t.Errorf("the flight the leaving caller started made %d upstream calls in total, want 1", fake.count())
	}
}

// The outbound deadline is a real one, so this test's Timeout is a small
// fixture: the fake clock governs TTL and refill, never a context.
// TST030
func TestHangingFetchEndsAtTheDeadline(t *testing.T) {
	fake := stageSource(t)
	fake.hold()
	cfg := testConfig()
	cfg.Timeout = 50 * time.Millisecond
	s := newSupplier(cfg, newFakeClock().now)

	// Waited on under a bound of its own, generous against a loaded machine but
	// far inside a deadline that is not being applied: an unbounded exchange
	// fails this test rather than wedging the suite until the binary's timeout.
	answered := make(chan error, 1)
	go func() {
		_, err := fetched(s, source+"q")
		answered <- err
	}()

	var err error
	select {
	case err = <-answered:
	case <-time.After(100 * cfg.Timeout):
		t.Fatalf("hanging fetch had not returned after %v, want its %v deadline to end it", 100*cfg.Timeout, cfg.Timeout)
	}

	if failure := asError(t, err); failure.Outcome != Timeout {
		t.Fatalf("hanging fetch: got %v, want timeout", failure.Outcome)
	}

	again := failedWith(t, s, source+"q")
	if again.Outcome != Timeout || fake.count() != 1 {
		t.Errorf("repeat request: got %v after %d upstream calls, want timeout after 1", again.Outcome, fake.count())
	}
}

// A stalled exchange holds up its own request and nothing else: the healthy
// source is served while the first exchange is still hanging, not after it.
// TST030
func TestOneHangingSourceDoesNotStallAnother(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	swapTransport(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "hanging.test" {
			close(entered)
			select {
			case <-release:
				return nil, errors.New("released")
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("payload")), Header: http.Header{}}, nil
	}))

	cfg := testConfig()
	// Long enough that the hanging exchange is still hanging rather than timing
	// out while the healthy one is served.
	cfg.Timeout = time.Hour
	clock := newFakeClock()
	hanging, healthy := newSupplier(cfg, clock.now), newSupplier(cfg, clock.now)

	stalled := make(chan struct{})
	go func() {
		defer close(stalled)
		_, _ = fetched(hanging, "https://hanging.test/q")
	}()
	<-entered

	if got := succeeded(t, healthy, "https://healthy.test/q"); string(got) != "payload" {
		t.Errorf("healthy source while another hangs: got %q, want \"payload\"", got)
	}

	close(release)
	<-stalled
}

// A body over the bound is a failure rather than a truncation, and a body at
// the bound is not.
// TST030
func TestBodyOverTheSizeBoundFails(t *testing.T) {
	fake := stageSource(t)
	cfg := testConfig()
	cfg.MaxBytes = 16
	s := newSupplier(cfg, newFakeClock().now)

	fake.answers(200, strings.Repeat("a", int(cfg.MaxBytes)))
	if within := succeeded(t, s, source+"atbound"); int64(len(within)) != cfg.MaxBytes {
		t.Errorf("body at the bound: got %d bytes, want %d", len(within), cfg.MaxBytes)
	}

	fake.answers(200, strings.Repeat("a", int(cfg.MaxBytes)+1))
	before := fake.count()
	if oversize := failedWith(t, s, source+"oversize"); oversize.Outcome != Oversize {
		t.Fatalf("body over the bound: got %v, want oversize", oversize.Outcome)
	}

	again := failedWith(t, s, source+"oversize")
	if again.Outcome != Oversize || fake.count() != before+1 {
		t.Errorf("repeat request: got %v after %d upstream calls, want oversize after 1", again.Outcome, fake.count()-before)
	}
}

// errReadCloser is an io.ReadCloser whose Read always fails, the shape the
// body-read error path needs and a real response body cannot otherwise be made
// to produce.
type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) {
	return 0, errors.New("errReadCloser: synthetic read failure")
}

func (errReadCloser) Close() error { return nil }

// A response whose body cannot be read is classified the same as one that
// never arrived: both are failed exchanges.
func TestABodyThatCannotBeReadIsClassifiedUnreachable(t *testing.T) {
	swapTransport(t, roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: errReadCloser{}, Header: http.Header{}}, nil
	}))
	s := newSupplier(testConfig(), newFakeClock().now)

	if failure := failedWith(t, s, source+"q"); failure.Outcome != Unreachable {
		t.Errorf("Outcome = %v, want %v", failure.Outcome, Unreachable)
	}
}

// A body the module's mapping cannot read is the module's failure, not a
// success.
func TestAMappingThatFailsIsAMalformedAnswer(t *testing.T) {
	fake := stageSource(t)
	fake.answers(200, "this is not JSON")
	s := newSupplier(testConfig(), newFakeClock().now)

	_, err := Get(context.Background(), s, source+"q", object)
	if failure := asError(t, err); failure.Outcome != Malformed {
		t.Errorf("Outcome = %v, want %v", failure.Outcome, Malformed)
	}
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

// TST017
func TestAnUnresolvableSecretFailsOnlyItsOwnSource(t *testing.T) {
	// One row per cause secret.Resolve distinguishes, so a cause given its own
	// handling later cannot lose its behaviour. setUp returns the path the
	// delivery variable is pointed at, empty where the case leaves it unset.
	cases := []struct {
		name  string
		setUp func(t *testing.T) string
	}{
		{
			// Empty rather than absent: the variable is then unset for Resolve
			// however the ambient environment is set, and restored when the
			// subtest ends.
			name:  "the path is unset",
			setUp: func(t *testing.T) string { return "" },
		},
		{
			name:  "the file is missing",
			setUp: func(t *testing.T) string { return filepath.Join(t.TempDir(), "no-such-secret") },
		},
		{
			name: "the file is unreadable",
			setUp: func(t *testing.T) string {
				if os.Geteuid() == 0 {
					t.Skip("running as root: mode bits do not deny a read")
				}
				return writeSecretFile(t, "unreadable", canary, 0o000)
			},
		},
		{
			name: "the file is empty after trailing-whitespace stripping",
			setUp: func(t *testing.T) string {
				return writeSecretFile(t, "blank", " \t\r\n\n", 0o600)
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := c.setUp(t)
			t.Setenv(secretName+"_FILE", path)

			fake := stageSource(t)
			clock := newFakeClock()
			keyed, open := newSupplier(keyedConfig(), clock.now), newSupplier(testConfig(), clock.now)

			failure := failedWith(t, keyed, source+"q")
			if failure.Outcome != SecretUnresolvable {
				t.Fatalf("Outcome = %v, want %v", failure.Outcome, SecretUnresolvable)
			}
			message := failure.Error()
			if !strings.Contains(message, secretName) {
				t.Errorf("message = %q, want the secret named", message)
			}
			if path != "" && strings.Contains(message, path) {
				t.Errorf("the failure carries the path the secret was looked for at: %q", message)
			}
			// The unreadable case's file holds the canary, so this is the
			// contents of an unresolvable secret reaching a message.
			if strings.Contains(message, canary) {
				t.Errorf("the failure carries the contents of the file: %q", message)
			}
			if calls := fake.count(); calls != 0 {
				t.Errorf("upstream calls for the keyed source = %d, want none", calls)
			}

			if got := succeeded(t, open, source+"q"); string(got) != `{"reading":42}` {
				t.Errorf("the source needing no secret: got %q, want the upstream's body", got)
			}
		})
	}
}

func TestAResolvedSecretReachesUpstreamAndNoResponse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source-key")
	if err := os.WriteFile(path, []byte(canary+"\n"), 0o600); err != nil {
		t.Fatalf("planting the secret: %v", err)
	}
	t.Setenv(secretName+"_FILE", path)

	fake := stageSource(t)
	s := newSupplier(keyedConfig(), newFakeClock().now)

	body := succeeded(t, s, source+"q")

	// Without this the sweep below passes on a backend that never placed the
	// secret at all.
	if placed := fake.headerOf(secretHeader); placed != canary {
		t.Errorf("upstream saw %s = %q, want the planted value", secretHeader, placed)
	}
	if strings.Contains(string(body), canary) {
		t.Errorf("the body Get returned carries the secret value: %q", body)
	}
}

func TestASecretDoesNotFollowARedirect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source-key")
	if err := os.WriteFile(path, []byte(canary+"\n"), 0o600); err != nil {
		t.Fatalf("planting the secret: %v", err)
	}
	t.Setenv(secretName+"_FILE", path)

	var mu sync.Mutex
	var hosts []string
	var elsewhereSaw string
	swapTransport(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		hosts = append(hosts, r.URL.Host)
		if r.URL.Host == "elsewhere.test" {
			elsewhereSaw = r.Header.Get(secretHeader)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
		}
		return &http.Response{
			StatusCode: http.StatusFound,
			Body:       http.NoBody,
			Header:     http.Header{"Location": {"https://elsewhere.test/"}},
		}, nil
	}))
	s := newSupplier(keyedConfig(), newFakeClock().now)

	if failure := failedWith(t, s, "https://redirecting.test/"); failure.Outcome != UpstreamStatus {
		t.Fatalf("a redirect: got %v, want the 3xx answered as an upstream status", failure.Outcome)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(hosts) != 1 || hosts[0] != "redirecting.test" {
		t.Errorf("hosts called = %v, want only the one the module named", hosts)
	}
	if elsewhereSaw != "" {
		t.Errorf("the redirect target saw %s = %q, want the secret to have stayed behind", secretHeader, elsewhereSaw)
	}
}

// A secret named without a way to place it, or placed without being named, is a
// module that cannot be served, and is refused where the supplier is built
// rather than at the request it would fail.
func TestAnEntryTheFrameworkCannotServePanicsAtConstruction(t *testing.T) {
	cases := map[string]func(Config) Config{
		"a secret it does not place": func(cfg Config) Config { cfg.Secret = secretName; return cfg },
		"a placement for a secret it does not name": func(cfg Config) Config {
			cfg.Inject = func(*http.Request, string) {}
			return cfg
		},
	}

	for name, break_ := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered == nil {
					t.Error("construction returned, want a panic")
				}
			}()
			NewSupplier(break_(testConfig()))
		})
	}

	// Both halves declared is the supplier a keyed source builds, so the panics
	// above are the half-declared pair and not every secret.
	NewSupplier(keyedConfig())
}

// heldSource is a test server that holds each request until `expected` have
// arrived, or a second has passed, and counts the connections opened to it.
type heldSource struct {
	*httptest.Server

	mu          sync.Mutex
	connections int
}

func newHeldSource(t *testing.T, expected int) *heldSource {
	t.Helper()
	held := &heldSource{}
	var arrived int
	allArrived := make(chan struct{})

	held.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		held.mu.Lock()
		arrived++
		if arrived == expected {
			close(allArrived)
		}
		held.mu.Unlock()

		select {
		case <-allArrived:
		case <-time.After(time.Second):
		}
		_, _ = fmt.Fprint(w, `{"reading":42}`)
	}))
	held.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			held.mu.Lock()
			held.connections++
			held.mu.Unlock()
		}
	}
	held.Start()
	t.Cleanup(held.Close)
	return held
}

func (s *heldSource) connectionsOpened() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connections
}

// TestConcurrentFetchesToOneHostShareOneConnection fetches from a source that
// holds each request until all have arrived, so that without a per-host limit
// all four are in flight together and open four connections. It runs over the
// real http.DefaultTransport: the limit lives there, and a swap would test the
// swap.
func TestConcurrentFetchesToOneHostShareOneConnection(t *testing.T) {
	const fetches = 4

	held := newHeldSource(t, fetches)
	t.Cleanup(http.DefaultTransport.(*http.Transport).CloseIdleConnections)

	cfg := testConfig()
	// The fetches queue behind one connection, each held up to a second, so the
	// run takes about four seconds; the margin keeps it clear of the per-call
	// deadline on a slow runner.
	cfg.Timeout = 30 * time.Second
	s := NewSupplier(cfg)

	var wg sync.WaitGroup
	errs := make([]error, fetches)
	for i := range fetches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = fetched(s, fmt.Sprintf("%s/?key=%d", held.URL, i))
		}()
	}
	wg.Wait()

	for i := range fetches {
		if errs[i] != nil {
			t.Fatalf("fetch %d: err = %v, want a success", i, errs[i])
		}
	}
	if got := held.connectionsOpened(); got != 1 {
		t.Errorf("connections opened to one host by %d concurrent fetches = %d, want 1", fetches, got)
	}
}
