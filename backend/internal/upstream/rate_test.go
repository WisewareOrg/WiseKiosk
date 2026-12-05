package upstream

import (
	"net/http"
	"testing"
	"testing/synctest"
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
func held(t *testing.T) *rig {
	cfg := testConfig()
	cfg.SuccessTTL = heldFor
	return newRig(t, cfg)
}

// failing is the fixture the failure-path case stages: the same source under the
// interval a failure is held for, which is the only thing holding the rate down
// when there is no answer to serve.
func failing(t *testing.T) *rig {
	cfg := testConfig()
	cfg.NegativeTTL = retriedEvery
	return newRig(t, cfg)
}

// The mechanism a success-path rate bound is met by. A display polling faster
// than the route holds its answer spends the surplus on the cache, so what
// reaches the source over a window is that window divided by the interval and no
// more. Which interval a module sets in its `Config`, and what that comes to, is the
// module's own package to assert.
func TestASourceIsAskedOncePerCacheIntervalForOneLocation(t *testing.T) {
	rig := held(t)

	for elapsed := time.Duration(0); elapsed < overOneHour; elapsed += polledEvery {
		served := rig.askStation("one")
		if served.Code != http.StatusOK {
			t.Fatalf("the poll at %s: status = %d, want %d (%s)", elapsed, served.Code, http.StatusOK, served.Body)
		}
		rig.clock.advance(polledEvery)
	}

	// Exactly the window over the interval: more would be a cache not holding,
	// and fewer would be one holding past its interval, which the same hour of
	// polling is what shows.
	want := int(overOneHour / heldFor)
	if calls := rig.fake.count(); calls != want {
		t.Errorf("upstream calls in %s at a %s interval = %d, want %d", overOneHour, heldFor, calls, want)
	}

	// The bound is per location: the cache is keyed on the URL, so a second place
	// is a second conversation and the first having spent its budget is not a
	// reason to starve it.
	if served := rig.askStation("two"); served.Code != http.StatusOK {
		t.Errorf("a second location: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}
}

// The mechanism that keeps a second ask off a source while a first has not
// answered, which no policy value reaches — every supplier gets it. Reissuing on
// top of a slow answer would multiply a route's rate exactly when the source is
// least able to bear it.
func TestASecondRequestIsNeverOutstandingWhileAFirstHasNotAnswered(t *testing.T) {
	const callers = 4

	synctest.Test(t, func(t *testing.T) {
		rig := held(t)

		release := rig.fake.hold()
		t.Cleanup(release)

		answered := make(chan int, callers)
		for range callers {
			go func() { answered <- rig.askStation("one").Code }()
		}

		// Wait returns once every caller is durably blocked on the one flight, so
		// the assertions below are made with all of them still outstanding.
		synctest.Wait()

		if answers := len(answered); answers != 0 {
			t.Errorf("%d of %d callers were answered while the source had not answered", answers, callers)
		}
		if calls := rig.fake.count(); calls != 1 {
			t.Errorf("outstanding upstream calls for one location = %d, want 1", calls)
		}

		release()
		for range callers {
			if code := <-answered; code != http.StatusOK {
				t.Errorf("a caller waiting on the one flight: status = %d, want %d", code, http.StatusOK)
			}
		}
		if calls := rig.fake.count(); calls != 1 {
			t.Errorf("upstream calls for %d concurrent requests = %d, want the one they shared", callers, calls)
		}
	})
}

// The mechanism the failure path's bound is met by. It is the sibling of the
// first case above and not the same one: what holds the rate down here is the
// interval a failure is held for, and a source that answers exercises the other
// interval instead. Which interval a module sets in its `Config`, and what that comes to,
// is the module's own package to assert.
func TestASourceIsAskedOncePerFailureIntervalForOneLocation(t *testing.T) {
	rig := failing(t)

	// The source is staged to fail rather than to be slow: a slow source that
	// eventually answers is held for the success interval and measures nothing
	// about this one.
	rig.fake.answers(http.StatusServiceUnavailable, "the source is down")

	for elapsed := time.Duration(0); elapsed < overOneHour; elapsed += askedEvery {
		refused := rig.askStation("one")
		if refused.Code != http.StatusBadGateway {
			t.Fatalf("the call at %s: status = %d, want %d (%s)", elapsed, refused.Code, http.StatusBadGateway, refused.Body)
		}
		rig.clock.advance(askedEvery)
	}

	// Exactly the window over the interval, from a caller asking ten times as
	// often: more would be a failure not held, and fewer would be one held past
	// its interval, which a recovered source would then go unnoticed for.
	want := int(overOneHour / retriedEvery)
	if calls := rig.fake.count(); calls != want {
		t.Errorf("upstream calls in %s at a %s failure interval = %d, want %d", overOneHour, retriedEvery, calls, want)
	}
}

// TST027<!-- Per-route rate-limit test -->, TST029<!-- Rejected-request client-contract test -->
func TestARequestOverTheRateLimitIsRejected(t *testing.T) {
	cfg := testConfig()
	cfg.RequestsPerMinute, cfg.Burst = 1, 1
	rig := newRig(t, cfg)

	if served := rig.askStation("one"); served.Code != http.StatusOK {
		t.Fatalf("the first request: status = %d, want %d (%s)", served.Code, http.StatusOK, served.Body)
	}

	// A second station, so the answer is decided by the bucket rather than by the
	// cache.
	refused := rig.askStation("two")

	wantRejection(t, refused, http.StatusTooManyRequests, "rate-limited")
	if calls := rig.fake.count(); calls != 1 {
		t.Errorf("upstream calls = %d, want the one the bucket had a token for", calls)
	}
}
