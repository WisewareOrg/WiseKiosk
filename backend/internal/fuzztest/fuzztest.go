// Package fuzztest is the deadline helper every backend fuzz target shares.
package fuzztest

import (
	"testing"
	"time"
)

// HangBudget is the per-input wall-clock deadline RunWithin applies.
const HangBudget = time.Second

// RunWithin fails the test if fn has not returned within HangBudget, naming the
// target that hung, or if fn returns a non-nil error. fn runs on its own
// goroutine and reports through its return value: FailNow must be called
// only from the goroutine running the test.
func RunWithin(t testing.TB, name string, fn func() error) {
	t.Helper()
	runWithin(t, HangBudget, name, fn)
}

// runWithin is RunWithin under a budget the helper's own test chooses.
func runWithin(t testing.TB, budget time.Duration, name string, fn func() error) {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		done <- fn()
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	case <-time.After(budget):
		t.Fatalf("%s did not return within %s", name, budget)
	}
}
