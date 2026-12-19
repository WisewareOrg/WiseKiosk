package hosttest

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
)

func request(t *testing.T, address string, header http.Header) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, address, nil)
	r.Header = header
	return r
}

func TestTheFirstRequestUnderTheHeldPrefixSaysItHasBegunAndBlocksUntilTheTestReleasesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := New()
		w.Held, w.HeldPrefix = make(chan struct{}), "https://photos.example/"
		returned := false
		go func() {
			_, _ = w.RoundTrip(request(t, "https://photos.example/a.jpg", nil))
			returned = true
		}()

		<-w.Held
		synctest.Wait()
		returnedBeforeRelease := returned
		w.Held <- struct{}{}
		synctest.Wait()

		if returnedBeforeRelease {
			t.Error("the held request returned before the test released it, want it blocked")
		}
		if !returned {
			t.Error("the held request did not return after the test sent on Held, want it released")
		}
	})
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
