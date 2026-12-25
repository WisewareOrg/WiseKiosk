// Package hosttest is what the module route tests share: every host a module may call as one
// http.RoundTripper that answers what a test staged and counts what was asked, photos told apart by
// their side, and a module's route asked and its answer measured as the page asks and reads it. It
// is test plumbing (docs/TESTING.md, a non-test package named <thing>test).
package hosttest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/phototest"
)

// Own is a box larger than every photo a World stages, so a photo asked at it comes out at its own
// extent.
var Own = image.Pt(1<<30, 1<<30)

// Served is one staged answer. A zero Status means 200. A Hang answers nothing: the exchange
// stays open until the request's context ends, then fails with the context's error, as a host
// that never replies does.
type Served struct {
	Body   []byte
	Status int
	Hang   bool
}

// Request is one request the World received: its address and a clone of its headers.
type Request struct {
	URL    string
	Host   string
	Header http.Header
}

// TB is the part of [testing.TB] the helpers use; a *testing.T satisfies it. It is declared here because
// a file not named *_test.go does not import the testing package.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

// World is the staged hosts.
type World struct {
	t        TB
	mu       sync.Mutex
	answers  map[string]Served
	asks     map[string]int
	requests []Request
	// sides is each photo's side, by address.
	sides map[string]int
}

// New returns a World with nothing staged.
func New(t TB) *World {
	return &World{t: t, answers: map[string]Served{}, asks: map[string]int{}, sides: map[string]int{}}
}

// ServePhoto answers address with a square JPEG whose side, at least 30, no other photo the World
// serves has; an address served again keeps its side.
func (w *World) ServePhoto(address string) {
	w.mu.Lock()
	side := cmp.Or(w.sides[address], 30+len(w.sides))
	w.sides[address] = side
	w.mu.Unlock()
	w.Serve(address, Served{Body: phototest.Encode(w.t, phototest.Ramp(side, side, 255), 75)})
}

// PhotoOf is the address of the photo ServePhoto served whose side body decodes to as a JPEG, or ""
// where body is not a JPEG or matches none.
func (w *World) PhotoOf(body []byte) string {
	photo, format := phototest.Decoded(body)
	w.mu.Lock()
	defer w.mu.Unlock()
	for address, side := range w.sides {
		if format == "jpeg" && photo.Bounds().Size() == image.Pt(side, side) {
			return address
		}
	}
	return ""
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
	w.requests = append(w.requests, Request{URL: address, Host: r.URL.Host, Header: r.Header.Clone()})
	answer, staged := w.answers[address]
	w.mu.Unlock()

	if staged && answer.Hang {
		<-r.Context().Done()
		return nil, r.Context().Err()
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

// AskedOf is the address of every request received for an address beginning with prefix, sorted.
func (w *World) AskedOf(prefix string) []string {
	var got []string
	for _, request := range w.Seen() {
		if strings.HasPrefix(request.URL, prefix) {
			got = append(got, request.URL)
		}
	}
	slices.Sort(got)
	return got
}

// Seen is every request received, in order, with a clone of its headers.
func (w *World) Seen() []Request {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Request, len(w.requests))
	for i, r := range w.requests {
		out[i] = Request{URL: r.URL, Host: r.Host, Header: r.Header.Clone()}
	}
	return out
}

// Answered is what one exchange with a route measured: its status; its outcome, the card's name for
// a 200, "none" for a 204, "unreadable" for a 200 that is not exactly a card or a failure whose
// body is not JSON, or the failure's cause; a 200's card, read strictly so a field beyond the
// card's leaves it nil; and the answer as the route wrote it.
type Answered[Card any] struct {
	Status   int
	Outcome  string
	Card     *Card
	Recorder *httptest.ResponseRecorder
}

// Refused reports whether the route refused the request as invalid parameters.
func (a Answered[Card]) Refused() bool {
	return a.Status == http.StatusBadRequest && a.Outcome == "invalid-parameters"
}

// Route is a module's route over a World's hosts, asked as the page asks it. Build one with NewRoute.
type Route[Request, Card any] struct {
	*World
	serve http.HandlerFunc
	path  string
	name  func(Card) string
}

// NewRoute is the route build makes over a new World, posted to at path; name is a card's name.
func NewRoute[Request, Card any](t TB, build func(http.RoundTripper) http.HandlerFunc, path string, name func(Card) string) *Route[Request, Card] {
	w := New(t)
	return &Route[Request, Card]{World: w, serve: build(w), path: path, name: name}
}

// Ask posts request as the page does, and measures the answer.
func (r *Route[Request, Card]) Ask(request Request) Answered[Card] {
	return r.post(context.Background(), request)
}

// AskWithin is Ask for a request carried by ctx, which the page ends when it gives up waiting.
func (r *Route[Request, Card]) AskWithin(ctx context.Context, request Request) Answered[Card] {
	return r.post(ctx, request)
}

// post posts body, encoded as JSON, carried by ctx, and measures the answer.
func (r *Route[Request, Card]) post(ctx context.Context, body any) Answered[Card] {
	r.t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		r.t.Fatalf("encoding the request: %v", err)
	}
	recorder := httptest.NewRecorder()
	r.serve(recorder, httptest.NewRequest(http.MethodPost, r.path, bytes.NewReader(encoded)).WithContext(ctx))

	got := Answered[Card]{Status: recorder.Code, Outcome: "none", Recorder: recorder}
	var card Card
	decoder := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes()))
	decoder.DisallowUnknownFields()
	switch {
	case recorder.Code == http.StatusOK && decoder.Decode(&card) == nil:
		got.Card, got.Outcome = &card, r.name(card)
	case recorder.Code == http.StatusOK:
		got.Outcome = "unreadable"
	case recorder.Code != http.StatusNoContent:
		var failure struct{ Cause string }
		if json.Unmarshal(recorder.Body.Bytes(), &failure) != nil {
			got.Outcome = "unreadable"
		} else {
			got.Outcome = failure.Cause
		}
	}
	return got
}

// Outcomes asks each request in turn and is the outcome of each.
func (r *Route[Request, Card]) Outcomes(requests ...Request) []string {
	var got []string
	for _, request := range requests {
		got = append(got, r.Ask(request).Outcome)
	}
	return got
}

// AfterKept is what posting body measured once kept has filled its place: whether kept was answered
// with a card, the answer to body, and the requests the hosts had over it. Body is a Request, or a
// map where a request needs a field left out.
func (r *Route[Request, Card]) AfterKept(kept Request, body any) (filled bool, answer Answered[Card], asked int) {
	filled = r.Ask(kept).Card != nil
	before := r.Asked("")
	answer = r.post(context.Background(), body)
	return filled, answer, r.Asked("") - before
}

// Positions is the n requests at positions 1 to n, each as at builds it.
func Positions[Request any](n int, at func(position int) Request) []Request {
	requests := make([]Request, n)
	for i := range requests {
		requests[i] = at(i + 1)
	}
	return requests
}
