package crafting

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
)

// served is one staged answer. A zero status means 200.
type served struct {
	body     []byte
	declared string
	status   int
}

// hosts is every host the module may call, as one transport.
type hosts struct {
	mu      sync.Mutex
	answers map[string]served
	asks    map[string]int
	gates   map[string]chan struct{}
	dims    map[string]extent
	photos  int
	t       *testing.T
}

// newHosts is each craft's feed of six plain posts, titled by the craft's initial, and each post's
// photo, a decodable JPEG whose dimensions no other staged photo has and whose shorter side is at
// least 30. t owns its cleanups.
func newHosts(t *testing.T) *hosts {
	h := &hosts{
		answers: map[string]served{},
		asks:    map[string]int{},
		gates:   map[string]chan struct{}{},
		dims:    map[string]extent{},
		t:       t,
	}
	for _, c := range crafts {
		items := plainItems(string(c.key[:1]), 6)
		h.answers[c.feedURL] = served{body: feed(items...)}
		for _, item := range items {
			h.photo(item.title)
		}
	}
	return h
}

// photo registers a photo for a title, with dimensions no other staged photo has.
func (h *hosts) photo(title string) {
	h.photos++
	size := extent{width: 64 + h.photos, height: 48 + h.photos}
	h.dims[title] = size
	h.answers[photoURL(title)] = served{body: encoded("image/jpeg", size.width, size.height), declared: "image/jpeg"}
}

// serve stages the answer the host gives for address, under the lock the exchanges read it by.
func (h *hosts) serve(address string, answer served) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answers[address] = answer
}

// hold keeps the answer for address from being given until release is called. Release is also
// registered on the test that built the hosts, so a failing case cannot leave a bubble deadlocked.
func (h *hosts) hold(address string) (release func()) {
	gate := make(chan struct{})
	h.mu.Lock()
	h.gates[address] = gate
	h.mu.Unlock()
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	h.t.Cleanup(release)
	return release
}

func (h *hosts) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	h.mu.Lock()
	h.asks[address]++
	answer, staged := h.answers[address]
	gate := h.gates[address]
	h.mu.Unlock()

	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	status := answer.status
	switch {
	case status != 0:
	case staged:
		status = http.StatusOK
	default:
		status = http.StatusNotFound
	}
	header := http.Header{}
	if answer.declared != "" {
		header.Set("Content-Type", answer.declared)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(answer.body))}, nil
}

// shown is a card as the page would be given it.
type shown struct {
	title        string
	declaredType string
	photo        decodedImage
}

// answered is what one exchange measured.
type answered struct {
	status     int
	cause      string
	unreadable string
	card       *shown
}

// outcome is the title for a 200, "none" for a 204, or the failure's cause.
func (a answered) outcome() string {
	switch {
	case a.status == http.StatusNoContent:
		return "none"
	case a.status == http.StatusOK && a.card != nil:
		return a.card.title
	case a.status == http.StatusOK:
		return "unreadable: " + a.unreadable
	}
	return a.cause
}

// world is the fixture: the hosts and the route built over them.
type world struct {
	hosts *hosts
	route http.Handler
}

// newWorld builds the module's route over the hosts, as the assembly does.
func newWorld(t *testing.T) *world {
	h := newHosts(t)
	return &world{hosts: h, route: http.HandlerFunc(NewRoute(h).PostApiCrafting)}
}

func (w *world) exchange(ctx context.Context, request any) answered {
	body, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	recorder := httptest.NewRecorder()
	w.route.ServeHTTP(recorder, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/crafting", bytes.NewReader(body)))

	got := answered{status: recorder.Code}
	switch recorder.Code {
	case http.StatusOK:
		var payload boundary.CraftingPayload
		decoder := json.NewDecoder(recorder.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			got.unreadable = err.Error()
			return got
		}
		got.card = &shown{title: payload.Title, declaredType: string(payload.MediaType), photo: decode(payload.Photo)}
	case http.StatusNoContent:
	default:
		var failure struct{ Cause string }
		_ = json.Unmarshal(recorder.Body.Bytes(), &failure)
		got.cause = failure.Cause
	}
	return got
}

func (w *world) ask(request boundary.CraftingRequest) answered {
	return w.exchange(context.Background(), request)
}

func (w *world) askWithin(ctx context.Context, request boundary.CraftingRequest) answered {
	return w.exchange(ctx, request)
}

func (w *world) post(body any) answered { return w.exchange(context.Background(), body) }

// stagePhoto sets the photo the image host serves for knitting's first post.
func (w *world) stagePhoto(photo served) {
	w.hosts.serve(photoURL("k1"), photo)
}

func (w *world) asked(address string) int {
	w.hosts.mu.Lock()
	defer w.hosts.mu.Unlock()
	return w.hosts.asks[address]
}

func (w *world) total() int {
	w.hosts.mu.Lock()
	defer w.hosts.mu.Unlock()
	total := 0
	for _, n := range w.hosts.asks {
		total += n
	}
	return total
}

// paddedTo adds a tEXt chunk before IEND so a decodable PNG is exactly n bytes.
func paddedTo(png []byte, n int) []byte {
	data := append([]byte("k\x00"), bytes.Repeat([]byte("x"), n-len(png)-12-2)...)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	chunk = append(chunk, "tEXt"...)
	chunk = append(chunk, data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	iend := len(png) - 12
	out := append(bytes.Clone(png[:iend]), chunk...)
	return append(out, png[iend:]...)
}

// requestsFor is the requests for positions 1..n of a craft at window, each at ownSize.
func requestsFor(craft boundary.CraftingCraft, n, window int) []boundary.CraftingRequest {
	requests := make([]boundary.CraftingRequest, n)
	for i := range requests {
		requests[i] = boundary.CraftingRequest{Craft: craft, Position: i + 1, FromNewest: window, Size: ownSize}
	}
	return requests
}

// everyCraft is requestsFor each craft in module order, at window n.
func everyCraft(n int) []boundary.CraftingRequest {
	var requests []boundary.CraftingRequest
	for _, c := range crafts {
		requests = append(requests, requestsFor(c.key, n, n)...)
	}
	return requests
}

func assertInvalidPlace(t *testing.T, a answered) {
	t.Helper()
	if a.status != http.StatusBadRequest || a.cause != "invalid-parameters" {
		t.Errorf("answered status %d cause %q, want 400 invalid-parameters", a.status, a.cause)
	}
}

func TestTST094_ARequestOutsideItsBoundsIsRejectedBeforeAnythingIsAskedOrAnswered(t *testing.T) {
	t.Run("the backend's judgement", func(t *testing.T) {
		for _, c := range crafts {
			for _, row := range []struct {
				position, window int
				admitted         bool
			}{
				{1, 1, true}, {16, 16, true}, {1, 50, true},
				{0, 5, false}, {17, 30, false}, {1, 0, false}, {4, 51, false}, {5, 4, false},
			} {
				_, err := validatePlace(boundary.CraftingRequest{Craft: c.key, Position: row.position, FromNewest: row.window, Size: 1})
				if (err == nil) != row.admitted {
					t.Errorf("%s position %d window %d: err = %v, want admitted %t", c.key, row.position, row.window, err, row.admitted)
				}
			}
		}
		if _, err := validatePlace(boundary.CraftingRequest{Craft: "crochet", Position: 1, FromNewest: 1, Size: 1}); err == nil {
			t.Error("a craft the module does not carry was admitted")
		}
	})

	t.Run("at the route", func(t *testing.T) {
		for _, held := range []bool{false, true} {
			for name, body := range map[string]any{
				"size 0":             boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 0},
				"no size":            map[string]any{"craft": "knitting", "position": 1, "fromNewest": 1},
				"place 0":            boundary.CraftingRequest{Craft: boundary.Knitting, Position: 0, FromNewest: 5, Size: 60},
				"place 17":           boundary.CraftingRequest{Craft: boundary.Knitting, Position: 17, FromNewest: 30, Size: 60},
				"window 0":           boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 0, Size: 60},
				"window 51":          boundary.CraftingRequest{Craft: boundary.Knitting, Position: 4, FromNewest: 51, Size: 60},
				"window below place": boundary.CraftingRequest{Craft: boundary.Knitting, Position: 5, FromNewest: 4, Size: 60},
			} {
				t.Run(fmt.Sprintf("%s, place held %t", name, held), func(t *testing.T) {
					w := newWorld(t)
					if held {
						if a := w.ask(boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 60}); a.status != http.StatusOK {
							t.Fatalf("filling the place answered %d, want 200", a.status)
						}
					}
					before := w.total()

					a := w.post(body)

					assertInvalidPlace(t, a)
					if after := w.total(); after != before {
						t.Errorf("%d requests reached the hosts after the post, want none", after-before)
					}
				})
			}
		}
	})

	t.Run("size 1 is admitted", func(t *testing.T) {
		a := newWorld(t).ask(boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 1})

		if a.status != http.StatusOK || a.card == nil {
			t.Fatalf("answered status %d card %v, want 200 with a card", a.status, a.card)
		}
		if a.card.title != "k1" {
			t.Errorf("card is %q, want k1", a.card.title)
		}
		if got := a.card.photo.shorter(); got != 1 {
			t.Errorf("shorter side = %d, want 1", got)
		}
	})
}

// FuzzValidatePlace drives validatePlace with a craft, a position, a window and a size
// (`check-fuzz`, docs/CI.md § Backend fuzz) and asserts it returns without panicking or hanging.
func FuzzValidatePlace(f *testing.F) {
	f.Add("knitting", 1, 1, 1)
	f.Add("crochet", 0, -1, 0)

	f.Fuzz(func(t *testing.T, craft string, position, fromNewest, size int) {
		fuzztest.RunWithin(t, "FuzzValidatePlace", func() error {
			_, _ = validatePlace(boundary.CraftingRequest{Craft: boundary.CraftingCraft(craft), Position: position, FromNewest: fromNewest, Size: size})
			return nil
		})
	})
}

func TestTST101_APhotoIsServedOnlyWhereItsBytesAreAJPEGOrPNGWithinTheCeiling(t *testing.T) {
	png := encoded("image/png", 80, 60)
	for _, row := range []struct {
		name       string
		photo      served
		wantType   string
		wantFormat string
		wantCause  string
	}{
		{"a JPEG", served{body: encoded("image/jpeg", 80, 60), declared: "image/jpeg"}, "image/jpeg", "jpeg", ""},
		{"a PNG", served{body: png, declared: "image/png"}, "image/png", "png", ""},
		{"a PNG declared as a JPEG", served{body: png, declared: "image/jpeg"}, "image/png", "png", ""},
		{"an SVG", served{body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), declared: "image/svg+xml"}, "", "", "malformed-payload"},
		{"a GIF declared as a JPEG", served{body: []byte("GIF89a not a picture"), declared: "image/jpeg"}, "", "", "malformed-payload"},
		{"a WebP", served{body: []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), declared: "image/webp"}, "", "", "malformed-payload"},
		{"an empty body", served{declared: "image/jpeg"}, "", "", "malformed-payload"},
		{"shorter than a JPEG's opening", served{body: []byte("\xFF\xD8"), declared: "image/jpeg"}, "", "", "malformed-payload"},
		{"shorter than a PNG's opening", served{body: []byte("\x89PN"), declared: "image/png"}, "", "", "malformed-payload"},
		{"a PNG one byte over the download ceiling", served{body: paddedTo(png, 2_359_297), declared: "image/png"}, "", "", "oversize"},
		{"a PNG at the download ceiling", served{body: paddedTo(png, 2_359_296), declared: "image/png"}, "image/png", "png", ""},
		{"a photo refused by its status", served{body: png, declared: "image/png", status: http.StatusInternalServerError}, "", "", "upstream-status"},
	} {
		t.Run(row.name, func(t *testing.T) {
			w := newWorld(t)
			w.stagePhoto(row.photo)

			first := w.ask(boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 60})
			w.ask(boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 60})

			if row.wantCause != "" {
				if first.cause != row.wantCause {
					t.Errorf("cause = %q (status %d), want %q", first.cause, first.status, row.wantCause)
				}
				if got := w.asked(photoURL("k1")); got != 2 {
					t.Errorf("k1's photo was asked %d times, want 2: a refused photo holds nothing", got)
				}
				return
			}
			if first.card == nil {
				t.Fatalf("status %d unreadable %q, want a card", first.status, first.unreadable)
			}
			if first.card.declaredType != row.wantType {
				t.Errorf("card declares %q, want %q", first.card.declaredType, row.wantType)
			}
			if first.card.photo.format != row.wantFormat {
				t.Errorf("card decodes as %q, want %q", first.card.photo.format, row.wantFormat)
			}
			if got := w.asked(photoURL("k1")); got != 1 {
				t.Errorf("k1's photo was asked %d times, want 1: a served photo is held", got)
			}
		})
	}
}

func TestTST123_AHeldProjectIsAnsweredForItsPlaceWithNothingAskedOfItsFeed(t *testing.T) {
	const filled = 20
	feedAsks := func(w *world) int {
		total := 0
		for _, c := range crafts {
			total += w.asked(c.feedURL)
		}
		return total
	}
	for _, row := range []struct {
		name      string
		change    func(w *world)
		request   boundary.CraftingRequest
		titles    []string
		feedAsks  int
		photoAsks int
	}{
		{"a smaller size", func(*world) {}, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 10}, []string{"k1"}, 0, 0},
		{"a larger size", func(*world) {}, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 80}, []string{"k1"}, 0, 0},
		{"another window", func(*world) {}, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 6, Size: filled}, []string{"k1"}, 0, 0},
		{"a minute short of 24 h", func(*world) { time.Sleep(24*time.Hour - time.Minute) }, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: filled}, []string{"k1"}, 0, 0},
		{"another place after the feed changed", func(w *world) {
			var items []feedItem
			for _, title := range []string{"n1", "n2", "n3", "n4", "n5", "n6"} {
				items = append(items, feedItem{title: title})
				w.hosts.photo(title)
			}
			w.hosts.serve(crafts[0].feedURL, served{body: feed(items...)})
		}, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 2, FromNewest: 2, Size: filled}, []string{"n1", "n2"}, 1, 1},
		{"a minute past 24 h", func(*world) { time.Sleep(24*time.Hour + time.Minute) }, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: filled}, []string{"k1"}, 1, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				if a := w.ask(boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: filled}); a.card == nil || a.card.title != "k1" {
					t.Fatalf("filling the place answered %+v, want k1", a)
				}
				feedBefore, photoBefore := feedAsks(w), w.total()-feedAsks(w)
				row.change(w)

				a := w.ask(row.request)

				if a.status != http.StatusOK || a.card == nil {
					t.Fatalf("answered status %d unreadable %q, want a card", a.status, a.unreadable)
				}
				if !slices.Contains(row.titles, a.card.title) {
					t.Errorf("title = %q, want one of %v", a.card.title, row.titles)
				}
				if shorter := a.card.photo.shorter(); shorter != filled {
					t.Errorf("shorter side = %d, want %d: the card keeps the size the first request asked", shorter, filled)
				}
				if got := feedAsks(w) - feedBefore; got != row.feedAsks {
					t.Errorf("feed asks since the fill = %d, want %d", got, row.feedAsks)
				}
				if got := w.total() - feedAsks(w) - photoBefore; got != row.photoAsks {
					t.Errorf("photo asks since the fill = %d, want %d", got, row.photoAsks)
				}
			})
		})
	}
}

func TestTST102_EachPlaceIsAnsweredWithAPostOfItsOwnCraftsWindowAndThatPostsOwnPhoto(t *testing.T) {
	k, s := boundary.Knitting, boundary.Sewing
	knittingFeed := crafts[0].feedURL
	onlyK1 := func(h *hosts) { h.serve(knittingFeed, served{body: feed(feedItem{title: "k1"})}) }
	var hostile []feedItem
	for i, address := range hostileAddresses {
		hostile = append(hostile, feedItem{title: "h" + string(rune('1'+i)), photo: address})
	}
	for _, row := range []struct {
		name     string
		stage    func(h *hosts)
		asks     []boundary.CraftingRequest
		want     []string
		feedAsks int
	}{
		{"a window as long as the places", func(*hosts) {}, requestsFor(k, 4, 4), []string{"k1", "k2", "k3", "k4"}, 4},
		{"a window longer than the feed", func(*hosts) {}, requestsFor(k, 6, 12), []string{"k1", "k2", "k3", "k4", "k5", "k6"}, 6},
		{"a feed of one post", onlyK1, []boundary.CraftingRequest{
			{Craft: k, Position: 1, FromNewest: 1, Size: ownSize}, {Craft: k, Position: 2, FromNewest: 2, Size: ownSize},
		}, []string{"k1", "none"}, 2},
		{"another craft's feed names the same post", func(h *hosts) {
			onlyK1(h)
			h.serve(crafts[1].feedURL, served{body: feed(feedItem{title: "k1"})})
		}, []boundary.CraftingRequest{
			{Craft: k, Position: 1, FromNewest: 1, Size: ownSize}, {Craft: s, Position: 1, FromNewest: 1, Size: ownSize},
		}, []string{"k1", "none"}, 1},
		{"a feed naming photos off the image host", func(h *hosts) {
			h.serve(knittingFeed, served{body: feed(append([]feedItem{{title: "k1"}}, hostile...)...)})
		}, requestsFor(k, 10, 10), []string{"k1", "none", "none", "none", "none", "none", "none", "none", "none", "none"}, 10},
		{"its feed refused", func(h *hosts) { h.serve(knittingFeed, served{status: http.StatusInternalServerError}) },
			everyCraft(2), []string{"s1", "s2", "q1", "q2", "upstream-status", "upstream-status"}, 1},
		{"its feed does not parse", func(h *hosts) { h.serve(knittingFeed, served{body: []byte("not a feed")}) },
			everyCraft(2), []string{"s1", "s2", "q1", "q2", "malformed-payload", "malformed-payload"}, 2},
		{"its feed read empty", func(h *hosts) { h.serve(knittingFeed, served{body: feed()}) },
			everyCraft(2), []string{"s1", "s2", "q1", "q2", "none", "none"}, 2},
	} {
		t.Run(row.name, func(t *testing.T) {
			w := newWorld(t)
			row.stage(w.hosts)

			var answers []answered
			for _, request := range row.asks {
				answers = append(answers, w.ask(request))
			}

			var got []string
			asked := map[string]bool{}
			for _, a := range answers {
				got = append(got, a.outcome())
				if a.card == nil {
					continue
				}
				asked[photoURL(a.card.title)] = true
				if want := w.hosts.dims[a.card.title]; a.card.photo.extent != want {
					t.Errorf("%s: photo is %+v, want its own %+v", a.card.title, a.card.photo.extent, want)
				}
			}

			slices.Sort(got)
			want := slices.Sorted(slices.Values(row.want))
			if !slices.Equal(got, want) {
				t.Errorf("outcomes = %v, want %v", got, want)
			}
			feeds := map[string]bool{}
			for _, c := range crafts {
				feeds[c.feedURL] = true
			}
			for address, n := range w.hosts.asks {
				switch {
				case feeds[address]:
				case !asked[address]:
					t.Errorf("%s was asked, though no answered card is its photo", address)
				case n != 1:
					t.Errorf("%s was asked %d times, want once", address, n)
				}
			}
			if got := w.asked(knittingFeed); got != row.feedAsks {
				t.Errorf("the knitting feed was asked %d times, want %d", got, row.feedAsks)
			}
		})
	}
}

func TestTST120_RequestsAtOnceForOnePlaceShareOneFillSizedByTheFirst(t *testing.T) {
	for _, firstGivesUp := range []bool{false, true} {
		name := "the first stays"
		if firstGivesUp {
			name = "the first gives up"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.stagePhoto(served{body: encoded("image/jpeg", 400, 300), declared: "image/jpeg"})
				release := w.hosts.hold(photoURL("k1"))

				var first, second answered
				var done sync.WaitGroup
				ctx1, cancel1 := context.WithCancel(context.Background())
				defer cancel1()
				done.Go(func() {
					first = w.askWithin(ctx1, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 30})
				})
				synctest.Wait()
				done.Go(func() {
					second = w.ask(boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 60})
				})
				synctest.Wait()
				if firstGivesUp {
					cancel1()
					synctest.Wait()
				}
				release()
				done.Wait()
				third := w.ask(boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: 90})

				shorter := func(a answered) int {
					if a.card == nil {
						return -1
					}
					return a.card.photo.shorter()
				}
				if got := shorter(second); got != 30 {
					t.Errorf("second's shorter side = %d (status %d), want 30", got, second.status)
				}
				if got := shorter(third); got != 30 {
					t.Errorf("third's shorter side = %d (status %d), want 30", got, third.status)
				}
				if got := shorter(first); !firstGivesUp && got != 30 {
					t.Errorf("first's shorter side = %d (status %d), want 30", got, first.status)
				}
				if got := w.asked(photoURL("k1")); got != 1 {
					t.Errorf("k1's photo was asked %d times, want 1", got)
				}
				if got := w.asked(crafts[0].feedURL); got != 1 {
					t.Errorf("the knitting feed was asked %d times, want 1", got)
				}
			})
		})
	}
}
