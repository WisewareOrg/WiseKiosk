package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The wire oracle: the response every contract gives through the real mux,
// asserted as exact status, headers and body bytes, with the number of calls
// that reached the stubbed source. It names no package that carries the
// request path, so it holds across a change of it.

type stubReply func(*http.Request) (*http.Response, error)

// stubUpstream replaces http.DefaultTransport. A request it has no answer for
// is an error, so a client that bypassed the swap or asked for an unexpected
// URL fails its row.
type stubUpstream struct {
	mu         sync.Mutex
	hits       int
	unexpected []string
	answer     map[string]stubReply
	keyOf      func(*http.Request) string
}

func (s *stubUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	s.hits++
	answer, ok := s.answer[s.keyOf(r)]
	if !ok {
		s.unexpected = append(s.unexpected, r.URL.String())
	}
	s.mu.Unlock()
	if !ok {
		return nil, errors.New("wire oracle: no answer for " + r.URL.String())
	}
	return answer(r)
}

func (s *stubUpstream) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits
}

func install(t *testing.T, s *stubUpstream) {
	t.Helper()
	held := http.DefaultTransport
	http.DefaultTransport = s
	t.Cleanup(func() {
		http.DefaultTransport = held
		if len(s.unexpected) > 0 {
			t.Errorf("upstream requests nothing answers for: %v", s.unexpected)
		}
	})
}

func reply(status int, body []byte) stubReply {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{}}, nil
	}
}

func failWith(err error) stubReply {
	return func(*http.Request) (*http.Response, error) { return nil, err }
}

// blocker enters, tells the test it has, and holds until released.
type blocker struct {
	entered chan struct{}
	release chan struct{}
}

func newBlocker() *blocker {
	return &blocker{entered: make(chan struct{}), release: make(chan struct{})}
}

func (b *blocker) reply(*http.Request) (*http.Response, error) {
	close(b.entered)
	<-b.release
	return nil, errors.New("wire oracle: released")
}

func wireServer() http.Handler {
	return newServer(http.NotFoundHandler(), nil)
}

func readTrimmed(t *testing.T, path string) string {
	t.Helper()
	return strings.TrimSpace(string(readBytes(t, path)))
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return b
}

// wantHeaders is the whole header map of a response: the four every response
// carries, and nothing else, plus the extras a row names.
func wantHeaders(t *testing.T, contentType string, extra map[string]string) http.Header {
	t.Helper()
	h := http.Header{
		"Content-Type":            {contentType},
		"Content-Security-Policy": {readTrimmed(t, "../internal/headers/csp.txt")},
		"Permissions-Policy":      {readTrimmed(t, "../internal/headers/permissions-policy.txt")},
		"X-Content-Type-Options":  {"nosniff"},
	}
	for k, v := range extra {
		h[k] = []string{v}
	}
	return h
}

type exchange struct {
	method string
	path   string
	body   string
	ctx    context.Context
}

func serveOnce(h http.Handler, x exchange) *httptest.ResponseRecorder {
	var rd io.Reader
	if x.body != "" {
		rd = strings.NewReader(x.body)
	}
	req := httptest.NewRequest(x.method, x.path, rd)
	if x.ctx != nil {
		req = req.WithContext(x.ctx)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// cancelledAfter sends x with a context it cancels only once the stub has
// been entered, and returns the answer.
func cancelledAfter(h http.Handler, x exchange, b *blocker) *httptest.ResponseRecorder {
	ctx, cancel := context.WithCancel(context.Background())
	x.ctx = ctx
	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- serveOnce(h, x) }()
	<-b.entered
	cancel()
	return <-done
}

// check asserts a recorded response against the whole of its wire form and
// the hits the stub has seen in total so far.
func check(t *testing.T, rec *httptest.ResponseRecorder, status int, header http.Header, body string, stub *stubUpstream, hits int) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status = %d, want %d (body %q)", rec.Code, status, rec.Body.String())
	}
	if got := rec.Body.String(); got != body {
		t.Errorf("body = %q, want %q", got, body)
	}
	got := rec.Result().Header
	if !maps.EqualFunc(got, header, func(a, b []string) bool { return strings.Join(a, "\x00") == strings.Join(b, "\x00") }) {
		t.Errorf("headers = %v, want %v", got, header)
	}
	if got := stub.count(); got != hits {
		t.Errorf("upstream calls so far = %d, want %d", got, hits)
	}
}

const (
	jsonType = "application/json"

	invalidBody = `{"cause":"invalid-parameters","message":"the request body could not be read as this source's parameters"}`

	weatherSuccessBody = `{"current":{"apparentTemp":109.5,"humidity":62,"isDay":true,"temp":97.3,"weatherCode":0,"windSpeed":8.2},"daily":[{"max":104.6,"min":87.4,"precipProbability":0,"time":"2026-09-02T00:00:00+04:00","weatherCode":3},{"max":107.5,"min":88.2,"precipProbability":12,"time":"2026-09-03T00:00:00+04:00","weatherCode":1},{"max":107.5,"min":87.7,"precipProbability":51,"time":"2026-09-04T00:00:00+04:00","weatherCode":51},{"max":107.1,"min":90,"precipProbability":2,"time":"2026-09-05T00:00:00+04:00","weatherCode":1},{"max":104.7,"min":88,"precipProbability":2,"time":"2026-09-06T00:00:00+04:00","weatherCode":0}],"hourly":[{"isDay":true,"precipProbability":0,"temp":96,"time":"2026-09-01T18:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":94.6,"time":"2026-09-01T19:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":94.1,"time":"2026-09-01T20:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":93.6,"time":"2026-09-01T21:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":93.1,"time":"2026-09-01T22:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":92.7,"time":"2026-09-01T23:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":92.2,"time":"2026-09-02T00:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":91.8,"time":"2026-09-02T01:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":91.4,"time":"2026-09-02T02:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":91,"time":"2026-09-02T03:00:00+04:00","weatherCode":0},{"isDay":false,"precipProbability":0,"temp":90.7,"time":"2026-09-02T04:00:00+04:00","weatherCode":0},{"isDay":true,"precipProbability":0,"temp":91.5,"time":"2026-09-02T05:00:00+04:00","weatherCode":0}]}`
)

func weatherBody(lat string) string { return `{"lat":` + lat + `,"lon":20}` }

func padTo(body string, n int) string { return body + strings.Repeat(" ", n-len(body)) }

func weatherOutcome(cause, message string) string {
	return `{"cause":"` + cause + `","message":"` + message + `","module":"weather"}`
}

func TestWeatherWire(t *testing.T) {
	forecast := readBytes(t, "../internal/modules/weather/testdata/open-meteo-forecast.json")
	shutdown := newBlocker()
	stub := &stubUpstream{
		keyOf: func(r *http.Request) string { return r.URL.Query().Get("latitude") },
		answer: map[string]stubReply{
			"10": reply(200, forecast),
			"90": reply(200, forecast),
			"11": failWith(errors.New("stub: refused")),
			"12": failWith(context.DeadlineExceeded),
			"13": reply(503, nil),
			"14": reply(200, make([]byte, 17<<10)),
			"15": reply(200, []byte("not json")),
			"16": shutdown.reply,
		},
	}
	for i := 0; i < 20; i++ {
		stub.answer[strconv.Itoa(30+i)] = reply(200, forecast)
	}
	install(t, stub)
	h := wireServer()
	post := func(body string) exchange {
		return exchange{method: http.MethodPost, path: "/api/weather", body: body}
	}
	rejected := func(message string) string {
		return `{"cause":"invalid-parameters","message":"` + message + `"}`
	}

	rows := []struct {
		name   string
		do     func() *httptest.ResponseRecorder
		status int
		body   string
		hits   int
	}{
		{"unknown field rejected", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"lat":10,"lon":20,"altitude":10}`))
		}, 400, invalidBody, 0},
		{"body over 1 KiB rejected", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(padTo(weatherBody("10"), 1025)))
		}, 400, invalidBody, 0},
		{"missing coordinate rejected", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"lat":10}`))
		}, 400, rejected("the request must name both a latitude and a longitude"), 0},
		{"outside the constraint rejected", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"lat":90.1,"lon":0}`))
		}, 400, rejected("the latitude must be between -90 and 90 degrees"), 0},
		{"success", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(weatherBody("10")))
		}, 200, weatherSuccessBody, 1},
		{"1 KiB edge accepted from cache", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(padTo(weatherBody("10"), 1024)))
		}, 200, weatherSuccessBody, 1},
		{"constraint edge accepted", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"lat":90,"lon":180}`))
		}, 200, weatherSuccessBody, 2},
		{"unreachable", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(weatherBody("11")))
		}, 502, weatherOutcome("unreachable", "the source could not be reached"), 3},
		{"timeout", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(weatherBody("12")))
		}, 504, weatherOutcome("timeout", "the source did not answer in time"), 4},
		{"upstream status", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(weatherBody("13")))
		}, 502, weatherOutcome("upstream-status", "the source answered with status 503"), 5},
		{"oversize", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(weatherBody("14")))
		}, 502, weatherOutcome("oversize", "the source's response was larger than this route accepts"), 6},
		{"malformed payload", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(weatherBody("15")))
		}, 502, weatherOutcome("malformed-payload", "the source's response could not be read as this module's payload"), 7},
		{"shutting down", func() *httptest.ResponseRecorder {
			t.Cleanup(func() { close(shutdown.release) })
			return cancelledAfter(h, post(weatherBody("16")), shutdown)
		}, 503, weatherOutcome("shutting-down", "this backend stopped serving before this source could answer"), 8},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			check(t, row.do(), row.status, wantHeaders(t, jsonType, nil), row.body, stub, row.hits)
		})
	}

	t.Run("rate limited", func(t *testing.T) {
		for i := 0; i < 20; i++ {
			before := stub.count()
			rec := serveOnce(h, post(weatherBody(strconv.Itoa(30+i))))
			if rec.Code != http.StatusTooManyRequests {
				continue
			}
			if before != 8 {
				t.Errorf("first 429 came after %d upstream calls, want 8", before)
			}
			check(t, rec, 429, wantHeaders(t, jsonType, nil),
				`{"cause":"rate-limited","message":"this source is being asked for more often than its limit allows"}`, stub, 8)
			return
		}
		t.Fatal("no request was rate limited")
	})
}

const (
	parkMK   = "75ea578a-adc8-4116-a54d-dccb60765ef9"
	parkEP   = "47f90d2c-e191-4239-a466-5892ef59a88b"
	parkHS   = "288747d1-8b4f-4a64-867e-ea7c9b27bad8"
	parkAK   = "1c84a229-8862-4648-9c71-378ddd2c7693"
	parkPath = "/api/park-wait-times"
)

func TestParkWire(t *testing.T) {
	live := readBytes(t, "../internal/modules/park_wait_times/testdata/mk-live.json")
	schedule := readBytes(t, "../internal/modules/park_wait_times/testdata/mk-schedule.json")
	shutdown := newBlocker()
	stub := &stubUpstream{
		keyOf: func(r *http.Request) string { return r.URL.Path },
		answer: map[string]stubReply{
			"/v1/entity/" + parkMK + "/live":     reply(200, live),
			"/v1/entity/" + parkMK + "/schedule": reply(200, schedule),
			"/v1/entity/" + parkEP + "/live":     reply(404, nil),
			"/v1/entity/" + parkHS + "/live":     reply(503, nil),
			"/v1/entity/" + parkAK + "/live":     shutdown.reply,
		},
	}
	install(t, stub)
	h := wireServer()
	post := func(body string) exchange {
		return exchange{method: http.MethodPost, path: parkPath, body: body}
	}
	mk := `{"parks":["Magic Kingdom"]}`
	const noPark = `{"cause":"invalid-parameters","message":"the request must name at least one park"}`
	const successBody = `{"parks":[{"available":true,"name":"Magic Kingdom","rides":[{"name":"Mad Tea Party","state":"Operating","waitMinutes":10},{"name":"Seven Dwarfs Mine Train","state":"Operating","waitMinutes":25},{"name":"The Barnstormer","state":"Operating","waitMinutes":5}]}]}`

	rows := []struct {
		name   string
		do     func() *httptest.ResponseRecorder
		status int
		body   string
		hits   int
	}{
		{"unknown field rejected", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"parks":["Magic Kingdom"],"region":"orlando"}`))
		}, 400, invalidBody, 0},
		{"body over 1 KiB rejected", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(padTo(mk, 1025)))
		}, 400, invalidBody, 0},
		{"names no park rejected", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"parks":[]}`))
		}, 400, noPark, 0},
		{"success", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(mk))
		}, 200, successBody, 2},
		{"1 KiB edge accepted from cache", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(padTo(mk, 1024)))
		}, 200, successBody, 2},
		{"no such park", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"parks":["Epcot"]}`))
		}, 200, `{"parks":[{"available":false,"message":"the source has no such park","name":"Epcot"}]}`, 3},
		{"other failure", func() *httptest.ResponseRecorder {
			return serveOnce(h, post(`{"parks":["Hollywood Studios"]}`))
		}, 200, `{"parks":[{"available":false,"message":"the source answered with status 503","name":"Hollywood Studios"}]}`, 4},
		{"shutting down", func() *httptest.ResponseRecorder {
			t.Cleanup(func() { close(shutdown.release) })
			return cancelledAfter(h, post(`{"parks":["Animal Kingdom"]}`), shutdown)
		}, 503, `{"cause":"shutting-down","message":"this backend stopped serving before this source could answer","module":"park_wait_times"}`, 5},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			check(t, row.do(), row.status, wantHeaders(t, jsonType, nil), row.body, stub, row.hits)
		})
	}
}

func TestHealthWire(t *testing.T) {
	stub := &stubUpstream{keyOf: func(r *http.Request) string { return r.URL.String() }}
	install(t, stub)
	rec := serveOnce(wireServer(), exchange{method: http.MethodGet, path: "/healthz"})
	check(t, rec, 200, wantHeaders(t, "text/plain; charset=utf-8", nil), "", stub, 0)
}

func TestFallbackWire(t *testing.T) {
	stub := &stubUpstream{keyOf: func(r *http.Request) string { return r.URL.String() }}
	install(t, stub)
	h := wireServer()
	rows := []struct {
		name   string
		method string
		path   string
		status int
		extra  map[string]string
		body   string
	}{
		{"unknown api path", http.MethodGet, "/api/nope", 404, nil,
			`{"cause":"unknown-source","message":"this backend serves no such source"}`},
		{"wrong method", http.MethodGet, parkPath, 405, map[string]string{"Allow": "POST"},
			`{"cause":"method-not-allowed","message":"this source answers POST only"}`},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			rec := serveOnce(h, exchange{method: row.method, path: row.path})
			check(t, rec, row.status, wantHeaders(t, jsonType, row.extra), row.body, stub, 0)
		})
	}
}
