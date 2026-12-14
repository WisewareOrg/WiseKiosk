package upstream

import (
	"net/http"
	"testing"
)

// Holds reports a success the cache holds and nothing else, and never calls the source.
func TestHoldsReportsOnlyAHeldSuccessAndNeverCalls(t *testing.T) {
	rows := []struct {
		name    string
		arrange func(r *rig)
		holds   bool
	}{
		{"a success", func(r *rig) { _, _ = fetched(r.supplier, source) }, true},
		{"nothing asked", func(*rig) {}, false},
		{"a failure", func(r *rig) {
			r.fake.status = http.StatusNotFound
			_, _ = fetched(r.supplier, source)
		}, false},
		{"a success past its hold", func(r *rig) {
			_, _ = fetched(r.supplier, source)
			r.clock.advance(testConfig().SuccessTTL)
		}, false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			r := newRig(t, testConfig())
			row.arrange(r)
			calls := r.fake.calls

			if holds := Holds(r.supplier, source); holds != row.holds {
				t.Errorf("Holds = %v, want %v", holds, row.holds)
			}
			if r.fake.calls != calls {
				t.Errorf("Holds made %d calls, want none", r.fake.calls-calls)
			}
		})
	}
}
