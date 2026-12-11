package crafting

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The source's addresses, a deliberate pin of craftFeeds' urls and imageHost in
// crafting.go: the staged source answers only these, so a changed production
// address fails the reads that expect a project.
const (
	knittingFeedURL = "https://www.allfreeknitting.com/rss-feed"
	sewingFeedURL   = "https://www.allfreesewing.com/rss-feed"
	quiltingFeedURL = "https://www.favequilts.com/rss-feed"
	imageHostName   = "irepo.primecp.com"
	elsewhereHost   = "elsewhere.example"
)

// The one wording a craft's failure carries, whatever made it fail: a deliberate
// pin of the wording the crafting README owns, which craft.unavailable builds.
var failureMessage = map[string]string{
	"knitting": "Knitting feed unavailable",
	"sewing":   "Sewing feed unavailable",
	"quilting": "Quilting feed unavailable",
}

var feedURL = map[string]string{
	"knitting": knittingFeedURL,
	"sewing":   sewingFeedURL,
	"quilting": quiltingFeedURL,
}

var crafts = []string{"knitting", "sewing", "quilting"}

// stagedAnswer is what the staged source answers one address with.
type stagedAnswer struct {
	status   int
	body     []byte
	location string
	// after delays the answer by this much of the clock.
	after time.Duration
	// hang never answers; the request ends only when its own context does.
	hang bool
}

// stagedRequest is one request that reached the staged source.
type stagedRequest struct {
	url  string
	host string
	at   time.Time
}

// stagedSource stands in for the craft source's hosts: 404 for any address not
// staged. Every wait is on the clock or the request's context, so a synctest
// bubble's time advances across it.
type stagedSource struct {
	mu          sync.Mutex
	answers     map[string]stagedAnswer
	requests    []stagedRequest
	inFlight    map[string]int
	maxInFlight map[string]int
}

func newStagedSource() *stagedSource {
	return &stagedSource{
		answers:     map[string]stagedAnswer{},
		inFlight:    map[string]int{},
		maxInFlight: map[string]int{},
	}
}

func (s *stagedSource) answer(address string, a stagedAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.status == 0 {
		a.status = http.StatusOK
	}
	s.answers[address] = a
}

func (s *stagedSource) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	s.mu.Lock()
	s.requests = append(s.requests, stagedRequest{url: address, host: r.URL.Hostname(), at: time.Now()})
	s.inFlight[r.URL.Hostname()]++
	s.maxInFlight[r.URL.Hostname()] = max(s.maxInFlight[r.URL.Hostname()], s.inFlight[r.URL.Hostname()])
	a, staged := s.answers[address]
	s.mu.Unlock()

	done := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.inFlight[r.URL.Hostname()]--
	}

	if !staged {
		a = stagedAnswer{status: http.StatusNotFound}
	}
	if a.hang {
		<-r.Context().Done()
		done()
		return nil, r.Context().Err()
	}
	if a.after > 0 {
		select {
		case <-time.After(a.after):
		case <-r.Context().Done():
			done()
			return nil, r.Context().Err()
		}
	}

	header := http.Header{}
	if a.location != "" {
		header.Set("Location", a.location)
	}
	return &http.Response{
		StatusCode: a.status,
		Header:     header,
		Body:       &closeCounted{Reader: bytes.NewReader(a.body), closed: done},
		Request:    r,
	}, nil
}

// closeCounted ends a request's time in flight when its body is closed.
type closeCounted struct {
	io.Reader
	once   sync.Once
	closed func()
}

func (c *closeCounted) Close() error {
	c.once.Do(c.closed)
	return nil
}

// requestsTo is the requests that reached host, in the order they arrived.
func (s *stagedSource) requestsTo(host string) []stagedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []stagedRequest
	for _, r := range s.requests {
		if r.host == host {
			out = append(out, r)
		}
	}
	return out
}

// requestsFor is how many requests reached address.
func (s *stagedSource) requestsFor(address string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.requests {
		if r.url == address {
			n++
		}
	}
	return n
}

func (s *stagedSource) requestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *stagedSource) mostInFlightAt(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxInFlight[host]
}

// feedRequest and craftingRequest are the request body as it crosses the
// boundary, spelled here rather than taken from the generated type so the wire
// names are what is held.
type feedRequest struct {
	PerDay     int `json:"perDay"`
	FromNewest int `json:"fromNewest"`
}

type craftingRequest struct {
	Knitting feedRequest `json:"knitting"`
	Sewing   feedRequest `json:"sewing"`
	Quilting feedRequest `json:"quilting"`
}

// everyCraft is a request asking every craft for the same count and window.
func everyCraft(perDay, fromNewest int) craftingRequest {
	each := feedRequest{PerDay: perDay, FromNewest: fromNewest}
	return craftingRequest{Knitting: each, Sewing: each, Quilting: each}
}

// anAdmittedFeed is a count and window the bounds admit, asked of every craft a
// case does not turn on.
var anAdmittedFeed = feedRequest{PerDay: 4, FromNewest: 30}

// withFeed is a request asking craft for feed and every other craft for
// anAdmittedFeed.
func withFeed(craft string, feed feedRequest) craftingRequest {
	request := craftingRequest{Knitting: anAdmittedFeed, Sewing: anAdmittedFeed, Quilting: anAdmittedFeed}
	switch craft {
	case "knitting":
		request.Knitting = feed
	case "sewing":
		request.Sewing = feed
	case "quilting":
		request.Quilting = feed
	}
	return request
}

// encoded is the request's body as it is posted. A struct of ints always
// encodes.
func (r craftingRequest) encoded() string {
	body, _ := json.Marshal(r)
	return string(body)
}

// bodyLeavingOut is a body asking every craft but the one left out for
// anAdmittedFeed, written without that craft's key.
func bodyLeavingOut(craft string) string {
	asked := map[string]feedRequest{}
	for _, c := range crafts {
		if c != craft {
			asked[c] = anAdmittedFeed
		}
	}
	body, _ := json.Marshal(asked)
	return string(body)
}

// payloadEntry and craftingPayload are the reply as it crosses the boundary.
type payloadEntry struct {
	Available bool    `json:"available"`
	Title     *string `json:"title"`
	Photo     *string `json:"photo"`
	Message   *string `json:"message"`
}

type craftingPayload struct {
	Entries []payloadEntry `json:"entries"`
}

// readResult is one read of the route: the status, the raw body, the payload the
// body decodes to where it answered 200, and how much of the clock it took.
type readResult struct {
	status  int
	body    string
	payload craftingPayload
	took    time.Duration
	started time.Time
}

// routeFixture is the module's route over the staged source. It is built inside a
// synctest bubble, so the supplier's clock, its holds and every deadline run on
// the bubble's time.
type routeFixture struct {
	t      *testing.T
	source *stagedSource
	serve  http.HandlerFunc
	feeds  map[string][]byte
}

func newRouteFixture(t *testing.T) *routeFixture {
	t.Helper()

	source := newStagedSource()
	return &routeFixture{
		t:      t,
		source: source,
		serve:  NewRoute(source).PostApiCrafting,
		feeds:  map[string][]byte{},
	}
}

// stageFeed answers craft's feed with body.
func (f *routeFixture) stageFeed(craft string, body []byte) {
	f.feeds[craft] = body
	f.source.answer(feedURL[craft], stagedAnswer{body: body})
}

// stageProjects answers craft's feed with n projects, each with a photo on the
// image host, and answers every photo with a JPEG of its own. It returns the
// feed's candidates.
func (f *routeFixture) stageProjects(craft string, n int) []candidate {
	items := make([]feedItem, 0, n)
	for i := range n {
		items = append(items, feedItem{
			title: fmt.Sprintf("%s project %02d", strings.ToUpper(craft[:1])+craft[1:], i+1),
			photo: photoAt(fmt.Sprintf("https://%s/synthetic/%s/%02d.jpg", imageHostName, craft, i+1)),
		})
	}
	f.stageFeed(craft, rss(items...))
	cs := f.candidatesOf(craft)
	for i, c := range cs {
		f.source.answer(c.photo, stagedAnswer{body: jpegNumbered(craft, i)})
	}
	return cs
}

// stageEveryCraft stages n projects for every craft and returns each craft's
// candidates.
func (f *routeFixture) stageEveryCraft(n int) map[string][]candidate {
	staged := map[string][]candidate{}
	for _, craft := range crafts {
		staged[craft] = f.stageProjects(craft, n)
	}
	return staged
}

// failFeed answers craft's feed with status.
func (f *routeFixture) failFeed(craft string, status int) {
	f.source.answer(feedURL[craft], stagedAnswer{status: status})
}

// failEveryFeed answers every feed with a failure, so an admitted read answers
// at once with three failure entries.
func (f *routeFixture) failEveryFeed() {
	for _, craft := range crafts {
		f.failFeed(craft, http.StatusInternalServerError)
	}
}

// onlyKnitting fails the sewing and quilting feeds and returns a request asking
// knitting for perDay from its newest window, and each failed craft for one of
// one.
func (f *routeFixture) onlyKnitting(perDay, window int) craftingRequest {
	f.failFeed("sewing", http.StatusNotFound)
	f.failFeed("quilting", http.StatusNotFound)
	return craftingRequest{
		Knitting: feedRequest{PerDay: perDay, FromNewest: window},
		Sewing:   feedRequest{PerDay: 1, FromNewest: 1},
		Quilting: feedRequest{PerDay: 1, FromNewest: 1},
	}
}

func (f *routeFixture) candidatesOf(craft string) []candidate {
	f.t.Helper()

	cs, err := candidates(f.feeds[craft])
	if err != nil {
		f.t.Fatalf("the staged %s feed does not parse: %v", craft, err)
	}
	return cs
}

// todaysOrder is the order the day's shaping gives craft's staged feed for a
// window, on the backend's day as the clock stands.
func (f *routeFixture) todaysOrder(craft string, fromNewest int) []candidate {
	return dayOrder(f.candidatesOf(craft), fromNewest, backendDay(time.Now()))
}

// read posts request to the route and waits for its answer.
func (f *routeFixture) read(request craftingRequest) readResult {
	f.t.Helper()

	return f.readBody(request.encoded())
}

// assertServed reads request and fails the test unless the route answered 200.
// It runs on the test's own goroutine.
func (f *routeFixture) assertServed(request craftingRequest) readResult {
	f.t.Helper()

	got := f.read(request)
	if got.status != http.StatusOK {
		f.t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
	}
	return got
}

// readBody posts body as it is written.
func (f *routeFixture) readBody(body string) readResult {
	f.t.Helper()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/crafting", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	started := time.Now()
	f.serve(recorder, request)
	result := readResult{
		status:  recorder.Code,
		body:    recorder.Body.String(),
		took:    time.Since(started),
		started: started,
	}

	if result.status == http.StatusOK {
		decoder := json.NewDecoder(strings.NewReader(result.body))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&result.payload); err != nil {
			// Errorf rather than Fatalf: a read may run on a goroutine of its own.
			f.t.Errorf("the reply does not decode as the crafting payload: %v\n%s", err, result.body)
		}
	}
	return result
}

// titles is the titles the payload carries for craft's projects, in payload
// order. A project's craft is read from its staged title.
func (p craftingPayload) titles(craft string) []string {
	prefix := strings.ToUpper(craft[:1]) + craft[1:] + " "
	var out []string
	for _, e := range p.Entries {
		if e.Available && e.Title != nil && strings.HasPrefix(*e.Title, prefix) {
			out = append(out, *e.Title)
		}
	}
	return out
}

// photoOf is the photo the payload carries beside title, empty where none.
func (p craftingPayload) photoOf(title string) string {
	for _, e := range p.Entries {
		if e.Title != nil && *e.Title == title && e.Photo != nil {
			return *e.Photo
		}
	}
	return ""
}

// failures is the messages of the payload's failure entries, in payload order.
func (p craftingPayload) failures() []string {
	var out []string
	for _, e := range p.Entries {
		if !e.Available {
			if e.Message == nil {
				out = append(out, "<no message>")
				continue
			}
			out = append(out, *e.Message)
		}
	}
	return out
}

// sequence is the payload's entries in payload order: a project as its title,
// a failure as "failure: " and its message.
func (p craftingPayload) sequence() []string {
	out := make([]string, 0, len(p.Entries))
	for _, e := range p.Entries {
		switch {
		case e.Available && e.Title != nil:
			out = append(out, *e.Title)
		case !e.Available && e.Message != nil:
			out = append(out, "failure: "+*e.Message)
		default:
			out = append(out, fmt.Sprintf("<malformed %+v>", e))
		}
	}
	return out
}

// jpegNumbered is a JPEG body told apart from every other staged photo by its
// trailing bytes.
func jpegNumbered(craft string, i int) []byte {
	return append(slices.Clone(jpegBytes), []byte(fmt.Sprintf("%s-%02d", craft, i))...)
}

func dataURIOf(jpeg []byte) string {
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpeg)
}
