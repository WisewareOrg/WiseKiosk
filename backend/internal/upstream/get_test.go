package upstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The standing liveness canary: an identical request inside the TTL costs
// nothing upstream, and the first one after it costs exactly one call.
// TST025<!-- TTL cache-behaviour test (liveness canary) -->
func TestCachedResultIsServedWithoutAnUpstreamCallAndRefetchesAfterTheTTL(t *testing.T) {
	clock := newFakeClock()
	fake := newFakeSource()
	cfg := testConfig()
	s := newSupplier(cfg, fake, clock.now)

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
// TST031<!-- Negative-caching test -->
func TestFailureIsServedFromCacheForTheNegativeTTL(t *testing.T) {
	clock := newFakeClock()
	fake := newFakeSource()
	fake.fails(errors.New("dial: no route to host"))
	cfg := testConfig()
	s := newSupplier(cfg, fake, clock.now)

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
// Holds reads the cache alone: it reports a success whose body the mapping
// reads, and never a miss, a held failure, a body the mapping refuses or a
// lapsed answer, and none of its reads calls the source or spends a token.
func TestHoldsReportsAHeldSuccessTheMappingReadsWithoutCallingTheSource(t *testing.T) {
	clock := newFakeClock()
	fake := newFakeSource()
	cfg := testConfig()
	cfg.RequestsPerMinute, cfg.Burst = 60, 1
	s := newSupplier(cfg, fake, clock.now)
	refuses := func([]byte) ([]byte, error) { return nil, errors.New("not this payload") }

	if Holds(s, source+"q", raw) {
		t.Errorf("before any Get: Holds = true, want false")
	}
	succeeded(t, s, source+"q")
	if !Holds(s, source+"q", raw) {
		t.Errorf("after a success: Holds = false, want true")
	}
	if Holds(s, source+"q", refuses) {
		t.Errorf("after a success the mapping refuses: Holds = true, want false")
	}

	fake.fails(errors.New("dial: no route to host"))
	clock.advance(time.Second)
	if down := failedWith(t, s, source+"down"); down.Outcome != Unreachable {
		t.Fatalf("the failing source: got %v, want unreachable", down.Outcome)
	}
	if Holds(s, source+"down", raw) {
		t.Errorf("after a held failure: Holds = true, want false")
	}
	if fake.count() != 2 {
		t.Errorf("Holds brought the total to %d upstream calls, want the 2 Get made", fake.count())
	}

	clock.advance(cfg.SuccessTTL)
	if Holds(s, source+"q", raw) {
		t.Errorf("after the success TTL: Holds = true, want false")
	}

	// The bucket holds one token and a second has come back since the last
	// Get, so a Holds that spent one would leave the next Get refused.
	fake.answers(http.StatusOK, `{"reading":42}`)
	for range 5 {
		Holds(s, source+"other", raw)
	}
	succeeded(t, s, source+"other")
	if fake.count() != 3 {
		t.Errorf("five Holds and one Get made %d upstream calls in total, want 3", fake.count())
	}
}

func TestNonSuccessStatusIsItsOwnOutcomeAndCarriesTheCode(t *testing.T) {
	fake := newFakeSource()
	fake.answers(503, "upstream is down")
	s := newSupplier(testConfig(), fake, newFakeClock().now)

	failure := failedWith(t, s, source+"q")
	if failure.Outcome != UpstreamStatus {
		t.Fatalf("non-success response: got %v, want upstream-status", failure.Outcome)
	}
	if failure.Status != 503 {
		t.Errorf("non-success response carried status %d, want 503", failure.Status)
	}

	again := failedWith(t, s, source+"q")
	if again.Outcome != UpstreamStatus {
		t.Errorf("repeat request: outcome = %v, want upstream-status", again.Outcome)
	}
	if calls := fake.count(); calls != 1 {
		t.Errorf("repeat request: upstream calls = %d, want 1", calls)
	}
}

// Callers that miss together are one upstream call, not one each, and every one
// of them gets that call's answer.
func TestConcurrentIdenticalMissesShareOneUpstreamCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFakeSource()
		release := fake.hold()
		s := newSupplier(testConfig(), fake, newFakeClock().now)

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
// TST027<!-- Per-route rate-limit test -->
func TestEachSourceHasItsOwnBudget(t *testing.T) {
	clock := newFakeClock()
	fake := newFakeSource()
	cfg := testConfig()
	s := newSupplier(cfg, fake, clock.now)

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
	other := newSupplier(cfg, fake, clock.now)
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
	fake := newFakeSource()
	cfg := testConfig()
	cfg.RequestsPerMinute, cfg.Burst = 60, 1
	s := newSupplier(cfg, fake, clock.now)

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
	synctest.Test(t, func(t *testing.T) {
		fake := newFakeSource()
		release := fake.hold()
		s := newSupplier(testConfig(), fake, newFakeClock().now)

		leaving, leave := context.WithCancel(context.Background())
		left := make(chan error, 1)
		go func() {
			_, err := Get(leaving, s, source+"q", raw)
			left <- err
		}()
		synctest.Wait()
		if fake.count() != 1 {
			t.Fatalf("the first caller's flight made %d upstream calls before the second caller joined, want 1", fake.count())
		}

		staying := make(chan error, 1)
		var stayed []byte
		go func() {
			var err error
			stayed, err = fetched(s, source+"q")
			staying <- err
		}()
		// Both callers are now blocked on the one flight, so the stayer has joined
		// before the leaver goes and before the source answers.
		synctest.Wait()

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
	})
}

// A failure is handed to each caller as a value of its own: a caller that
// rewrites the *Error it got changes nothing another caller is given, whether
// that answer came from the cache or from the flight both callers shared.
func TestACallerModifyingItsFailureLeavesAnotherCallersUnchanged(t *testing.T) {
	fake := newFakeSource()
	fake.answers(http.StatusNotFound, "")
	s := newSupplier(testConfig(), fake, newFakeClock().now)

	first := failedWith(t, s, source+"q")
	wantOutcome, wantStatus := first.Outcome, first.Status
	first.Outcome, first.Status = Malformed, 999

	cached := failedWith(t, s, source+"q")
	if cached.Outcome != wantOutcome || cached.Status != wantStatus {
		t.Errorf("a failure served from the cache after another caller rewrote its own: got %v/%d, want %v/%d",
			cached.Outcome, cached.Status, wantOutcome, wantStatus)
	}
	if cached == first {
		t.Error("two callers were handed the same *Error")
	}
	if calls := fake.count(); calls != 1 {
		t.Errorf("upstream calls = %d, want 1: the second caller should be served the held failure", calls)
	}
}

// The same holds for callers that shared one flight rather than one cache entry.
func TestCallersSharingAFlightAreHandedFailuresOfTheirOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFakeSource()
		fake.answers(http.StatusNotFound, "")
		release := fake.hold()
		s := newSupplier(testConfig(), fake, newFakeClock().now)

		failures := make([]error, 2)
		var finished sync.WaitGroup
		for i := range failures {
			finished.Go(func() { _, failures[i] = fetched(s, source+"q") })
		}
		synctest.Wait()
		release()
		finished.Wait()

		first, second := asError(t, failures[0]), asError(t, failures[1])
		if first == second {
			t.Fatal("two callers of one flight were handed the same *Error")
		}
		first.Outcome = Malformed
		if second.Outcome != UpstreamStatus {
			t.Errorf("the other caller's failure after the first rewrote its own: got %v, want %v", second.Outcome, UpstreamStatus)
		}
		if calls := fake.count(); calls != 1 {
			t.Errorf("upstream calls = %d, want one flight", calls)
		}
	})
}

// A flight that starts after another stored its answer finds it held: it makes
// no upstream call and spends no token. This is the cache read inside the flight,
// which closes the window between a caller's cache miss and its joining a flight,
// and it is asserted directly so it holds on any core count.
// TST025<!-- TTL cache-behaviour test (liveness canary) -->
func TestAFlightStartingAfterAnotherStoredReturnsTheHeldAnswer(t *testing.T) {
	cfg := testConfig()
	clock := newFakeClock()
	fake := newFakeSource()
	s := newSupplier(cfg, fake, clock.now)

	held := answer{body: []byte(`{"reading":7}`)}
	s.results.Set(source+"q", held, cfg.SuccessTTL)

	got := s.fly(source + "q")
	if string(got.body) != `{"reading":7}` || got.failure != nil {
		t.Errorf("the flight returned %+v, want the held answer", got)
	}
	if calls := fake.count(); calls != 0 {
		t.Errorf("the flight made %d upstream calls, want none", calls)
	}
	if !s.limiter.AllowN(clock.now(), cfg.Burst) {
		t.Error("the flight spent a token, want the whole burst still available")
	}
}

// One flight spends one token and makes one call however many callers race it,
// including a caller that missed the cache just before a flight stored its answer
// and ended. Each round is a fresh supplier asked for a fresh target by callers
// released together, so the window between a caller's cache miss and its joining
// a flight is crossed by some of them.
func TestCallersRacingOneUncachedTargetMakeOneUpstreamCall(t *testing.T) {
	const (
		rounds  = 2000
		callers = 32
	)
	fake := newFakeSource()

	var doubled []string
	for round := range rounds {
		s := newSupplier(testConfig(), fake, newFakeClock().now)
		target := source + strconv.Itoa(round)
		before := fake.count()

		start := make(chan struct{})
		var callersDone sync.WaitGroup
		for range callers {
			callersDone.Go(func() {
				<-start
				_, _ = fetched(s, target)
			})
		}
		close(start)
		callersDone.Wait()

		if calls := fake.count() - before; calls != 1 {
			doubled = append(doubled, fmt.Sprintf("%s: %d calls", target, calls))
		}
	}
	if len(doubled) > 0 {
		t.Errorf("%d of %d targets did not make exactly one upstream call, first: %s", len(doubled), rounds, doubled[0])
	}
}

// The deadline is a context timer, so under synctest it runs in virtual time:
// the hanging exchange ends when the bubble's clock reaches Timeout, with no wait
// on the real one, and an exchange the deadline did not end leaves the bubble
// deadlocked rather than the suite waiting out a bound.
// TST030<!-- Upstream timeout & size-bound test -->
func TestHangingFetchEndsAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFakeSource()
		fake.hold()
		cfg := testConfig()
		s := newSupplier(cfg, fake, newFakeClock().now)

		start := time.Now()
		failure := failedWith(t, s, source+"q")
		if failure.Outcome != Timeout {
			t.Fatalf("hanging fetch: got %v, want timeout", failure.Outcome)
		}
		if waited := time.Since(start); waited != cfg.Timeout {
			t.Errorf("hanging fetch ended after %v, want its %v deadline", waited, cfg.Timeout)
		}

		again := failedWith(t, s, source+"q")
		if again.Outcome != Timeout {
			t.Errorf("repeat request: outcome = %v, want timeout", again.Outcome)
		}
		if calls := fake.count(); calls != 1 {
			t.Errorf("repeat request: upstream calls = %d, want 1", calls)
		}
	})
}

// A stalled exchange holds up its own request and nothing else: the healthy
// source is served while the first exchange is still hanging, not after it.
// TST030<!-- Upstream timeout & size-bound test -->
func TestOneHangingSourceDoesNotStallAnother(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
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
	})

	cfg := testConfig()
	// Long enough that the hanging exchange is still hanging rather than timing
	// out while the healthy one is served.
	cfg.Timeout = time.Hour
	clock := newFakeClock()
	hanging, healthy := newSupplier(cfg, transport, clock.now), newSupplier(cfg, transport, clock.now)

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
// TST030<!-- Upstream timeout & size-bound test -->
func TestBodyOverTheSizeBoundFails(t *testing.T) {
	fake := newFakeSource()
	cfg := testConfig()
	cfg.MaxBytes = 16
	s := newSupplier(cfg, fake, newFakeClock().now)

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
	if again.Outcome != Oversize {
		t.Errorf("repeat request: outcome = %v, want oversize", again.Outcome)
	}
	if calls := fake.count() - before; calls != 1 {
		t.Errorf("repeat request: upstream calls = %d, want 1", calls)
	}
}

// A response whose body cannot be read is classified the same as one that
// never arrived: both are failed exchanges.
func TestABodyThatCannotBeReadIsClassifiedUnreachable(t *testing.T) {
	unreadable := roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: errReadCloser{}, Header: http.Header{}}, nil
	})
	s := newSupplier(testConfig(), unreadable, newFakeClock().now)

	if failure := failedWith(t, s, source+"q"); failure.Outcome != Unreachable {
		t.Errorf("Outcome = %v, want %v", failure.Outcome, Unreachable)
	}
}

// A body the module's mapping cannot read is the module's failure, not a
// success.
func TestAMappingThatFailsIsAMalformedAnswer(t *testing.T) {
	fake := newFakeSource()
	fake.answers(200, "this is not JSON")
	s := newSupplier(testConfig(), fake, newFakeClock().now)

	_, err := Get(context.Background(), s, source+"q", object)
	if failure := asError(t, err); failure.Outcome != Malformed {
		t.Errorf("Outcome = %v, want %v", failure.Outcome, Malformed)
	}
}

// TST017<!-- Unresolvable-secret failure-path test -->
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

			fake := newFakeSource()
			clock := newFakeClock()
			keyed, open := newSupplier(keyedConfig(), fake, clock.now), newSupplier(testConfig(), fake, clock.now)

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
	plant(t)

	fake := newFakeSource()
	s := newSupplier(keyedConfig(), fake, newFakeClock().now)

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
	plant(t)

	var mu sync.Mutex
	var hosts []string
	var elsewhereSaw string
	redirecting := roundTrip(func(r *http.Request) (*http.Response, error) {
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
	})
	s := newSupplier(keyedConfig(), redirecting, newFakeClock().now)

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
			NewSupplier(break_(testConfig()), newFakeSource())
		})
	}

	// Both halves declared is the supplier a keyed source builds, so the panics
	// above are the half-declared pair and not every secret.
	NewSupplier(keyedConfig(), newFakeSource())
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
// transport NewTransport builds: the limit lives there, and a stand-in would
// test the stand-in.
func TestConcurrentFetchesToOneHostShareOneConnection(t *testing.T) {
	const fetches = 4

	held := newHeldSource(t, fetches)
	transport := NewTransport()
	t.Cleanup(transport.CloseIdleConnections)

	cfg := testConfig()
	// The fetches queue behind one connection, each held up to a second, so the
	// run takes about four seconds; the margin keeps it clear of the per-call
	// deadline on a slow runner.
	cfg.Timeout = 30 * time.Second
	s := NewSupplier(cfg, transport)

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

// The per-host connection limit belongs to the transport NewTransport builds.
// The process-wide default transport, which every other client in the process
// resolves, keeps the standard library's unlimited setting.
func TestTheDefaultTransportCarriesNoConnectionLimit(t *testing.T) {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatalf("http.DefaultTransport is a %T, want the standard library's *http.Transport", http.DefaultTransport)
	}
	if transport.MaxConnsPerHost != 0 {
		t.Errorf("http.DefaultTransport.MaxConnsPerHost = %d, want 0", transport.MaxConnsPerHost)
	}
}
