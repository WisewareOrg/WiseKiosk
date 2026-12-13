package upstream

import (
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
	if failure, isError := err.(*Error); isError {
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

	rows := []struct {
		name  string
		store func(r *rig) // stores the target at the rig clock's instant, if it stores
		// since is the instant the call passes, as an offset from the store instant.
		since time.Duration
		// after is how far the clock advances between the store and the call.
		after time.Duration
		want  heldSinceRead
	}{
		{
			name:  "a success stored at since",
			store: func(r *rig) { _, _ = fetched(r.supplier, source+"q") },
			since: 0,
			after: time.Second,
			want:  heldSinceRead{value: body, hit: true, mapped: 1},
		},
		{
			name: "a failure stored at since",
			store: func(r *rig) {
				r.fake.answers(http.StatusNotFound, "")
				_, _ = fetched(r.supplier, source+"q")
			},
			since: 0,
			after: time.Second,
			want:  heldSinceRead{hit: true, outcome: UpstreamStatus},
		},
		{
			name:  "a success stored before since",
			store: func(r *rig) { _, _ = fetched(r.supplier, source+"q") },
			since: time.Nanosecond,
			after: time.Second,
			want:  heldSinceRead{},
		},
		{
			name:  "a target never asked",
			store: func(r *rig) {},
			since: 0,
			after: time.Second,
			want:  heldSinceRead{},
		},
		{
			name: "a failure stored at since whose negative TTL has lapsed",
			store: func(r *rig) {
				r.fake.answers(http.StatusNotFound, "")
				_, _ = fetched(r.supplier, source+"q")
			},
			since: 0,
			after: cfg.NegativeTTL,
			want:  heldSinceRead{},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			r := newRig(t, cfg)
			t0 := r.clock.now()
			row.store(r)
			r.clock.advance(row.after)

			got := r.measureHeldSince(source+"q", t0.Add(row.since))

			if got != row.want {
				t.Errorf("HeldSince measured %+v, want %+v", got, row.want)
			}
		})
	}
}
