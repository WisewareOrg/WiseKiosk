package upstream

import (
	"net/http"
	"testing"
	"time"
)

// The mechanism a module's upstream-rate bound is met by, read against a fixture
// supplier rather than any module's: what a module contributes is its figures,
// and those are asserted in the package that declares them. The cases run here
// because the clock a cache interval is measured on is injectable inside this
// package and nowhere else.
//
// The figures below are the fixture's own and are deliberately not any module's.
// A case echoing a module's numbers would pass for two reasons and tell them
// apart for neither.
const (
	// heldFor is how long the fixture supplier serves a success from cache.
	heldFor = 20 * time.Minute
	// polledEvery is how often the staged display asks. It is shorter than
	// heldFor, which is the arrangement the bound exists for: the surplus asks
	// reach the cache rather than the source.
	polledEvery = 5 * time.Minute
	// overOneHour is the window the calls are counted in, and heldFor divides it.
	overOneHour = time.Hour
	// retriedEvery is how long the fixture supplier holds a failure for. It is
	// shorter than heldFor, a source that is down being worth retrying sooner
	// than one that answered is worth asking again, and it divides overOneHour.
	retriedEvery = 10 * time.Minute
	// askedEvery is how often the failure-path case calls the route. It is far
	// shorter than retriedEvery: a module passing every incoming request upstream
	// and one holding the failure are indistinguishable under a caller that asks
	// once.
	askedEvery = time.Minute
)

// held is the fixture these cases stage: a supplier under a cache interval long
// enough for the polling below to spend most of it on the cache.
func held(clock *fakeClock) http.Handler {
	cfg := testConfig()
	cfg.SuccessTTL = heldFor
	return assemble(map[string]http.Handler{"readings": asRoute(stationRoute("readings", newSupplier(cfg, clock.now)))})
}

// failing is the fixture the failure-path case stages: the same source under the
// interval a failure is held for, which is the only thing holding the rate down
// when there is no answer to serve.
func failing(clock *fakeClock) http.Handler {
	cfg := testConfig()
	cfg.NegativeTTL = retriedEvery
	return assemble(map[string]http.Handler{"readings": asRoute(stationRoute("readings", newSupplier(cfg, clock.now)))})
}

// The mechanism a success-path rate bound is met by. A display polling faster
// than the route holds its answer spends the surplus on the cache, so what
// reaches the source over a window is that window divided by the interval and no
// more. Which interval a module registers, and what that comes to, is the
// module's own package to assert.
func TestASourceIsAskedOncePerCacheIntervalForOneLocation(t *testing.T) {
	clock := newFakeClock()
	fake := stageSource(t)
	handler := held(clock)

	for elapsed := time.Duration(0); elapsed < overOneHour; elapsed += polledEvery {
		served := askStation(handler, "readings", "one")
		if served.Code != http.StatusOK {
			t.Fatalf("the poll at %s: status = %d, want %d (%s)", elapsed, served.Code, http.StatusOK, served.Body)
		}
		clock.advance(polledEvery)
	}

	// Exactly the window over the interval: more would be a cache not holding,
	// and fewer would be one holding past its interval, which the same hour of
	// polling is what shows.
	want := int(overOneHour / heldFor)
	if calls := fake.count(); calls != want {
		t.Errorf("upstream calls in %s at a %s interval = %d, want %d", overOneHour, heldFor, calls, want)
	}

	// The bound is per location: the cache is keyed on the URL, so a second place
	// is a second conversation and the first having spent its budget is not a
	// reason to starve it.
	if served := askStation(handler, "readings", "two"); served.Code != http.StatusOK {
		t.Errorf("a second location: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}
}

// The mechanism that keeps a second ask off a source while a first has not
// answered, which no policy value reaches — every supplier gets it. Reissuing on
// top of a slow answer would multiply a route's rate exactly when the source is
// least able to bear it.
func TestASecondRequestIsNeverOutstandingWhileAFirstHasNotAnswered(t *testing.T) {
	// How many ask at once, and how long the ones after the first are given to
	// reach the supplier. The wait is scheduling slack rather than part of the
	// property: what it buys is that the assertions below are made with all four
	// still outstanding.
	const (
		callers = 4
		joining = 100 * time.Millisecond
	)

	fake := stageSource(t)
	handler := held(newFakeClock())

	release := fake.hold()
	t.Cleanup(release)

	arrived := make(chan struct{}, callers)
	answered := make(chan int, callers)
	for range callers {
		go func() {
			arrived <- struct{}{}
			answered <- askStation(handler, "readings", "one").Code
		}()
	}
	for range callers {
		<-arrived
	}

	waitFor(t, "the staged source to be reached", func() bool { return fake.count() >= 1 })
	time.Sleep(joining)

	if answers := len(answered); answers != 0 {
		t.Errorf("%d of %d callers were answered while the source had not answered", answers, callers)
	}
	if calls := fake.count(); calls != 1 {
		t.Errorf("outstanding upstream calls for one location = %d, want 1", calls)
	}

	release()
	for range callers {
		if code := <-answered; code != http.StatusOK {
			t.Errorf("a caller waiting on the one flight: status = %d, want %d", code, http.StatusOK)
		}
	}
	if calls := fake.count(); calls != 1 {
		t.Errorf("upstream calls for %d concurrent requests = %d, want the one they shared", callers, calls)
	}
}

// The mechanism the failure path's bound is met by. It is the sibling of the
// first case above and not the same one: what holds the rate down here is the
// interval a failure is held for, and a source that answers exercises the other
// interval instead. Which interval a module registers, and what that comes to,
// is the module's own package to assert.
func TestASourceIsAskedOncePerFailureIntervalForOneLocation(t *testing.T) {
	clock := newFakeClock()
	fake := stageSource(t)
	handler := failing(clock)

	// The source is staged to fail rather than to be slow: a slow source that
	// eventually answers is held for the success interval and measures nothing
	// about this one.
	fake.answers(http.StatusServiceUnavailable, "the source is down")

	for elapsed := time.Duration(0); elapsed < overOneHour; elapsed += askedEvery {
		refused := askStation(handler, "readings", "one")
		if refused.Code != http.StatusBadGateway {
			t.Fatalf("the call at %s: status = %d, want %d (%s)", elapsed, refused.Code, http.StatusBadGateway, refused.Body)
		}
		clock.advance(askedEvery)
	}

	// Exactly the window over the interval, from a caller asking ten times as
	// often: more would be a failure not held, and fewer would be one held past
	// its interval, which a recovered source would then go unnoticed for.
	want := int(overOneHour / retriedEvery)
	if calls := fake.count(); calls != want {
		t.Errorf("upstream calls in %s at a %s failure interval = %d, want %d", overOneHour, retriedEvery, calls, want)
	}
}

// TST027, TST029
func TestARequestOverTheRateLimitIsRejected(t *testing.T) {
	fake := stageSource(t)
	cfg := testConfig()
	cfg.RequestsPerMinute, cfg.Burst = 1, 1
	handler := assemble(map[string]http.Handler{
		"readings": asRoute(stationRoute("readings", newSupplier(cfg, newFakeClock().now))),
	})

	if served := askStation(handler, "readings", "one"); served.Code != http.StatusOK {
		t.Fatalf("the first request: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}

	// A second station, so the answer is decided by the bucket rather than by the
	// cache.
	refused := askStation(handler, "readings", "two")

	wantRejection(t, refused, http.StatusTooManyRequests, "rate-limited")
	if calls := fake.count(); calls != 1 {
		t.Errorf("upstream calls = %d, want the one the bucket had a token for", calls)
	}
}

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
