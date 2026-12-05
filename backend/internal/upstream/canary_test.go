package upstream

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// canaryQuery is the second outbound placement the canary supplier puts the
// secret in, beside secretHeader.
const canaryQuery = "apikey"

// sweep fails where value appears in a response's body or in any of its header
// values, naming the surface that carried it.
func sweep(t *testing.T, surface string, recorder *httptest.ResponseRecorder, value string) {
	t.Helper()

	if strings.Contains(recorder.Body.String(), value) {
		t.Errorf("%s: the response body carries the secret value: %q", surface, recorder.Body)
	}
	for name, values := range recorder.Header() {
		for _, carried := range values {
			if strings.Contains(carried, value) {
				t.Errorf("%s: response header %s carries the secret value: %q", surface, name, carried)
			}
		}
	}
}

// canaryConfig is the policy of a source needing secretName and placing it in
// both an outbound header and an outbound query parameter.
func canaryConfig() Config {
	cfg := testConfig()
	cfg.Secret = secretName
	cfg.Inject = func(request *http.Request, secretValue string) {
		request.Header.Set(secretHeader, secretValue)
		query := request.URL.Query()
		query.Set(canaryQuery, secretValue)
		request.URL.RawQuery = query.Encode()
	}
	return cfg
}

// canaryHandler is the keyed fake module assembled with the framework's
// fallback.
func canaryHandler(s *Supplier) http.Handler {
	return assemble(map[string]http.Handler{"keyed": asRoute(stationRoute("keyed", s))})
}

// TestNoSecretValueReachesAnyResponseOrLog plants a known value through the
// <NAME>_FILE delivery path and sweeps every response body, every response
// header value and the captured log output for it, across the surfaces this
// package writes: a served payload, each failure, and the paths no route serves
// (ADR 0023 rev 2).
// TST022<!-- Canary-secret leak test -->
func TestNoSecretValueReachesAnyResponseOrLog(t *testing.T) {
	logged := captureLog(t)

	t.Run("a resolved secret reaches the upstream and no client surface", func(t *testing.T) {
		plant(t)
		fake := newFakeSource()
		handler := canaryHandler(newSupplier(canaryConfig(), fake, newFakeClock().now))

		recorder := askStation(handler, "keyed", "one")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d (%s)", recorder.Code, http.StatusOK, recorder.Body)
		}

		// Without this the sweep below passes on a backend that placed no secret
		// at all.
		if header := fake.headerOf(secretHeader); header != canary {
			t.Errorf("upstream saw header %s = %q, want the planted value", secretHeader, header)
		}
		if query := fake.queryOf(canaryQuery); query != canary {
			t.Errorf("upstream saw parameter %s = %q, want the planted value", canaryQuery, query)
		}

		sweep(t, "the served response", recorder, canary)
	})

	t.Run("an upstream echoing the secret in its error is not echoed on", func(t *testing.T) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError} {
			t.Run(fmt.Sprint(status), func(t *testing.T) {
				plant(t)
				fake := newFakeSource()
				fake.answers(status, `{"error":"key `+canary+` is not valid"}`)
				handler := canaryHandler(newSupplier(canaryConfig(), fake, newFakeClock().now))

				recorder := askStation(handler, "keyed", "one")

				wantFailure(t, recorder, http.StatusBadGateway, "keyed", "upstream-status")
				if header := fake.headerOf(secretHeader); header != canary {
					t.Errorf("upstream saw header %s = %q, want the planted value", secretHeader, header)
				}
				sweep(t, "the echoed upstream error", recorder, canary)
			})
		}
	})

	t.Run("a transport failure carries no URL-placed secret", func(t *testing.T) {
		plant(t)
		fake := newFakeSource()
		s := newSupplier(canaryConfig(), fake, newFakeClock().now)
		handler := canaryHandler(s)

		// The live call first, so the sweep below is known to be sweeping an error
		// raised over a URL that carried the secret.
		if live := askStation(handler, "keyed", "one"); live.Code != http.StatusOK {
			t.Fatalf("the live call: status = %d, want %d (%s)", live.Code, http.StatusOK, live.Body)
		}
		if query := fake.queryOf(canaryQuery); query != canary {
			t.Fatalf("upstream saw parameter %s = %q, want the planted value", canaryQuery, query)
		}

		// net/http wraps a failed call in an error whose text renders the request
		// URL, which here carries the secret in its query.
		fake.fails(errors.New("dial tcp: connection refused"))
		_, err := Get(context.Background(), s, stationURL("two"), raw)
		if err == nil {
			t.Fatal("a call against a failing source answered no error")
		}
		for _, rendered := range []string{fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), err.Error()} {
			if strings.Contains(rendered, canary) {
				t.Errorf("the failure Get answered renders the secret value: %q", rendered)
			}
		}

		recorder := askStation(handler, "keyed", "three")
		wantFailure(t, recorder, http.StatusBadGateway, "keyed", "unreachable")
		sweep(t, "the transport failure", recorder, canary)
	})

	t.Run("an unresolvable secret is named and never shown", func(t *testing.T) {
		// Empty rather than absent: the variable is then unset for Resolve however
		// the ambient environment is set, and restored when the subtest ends.
		t.Setenv(secretName+"_FILE", "")

		fake := newFakeSource()
		handler := canaryHandler(newSupplier(canaryConfig(), fake, newFakeClock().now))

		recorder := askStation(handler, "keyed", "one")

		fields := wantFailure(t, recorder, http.StatusBadGateway, "keyed", "secret-unresolvable")
		if message, _ := fields["message"].(string); !strings.Contains(message, secretName) {
			t.Errorf("message = %q, want the secret named", message)
		}
		if calls := fake.count(); calls != 0 {
			t.Errorf("upstream saw %d calls, want no call at all", calls)
		}
		sweep(t, "the unresolvable-secret failure", recorder, canary)
	})

	t.Run("the API paths no route serves", func(t *testing.T) {
		plant(t)
		fake := newFakeSource()
		handler := canaryHandler(newSupplier(canaryConfig(), fake, newFakeClock().now))

		requests := []struct{ method, target string }{
			{http.MethodPost, "/api/unknown"},
			{http.MethodPost, "/api/"},
			{http.MethodPost, "/api/" + canary},
			{http.MethodGet, "/api/keyed/" + canary},
			{http.MethodGet, "/api/keyed"},
		}
		for _, request := range requests {
			recorder := ask(handler, request.method, request.target, "")
			sweep(t, request.method+" "+request.target, recorder, canary)
		}
	})

	t.Run("an error no row names", func(t *testing.T) {
		plant(t)

		// The module's error text carries the secret verbatim, as an echoed
		// upstream error would; the log sweep below reads the line written for it.
		// A secret hashed, truncated or prefixed in the text is not caught.
		recorder := answered(failingWith("keyed", errors.New("no row names this "+canary)))

		sweep(t, "the undistinguished failure", recorder, canary)
	})

	if collected := logged.text(); strings.Contains(collected, canary) {
		t.Errorf("the captured log output carries the secret value: %q", collected)
	}
}
