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

// recordThenAskAgain records path with err in one fill and returns what Done reports for it in the next, at the same box.
func recordThenAskAgain(t *testing.T, err error) (doneAfter bool) {
	t.Helper()
	board := New[card](2)
	_, _ = board.Serve(context.Background(), 0, 10, 10, func(_ context.Context, f Fill) (*card, error) {
		f.Record("/a.jpg", err)
		return nil, nil
	})
	_, _ = board.Serve(context.Background(), 1, 10, 10, func(_ context.Context, f Fill) (*card, error) {
		doneAfter = f.Done("/a.jpg")
		return nil, nil
	})
	return doneAfter
}

func TestRecordNotesAPhotoAnsweredForABodyOrARefusal(t *testing.T) {
	for _, row := range []struct {
		name     string
		err      error
		wantDone bool
	}{
		{"a malformed answer is recorded", &upstream.Error{Outcome: upstream.Malformed}, true},
		{"an oversize answer is recorded", &upstream.Error{Outcome: upstream.Oversize}, true},
		{"no error is recorded", nil, true},
		{"an unreachable host is not recorded", &upstream.Error{Outcome: upstream.Unreachable}, false},
		{"an upstream status is not recorded", &upstream.Error{Outcome: upstream.UpstreamStatus, Status: http.StatusInternalServerError}, false},
		{"an error of another kind is not recorded", errors.New("not an upstream error"), false},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if got := recordThenAskAgain(t, row.err); got != row.wantDone {
					t.Errorf("Done = %t in a later fill, want %t", got, row.wantDone)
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

// amendFrom fills place 0 at 10x20 with title, so the Amend tests start from a held card.
func amendFrom(t *testing.T, board *Board[card], title string) {
	t.Helper()
	if _, err := board.Amend(context.Background(), 0, 10, 20, func(context.Context, Fill, *card) (*card, error) { return &card{Title: title}, nil }); err != nil {
		t.Fatalf("filling the place returned %v", err)
	}
}

// heldAt is the card Amend hands fill for place at the box, nil where none is held; fill returns none.
func heldAt(board *Board[card], place, width, height int) (handed *card) {
	_, _ = board.Amend(context.Background(), place, width, height, func(_ context.Context, _ Fill, held *card) (*card, error) {
		handed = held
		return nil, nil
	})
	return handed
}

func TestAmendHandsFillTheHeldCardOnlyForTheSamePlaceAndBoxWithinTheHold(t *testing.T) {
	for _, row := range []struct {
		name                 string
		place, width, height int
		after                time.Duration
		want                 string // the held card's title, or "" for none
	}{
		{"the same place and box within the hold", 0, 10, 20, 24*time.Hour - time.Second, "held"},
		{"an empty place", 1, 10, 20, 0, ""},
		{"another width", 0, 11, 20, 0, ""},
		{"another height", 0, 10, 21, 0, ""},
		{"the hold reached", 0, 10, 20, 24 * time.Hour, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				board := New[card](2)
				amendFrom(t, board, "held")
				time.Sleep(row.after)

				got := heldAt(board, row.place, row.width, row.height)

				if (got == nil) != (row.want == "") || (got != nil && got.Title != row.want) {
					t.Errorf("fill was handed %v at %s, want the card titled %q (none if empty)", got, row.name, row.want)
				}
			})
		})
	}
}

func TestACardAmendReturnsForAHeldOneReplacesItAndKeepsTheHeldMoment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board := New[card](2)
		amendFrom(t, board, "first")
		time.Sleep(23 * time.Hour)
		amended, err := board.Amend(context.Background(), 0, 10, 20, func(context.Context, Fill, *card) (*card, error) { return &card{Title: "amended"}, nil })
		time.Sleep(30 * time.Minute)
		beforeTheHold := heldAt(board, 0, 10, 20)
		time.Sleep(30 * time.Minute)

		atTheHold := heldAt(board, 0, 10, 20)

		if err != nil || amended == nil || amended.Title != "amended" {
			t.Fatalf("Amend = %v, %v, want the card fill returned", amended, err)
		}
		if beforeTheHold == nil || beforeTheHold.Title != "amended" {
			t.Errorf("fill was handed %v 30 minutes after the amend, want the amended card", beforeTheHold)
		}
		if atTheHold != nil {
			t.Errorf("fill was handed %v 24 hours after the first fill, want none: the amended card keeps the first fill's moment", atTheHold)
		}
	})
}

func TestACardAmendReturnsNoneOrAnErrorForLeavesTheHeldCardAsItWas(t *testing.T) {
	for _, row := range []struct {
		name string
		err  error
	}{
		{"none", nil},
		{"an error", errors.New("fill failed")},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				board := New[card](2)
				amendFrom(t, board, "held")
				_, err := board.Amend(context.Background(), 0, 10, 20, func(context.Context, Fill, *card) (*card, error) { return nil, row.err })

				handed := heldAt(board, 0, 10, 20)

				if !errors.Is(err, row.err) {
					t.Errorf("Amend's error = %v, want %v as fill returned it", err, row.err)
				}
				if handed == nil || handed.Title != "held" {
					t.Errorf("the next Amend was handed %v, want the held card after fill returned %s", handed, row.name)
				}
			})
		})
	}
}
