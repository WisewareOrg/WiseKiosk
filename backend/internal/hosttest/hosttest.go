// Package hosttest is what the module route tests share: the staged transport, every
// host a module may call as one http.RoundTripper that answers what a test
// staged, counts what was asked, and the
// reading of a route's answer. It is
// test plumbing (docs/TESTING.md, a non-test package named <thing>test).
package hosttest

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// Served is one staged answer. A zero Status means 200. A Hang answers nothing: the exchange
// stays open until the request's context ends, then fails with the context's error, as a host
// that never replies does. A Delay answers after that long, or fails with the context's error if
// the request's context ends first.
type Served struct {
	Body   []byte
	Status int
	Hang   bool
	Delay  time.Duration
}

// Request is one request the World received: its address and a clone of its headers.
type Request struct {
	URL    string
	Header http.Header
}

// World is the staged hosts.
type World struct {
	mu       sync.Mutex
	answers  map[string]Served
	asks     map[string]int
	requests []Request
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
	w.mu.Unlock()

	if staged && answer.Hang {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}

	if staged && answer.Delay > 0 {
		select {
		case <-time.After(answer.Delay):
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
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

// Answered is what one exchange with a route measured: its status; its outcome, the card's name for
// a 200, "none" for a 204, "unreadable" for a 200 that is not exactly a card, or the failure's
// cause; a 200's card, read strictly so a field beyond the card's leaves it nil; and the answer as
// the route wrote it.
type Answered[Card any] struct {
	Status   int
	Outcome  string
	Card     *Card
	Recorder *httptest.ResponseRecorder
}

// Ask posts body to route at path as the page does, and measures the answer; name is the card's
// name.
func Ask[Card any](route http.HandlerFunc, path string, name func(Card) string, body any) Answered[Card] {
	encoded, _ := json.Marshal(body)
	recorder := httptest.NewRecorder()
	route(recorder, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded)))

	got := Answered[Card]{Status: recorder.Code, Outcome: "none", Recorder: recorder}
	var card Card
	decoder := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes()))
	decoder.DisallowUnknownFields()
	switch {
	case recorder.Code == http.StatusOK && decoder.Decode(&card) == nil:
		got.Card, got.Outcome = &card, name(card)
	case recorder.Code == http.StatusOK:
		got.Outcome = "unreadable"
	case recorder.Code != http.StatusNoContent:
		var failure struct{ Cause string }
		_ = json.Unmarshal(recorder.Body.Bytes(), &failure)
		got.Outcome = failure.Cause
	}
	return got
}

// Positions is the n requests at positions 1 to n, each as at builds it.
func Positions[Request any](n int, at func(position int) Request) []Request {
	requests := make([]Request, n)
	for i := range requests {
		requests[i] = at(i + 1)
	}
	return requests
}
