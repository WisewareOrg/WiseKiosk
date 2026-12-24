package moodboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/errtest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// card is the payload the board holds in these tests.
type card struct{ Title string }

// board is a Board under test, its fills reduced to the one photo /a.jpg and a card titled by the fill's call.
type board struct {
	*Board[card]
	fills int
}

func newBoard(places int) *board { return &board{Board: New[card](places)} }

// record runs a fill of place at w × h that records /a.jpg with err and holds no card.
func (b *board) record(place, w, h int, err error) {
	errtest.Ignore(b.Serve(context.Background(), place, w, h, func(_ context.Context, f Fill) (*card, error) {
		f.Record("/a.jpg", err)
		return nil, nil
	}))
}

// done is whether a fill of place at w × h finds /a.jpg answered.
func (b *board) done(place, w, h int) (done bool) {
	errtest.Ignore(b.Serve(context.Background(), place, w, h, func(_ context.Context, f Fill) (*card, error) {
		done = f.Done("/a.jpg")
		return nil, nil
	}))
	return done
}

// served is the card place is answered with at w × h, a fill holding a card numbered by the fills run.
func (b *board) served(place, w, h int) card {
	got := errtest.Must(b.Serve(context.Background(), place, w, h, func(context.Context, Fill) (*card, error) {
		b.fills++
		return &card{Title: strconv.Itoa(b.fills)}, nil
	}))
	return *got
}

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
			b := newBoard(2)
			b.record(0, 10, 10, row.err)

			done := b.done(1, 10, 10)

			if done != row.wantDone {
				t.Errorf("Done = %t in a later fill, want %t", done, row.wantDone)
			}
		})
	}
}

func TestDoneIsTrueForItsBoxUntilTheHoldAndFalseForAnotherBox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBoard(1)
		b.record(0, 10, 10, nil)

		sameBox, otherBox := b.done(0, 10, 10), b.done(0, 10, 11)
		time.Sleep(24*time.Hour - time.Second)
		shortOfTheHold := b.done(0, 10, 10)
		time.Sleep(time.Second)
		atTheHold := b.done(0, 10, 10)

		if !sameBox {
			t.Error("Done = false at once at the recorded box, want true")
		}
		if !shortOfTheHold {
			t.Error("Done = false 1 s short of 24 hours at the recorded box, want true")
		}
		if otherBox {
			t.Error("Done = true at another box, want false: the record is per box")
		}
		if atTheHold {
			t.Error("Done = true at 24 hours, want false")
		}
	})
}

func TestAHeldCardIsServedForItsBoxUntilTheHoldAndFilledAfreshAtAnotherBoxOrAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBoard(1)
		filled := b.served(0, 10, 10)

		again := b.served(0, 10, 10)
		otherBox := b.served(0, 10, 11)
		time.Sleep(24*time.Hour - time.Second)
		shortOfTheHold := b.served(0, 10, 11)
		time.Sleep(time.Second)
		atTheHold := b.served(0, 10, 11)

		if again != filled {
			t.Errorf("the place was answered %v then %v at its box, want the held card again", filled, again)
		}
		if shortOfTheHold != otherBox {
			t.Errorf("1 s short of 24 hours the place was answered %v, want the card held at its box, %v", shortOfTheHold, otherBox)
		}
		if otherBox == filled {
			t.Errorf("another box was answered %v, want a card filled afresh", otherBox)
		}
		if atTheHold == shortOfTheHold {
			t.Errorf("at 24 hours the place was answered %v, want a card filled afresh", atTheHold)
		}
	})
}

func TestAnAmendedCardKeepsTheHeldMomentAndANilOrFailedAmendLeavesThePlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBoard(1)
		held := b.served(0, 10, 10)
		amend := func(amended *card, err error) {
			errtest.Ignore(b.Amend(context.Background(), 0, 10, 10, func(context.Context, Fill, *card) (*card, error) { return amended, err }))
		}

		time.Sleep(12 * time.Hour)
		amend(nil, nil)
		amend(&card{Title: "failed"}, errors.New("the source failed"))
		afterNilAndFailed := b.served(0, 10, 10)
		amend(&card{Title: "amended"}, nil)
		time.Sleep(12*time.Hour - time.Second)
		shortOfTheFirstHold := b.served(0, 10, 10)
		time.Sleep(time.Second)
		atTheFirstHold := b.served(0, 10, 10)

		if afterNilAndFailed != held {
			t.Errorf("after a nil and a failed amend the place was answered %v, want the held card %v", afterNilAndFailed, held)
		}
		if shortOfTheFirstHold.Title != "amended" {
			t.Errorf("1 s short of 24 hours from the first hold the place was answered %v, want the amended card", shortOfTheFirstHold)
		}
		if atTheFirstHold.Title == "amended" {
			t.Error("at 24 hours from the first hold the place was answered the amended card, want one filled afresh: an amend keeps the held moment")
		}
	})
}

func TestASecondServeWaitsWhileAFillRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBoard(2)
		release, firstIn, secondIn := make(chan struct{}), false, false
		go func() {
			errtest.Ignore(b.Serve(context.Background(), 0, 10, 10, func(context.Context, Fill) (*card, error) {
				firstIn = true
				<-release
				return nil, nil
			}))
		}()
		synctest.Wait()

		go func() {
			errtest.Ignore(b.Serve(context.Background(), 1, 10, 10, func(context.Context, Fill) (*card, error) {
				secondIn = true
				return nil, nil
			}))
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
		b := newBoard(1)
		ctx, cancel := context.WithCancel(context.Background())
		var seen error
		errtest.Ignore(b.Serve(ctx, 0, 10, 10, func(ctx context.Context, _ Fill) (*card, error) {
			cancel()
			time.Sleep(time.Second)
			seen = ctx.Err()
			return &card{Title: "held"}, nil
		}))

		held := b.served(0, 10, 10)

		if seen != nil {
			t.Errorf("the fill's context err = %v after the request was cancelled, want none", seen)
		}
		if held.Title != "held" {
			t.Errorf("the next Serve = %v, want the held card", held)
		}
		if b.fills != 0 {
			t.Errorf("fill ran %d more times, want none: the next Serve is answered from the held card", b.fills)
		}
	})
}

func TestWriteAnswersNoContentForNoCardAndTheCardAsJSONOtherwise(t *testing.T) {
	none := httptest.NewRecorder()
	Write[card](none, nil)
	held := httptest.NewRecorder()
	Write(held, &card{Title: "held"})

	if none.Code != http.StatusNoContent {
		t.Errorf("no card: status = %d, want %d", none.Code, http.StatusNoContent)
	}
	if held.Code != http.StatusOK || held.Header().Get("Content-Type") != "application/json" || !strings.Contains(held.Body.String(), `"Title":"held"`) {
		t.Errorf("a card: status = %d, type = %q, body = %q, want its JSON", held.Code, held.Header().Get("Content-Type"), held.Body)
	}
}

// refusingWriter is a response writer whose body write fails.
type refusingWriter struct{ header http.Header }

func (w refusingWriter) Header() http.Header { return w.header }
func (refusingWriter) WriteHeader(int)       {}
func (refusingWriter) Write([]byte) (int, error) {
	return 0, errors.New("refusingWriter: the client is gone")
}

func TestACardTheClientWillNotTakeIsLoggedAndWritesNothingElse(t *testing.T) {
	logged := canarytest.CaptureLog(t)

	Write(refusingWriter{header: http.Header{}}, &card{Title: "held"})

	if !strings.Contains(logged.String(), "writing the card") {
		t.Errorf("log = %q, want the failed write", logged)
	}
}
