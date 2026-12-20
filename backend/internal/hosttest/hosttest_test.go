package hosttest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func request(t *testing.T, address string, header http.Header) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, address, nil)
	r.Header = header
	return r
}

func TestSeenIsEveryRequestInOrderWithItsURLAndAClonedHeader(t *testing.T) {
	w := New()
	header := http.Header{"X-Api-Key": {"one"}}
	_, _ = w.RoundTrip(request(t, "https://a.example/1", header))
	_, _ = w.RoundTrip(request(t, "https://b.example/2", http.Header{"X-Api-Key": {"two"}}))

	header.Set("X-Api-Key", "changed after the request")
	seen := w.Seen()
	seen[0].Header.Set("X-Api-Key", "changed through Seen")
	again := w.Seen()

	if len(again) != 2 || again[0].URL != "https://a.example/1" || again[1].URL != "https://b.example/2" {
		t.Fatalf("Seen = %v, want the two requests in order", again)
	}
	if got := again[0].Header.Get("X-Api-Key"); got != "one" {
		t.Errorf("the first request's header reads %q, want %q: a header was shared, not cloned", got, "one")
	}
	if got := again[1].Header.Get("X-Api-Key"); got != "two" {
		t.Errorf("the second request's header reads %q, want %q", got, "two")
	}
}

type card struct{ Name string }

func TestAskReadsARoutesAnswerAsACardANoneOrAFailure(t *testing.T) {
	name := func(c card) string { return c.Name }
	for _, row := range []struct {
		name    string
		status  int
		body    string
		outcome string
		card    bool
	}{
		{"a card", http.StatusOK, `{"Name":"c1"}`, "c1", true},
		{"a 200 carrying a field beyond the card's", http.StatusOK, `{"Name":"c1","Extra":1}`, "unreadable", false},
		{"no content", http.StatusNoContent, ``, "none", false},
		{"a failure", http.StatusBadGateway, `{"cause":"upstream-status"}`, "upstream-status", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			route := func(w http.ResponseWriter, r *http.Request) {
				var sent map[string]int
				_ = json.NewDecoder(r.Body).Decode(&sent)
				if r.URL.Path != "/api/x" || sent["n"] != 7 {
					t.Errorf("the route was asked %s with %v, want /api/x with n 7", r.URL.Path, sent)
				}
				w.WriteHeader(row.status)
				_, _ = w.Write([]byte(row.body))
			}

			got := Ask(route, "/api/x", name, map[string]int{"n": 7})

			if got.Status != row.status || got.Outcome != row.outcome || (got.Card != nil) != row.card {
				t.Errorf("Ask = status %d, outcome %q, card %v, want %d, %q, card %t", got.Status, got.Outcome, got.Card, row.status, row.outcome, row.card)
			}
			if !strings.Contains(got.Recorder.Body.String(), row.body) {
				t.Errorf("the recorder holds %q, want the answer as written", got.Recorder.Body)
			}
		})
	}
}

func TestPositionsBuildsOneRequestForEachPositionFromOne(t *testing.T) {
	got := Positions(3, func(position int) int { return position * 10 })

	if want := []int{10, 20, 30}; !slices.Equal(got, want) {
		t.Errorf("Positions = %v, want %v", got, want)
	}
}

func TestAHangingAnswerEndsWithTheRequestsDeadlineAndNotBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := New()
		w.Serve("https://a.example/slow", Served{Hang: true})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		r := request(t, "https://a.example/slow", http.Header{}).WithContext(ctx)

		start := time.Now()
		response, err := w.RoundTrip(r)

		if response != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("RoundTrip = %v, %v, want no response and the deadline's error", response, err)
		}
		if waited := time.Since(start); waited != 15*time.Second {
			t.Errorf("the exchange ended after %v, want the 15s the request's deadline allowed", waited)
		}
		if got := w.Asked("https://a.example/slow"); got != 1 {
			t.Errorf("the address was asked %d times, want 1", got)
		}
	})
}

func TestADelayedAnswerArrivesAfterTheDelayWithinTheDeadlineAndFailsPastIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := New()
		w.Serve("https://a.example/late", Served{Body: []byte("late"), Delay: 40 * time.Second})
		for _, row := range []struct {
			deadline time.Duration
			answered bool
			waited   time.Duration
		}{{60 * time.Second, true, 40 * time.Second}, {15 * time.Second, false, 15 * time.Second}} {
			ctx, cancel := context.WithTimeout(context.Background(), row.deadline)
			start := time.Now()
			response, err := w.RoundTrip(request(t, "https://a.example/late", http.Header{}).WithContext(ctx))
			cancel()

			if (response != nil) != row.answered || (err == nil) != row.answered {
				t.Errorf("deadline %v: RoundTrip = %v, %v, want answered = %t", row.deadline, response, err, row.answered)
			}
			if waited := time.Since(start); waited != row.waited {
				t.Errorf("deadline %v: the exchange ended after %v, want %v", row.deadline, waited, row.waited)
			}
		}
	})
}
