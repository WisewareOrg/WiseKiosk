package upstream

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

// heldSinceRead is everything one HeldSince call did, measured: what it
// answered, whether it had the target, the failure it carried, how often it ran
// the mapping, and what it cost upstream.
type heldSinceRead struct {
	value    string
	hit      bool
	failed   bool // an error came back
	outcome  Outcome
	mapped   int
	requests int
	tokens   int
}

// measureHeldSince calls HeldSince on the target and measures it.
func (r *rig) measureHeldSince(target string, since time.Time) heldSinceRead {
	callsBefore := r.fake.count()
	tokensBefore := r.supplier.limiter.TokensAt(r.supplier.now())

	var mapped int
	value, hit, err := HeldSince(r.supplier, target, since, func(body []byte) (string, error) {
		mapped++
		return string(body), nil
	})

	read := heldSinceRead{
		value:    value,
		hit:      hit,
		mapped:   mapped,
		requests: r.fake.count() - callsBefore,
		tokens:   int(tokensBefore - r.supplier.limiter.TokensAt(r.supplier.now())),
	}
	read.failed = err != nil
	var failure *Error
	if errors.As(err, &failure) {
		read.outcome = failure.Outcome
	}
	return read
}

// HeldSince answers from the cache alone: an entry stored at or after the
// instant is served, anything else is a miss, and no request is made or token
// spent either way.
func TestHeldSinceAnswersFromTheCacheStoredSinceAnInstantAndNeverAsksTheSource(t *testing.T) {
	const body = `{"reading":42}`
	cfg := testConfig()

	type stored int
	const (
		nothing stored = iota
		success
		failure
	)
	rows := []struct {
		name   string
		stores stored
		// since is the instant the call passes, as an offset from the store instant.
		since time.Duration
		// after is how far the clock advances between the store and the call.
		after time.Duration
		want  heldSinceRead
	}{
		{"a success stored at since", success, 0, time.Second, heldSinceRead{value: body, hit: true, mapped: 1}},
		{"a failure stored at since", failure, 0, time.Second, heldSinceRead{hit: true, failed: true, outcome: UpstreamStatus}},
		{"a success stored before since", success, time.Nanosecond, time.Second, heldSinceRead{}},
		{"a target never asked", nothing, 0, time.Second, heldSinceRead{}},
		{"a failure stored at since whose negative TTL has lapsed", failure, 0, cfg.NegativeTTL, heldSinceRead{}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			r := newRig(t, cfg)
			t0 := r.clock.now()
			switch row.stores {
			case success:
				_, _ = fetched(r.supplier, source+"q")
			case failure:
				r.fake.answers(http.StatusNotFound, "")
				_, _ = fetched(r.supplier, source+"q")
			}
			r.clock.advance(row.after)

			got := r.measureHeldSince(source+"q", t0.Add(row.since))

			if got != row.want {
				t.Errorf("HeldSince measured %+v, want %+v", got, row.want)
			}
		})
	}
}
