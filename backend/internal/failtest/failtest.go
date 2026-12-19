// Package failtest is the one stand-in for a testing.TB that records a failure
// instead of failing the test, so a test of a check can watch the check fail.
// It is test plumbing (docs/TESTING.md, a non-test package named <thing>test).
package failtest

import (
	"runtime"
	"testing"
)

// recorder is a testing.TB whose Errorf and Fatalf record; Fatalf ends the goroutine it is called
// on, as testing's does. No other failure method is overridden.
type recorder struct {
	testing.TB
	failed bool
}

func (r *recorder) Errorf(string, ...any) { r.failed = true }
func (r *recorder) Fatalf(string, ...any) { r.failed = true; runtime.Goexit() }

// Run runs f with a testing.TB whose Errorf and Fatalf record instead of failing
// t (Fatalf ends f's goroutine, as testing's does), and reports whether f failed.
func Run(t testing.TB, f func(t testing.TB)) (failed bool) {
	t.Helper()
	r := &recorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		f(r)
	}()
	<-done
	return r.failed
}
