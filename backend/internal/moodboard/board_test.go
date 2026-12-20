package moodboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// card is the payload the board holds in these tests.
type card struct{ Title string }

// filling counts the fills it is handed and answers each with the card it names, or none where title is "".
type filling struct {
	calls int
	title string
}

func (f *filling) fill(_ context.Context, _ Fill) (*card, error) {
	f.calls++
	if f.title == "" {
		return nil, nil
	}
	return &card{Title: f.title}, nil
}

func TestASecondConcurrentServeReachesFillOnlyAfterTheFirstReturns(t *testing.T) {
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

func TestACardFillReturnsNoneOrAnErrorForIsNotHeldAndThePlaceIsFilledAgainOnTheNextServe(t *testing.T) {
	failed := errors.New("the fill failed")
	for _, row := range []struct {
		name string
		fill func(context.Context, Fill) (*card, error)
		err  error
	}{
		{"no card", func(context.Context, Fill) (*card, error) { return nil, nil }, nil},
		{"an error", func(context.Context, Fill) (*card, error) { return nil, failed }, failed},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				board, calls := New[card](1), 0
				fill := func(ctx context.Context, f Fill) (*card, error) {
					calls++
					return row.fill(ctx, f)
				}

				first, firstErr := board.Serve(context.Background(), 0, 10, 10, fill)
				second, secondErr := board.Serve(context.Background(), 0, 10, 10, fill)

				if first != nil || second != nil {
					t.Errorf("Serve = %v then %v, want no card each time", first, second)
				}
				if !errors.Is(firstErr, row.err) || !errors.Is(secondErr, row.err) {
					t.Errorf("Serve errors = %v then %v, want %v each time", firstErr, secondErr, row.err)
				}
				if calls != 2 {
					t.Errorf("fill ran %d times over two Serves, want 2: nothing was held", calls)
				}
			})
		})
	}
}

func TestAFillRunsUnderAContextTheRequestsCancellationDoesNotReachAndItsCardIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board, filler := heldBoard()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var seen error
		fill := func(ctx context.Context, f Fill) (*card, error) {
			seen = ctx.Err()
			return filler.fill(ctx, f)
		}

		_, _ = board.Serve(ctx, 0, 10, 10, fill)
		held, _ := board.Serve(context.Background(), 0, 10, 10, filler.fill)

		if seen != nil {
			t.Errorf("the fill's context err = %v under a cancelled request, want none", seen)
		}
		if held == nil || held.Title != "held" {
			t.Errorf("the next Serve = %v, want the held card", held)
		}
		if filler.calls != 1 {
			t.Errorf("fill ran %d times, want once: the next Serve is answered from the held card", filler.calls)
		}
	})
}

func TestWriteAnswers204ForNoCardAndJSON200ForACard(t *testing.T) {
	none := httptest.NewRecorder()
	Write[card](none, nil)
	held := httptest.NewRecorder()
	Write(held, &card{Title: "held"})

	if none.Code != http.StatusNoContent || none.Body.Len() != 0 {
		t.Errorf("no card answered %d with %q, want 204 and no body", none.Code, none.Body)
	}
	if held.Code != http.StatusOK || held.Header().Get("Content-Type") != "application/json" {
		t.Errorf("a card answered %d as %q, want 200 as application/json", held.Code, held.Header().Get("Content-Type"))
	}
	if strings.TrimSpace(held.Body.String()) != `{"Title":"held"}` {
		t.Errorf("a card's body = %q, want its JSON", held.Body)
	}
}

func TestAHeldCardIsServedForItsBoxWithinTheHoldWithoutFillingAndAsACopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board, filler := heldBoard()
		first, _ := board.Serve(context.Background(), 0, 10, 20, filler.fill)
		first.Title = "changed by the caller"
		time.Sleep(24*time.Hour - time.Second)
		second, err := board.Serve(context.Background(), 0, 10, 20, filler.fill)
		second.Title = "changed by the caller again"

		third, _ := board.Serve(context.Background(), 0, 10, 20, filler.fill)

		if err != nil || third == nil || third.Title != "held" {
			t.Fatalf("Serve = %v, %v, want the held card %q whatever a caller did to the copies", third, err, "held")
		}
		if filler.calls != 1 {
			t.Errorf("fill ran %d times, want once: the held card is served within the hold", filler.calls)
		}
	})
}

// heldBoard is a board of two places and a filler whose card is titled "held".
func heldBoard() (*Board[card], *filling) { return New[card](2), &filling{title: "held"} }

// A place is part of the box here: another place at the same box is filled on its own.
func TestAHeldCardIsFilledAgainWhenTheBoxChanges(t *testing.T) {
	for _, row := range []struct {
		name                 string
		place, width, height int
	}{
		{"the width changes", 0, 11, 20},
		{"the height changes", 0, 10, 21},
		{"the place changes", 1, 10, 20},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				board, filler := heldBoard()
				_, _ = board.Serve(context.Background(), 0, 10, 20, filler.fill)

				_, _ = board.Serve(context.Background(), row.place, row.width, row.height, filler.fill)

				if filler.calls != 2 {
					t.Errorf("fill ran %d times over %s, want 2", filler.calls, row.name)
				}
			})
		})
	}
}

func TestAHeldCardIsFilledAgainAtTheHoldAndNotOneSecondBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board, filler := heldBoard()
		_, _ = board.Serve(context.Background(), 0, 10, 20, filler.fill)

		time.Sleep(24*time.Hour - time.Second)
		_, _ = board.Serve(context.Background(), 0, 10, 20, filler.fill)
		shortOfTheHold := filler.calls
		time.Sleep(time.Second)
		_, _ = board.Serve(context.Background(), 0, 10, 20, filler.fill)

		if shortOfTheHold != 1 {
			t.Errorf("fill ran %d times 1 s short of 24 hours, want once", shortOfTheHold)
		}
		if filler.calls != 2 {
			t.Errorf("fill ran %d times at 24 hours, want 2", filler.calls)
		}
	})
}

// recorded is what Record reported in one fill and what Done reported for the same path in a later one.
type recorded struct{ refused, doneAfter bool }

// recordThenAskAgain records path with err in one fill and asks Done for it in the next, at the same box.
func recordThenAskAgain(t *testing.T, err error) recorded {
	t.Helper()
	var got recorded
	board := New[card](2)
	_, _ = board.Serve(context.Background(), 0, 10, 10, func(_ context.Context, f Fill) (*card, error) {
		got.refused = f.Record("/a.jpg", err)
		return nil, nil
	})
	_, _ = board.Serve(context.Background(), 1, 10, 10, func(_ context.Context, f Fill) (*card, error) {
		got.doneAfter = f.Done("/a.jpg")
		return nil, nil
	})
	return got
}

func TestRecordNotesAPhotoAnsweredForABodyOrARefusalAndReportsOnlyARefusal(t *testing.T) {
	for _, row := range []struct {
		name                  string
		err                   error
		wantRefused, wantDone bool
	}{
		{"a malformed answer is recorded and refused", &upstream.Error{Outcome: upstream.Malformed}, true, true},
		{"an oversize answer is recorded and refused", &upstream.Error{Outcome: upstream.Oversize}, true, true},
		{"no error is recorded and not refused", nil, false, true},
		{"an unreachable host is not recorded and not refused", &upstream.Error{Outcome: upstream.Unreachable}, false, false},
		{"an upstream status is not recorded and not refused", &upstream.Error{Outcome: upstream.UpstreamStatus, Status: http.StatusInternalServerError}, false, false},
		{"an error of another kind is not recorded and not refused", errors.New("not an upstream error"), false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := recordThenAskAgain(t, row.err)

				if got.refused != row.wantRefused {
					t.Errorf("Record reported refused = %t, want %t", got.refused, row.wantRefused)
				}
				if got.doneAfter != row.wantDone {
					t.Errorf("Done = %t in a later fill, want %t", got.doneAfter, row.wantDone)
				}
			})
		})
	}
}

func TestDoneIsTrueForAPathRecordedAtThisBoxWithinTheHoldAndFalseForAnotherBoxAndAtTheHold(t *testing.T) {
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

// amending counts the fills it is handed, records the held card each was handed (nil where none),
// and answers each with the card it names.
type amending struct {
	calls int
	held  []*card
	title string
}

func (a *amending) fill(_ context.Context, _ Fill, held *card) (*card, error) {
	a.calls++
	if held == nil {
		a.held = append(a.held, nil)
	} else {
		copied := *held
		a.held = append(a.held, &copied)
	}
	return &card{Title: a.title}, nil
}

func TestAmendHandsFillTheHeldCardOnlyForItsBoxWithinTheHold(t *testing.T) {
	for _, row := range []struct {
		name                 string
		place, width, height int
		after                time.Duration
		wantHeld             bool
	}{
		{"the same box at once", 0, 10, 20, 0, true},
		{"the same box 1 s short of the hold", 0, 10, 20, 24*time.Hour - time.Second, true},
		{"the same box at the hold", 0, 10, 20, 24 * time.Hour, false},
		{"the width changed", 0, 11, 20, 0, false},
		{"the height changed", 0, 10, 21, 0, false},
		{"another place", 1, 10, 20, 0, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				board, filler := New[card](2), &amending{title: "first"}
				_, _ = board.Amend(context.Background(), 0, 10, 20, filler.fill)
				time.Sleep(row.after)

				_, _ = board.Amend(context.Background(), row.place, row.width, row.height, filler.fill)

				if filler.held[0] != nil {
					t.Errorf("the first fill was handed %v on an empty place, want none", filler.held[0])
				}
				got := filler.held[1]
				if row.wantHeld && (got == nil || got.Title != "first") {
					t.Errorf("the second fill was handed %v, want the held card %q", got, "first")
				}
				if !row.wantHeld && got != nil {
					t.Errorf("the second fill was handed %v, want none", got)
				}
			})
		})
	}
}

func TestACardAmendReturnsForAHeldCardKeepsTheHeldMomentAndAnyOtherCardIsHeldFromNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board, filler := New[card](1), &amending{title: "first"}
		_, _ = board.Amend(context.Background(), 0, 10, 20, filler.fill)
		time.Sleep(12 * time.Hour)
		filler.title = "amended"
		amended, _ := board.Amend(context.Background(), 0, 10, 20, filler.fill)
		time.Sleep(12*time.Hour - time.Second)
		before, _ := board.Serve(context.Background(), 0, 10, 20, func(context.Context, Fill) (*card, error) { return &card{Title: "refilled"}, nil })
		time.Sleep(time.Second)
		filler.title = "second"
		_, _ = board.Amend(context.Background(), 0, 10, 20, filler.fill)
		time.Sleep(24*time.Hour - time.Second)
		after, _ := board.Serve(context.Background(), 0, 10, 20, func(context.Context, Fill) (*card, error) { return &card{Title: "refilled"}, nil })

		if amended == nil || amended.Title != "amended" {
			t.Errorf("Amend = %v, want the card fill returned", amended)
		}
		if before == nil || before.Title != "amended" {
			t.Errorf("Serve 1 s short of the hold from the first fill = %v, want the amended card", before)
		}
		if got := filler.held[2]; got != nil {
			t.Errorf("the amend at the hold from the first fill was handed %v, want none: the amended card kept the first moment", got)
		}
		if after == nil || after.Title != "second" {
			t.Errorf("Serve 1 s short of the hold from the card held at the hold = %v, want that card %q", after, "second")
		}
	})
}

func TestAnAmendWhoseFillReturnsNoneOrAnErrorLeavesTheHeldCardAsItWasWhateverFillDidToIt(t *testing.T) {
	failed := errors.New("the fill failed")
	for _, row := range []struct {
		name string
		fill func(context.Context, Fill, *card) (*card, error)
		err  error
	}{
		{"no card", func(_ context.Context, _ Fill, held *card) (*card, error) { held.Title = "changed"; return nil, nil }, nil},
		{"an error", func(_ context.Context, _ Fill, held *card) (*card, error) { held.Title = "changed"; return nil, failed }, failed},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				board, filler := New[card](1), &amending{title: "first"}
				_, _ = board.Amend(context.Background(), 0, 10, 20, filler.fill)

				_, err := board.Amend(context.Background(), 0, 10, 20, row.fill)
				_, _ = board.Amend(context.Background(), 0, 10, 20, filler.fill)

				if !errors.Is(err, row.err) {
					t.Errorf("Amend error = %v, want %v", err, row.err)
				}
				if got := filler.held[1]; got == nil || got.Title != "first" {
					t.Errorf("the next fill was handed %v, want the card held as it was, %q", got, "first")
				}
			})
		})
	}
}

func TestAnAmendRunsUnderAContextTheRequestsCancellationDoesNotReachAndAfterTheSweepOfAnswersPastTheHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board := New[card](1)
		_, _ = board.Amend(context.Background(), 0, 10, 10, func(_ context.Context, f Fill, _ *card) (*card, error) {
			f.Record("/a.jpg", nil)
			return nil, nil
		})
		time.Sleep(24 * time.Hour)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var seen error
		var done bool

		_, _ = board.Amend(ctx, 0, 10, 10, func(ctx context.Context, f Fill, _ *card) (*card, error) {
			seen, done = ctx.Err(), f.Done("/a.jpg")
			return nil, nil
		})

		if seen != nil {
			t.Errorf("the fill's context err = %v under a cancelled request, want none", seen)
		}
		if done {
			t.Error("Done = true for a photo recorded 24 hours before, want false: the sweep ran")
		}
	})
}

func TestASecondConcurrentAmendReachesFillOnlyAfterAServeReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board := New[card](2)
		release, amendIn := make(chan struct{}), false
		go func() {
			_, _ = board.Serve(context.Background(), 0, 10, 10, func(context.Context, Fill) (*card, error) {
				<-release
				return nil, nil
			})
		}()
		synctest.Wait()
		go func() {
			_, _ = board.Amend(context.Background(), 1, 10, 10, func(context.Context, Fill, *card) (*card, error) {
				amendIn = true
				return nil, nil
			})
		}()

		synctest.Wait()
		whileServing := amendIn
		close(release)
		synctest.Wait()

		if whileServing {
			t.Error("the Amend reached its fill while a Serve was in its own, want it to wait")
		}
		if !amendIn {
			t.Error("the Amend never reached its fill after the Serve returned")
		}
	})
}
