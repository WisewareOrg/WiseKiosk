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

// photoPrefix marks the targets the stand-in hold governs, as a module's own
// judge of which targets it governs would.
const photoPrefix = "https://photos.test/"

// endOfUTCDay is the stand-in day end the tests give a supplier: the start of
// the day after stored's, in UTC.
func endOfUTCDay(stored time.Time) time.Time {
	y, m, d := stored.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

// holdingPhotos is a HoldUntil governing the photoPrefix targets and no other.
func holdingPhotos(target string, stored time.Time) (time.Time, bool) {
	if !strings.HasPrefix(target, photoPrefix) {
		return time.Time{}, false
	}
	return endOfUTCDay(stored), true
}

func holdConfig() Config {
	cfg := testConfig()
	cfg.HoldUntil = holdingPhotos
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
	photo := photoPrefix + "a.jpg"

	succeeded(t, s, photo)
	untilJustBeforeMidnight(clock)
	succeeded(t, s, photo)
	if fake.count() != 1 {
		t.Fatalf("the photo was requested %d times by 23:59:59, want 1: the hold outlasts SuccessTTL", fake.count())
	}

	clock.advance(time.Second)
	succeeded(t, s, photo)
	if fake.count() != 2 {
		t.Errorf("the photo was requested %d times at 00:00:00 the next day, want 2: the hold ends with the day", fake.count())
	}
}

func TestAFailureIsHeldUntilTheDayEndsAndThenAskedAgain(t *testing.T) {
	clock := atTenOClock()
	fake := newFakeSource()
	fake.answers(http.StatusInternalServerError, "")
	s := newSupplier(holdConfig(), fake, clock.now)
	photo := photoPrefix + "a.jpg"

	_ = failedWith(t, s, photo)
	untilJustBeforeMidnight(clock)
	if failure := failedWith(t, s, photo); failure.Outcome != UpstreamStatus {
		t.Errorf("the held failure: got %v, want upstream-status", failure.Outcome)
	}
	if fake.count() != 1 {
		t.Fatalf("the photo was requested %d times by 23:59:59, want 1: the failure's hold outlasts NegativeTTL", fake.count())
	}

	fake.answers(http.StatusOK, "image")
	clock.advance(time.Second)
	if body := succeeded(t, s, photo); string(body) != "image" {
		t.Errorf("the photo after the day boundary: got %q, want the source's body", body)
	}
	if fake.count() != 2 {
		t.Errorf("the photo was requested %d times at 00:00:00 the next day, want 2", fake.count())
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
	if fake.count() != 2 {
		t.Errorf("a target outside the hold was requested %d times after SuccessTTL, want 2", fake.count())
	}

	fake.answers(http.StatusInternalServerError, "")
	other := source + "other"
	_ = failedWith(t, s, other)
	clock.advance(testConfig().NegativeTTL)
	_ = failedWith(t, s, other)
	if fake.count() != 4 {
		t.Errorf("a failing target outside the hold was requested %d times in all after NegativeTTL, want 4", fake.count())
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
		return holdingPhotos(target, at)
	}
	s := newSupplier(cfg, newFakeSource(), clock.now)
	photo := photoPrefix + "a.jpg"

	succeeded(t, s, photo)

	mu.Lock()
	defer mu.Unlock()
	if len(targets) == 0 {
		t.Fatal("HoldUntil was never consulted")
	}
	if targets[0] != photo || !instants[0].Equal(stored) {
		t.Errorf("HoldUntil(%q, %v), want (%q, %v)", targets[0], instants[0], photo, stored)
	}
}

func TestARateLimitedPhotoIsNeverHeldAndIsRequestedOnceTheLimitHasRoom(t *testing.T) {
	clock := atTenOClock()
	fake := newFakeSource()
	cfg := holdConfig()
	cfg.RequestsPerMinute, cfg.Burst = 1, 1
	s := newSupplier(cfg, fake, clock.now)

	succeeded(t, s, photoPrefix+"a.jpg")
	refused := photoPrefix + "b.jpg"
	for range 2 {
		failure := failedWith(t, s, refused)
		if failure.Outcome != RateLimited {
			t.Fatalf("the photo over the limit: got %v, want rate-limited", failure.Outcome)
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
		"under the hold":         photoPrefix + "a.jpg",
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
		photo := photoPrefix + "a.jpg"

		fresh := failedWith(t, s, photo)
		if fresh.Outcome != Timeout || fresh.Held {
			t.Fatalf("the photo that did not answer: got outcome %v held %v, want timeout, fresh", fresh.Outcome, fresh.Held)
		}

		clock.advance(time.Hour)
		cached := failedWith(t, s, photo)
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
		photo := photoPrefix + "a.jpg"

		const callers = 3
		results := make(chan *Error, callers)
		for range callers {
			go func() {
				_, err := fetched(s, photo)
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
		if later := failedWith(t, s, photo); !later.Held {
			t.Error("a call after the flight stored its failure reads it as fresh, want held")
		}
		if fake.count() != 1 {
			t.Errorf("the source saw %d requests, want 1", fake.count())
		}
	})
}

func TestAPhotoTheReadCutOffStoresNoFailureAndItsRealOutcomeIsWhatIsFound(t *testing.T) {
	cases := map[string]struct {
		status   int
		body     string
		wantBody string
		wantHeld Outcome
	}{
		"photo":   {status: http.StatusOK, body: "image", wantBody: "image"},
		"failure": {status: http.StatusInternalServerError, wantHeld: UpstreamStatus},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newFakeSource()
				fake.answers(c.status, c.body)
				release := fake.hold()
				s := newSupplier(holdConfig(), fake, atTenOClock().now)
				photo := photoPrefix + "a.jpg"

				ctx, cutOff := context.WithCancel(context.Background())
				left := make(chan error, 1)
				go func() {
					_, err := Get(ctx, s, photo, raw)
					left <- err
				}()
				synctest.Wait()
				cutOff()
				leaving := asError(t, <-left)
				if leaving.Outcome != ShuttingDown || leaving.Held {
					t.Fatalf("the cut-off call: got outcome %v held %v, want shutting-down, fresh", leaving.Outcome, leaving.Held)
				}

				release()
				synctest.Wait()

				if c.wantHeld == 0 {
					if body := succeeded(t, s, photo); string(body) != c.wantBody {
						t.Errorf("the later call: got %q, want the flight's body", body)
					}
				} else {
					later := failedWith(t, s, photo)
					if later.Outcome != c.wantHeld || !later.Held {
						t.Errorf("the later call: got outcome %v held %v, want %v, held", later.Outcome, later.Held, c.wantHeld)
					}
				}
				if fake.count() != 1 {
					t.Errorf("the source saw %d requests, want 1: the later call finds the outcome", fake.count())
				}
			})
		})
	}
}
