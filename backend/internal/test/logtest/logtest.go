// Package logtest is what tests that look at the standard logger, or at a response that cannot be
// written, share. It is test plumbing (docs/TESTING.md, a non-test package under internal/test).
package logtest

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"sync"
)

// TB is the part of [testing.TB] the helpers use; a *testing.T and a *testing.B satisfy it. It is declared
// here because a file not named *_test.go does not import the testing package.
type TB interface {
	Helper()
	Cleanup(func())
}

// Log is what the standard logger wrote while a Capture was in force.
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

// Capture sends the standard logger's output to the returned Log until the test ends, then restores
// the writer it replaced.
func Capture(t TB) *Log {
	t.Helper()
	captured, previous := &Log{}, log.Writer()
	log.SetOutput(captured)
	t.Cleanup(func() { log.SetOutput(previous) })
	return captured
}

// RefusingWriter is a response writer whose body write fails, as a client that has gone does.
type RefusingWriter struct{ header http.Header }

// Header is an empty header, kept for the writer's life.
func (w *RefusingWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

// WriteHeader takes the status and does nothing.
func (*RefusingWriter) WriteHeader(int) {}

// Write fails, having written nothing.
func (*RefusingWriter) Write([]byte) (int, error) {
	return 0, errors.New("logtest.RefusingWriter: the client is gone")
}
