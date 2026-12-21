package camping

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
)

// TestNoSecretValueReachesAnyResponseOrLogOfTheCampingRoute plants a known value through the
// NPS_API_KEY_FILE delivery path and sweeps every response body, every response header value and the
// captured log output for it, across the surfaces the route writes: a served card and the key
// left unresolved (ADR 0023 rev 2).
func TestNoSecretValueReachesAnyResponseOrLogOfTheCampingRoute(t *testing.T) {
	logged := canarytest.CaptureLog(t)

	t.Run("a served card", func(t *testing.T) {
		w := newWorld(t)

		a := w.Ask(place(1, 2, own))

		if a.Card == nil {
			t.Fatalf("the request answered %q, want a card", a.Outcome)
		}
		got := w.keyTravel()
		if got.records == 0 {
			t.Fatal("no request reached the records host, want at least one: the sweep is meaningless otherwise")
		}
		if got.recordsWithKey != got.records {
			t.Errorf("%d of %d records requests carried the planted value as X-Api-Key, want every one", got.recordsWithKey, got.records)
		}
		if got.keyInAddress != 0 {
			t.Errorf("%d requests carried the planted value in their address, want none", got.keyInAddress)
		}
		if got.image == 0 {
			t.Error("no request reached the image host, want at least one to sweep")
		}
		if got.imageKeyInHeader != 0 {
			t.Errorf("%d of %d image-host requests carried the planted value in a header, want none", got.imageKeyInHeader, got.image)
		}
		if leaks := canarytest.Leaks(a.Recorder); len(leaks) != 0 {
			t.Errorf("the served card: the planted value is in %v, want it nowhere", leaks)
		}
	})

	t.Run("the key file unset", func(t *testing.T) {
		w := newWorld(t)
		t.Setenv(keyName+"_FILE", "")

		a := w.Ask(place(1, 2, own))

		var failure struct{ Cause, Module, Message string }
		_ = json.Unmarshal(a.Recorder.Body.Bytes(), &failure)
		if a.Status != http.StatusBadGateway || failure.Cause != "secret-unresolvable" || failure.Module != "camping" {
			t.Errorf("the request answered %d %+v, want 502, camping's secret-unresolvable", a.Status, failure)
		}
		if !strings.Contains(failure.Message, keyName) {
			t.Errorf("message = %q, want the secret named", failure.Message)
		}
		if asked := w.Asked(""); asked != 0 {
			t.Errorf("the hosts were asked %d times, want no request at all", asked)
		}
		if leaks := canarytest.Leaks(a.Recorder); len(leaks) != 0 {
			t.Errorf("the unresolvable key: the planted value is in %v, want it nowhere", leaks)
		}
	})

	if strings.Contains(logged.String(), canarytest.Value) {
		t.Errorf("the captured log carries the planted value: %q", logged)
	}
}

// travel is how many requests went to the records host and how many of them carried the key in
// X-Api-Key, how many requests to any host carried it in their address, and how many went to the
// image host and how many of those carried it in any header.
type travel struct{ records, recordsWithKey, keyInAddress, image, imageKeyInHeader int }

func (w *world) keyTravel() travel {
	var got travel
	for _, request := range w.Seen() {
		address, _ := url.Parse(request.URL)
		if strings.Contains(request.URL, canarytest.Value) {
			got.keyInAddress++
		}
		switch address.Host {
		case "developer.nps.gov":
			got.records++
			if request.Header.Get("X-Api-Key") == canarytest.Value {
				got.recordsWithKey++
			}
		case "www.nps.gov":
			got.image++
			for _, values := range request.Header {
				if slices.ContainsFunc(values, func(v string) bool { return strings.Contains(v, canarytest.Value) }) {
					got.imageKeyInHeader++
					break
				}
			}
		}
	}
	return got
}
