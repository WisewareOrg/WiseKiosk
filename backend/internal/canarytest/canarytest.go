// Package canarytest holds the value the secret-leak sweeps plant and search
// for. Several packages sweep — upstream's routes, the assembled server's
// surfaces, and each keyed module's own route — and Go's package boundary
// would otherwise make the value several literals, where strengthening one
// leaves the others sweeping for something else while all read as one
// mechanism.
package canarytest

import (
	"bytes"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Value is planted through the <NAME>_FILE delivery path and swept for in every
// response body, every response header value and the captured log output
// (ADR 0023 rev 2). It is distinctive rather than plausible, so a match is the
// planted value and never an accident of the payload.
const Value = "canary-3f8a-not-in-any-output"

// Plant writes Value to a file only the owner reads and points <name>_FILE at it for the test.
func Plant(t testing.TB, name string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(Value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(name+"_FILE", path)
}

// Log is what the standard logger wrote while a CaptureLog was in force.
type Log struct {
	mu   sync.Mutex
	text bytes.Buffer
}

// Write records p, so a Log is the standard logger's output.
func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *Log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// CaptureLog sends the standard logger's output to the returned Log until the test ends, then restores
// the writer it replaced.
func CaptureLog(t testing.TB) *Log {
	t.Helper()
	captured, previous := &Log{}, log.Writer()
	log.SetOutput(captured)
	t.Cleanup(func() { log.SetOutput(previous) })
	return captured
}

// AssertClean reports, for each place Value appears in the surface's response (its body, any header
// value, and the captured log), an error naming the surface and the place.
func AssertClean(t testing.TB, surface string, recorder *httptest.ResponseRecorder, logged *Log) {
	t.Helper()
	if strings.Contains(recorder.Body.String(), Value) {
		t.Errorf("%s: the planted value is in the response body", surface)
	}
	for name, values := range recorder.Header() {
		for _, value := range values {
			if strings.Contains(value, Value) {
				t.Errorf("%s: the planted value is in the %s response header", surface, name)
			}
		}
	}
	if strings.Contains(logged.String(), Value) {
		t.Errorf("%s: the planted value is in the log", surface)
	}
}
