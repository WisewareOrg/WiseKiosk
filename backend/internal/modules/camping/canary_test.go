package camping

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/hosttest"
)

// TestNoSecretValueReachesAnyResponseOrLogOfTheCampingRoute plants a known value through the
// NPS_API_KEY_FILE delivery path and sweeps every response body, every response header value and the
// captured log output for it, across the surfaces the route writes: a served card, each refusal of
// the records host, a failure to reach it, and the key left unresolved (ADR 0023 rev 2).
func TestNoSecretValueReachesAnyResponseOrLogOfTheCampingRoute(t *testing.T) {
	logged := canarytest.CaptureLog(t)
	echoing := hosttest.Served{Status: http.StatusInternalServerError, Body: []byte(`{"error":"key ` + canarytest.Value + ` is not valid"}`)}

	t.Run("a served card", func(t *testing.T) {
		w := newWorld(t)

		a := w.ask(place(1, 2, own))

		if a.card == nil {
			t.Fatalf("the request answered %q, want a card", a.outcome)
		}
		got := w.keyTravel()
		if got.records == 0 || got.recordsWithKey != got.records {
			t.Errorf("%d of %d records requests carried the planted value as X-Api-Key, want every one: the sweep is meaningless otherwise", got.recordsWithKey, got.records)
		}
		if got.imageKeyInHeader > 0 || len(got.keyInAddress) > 0 {
			t.Errorf("the planted value reached the image host in %d headers and the addresses %v, want neither", got.imageKeyInHeader, got.keyInAddress)
		}
		canarytest.AssertClean(t, "the served card", a.recorder, logged)
	})

	t.Run("a refused list whose body echoes the key", func(t *testing.T) {
		w := newWorld(t)
		w.Serve(listURL, echoing)

		a := w.ask(place(1, 2, own))

		if a.outcome != "upstream-status" {
			t.Fatalf("the request answered %q, want upstream-status", a.outcome)
		}
		if got := w.keyTravel(); got.recordsWithKey == 0 {
			t.Error("the planted value never reached the records host, so the sweep is meaningless")
		}
		canarytest.AssertClean(t, "the refused list", a.recorder, logged)
	})

	t.Run("a refused park whose body echoes the key", func(t *testing.T) {
		w := newWorld(t)
		w.Serve(parkURL("p1"), echoing)

		a := w.ask(place(1, 2, own))

		if a.outcome != "upstream-status" {
			t.Fatalf("the request answered %q, want upstream-status", a.outcome)
		}
		if got := w.keyTravel(); got.recordsWithKey < 2 {
			t.Errorf("the planted value reached the records host %d times, want the list's and the park's", got.recordsWithKey)
		}
		canarytest.AssertClean(t, "the refused park", a.recorder, logged)
	})

	t.Run("a transport failure on the records host", func(t *testing.T) {
		w := newWorld(t)
		if live := w.ask(place(1, 2, own)); live.card == nil {
			t.Fatalf("the live request answered %q, want a card", live.outcome)
		}
		w.flight.fails = func(r *http.Request) error {
			if r.URL.Host == "developer.nps.gov" {
				return errors.New("dial tcp: connection refused")
			}
			return nil
		}

		a := w.ask(place(2, 2, own))

		if a.outcome != "unreachable" {
			t.Fatalf("the request answered %q, want unreachable", a.outcome)
		}
		if got := w.keyTravel(); got.recordsWithKey == 0 {
			t.Error("the planted value never reached the records host, so the sweep is meaningless")
		}
		canarytest.AssertClean(t, "the transport failure", a.recorder, logged)
	})

	t.Run("the key file unset", func(t *testing.T) {
		w := newWorld(t)
		t.Setenv(keyName+"_FILE", "")

		a := w.ask(place(1, 2, own))

		var failure struct{ Cause, Module, Message string }
		_ = json.Unmarshal(a.recorder.Body.Bytes(), &failure)
		if a.status != http.StatusBadGateway || failure.Cause != "secret-unresolvable" || failure.Module != "camping" {
			t.Errorf("the request answered %d %+v, want 502, camping's secret-unresolvable", a.status, failure)
		}
		if !strings.Contains(failure.Message, keyName) {
			t.Errorf("message = %q, want the secret named", failure.Message)
		}
		if asked := w.Asked(""); asked != 0 {
			t.Errorf("the hosts were asked %d times, want no request at all", asked)
		}
		canarytest.AssertClean(t, "the unresolvable key", a.recorder, logged)
	})
}
