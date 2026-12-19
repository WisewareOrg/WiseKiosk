// Package hosttest is the staged transport the module route tests share: every
// host a module may call, as one http.RoundTripper that answers what a test
// staged, counts what was asked and can hold a request until released. It is
// test plumbing (docs/TESTING.md, a non-test package named <thing>test).
package hosttest

import (
	"bytes"
	"cmp"
	"io"
	"net/http"
	"strings"
	"sync"
)

// Served is one staged answer. A zero Status means 200.
type Served struct {
	Body   []byte
	Status int
}

// Request is one request the World received: its address and a clone of its headers.
type Request struct {
	URL    string
	Header http.Header
}

// World is the staged hosts. Held and HeldPrefix are set by a test before its
// first request: the first request whose address begins with HeldPrefix sends
// on Held to say it has begun, then blocks receiving from Held until the test
// sends to it (or closes it) to release it. Held is unbuffered, so the send
// is a rendezvous.
type World struct {
	Held       chan struct{}
	HeldPrefix string

	mu       sync.Mutex
	answers  map[string]Served
	asks     map[string]int
	requests []Request
	gated    bool
}

// New returns a World with nothing staged.
func New() *World {
	return &World{answers: map[string]Served{}, asks: map[string]int{}}
}

// Serve stages the answer the host gives for address.
func (w *World) Serve(address string, answer Served) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.answers[address] = answer
}

// RoundTrip answers the staged answer for the request's address, or 404 where none is staged.
func (w *World) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	w.mu.Lock()
	w.asks[address]++
	w.requests = append(w.requests, Request{URL: address, Header: r.Header.Clone()})
	answer, staged := w.answers[address]
	hold := w.Held != nil && !w.gated && strings.HasPrefix(address, w.HeldPrefix)
	if hold {
		w.gated = true
	}
	w.mu.Unlock()

	if hold {
		w.Held <- struct{}{}
		<-w.Held
	}
	status := http.StatusNotFound
	if staged {
		status = cmp.Or(answer.Status, http.StatusOK)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(answer.Body))}, nil
}

// Asked is how many requests the hosts have had for addresses beginning with prefix.
func (w *World) Asked(prefix string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for address, count := range w.asks {
		if strings.HasPrefix(address, prefix) {
			n += count
		}
	}
	return n
}

// Staged is the body the host gives for address.
func (w *World) Staged(address string) []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.answers[address].Body
}

// Len is the number of addresses staged.
func (w *World) Len() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.answers)
}

// Seen is every request received, in order, with a clone of its headers.
func (w *World) Seen() []Request {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Request, len(w.requests))
	for i, r := range w.requests {
		out[i] = Request{URL: r.URL, Header: r.Header.Clone()}
	}
	return out
}
