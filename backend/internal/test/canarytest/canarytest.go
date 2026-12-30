// Package canarytest holds the value the secret-leak sweeps plant and search
// for. Several packages sweep — upstream's routes, the assembled server's
// surfaces, and each keyed module's own route — and Go's package boundary
// would otherwise make the value several literals, where strengthening one
// leaves the others sweeping for something else while all read as one
// mechanism.
package canarytest

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Value is planted through the <NAME>_FILE delivery path and swept for in every
// response body, every response header value and the captured log output
// (ADR 0023 rev 2). It is distinctive rather than plausible, so a match is the
// planted value and never an accident of the payload.
const Value = "canary-3f8a-not-in-any-output"

// TB is the part of [testing.TB] the helpers use; a *testing.T and a *testing.B satisfy it. It is declared
// here because a file not named *_test.go does not import the testing package.
type TB interface {
	Helper()
	TempDir() string
	Setenv(key, value string)
	Fatalf(format string, args ...any)
}

// Plant writes Value to a file only the owner reads and points <name>_FILE at it for the test.
func Plant(t TB, name string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(Value+"\n"), 0o600); err != nil {
		t.Fatalf("planting the canary: %v", err)
	}
	t.Setenv(name+"_FILE", path)
}

// Leaks is every place Value appears in a response: "the body", and "the <name> header" for each
// header value carrying it. It measures; the sweep that cites it judges.
func Leaks(recorder *httptest.ResponseRecorder) []string {
	var places []string
	if strings.Contains(recorder.Body.String(), Value) {
		places = append(places, "the body")
	}
	for name, values := range recorder.Header() {
		if slices.ContainsFunc(values, func(value string) bool { return strings.Contains(value, Value) }) {
			places = append(places, "the "+name+" header")
		}
	}
	return places
}
