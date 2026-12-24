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
	"slices"
	"strings"
	"sync"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/errtest"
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
	Cleanup(func())
}

// Plant writes Value to a file only the owner reads and points <name>_FILE at it for the test.
func Plant(t TB, name string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	errtest.Check(os.WriteFile(path, []byte(Value+"\n"), 0o600))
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

// String is what the standard logger has written so far.
func (l *Log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// CaptureLog sends the standard logger's output to the returned Log until the test ends, then restores
// the writer it replaced.
func CaptureLog(t TB) *Log {
	t.Helper()
	captured, previous := &Log{}, log.Writer()
	log.SetOutput(captured)
	t.Cleanup(func() { log.SetOutput(previous) })
	return captured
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
