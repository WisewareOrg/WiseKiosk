package upstream

import (
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
)

// Held is the cache step alone: what Get would answer for a target the cache
// holds, and a miss for any other, with no call, no flight joined and no token
// spent.

func TestHeldReportsAMissWithoutCallingTheSourceOrSpendingAToken(t *testing.T) {
	cfg := testConfig()
	cfg.Burst = 1
	fake := newFakeSource()
	s := newSupplier(cfg, fake, newFakeClock().now)

	body, held, err := Held(s, source+"never-asked", raw)
	requestedByTheMiss := fake.count()
	_, errAfterTheMiss := fetched(s, source+"another")

	if held {
		t.Error("Held on a target never asked: held true, want a miss")
	}
	if err != nil {
		t.Errorf("Held on a target never asked: error %v, want none", err)
	}
	if body != nil {
		t.Errorf("Held on a target never asked: body %q, want none", body)
	}
	if requestedByTheMiss != 0 {
		t.Errorf("the source saw %d requests, want none: a miss makes no call", requestedByTheMiss)
	}
	if errAfterTheMiss != nil {
		t.Errorf("a Get on the burst-1 supplier after the miss returned %v, want an answer: the miss spent no token", errAfterTheMiss)
	}
}

func TestHeldAnswersAHeldSuccessAsGetWouldWithoutCallingTheSource(t *testing.T) {
	fake := newFakeSource()
	s := newSupplier(testConfig(), fake, newFakeClock().now)
	want := succeeded(t, s, source+"a")

	body, held, err := Held(s, source+"a", raw)

	if !held || err != nil {
		t.Fatalf("Held on a held success: held %v, error %v, want true, nil", held, err)
	}
	if string(body) != string(want) {
		t.Errorf("Held on a held success returned %q, want the mapping of the held body %q", body, want)
	}
	if fake.count() != 1 {
		t.Errorf("the source saw %d requests, want the one Get made", fake.count())
	}
}

func TestHeldAnswersAHeldBodyItsMappingRefusesAsMalformed(t *testing.T) {
	fake := newFakeSource()
	s := newSupplier(testConfig(), fake, newFakeClock().now)
	succeeded(t, s, source+"a")
	refuse := func([]byte) (struct{}, error) { return struct{}{}, errors.New("not this module's payload") }

	_, held, err := Held(s, source+"a", refuse)

	if !held {
		t.Fatal("Held on a held body its mapping refuses: held false, want true")
	}
	failure := asError(t, err)
	if failure.Outcome != Malformed {
		t.Errorf("Held on a held body its mapping refuses: outcome %v, want malformed, as Get answers", failure.Outcome)
	}
	if failure.Held {
		t.Error("Held on a held body its mapping refuses: the failure reads as held, want fresh: a Malformed is the mapping's, never the cache's")
	}
}

func TestHeldAnswersAHeldFailureMarkedHeldWithoutCallingTheSource(t *testing.T) {
	fake := newFakeSource()
	fake.answers(http.StatusInternalServerError, "")
	s := newSupplier(testConfig(), fake, newFakeClock().now)
	_ = failedWith(t, s, source+"a")

	_, held, err := Held(s, source+"a", raw)

	if !held {
		t.Fatal("Held on a held failure: held false, want true")
	}
	failure := asError(t, err)
	if failure.Outcome != UpstreamStatus {
		t.Errorf("Held on a held failure: outcome %v, want the stored upstream-status", failure.Outcome)
	}
	if failure.Status != http.StatusInternalServerError {
		t.Errorf("Held on a held failure: status %d, want the stored %d", failure.Status, http.StatusInternalServerError)
	}
	if !failure.Held {
		t.Error("Held on a held failure: the failure reads as fresh, want it marked held")
	}
	if fake.count() != 1 {
		t.Errorf("the source saw %d requests, want the one Get made", fake.count())
	}
}

func TestHeldReportsATargetWhoseFlightIsStillRunningAsAMissAndJoinsNoFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFakeSource()
		release := fake.hold()
		t.Cleanup(release)
		s := newSupplier(testConfig(), fake, newFakeClock().now)
		go func() { _, _ = fetched(s, source+"a") }()
		synctest.Wait()

		_, heldInFlight, errInFlight := Held(s, source+"a", raw)
		countInFlight := fake.count()
		release()
		synctest.Wait()
		_, heldAfter, errAfter := Held(s, source+"a", raw)

		if heldInFlight || errInFlight != nil {
			t.Errorf("Held while the flight is running: held %v, error %v, want a miss", heldInFlight, errInFlight)
		}
		if countInFlight != 1 {
			t.Errorf("the source saw %d requests while the flight was running, want the flight's one", countInFlight)
		}
		if !heldAfter || errAfter != nil {
			t.Errorf("Held after the flight stored its answer: held %v, error %v, want the held answer", heldAfter, errAfter)
		}
		if fake.count() != 1 {
			t.Errorf("the source saw %d requests in all, want the flight's one", fake.count())
		}
	})
}
