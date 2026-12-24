package errtest

import (
	"errors"
	"testing"
)

func TestMustIsTheValueWhereTheCallSucceeded(t *testing.T) {
	if got := Must(42, nil); got != 42 {
		t.Errorf("Must = %d, want 42", got)
	}
}

func TestMustPanicsWithTheErrorWhereTheCallFailed(t *testing.T) {
	failure := errors.New("boom")

	defer func() {
		if got := recover(); got != failure {
			t.Errorf("recovered %v, want %v", got, failure)
		}
	}()
	Must(0, failure)
}
