package moodboard

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// card is the payload the board holds in these tests.
type card struct{ Title string }

func TestRecordNotesABodyOrARefusalAndNothingElse(t *testing.T) {
	for _, row := range []struct {
		name     string
		err      error
		wantDone bool
	}{
		{"no error", nil, true},
		{"malformed", &upstream.Error{Outcome: upstream.Malformed}, true},
		{"oversize", &upstream.Error{Outcome: upstream.Oversize}, true},
		{"timeout", &upstream.Error{Outcome: upstream.Timeout}, false},
		{"unreachable", &upstream.Error{Outcome: upstream.Unreachable}, false},
		{"upstream status", &upstream.Error{Outcome: upstream.UpstreamStatus, Status: http.StatusInternalServerError}, false},
		{"rate limited", &upstream.Error{Outcome: upstream.RateLimited}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				board := New[card](2)
				_, _ = board.Serve(context.Background(), 0, 10, 10, func(_ context.Context, f Fill) (*card, error) {
					f.Record("/a.jpg", row.err)
					return nil, nil
				})
				var done bool
				_, _ = board.Serve(context.Background(), 1, 10, 10, func(_ context.Context, f Fill) (*card, error) {
					done = f.Done("/a.jpg")
					return nil, nil
				})
				if done != row.wantDone {
					t.Errorf("Done = %t in a later fill, want %t", done, row.wantDone)
				}
			})
		})
	}
}

func TestDoneIsTrueForItsBoxUntilTheHoldAndFalseForAnotherBox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board := New[card](1)
		_, _ = board.Serve(context.Background(), 0, 10, 10, func(_ context.Context, f Fill) (*card, error) {
			f.Record("/a.jpg", nil)
			return nil, nil
		})
		var sameBox, otherBox, shortOfTheHold, atTheHold bool
		asks := func(width, height int, done *bool) {
			_, _ = board.Serve(context.Background(), 0, width, height, func(_ context.Context, f Fill) (*card, error) {
				*done = f.Done("/a.jpg")
				return nil, nil
			})
		}

		asks(10, 10, &sameBox)
		asks(10, 11, &otherBox)
		time.Sleep(24*time.Hour - time.Second)
		asks(10, 10, &shortOfTheHold)
		time.Sleep(time.Second)
		asks(10, 10, &atTheHold)

		if !sameBox || !shortOfTheHold {
			t.Errorf("Done = %t at once and %t 1 s short of 24 hours at the recorded box, want true for both", sameBox, shortOfTheHold)
		}
		if otherBox {
			t.Error("Done = true at another box, want false: the record is per box")
		}
		if atTheHold {
			t.Error("Done = true at 24 hours, want false")
		}
	})
}

func TestASecondServeWaitsWhileAFillRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board := New[card](2)
		release, firstIn, secondIn := make(chan struct{}), false, false
		go func() {
			_, _ = board.Serve(context.Background(), 0, 10, 10, func(context.Context, Fill) (*card, error) {
				firstIn = true
				<-release
				return nil, nil
			})
		}()
		synctest.Wait()
		go func() {
			_, _ = board.Serve(context.Background(), 1, 10, 10, func(context.Context, Fill) (*card, error) {
				secondIn = true
				return nil, nil
			})
		}()

		synctest.Wait()
		secondInWhileFirstFills := secondIn
		close(release)
		synctest.Wait()

		if !firstIn {
			t.Fatal("the first Serve never reached its fill")
		}
		if secondInWhileFirstFills {
			t.Error("the second Serve reached its fill while the first was in its own, want it to wait for the first to return")
		}
		if !secondIn {
			t.Error("the second Serve never reached its fill after the first returned")
		}
	})
}

func TestAFillFinishesAndIsHeldAfterItsRequestIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board := New[card](1)
		ctx, cancel := context.WithCancel(context.Background())
		var seen error
		calls := 0
		fill := func(ctx context.Context, _ Fill) (*card, error) {
			calls++
			cancel()
			time.Sleep(time.Second)
			seen = ctx.Err()
			return &card{Title: "held"}, nil
		}

		_, _ = board.Serve(ctx, 0, 10, 10, fill)
		held, _ := board.Serve(context.Background(), 0, 10, 10, fill)

		if seen != nil {
			t.Errorf("the fill's context err = %v after the request was cancelled, want none", seen)
		}
		if held == nil || held.Title != "held" {
			t.Errorf("the next Serve = %v, want the held card", held)
		}
		if calls != 1 {
			t.Errorf("fill ran %d times, want once: the next Serve is answered from the held card", calls)
		}
	})
}
