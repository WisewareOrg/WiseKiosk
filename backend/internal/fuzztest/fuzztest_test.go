package fuzztest

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// recorder keeps what runWithin reports instead of failing the surrounding test.
type recorder struct {
	testing.TB
	message string
}

func (r *recorder) Helper() {}

func (r *recorder) Fatalf(format string, args ...any) {
	r.message = fmt.Sprintf(format, args...)
}

func TestRunWithinPassesWhenTheFunctionReturnsNilInTime(t *testing.T) {
	r := &recorder{TB: t}

	runWithin(r, time.Minute, "FuzzX", func() error { return nil })

	if r.message != "" {
		t.Errorf("reported %q, want nothing", r.message)
	}
}

func TestRunWithinReportsTheFunctionsErrorUnderTheTargetsName(t *testing.T) {
	r := &recorder{TB: t}

	runWithin(r, time.Minute, "FuzzX", func() error { return errors.New("boom") })

	if want := "FuzzX: boom"; r.message != want {
		t.Errorf("reported %q, want %q", r.message, want)
	}
}

func TestRunWithinReportsAFunctionThatDoesNotReturnWithinTheBudget(t *testing.T) {
	r := &recorder{TB: t}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	runWithin(r, 10*time.Millisecond, "FuzzX", func() error {
		<-release
		return nil
	})

	if want := "FuzzX did not return within 10ms"; r.message != want {
		t.Errorf("reported %q, want %q", r.message, want)
	}
}
