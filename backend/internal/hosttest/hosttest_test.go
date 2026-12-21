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

	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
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
	if got := w.AskedOf("https://b."); len(got) != 1 || got[0] != "https://b.example/2" {
		t.Errorf("AskedOf(https://b.) = %v, want the one address beginning with it", got)
	}
}

type card struct{ Name string }

// routeAnswering is a Route whose handler checks it was posted {"n":7} at /api/x, asks its hosts
// once, and answers status and body.
func routeAnswering(t *testing.T, status int, body string) *Route[map[string]int, card] {
	return NewRoute[map[string]int, card](func(hosts http.RoundTripper) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var sent map[string]int
			_ = json.NewDecoder(r.Body).Decode(&sent)
			if r.URL.Path != "/api/x" || sent["n"] != 7 {
				t.Errorf("the route was asked %s with %v, want /api/x with n 7", r.URL.Path, sent)
			}
			_, _ = hosts.RoundTrip(httptest.NewRequest(http.MethodGet, "https://a.example/x", nil))
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}, "/api/x", func(c card) string { return c.Name })
}

func TestARouteIsAskedAsThePageAsksAndItsAnswerReadAsACardANoneOrAFailure(t *testing.T) {
	request := map[string]int{"n": 7}
	for _, row := range []struct {
		name    string
		status  int
		body    string
		outcome string
		card    bool
		refused bool
	}{
		{"a card", http.StatusOK, `{"Name":"c1"}`, "c1", true, false},
		{"a 200 carrying a field beyond the card's", http.StatusOK, `{"Name":"c1","Extra":1}`, "unreadable", false, false},
		{"no content", http.StatusNoContent, ``, "none", false, false},
		{"a failure", http.StatusBadGateway, `{"cause":"upstream-status"}`, "upstream-status", false, false},
		{"a refusal", http.StatusBadRequest, `{"cause":"invalid-parameters"}`, "invalid-parameters", false, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			route := routeAnswering(t, row.status, row.body)

			filled, got, asked := route.AfterKept(request, request)
			outcomes := route.Outcomes(request, request)

			if got.Status != row.status {
				t.Errorf("the status = %d, want %d", got.Status, row.status)
			}
			if got.Outcome != row.outcome {
				t.Errorf("the outcome = %q, want %q", got.Outcome, row.outcome)
			}
			if (got.Card != nil) != row.card {
				t.Errorf("the card = %v, want a card %t", got.Card, row.card)
			}
			if filled != row.card {
				t.Errorf("AfterKept found the kept place filled %t, want %t", filled, row.card)
			}
			if got.Refused() != row.refused {
				t.Errorf("Refused = %t, want %t", got.Refused(), row.refused)
			}
			if !strings.Contains(got.Recorder.Body.String(), row.body) {
				t.Errorf("the recorder holds %q, want the answer as written", got.Recorder.Body)
			}
			if asked != 1 {
				t.Errorf("AfterKept counted %d host requests over the second ask, want its 1 and none of the first's", asked)
			}
			if want := []string{row.outcome, row.outcome}; !slices.Equal(outcomes, want) {
				t.Errorf("Outcomes = %v, want %v, one per request", outcomes, want)
			}
		})
	}
}

func TestPhotoOfNamesTheServedPhotoABodyIsAndNoneForAnyOther(t *testing.T) {
	w := New()
	for _, address := range []string{"https://a.example/1", "https://a.example/2", "https://a.example/1"} {
		w.ServePhoto(address)
	}

	for body, want := range map[string]string{
		string(w.Staged("https://a.example/1")):                                   "https://a.example/1",
		string(w.Staged("https://a.example/2")):                                   "https://a.example/2",
		string(phototest.Encode(phototest.Ramp(29, 29, 255), 75)):                 "",
		string(phototest.Encode(phototest.Ramp(30, 30, 255), phototest.Lossless)): "",
	} {
		if got := w.PhotoOf([]byte(body)); got != want {
			t.Errorf("PhotoOf a %d-byte body = %q, want %q: each served photo, the one served twice too, by its own side, and no JPEG of another side or PNG", len(body), got, want)
		}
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
