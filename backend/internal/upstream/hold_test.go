package upstream

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// midday is where the hold tests start the fake clock: far enough from both
// midnights that every TTL in testConfig has passed well before the day ends.
const midday = 12 * time.Hour

// TestTST111_AHeldOutcomeLastsUntilTheDayEndsAndOnlyARealOutcomeIsHeld holds the
// supplier's day hold to SRS085's four clauses, each on its own staging.
func TestTST111_AHeldOutcomeLastsUntilTheDayEndsAndOnlyARealOutcomeIsHeld(t *testing.T) {
	t.Run("a held failure is returned from its hold without a new request", func(t *testing.T) {
		rows := []struct {
			name  string
			stage func(*fakeSource)
			want  Outcome
		}{
			{"an upstream status", func(fake *fakeSource) { fake.answers(http.StatusNotFound, "") }, UpstreamStatus},
			{"a timeout", func(fake *fakeSource) { fake.hold() }, Timeout},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					clock := newFakeClock()
					clock.advance(midday)
					fake := newFakeSource()
					row.stage(fake)
					s := newSupplier(holdConfig(), fake, clock.now)
					first := failedWith(t, s, source+"q")

					// Past the negative TTL and inside the day, so only the day hold serves it.
					clock.advance(2 * time.Hour)
					second := failedWith(t, s, source+"q")

					if first.Held {
						t.Error("the failure the call itself made is marked Held, want it fresh")
					}
					if !second.Held {
						t.Error("the failure read back from the hold is not marked Held")
					}
					if second.Outcome != row.want {
						t.Errorf("the held failure's outcome = %v, want %v", second.Outcome, row.want)
					}
					if calls := fake.count(); calls != 1 {
						t.Errorf("upstream calls = %d, want 1: the held failure should make no new request", calls)
					}
				})
			})
		}
	})

	t.Run("a held success and a held failure are asked again across the day boundary and not before it", func(t *testing.T) {
		rows := []struct {
			name  string
			stage func(*fakeSource)
		}{
			{"a success", func(fake *fakeSource) {}},
			{"a failure", func(fake *fakeSource) { fake.answers(http.StatusNotFound, "") }},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				clock := newFakeClock()
				clock.advance(midday)
				fake := newFakeSource()
				row.stage(fake)
				s := newSupplier(holdConfig(), fake, clock.now)
				_, _ = fetched(s, source+"q")

				clock.advance(midday - time.Nanosecond)
				_, _ = fetched(s, source+"q")
				callsBeforeMidnight := fake.count()

				clock.advance(time.Nanosecond)
				_, _ = fetched(s, source+"q")
				callsAtMidnight := fake.count()

				if callsBeforeMidnight != 1 {
					t.Errorf("upstream calls one nanosecond before the day ended = %d, want 1", callsBeforeMidnight)
				}
				if callsAtMidnight != 2 {
					t.Errorf("upstream calls at the day's end = %d, want 2: the target should be asked again", callsAtMidnight)
				}
			})
		}
	})

	t.Run("a rate-limited refusal is not held and the target is asked again once the limit has room", func(t *testing.T) {
		clock := newFakeClock()
		clock.advance(midday)
		fake := newFakeSource()
		cfg := holdConfig()
		cfg.RequestsPerMinute, cfg.Burst = 60, 1
		s := newSupplier(cfg, fake, clock.now)
		succeeded(t, s, source+"first")
		refused := failedWith(t, s, source+"refused")

		clock.advance(2 * time.Second)
		_, err := fetched(s, source+"refused")

		if refused.Outcome != RateLimited {
			t.Fatalf("the request past the bucket: got %v, want rate-limited", refused.Outcome)
		}
		if refused.Held {
			t.Error("the refusal is marked Held, want a refusal never held")
		}
		if err != nil {
			t.Errorf("the refused target once a token is back returned %v, want the source's body", err)
		}
		if calls := fake.count(); calls != 2 {
			t.Errorf("upstream calls = %d, want 2: the refused target should be asked once the limit has room", calls)
		}
	})

	t.Run("a caller cut off by its own context stores no failure and the flight's real outcome is held", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			clock := newFakeClock()
			clock.advance(midday)
			fake := newFakeSource()
			fake.answers(http.StatusNotFound, "")
			release := fake.hold()
			s := newSupplier(holdConfig(), fake, clock.now)
			leaving, leave := context.WithCancel(context.Background())
			cutOff := make(chan error, 1)
			go func() {
				_, err := Get(leaving, s, source+"q", raw)
				cutOff <- err
			}()
			synctest.Wait()

			leave()
			cut := asError(t, <-cutOff)
			release()
			synctest.Wait()
			clock.advance(2 * time.Hour)
			later := failedWith(t, s, source+"q")

			if cut.Outcome != ShuttingDown {
				t.Errorf("the caller whose context ended: got %v, want shutting-down", cut.Outcome)
			}
			if cut.Held {
				t.Error("the cut-off caller's failure is marked Held, want it fresh")
			}
			if later.Outcome != UpstreamStatus {
				t.Errorf("a later call: got %v, want the flight's real outcome %v", later.Outcome, UpstreamStatus)
			}
			if !later.Held {
				t.Error("a later call's failure is not marked Held, want it read from the hold")
			}
			if calls := fake.count(); calls != 1 {
				t.Errorf("upstream calls = %d, want 1: a later call should find the held outcome", calls)
			}
		})
	})
}

// A failure is Held only where it was read back from the hold. Two paths the
// held-failure case above cannot reach: the cache read inside a flight, which
// finds what a finished flight stored, and callers joined to a flight that made
// its own call.
func TestAFailureIsMarkedHeldOnlyWhereItWasReadFromTheHold(t *testing.T) {
	t.Run("a flight's re-check hit is held", func(t *testing.T) {
		clock := newFakeClock()
		fake := newFakeSource()
		s := newSupplier(holdConfig(), fake, clock.now)
		s.results.Set(source+"q", answer{failure: &Error{Outcome: UpstreamStatus, Status: http.StatusNotFound}}, time.Hour)

		got := s.fly(source + "q")

		if !got.held {
			t.Error("the flight's re-check hit is not marked held, want it read from the hold")
		}
		if calls := fake.count(); calls != 0 {
			t.Errorf("the flight made %d upstream calls, want none", calls)
		}
	})

	t.Run("callers joined to a flight that made its own call are handed fresh failures", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			fake := newFakeSource()
			fake.answers(http.StatusNotFound, "")
			release := fake.hold()
			s := newSupplier(holdConfig(), fake, newFakeClock().now)
			failures := make([]error, 2)
			var finished sync.WaitGroup
			for i := range failures {
				finished.Go(func() { _, failures[i] = fetched(s, source+"q") })
			}
			synctest.Wait()

			release()
			finished.Wait()

			for i, err := range failures {
				if asError(t, err).Held {
					t.Errorf("joined caller %d's failure is marked Held, want it fresh: the flight made the call", i)
				}
			}
		})
	})
}
