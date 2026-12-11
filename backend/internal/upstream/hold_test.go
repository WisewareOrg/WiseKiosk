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

// holdFixture is a supplier under a hold, on a clock stepped to 10:00 UTC on its
// first day, over a fake source, with a target the hold governs.
type holdFixture struct {
	t        *testing.T
	clock    *fakeClock
	source   *fakeSource
	supplier *Supplier
	governed string
}

func newHoldFixture(t *testing.T, cfg Config) *holdFixture {
	t.Helper()

	clock := newFakeClock()
	clock.advance(10 * time.Hour)
	fake := newFakeSource()
	return &holdFixture{
		t:        t,
		clock:    clock,
		source:   fake,
		supplier: newSupplier(cfg, fake, clock.now),
		governed: governedPrefix + "a.bin",
	}
}

// untilJustBeforeMidnight steps the clock to one second before the next UTC
// midnight.
func (f *holdFixture) untilJustBeforeMidnight() {
	f.clock.advance(endOfUTCDay(f.clock.now()).Add(-time.Second).Sub(f.clock.now()))
}

// cancelledMidFlight cancels the caller's context while the source holds its
// answer to the governed target, then lets the source answer with status and
// body. It returns the cancelled call's failure. It runs inside a synctest
// bubble.
func (f *holdFixture) cancelledMidFlight(status int, body string) *Error {
	f.t.Helper()

	f.source.answers(status, body)
	release := f.source.hold()
	ctx, cancel := context.WithCancel(context.Background())
	left := make(chan error, 1)
	go func() {
		_, err := Get(ctx, f.supplier, f.governed, raw)
		left <- err
	}()
	synctest.Wait()
	cancel()
	cancelled := asError(f.t, <-left)
	release()
	synctest.Wait()
	return cancelled
}

// The answer stored at 10:00 is what the source says then; from then on the
// source would say something else, so a held answer is told apart from a fresh one.
func TestAnAnswerIsHeldUntilTheDayEndsAndThenAskedAgain(t *testing.T) {
	stored := []struct {
		name   string
		status int
	}{
		{"a success", http.StatusOK},
		{"a failure", http.StatusInternalServerError},
	}
	for _, c := range stored {
		t.Run(c.name, func(t *testing.T) {
			f := newHoldFixture(t, holdConfig())
			f.source.answers(c.status, "stored")
			storedBody, storedErr := fetched(f.supplier, f.governed)
			f.source.answers(http.StatusOK, "asked again")

			f.untilJustBeforeMidnight()
			bodyBeforeMidnight, errBeforeMidnight := fetched(f.supplier, f.governed)
			requestedBeforeMidnight := f.source.count()
			f.clock.advance(time.Second)
			bodyAtMidnight, errAtMidnight := fetched(f.supplier, f.governed)
			requestedAtMidnight := f.source.count()

			if string(bodyBeforeMidnight) != string(storedBody) {
				t.Errorf("%s on the governed target: at 23:59:59 got %q, want the stored %q", c.name, bodyBeforeMidnight, storedBody)
			}
			if (errBeforeMidnight == nil) != (storedErr == nil) {
				t.Errorf("%s on the governed target: at 23:59:59 Get returned error %v, want the stored outcome's %v", c.name, errBeforeMidnight, storedErr)
			}
			if requestedBeforeMidnight != 1 {
				t.Errorf("%s on the governed target: requested %d times by 23:59:59, want 1: the hold outlasts both TTLs", c.name, requestedBeforeMidnight)
			}
			if requestedAtMidnight != 2 {
				t.Errorf("%s on the governed target: requested %d times at 00:00:00 the next day, want 2: the hold ends with the day", c.name, requestedAtMidnight)
			}
			if errAtMidnight != nil {
				t.Errorf("%s on the governed target: at 00:00:00 Get returned %v, want the source's new answer", c.name, errAtMidnight)
			}
			if string(bodyAtMidnight) != "asked again" {
				t.Errorf("%s on the governed target: at 00:00:00 got %q, want the source's new answer %q", c.name, bodyAtMidnight, "asked again")
			}
		})
	}
}

func TestATargetTheHoldDoesNotGovernKeepsTheConfiguredTTLs(t *testing.T) {
	f := newHoldFixture(t, holdConfig())
	feed := source + "feed"
	other := source + "other"

	succeeded(t, f.supplier, feed)
	f.clock.advance(testConfig().SuccessTTL)
	succeeded(t, f.supplier, feed)
	requestedAfterSuccessTTL := f.source.count()
	f.source.answers(http.StatusInternalServerError, "")
	_ = failedWith(t, f.supplier, other)
	f.clock.advance(testConfig().NegativeTTL)
	_ = failedWith(t, f.supplier, other)
	requestedInAll := f.source.count()

	if requestedAfterSuccessTTL != 2 {
		t.Errorf("a target outside the hold was requested %d times after SuccessTTL, want 2", requestedAfterSuccessTTL)
	}
	if requestedInAll != 4 {
		t.Errorf("a failing target outside the hold was requested %d times in all after NegativeTTL, want 4", requestedInAll)
	}
}

func TestTheHoldIsAskedWithTheTargetAndTheInstantItWasStored(t *testing.T) {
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
	f := newHoldFixture(t, cfg)
	stored := f.clock.now()

	succeeded(t, f.supplier, f.governed)

	mu.Lock()
	defer mu.Unlock()
	if len(targets) == 0 {
		t.Fatal("HoldUntil was never consulted")
	}
	if targets[0] != f.governed {
		t.Errorf("HoldUntil was asked with target %q, want %q", targets[0], f.governed)
	}
	if !instants[0].Equal(stored) {
		t.Errorf("HoldUntil was asked with instant %v, want the instant the answer was stored, %v", instants[0], stored)
	}
}

// Whether a refusal reads as held is the marker table's.
func TestARateLimitedTargetIsNeverHeldAndIsRequestedOnceTheLimitHasRoom(t *testing.T) {
	cfg := holdConfig()
	cfg.RequestsPerMinute, cfg.Burst = 1, 1
	f := newHoldFixture(t, cfg)
	succeeded(t, f.supplier, f.governed)
	refused := governedPrefix + "b.bin"

	first := failedWith(t, f.supplier, refused)
	second := failedWith(t, f.supplier, refused)
	requestedWhileRefused := f.source.count()
	f.clock.advance(time.Minute)
	_, errOnceRoom := fetched(f.supplier, refused)
	requestedOnceRoom := f.source.count()

	if first.Outcome != RateLimited {
		t.Errorf("the governed target over the limit: got %v, want rate-limited", first.Outcome)
	}
	if second.Outcome != RateLimited {
		t.Errorf("the governed target asked again over the limit: got %v, want rate-limited, the refusal not held as an answer", second.Outcome)
	}
	if requestedWhileRefused != 1 {
		t.Errorf("the source saw %d requests while the target was refused, want 1: a refusal makes no call", requestedWhileRefused)
	}
	if errOnceRoom != nil {
		t.Errorf("the refused target once the limit had room: Get returned %v, want the source's answer", errOnceRoom)
	}
	if requestedOnceRoom != 2 {
		t.Errorf("the source saw %d requests after the limit had room, want 2: the refusal was held", requestedOnceRoom)
	}
}

// Every row's supplier holds one token, so a row spends it once. A row's act
// returns the errors its callers read; each is judged here, on the test's own
// goroutine.
func TestAFailureIsMarkedHeldOnlyWhereTheCacheServedIt(t *testing.T) {
	feed := source + "feed"
	paths := []struct {
		name     string
		act      func(f *holdFixture) []error
		outcome  Outcome
		held     bool
		requests int
	}{
		{"from its own flight under the hold", func(f *holdFixture) []error {
			_, err := fetched(f.supplier, f.governed)
			return []error{err}
		}, UpstreamStatus, false, 1},
		{"from the cache under the hold", func(f *holdFixture) []error {
			_, _ = fetched(f.supplier, f.governed)
			_, err := fetched(f.supplier, f.governed)
			return []error{err}
		}, UpstreamStatus, true, 1},
		{"from its own flight under the negative TTL", func(f *holdFixture) []error {
			_, err := fetched(f.supplier, feed)
			return []error{err}
		}, UpstreamStatus, false, 1},
		{"from the cache under the negative TTL", func(f *holdFixture) []error {
			_, _ = fetched(f.supplier, feed)
			_, err := fetched(f.supplier, feed)
			return []error{err}
		}, UpstreamStatus, true, 1},
		{"a timeout from its own flight", func(f *holdFixture) []error {
			f.t.Cleanup(f.source.hold())
			_, err := fetched(f.supplier, f.governed)
			return []error{err}
		}, Timeout, false, 1},
		{"a timeout from the cache", func(f *holdFixture) []error {
			f.t.Cleanup(f.source.hold())
			_, _ = fetched(f.supplier, f.governed)
			f.clock.advance(time.Hour)
			_, err := fetched(f.supplier, f.governed)
			return []error{err}
		}, Timeout, true, 1},
		{"each of three callers joined to one flight", func(f *holdFixture) []error {
			release := f.source.hold()
			results := make(chan error, 3)
			for range 3 {
				go func() {
					_, err := fetched(f.supplier, f.governed)
					results <- err
				}()
			}
			synctest.Wait()
			release()
			return []error{<-results, <-results, <-results}
		}, UpstreamStatus, false, 1},
		{"from a flight that finds the failure another flight stored", func(f *holdFixture) []error {
			_, _ = fetched(f.supplier, f.governed)
			found := f.supplier.fly(f.governed)
			_, err := served(found.answer, found.fromCache, raw)
			return []error{err}
		}, UpstreamStatus, true, 1},
		{"a refusal by the rate limit", func(f *holdFixture) []error {
			_, _ = fetched(f.supplier, source+"spends the token")
			_, err := fetched(f.supplier, f.governed)
			return []error{err}
		}, RateLimited, false, 1},
	}
	for _, c := range paths {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := holdConfig()
				cfg.Burst = 1
				f := newHoldFixture(t, cfg)
				f.source.answers(http.StatusInternalServerError, "")

				errs := c.act(f)

				for i, err := range errs {
					failure := asError(t, err)
					if failure.Outcome != c.outcome {
						t.Errorf("caller %d: outcome %v, want %v", i, failure.Outcome, c.outcome)
					}
					if failure.Held != c.held {
						t.Errorf("caller %d: held %v, want %v", i, failure.Held, c.held)
					}
				}
				if f.source.count() != c.requests {
					t.Errorf("the source saw %d requests, want %d", f.source.count(), c.requests)
				}
			})
		})
	}
}

func TestACancelledCallersTargetThatTheSourceAnsweredIsFoundAsTheAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHoldFixture(t, holdConfig())
		cancelled := f.cancelledMidFlight(http.StatusOK, "image")

		later := succeeded(t, f.supplier, f.governed)

		if cancelled.Outcome != ShuttingDown {
			t.Errorf("the cancelled call: outcome %v, want shutting-down", cancelled.Outcome)
		}
		if cancelled.Held {
			t.Error("the cancelled call reads as held, want fresh")
		}
		if string(later) != "image" {
			t.Errorf("the later call: got %q, want the flight's body", later)
		}
		if f.source.count() != 1 {
			t.Errorf("the source saw %d requests, want 1: the later call finds the outcome", f.source.count())
		}
	})
}

func TestACancelledCallersTargetThatTheSourceFailedIsFoundAsTheHeldFailureNotACancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHoldFixture(t, holdConfig())
		cancelled := f.cancelledMidFlight(http.StatusInternalServerError, "")

		later := failedWith(t, f.supplier, f.governed)

		if cancelled.Outcome != ShuttingDown {
			t.Errorf("the cancelled call: outcome %v, want shutting-down", cancelled.Outcome)
		}
		if cancelled.Held {
			t.Error("the cancelled call reads as held, want fresh")
		}
		if later.Outcome != UpstreamStatus {
			t.Errorf("the later call: outcome %v, want upstream-status, the source's own failure", later.Outcome)
		}
		if !later.Held {
			t.Error("the later call reads the stored failure as fresh, want held")
		}
		if f.source.count() != 1 {
			t.Errorf("the source saw %d requests, want 1: the later call finds the outcome", f.source.count())
		}
	})
}
