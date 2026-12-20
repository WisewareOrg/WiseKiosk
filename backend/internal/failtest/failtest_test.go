package failtest

import "testing"

func TestRunReportsABodyThatCallsErrorfAsFailedAndLetsItFinish(t *testing.T) {
	finished := false

	failed := Run(t, func(t testing.TB) {
		t.Errorf("a recorded failure")
		finished = true
	})

	if !failed {
		t.Error("Run reported not failed, want failed for a body that called Errorf")
	}
	if !finished {
		t.Error("the body stopped at Errorf, want it to run on as testing's Errorf does")
	}
}

func TestRunReportsABodyThatCallsFatalfAsFailedAndStopsItThere(t *testing.T) {
	ranPast := false

	failed := Run(t, func(t testing.TB) {
		t.Fatalf("a fatal failure")
		ranPast = true
	})

	if !failed {
		t.Error("Run reported not failed, want failed for a body that called Fatalf")
	}
	if ranPast {
		t.Error("the body ran past Fatalf, want it ended there as testing's Fatalf does")
	}
}
