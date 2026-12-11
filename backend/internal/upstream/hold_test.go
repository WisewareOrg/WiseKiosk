package upstream

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// governedPrefix marks the targets the stand-in hold governs, as a module's own
// judge of which targets it governs would.
const governedPrefix = "https://photos.test/"

// endOfUTCDay is the stand-in day end the tests give a supplier: the start of
// the day after stored's, in UTC.
func endOfUTCDay(stored time.Time) time.Time {
	y, m, d := stored.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

// holdingGoverned is a HoldUntil governing the governedPrefix targets and no other.
func holdingGoverned(target string, stored time.Time) (time.Time, bool) {
	if !strings.HasPrefix(target, governedPrefix) {
		return time.Time{}, false
	}
	return endOfUTCDay(stored), true
}

func holdConfig() Config {
	cfg := testConfig()
	cfg.HoldUntil = holdingGoverned
	return cfg
}

// atTenOClock is a clock stepped to 10:00 UTC on its first day.
func atTenOClock() *fakeClock {
	clock := newFakeClock()
	clock.advance(10 * time.Hour)
	return clock
}

// untilJustBeforeMidnight steps the clock to one second before the next UTC
// midnight.
func untilJustBeforeMidnight(clock *fakeClock) {
	clock.advance(endOfUTCDay(clock.now()).Add(-time.Second).Sub(clock.now()))
}

func TestASuccessIsHeldUntilTheDayEndsAndThenAskedAgain(t *testing.T) {
	clock := atTenOClock()
	fake := newFakeSource()
	s := newSupplier(holdConfig(), fake, clock.now)
	governed := governedPrefix + "a.bin"

	succeeded(t, s, governed)
	untilJustBeforeMidnight(clock)
	succeeded(t, s, governed)
	requestedBeforeMidnight := fake.count()
	clock.advance(time.Second)
	succeeded(t, s, governed)
	requestedAtMidnight := fake.count()

	if requestedBeforeMidnight != 1 {
		t.Errorf("the governed target was requested %d times by 23:59:59, want 1: the hold outlasts SuccessTTL", requestedBeforeMidnight)
	}
	if requestedAtMidnight != 2 {
		t.Errorf("the governed target was requested %d times at 00:00:00 the next day, want 2: the hold ends with the day", requestedAtMidnight)
	}
}

func TestAFailureIsHeldUntilTheDayEndsAndThenAskedAgain(t *testing.T) {
	clock := atTenOClock()
	fake := newFakeSource()
	fake.answers(http.StatusInternalServerError, "")
	s := newSupplier(holdConfig(), fake, clock.now)
	governed := governedPrefix + "a.bin"

	_ = failedWith(t, s, governed)
	untilJustBeforeMidnight(clock)
	heldFailure := failedWith(t, s, governed)
	requestedBeforeMidnight := fake.count()
	fake.answers(http.StatusOK, "image")
	clock.advance(time.Second)
	bodyAtMidnight := succeeded(t, s, governed)
	requestedAtMidnight := fake.count()

	if heldFailure.Outcome != UpstreamStatus {
		t.Errorf("the held failure: got %v, want upstream-status", heldFailure.Outcome)
	}
	if requestedBeforeMidnight != 1 {
		t.Errorf("the governed target was requested %d times by 23:59:59, want 1: the failure's hold outlasts NegativeTTL", requestedBeforeMidnight)
	}
	if string(bodyAtMidnight) != "image" {
		t.Errorf("the governed target after the day boundary: got %q, want the source's body", bodyAtMidnight)
	}
	if requestedAtMidnight != 2 {
		t.Errorf("the governed target was requested %d times at 00:00:00 the next day, want 2", requestedAtMidnight)
	}
}

func TestATargetTheHoldDoesNotGovernKeepsTheConfiguredTTLs(t *testing.T) {
	clock := atTenOClock()
	fake := newFakeSource()
	s := newSupplier(holdConfig(), fake, clock.now)
	feed := source + "feed"

	succeeded(t, s, feed)
	clock.advance(testConfig().SuccessTTL)
	succeeded(t, s, feed)
	requestedAfterSuccessTTL := fake.count()
	fake.answers(http.StatusInternalServerError, "")
	other := source + "other"
	_ = failedWith(t, s, other)
	clock.advance(testConfig().NegativeTTL)
	_ = failedWith(t, s, other)
	requestedInAll := fake.count()

	if requestedAfterSuccessTTL != 2 {
		t.Errorf("a target outside the hold was requested %d times after SuccessTTL, want 2", requestedAfterSuccessTTL)
	}
	if requestedInAll != 4 {
		t.Errorf("a failing target outside the hold was requested %d times in all after NegativeTTL, want 4", requestedInAll)
	}
}

func TestTheHoldIsAskedWithTheTargetAndTheInstantItWasStored(t *testing.T) {
	clock := atTenOClock()
	stored := clock.now()
	var mu sync.Mutex
	var targets []string
	var instants []time.Time
	cfg := testConfig()
	cfg.HoldUntil = func(target string, at time.Time) (time.Time, bool) {
		mu.Lock()
		defer mu.Unlock()
		targets = append(targets, target)
		instants = append(instants, at)
		return holdingGoverned(target, at)
	}
	s := newSupplier(cfg, newFakeSource(), clock.now)
	governed := governedPrefix + "a.bin"

	succeeded(t, s, governed)

	mu.Lock()
	defer mu.Unlock()
	if len(targets) == 0 {
		t.Fatal("HoldUntil was never consulted")
	}
	if targets[0] != governed || !instants[0].Equal(stored) {
		t.Errorf("HoldUntil(%q, %v), want (%q, %v)", targets[0], instants[0], governed, stored)
	}
}

func TestARateLimitedTargetIsNeverHeldAndIsRequestedOnceTheLimitHasRoom(t *testing.T) {
	clock := atTenOClock()
	fake := newFakeSource()
	cfg := holdConfig()
	cfg.RequestsPerMinute, cfg.Burst = 1, 1
	s := newSupplier(cfg, fake, clock.now)

	succeeded(t, s, governedPrefix+"a.bin")
	refused := governedPrefix + "b.bin"
	for range 2 {
		failure := failedWith(t, s, refused)
		if failure.Outcome != RateLimited {
			t.Fatalf("the governed target over the limit: got %v, want rate-limited", failure.Outcome)
		}
		if failure.Held {
			t.Error("a rate-limited refusal reads as held, want fresh")
		}
	}
	if fake.count() != 1 {
		t.Fatalf("the source saw %d requests, want 1: a refusal makes no call", fake.count())
	}

	clock.advance(time.Minute)
	succeeded(t, s, refused)
	if fake.count() != 2 {
		t.Errorf("the source saw %d requests after the limit had room, want 2: the refusal was held", fake.count())
	}
}

func TestAHeldFailureIsMarkedHeldAndAFreshOneIsNot(t *testing.T) {
	for name, target := range map[string]string{
		"under the hold":         governedPrefix + "a.bin",
		"under the negative TTL": source + "feed",
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeSource()
			fake.answers(http.StatusInternalServerError, "")
			s := newSupplier(holdConfig(), fake, atTenOClock().now)

			if fresh := failedWith(t, s, target); fresh.Held {
				t.Error("a failure from its own flight reads as held, want fresh")
			}
			if cached := failedWith(t, s, target); !cached.Held {
				t.Error("a failure from the cache reads as fresh, want held")
			}
			if fake.count() != 1 {
				t.Errorf("the source saw %d requests, want 1", fake.count())
			}
		})
	}
}

func TestAHeldTimeoutIsMarkedHeldAndTheFreshOneIsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := atTenOClock()
		fake := newFakeSource()
		fake.hold()
		s := newSupplier(holdConfig(), fake, clock.now)
		governed := governedPrefix + "a.bin"

		fresh := failedWith(t, s, governed)
		if fresh.Outcome != Timeout || fresh.Held {
			t.Fatalf("the governed target that did not answer: got outcome %v held %v, want timeout, fresh", fresh.Outcome, fresh.Held)
		}

		clock.advance(time.Hour)
		cached := failedWith(t, s, governed)
		if cached.Outcome != Timeout || !cached.Held {
			t.Errorf("the timeout a later call finds: got outcome %v held %v, want timeout, held", cached.Outcome, cached.Held)
		}
		if fake.count() != 1 {
			t.Errorf("the source saw %d requests, want 1: the held timeout is not asked again", fake.count())
		}
	})
}

func TestCallersJoiningOneFailingFlightAllReadItAsFresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFakeSource()
		fake.answers(http.StatusInternalServerError, "")
		release := fake.hold()
		s := newSupplier(holdConfig(), fake, atTenOClock().now)
		governed := governedPrefix + "a.bin"

		const callers = 3
		results := make(chan *Error, callers)
		for range callers {
			go func() {
				_, err := fetched(s, governed)
				results <- asError(t, err)
			}()
		}
		synctest.Wait()
		release()
		synctest.Wait()

		for range callers {
			if failure := <-results; failure.Held {
				t.Error("a caller joined to the failing flight reads it as held, want fresh")
			}
		}
		if later := failedWith(t, s, governed); !later.Held {
			t.Error("a call after the flight stored its failure reads it as fresh, want held")
		}
		if fake.count() != 1 {
			t.Errorf("the source saw %d requests, want 1", fake.count())
		}
	})
}

// cancelledMidFlight cancels the caller's context while the source holds its
// answer to a governed target, then lets the source answer. It returns the
// supplier, the source and the target, with the cancelled call's failure. It runs
// inside a synctest bubble.
func cancelledMidFlight(t *testing.T, status int, body string) (*Supplier, *fakeSource, string, *Error) {
	t.Helper()

	fake := newFakeSource()
	fake.answers(status, body)
	release := fake.hold()
	s := newSupplier(holdConfig(), fake, atTenOClock().now)
	governed := governedPrefix + "a.bin"

	ctx, cancel := context.WithCancel(context.Background())
	left := make(chan error, 1)
	go func() {
		_, err := Get(ctx, s, governed, raw)
		left <- err
	}()
	synctest.Wait()
	cancel()
	cancelled := asError(t, <-left)
	release()
	synctest.Wait()
	return s, fake, governed, cancelled
}

func TestACancelledCallersTargetThatTheSourceAnsweredIsFoundAsTheAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, fake, governed, cancelled := cancelledMidFlight(t, http.StatusOK, "image")

		later := succeeded(t, s, governed)

		if cancelled.Outcome != ShuttingDown || cancelled.Held {
			t.Errorf("the cancelled call: got outcome %v held %v, want shutting-down, fresh", cancelled.Outcome, cancelled.Held)
		}
		if string(later) != "image" {
			t.Errorf("the later call: got %q, want the flight's body", later)
		}
		if fake.count() != 1 {
			t.Errorf("the source saw %d requests, want 1: the later call finds the outcome", fake.count())
		}
	})
}

func TestACancelledCallersTargetThatTheSourceFailedIsFoundAsTheHeldFailureNotACancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, fake, governed, cancelled := cancelledMidFlight(t, http.StatusInternalServerError, "")

		later := failedWith(t, s, governed)

		if cancelled.Outcome != ShuttingDown || cancelled.Held {
			t.Errorf("the cancelled call: got outcome %v held %v, want shutting-down, fresh", cancelled.Outcome, cancelled.Held)
		}
		if later.Outcome != UpstreamStatus || !later.Held {
			t.Errorf("the later call: got outcome %v held %v, want upstream-status, held", later.Outcome, later.Held)
		}
		if fake.count() != 1 {
			t.Errorf("the source saw %d requests, want 1: the later call finds the outcome", fake.count())
		}
	})
}
