package crafting

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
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

// world is the fixture: every host the module may call, as one transport, and the module's route
// built over it as the assembly builds it. Each craft's feed is six plain posts titled by the
// craft's initial.
type world struct {
	mu      sync.Mutex
	answers map[string]served
	asks    map[string]int
	dims    map[string]extent
	gate    chan struct{}
	route   http.HandlerFunc
}

func newWorld() *world {
	w := &world{answers: map[string]served{}, asks: map[string]int{}, dims: map[string]extent{}}
	for _, c := range crafts {
		w.stageFeed(c.feedURL, plainItems(string(c.key[:1]), 6)...)
	}
	w.route = NewRoute(w).PostApiCrafting
	return w
}

// serve stages the answer the host gives for address, under the lock the exchanges read it by.
func (w *world) serve(address string, answer served) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.answers[address] = answer
}

// stageFeed serves items as the feed at address, and each post's photo as a decodable JPEG whose
// dimensions no other staged photo has and whose shorter side is at least 30.
func (w *world) stageFeed(address string, items ...feedItem) {
	w.serve(address, served{body: feed(items...)})
	for _, item := range items {
		size := extent{width: 65 + len(w.dims), height: 49 + len(w.dims)}
		w.dims[item.title] = size
		w.serve(photoURL(item.title), served{body: encoded("image/jpeg", size.width, size.height), declared: "image/jpeg"})
	}
}

// hold keeps every answer from being given until the returned release is called.
func (w *world) hold() (release func()) {
	w.gate = make(chan struct{})
	return sync.OnceFunc(func() { close(w.gate) })
}

func (w *world) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	w.mu.Lock()
	w.asks[address]++
	answer, staged := w.answers[address]
	w.mu.Unlock()

	if w.gate != nil {
		select {
		case <-w.gate:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	status := http.StatusNotFound
	if staged {
		status = cmp.Or(answer.status, http.StatusOK)
	}
	header := http.Header{"Content-Type": {answer.declared}}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(answer.body))}, nil
}

// tally is the requests the hosts have had so far, feeds and photos apart.
type tally struct{ feeds, photos int }

func (w *world) tally() tally {
	w.mu.Lock()
	defer w.mu.Unlock()
	var got tally
	for address, n := range w.asks {
		if isFeed(address) {
			got.feeds += n
		} else {
			got.photos += n
		}
	}
	return got
}

func (w *world) asked(address string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.asks[address]
}

func isFeed(address string) bool {
	return slices.ContainsFunc(crafts, func(c craft) bool { return c.feedURL == address })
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

// ask posts body to the route as the page does, and measures the answer.
func (w *world) ask(body any) answered { return w.askWithin(context.Background(), body) }

func (w *world) askWithin(ctx context.Context, body any) answered {
	encoded, _ := json.Marshal(body)
	recorder := httptest.NewRecorder()
	w.route(recorder, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/crafting", bytes.NewReader(encoded)))

	got := answered{status: recorder.Code}
	if recorder.Code != http.StatusOK {
		var failure struct{ Cause string }
		_ = json.Unmarshal(recorder.Body.Bytes(), &failure)
		got.cause = failure.Cause
		return got
	}
	var payload boundary.CraftingPayload
	decoder := json.NewDecoder(recorder.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		got.unreadable = err.Error()
		return got
	}
	got.card = &shown{title: payload.Title, declaredType: string(payload.MediaType), photo: decode(payload.Photo)}
	return got
}

// knittingFirst is the request for knitting's first place from a window of one, at size.
func knittingFirst(size int) boundary.CraftingRequest {
	return boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 1, Size: size}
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

func TestTST094_ARequestOutsideItsBoundsIsRejectedBeforeAnythingIsAskedOrAnswered(t *testing.T) {
	rows := []struct {
		name     string
		body     map[string]any
		admitted bool
	}{
		{"place 1, window 1, size 1", map[string]any{"position": 1, "fromNewest": 1, "size": 1}, true},
		{"place 16, window 16", map[string]any{"position": 16, "fromNewest": 16, "size": 60}, true},
		{"place 1, window 50", map[string]any{"position": 1, "fromNewest": 50, "size": 60}, true},
		{"place 0", map[string]any{"position": 0, "fromNewest": 5, "size": 60}, false},
		{"place 17", map[string]any{"position": 17, "fromNewest": 30, "size": 60}, false},
		{"window 0", map[string]any{"position": 1, "fromNewest": 0, "size": 60}, false},
		{"window 51", map[string]any{"position": 4, "fromNewest": 51, "size": 60}, false},
		{"window below place", map[string]any{"position": 5, "fromNewest": 4, "size": 60}, false},
		{"size 0", map[string]any{"position": 1, "fromNewest": 1, "size": 0}, false},
		{"no size", map[string]any{"position": 1, "fromNewest": 1}, false},
	}
	for _, c := range crafts {
		for _, held := range []bool{false, true} {
			for _, row := range rows {
				t.Run(fmt.Sprintf("%s %s, place held %t", c.key, row.name, held), func(t *testing.T) {
					w := newWorld()
					if held && w.ask(boundary.CraftingRequest{Craft: c.key, Position: 1, FromNewest: 1, Size: 60}).card == nil {
						t.Fatal("filling place 1 answered no card")
					}
					body := maps.Clone(row.body)
					body["craft"] = c.key
					before := w.tally()

					a := w.ask(body)

					if admitted := a.status != http.StatusBadRequest; admitted != row.admitted {
						t.Fatalf("answered status %d cause %q, want admitted %t", a.status, a.cause, row.admitted)
					}
					if row.admitted {
						return
					}
					if a.cause != "invalid-parameters" {
						t.Errorf("cause = %q, want invalid-parameters", a.cause)
					}
					if after := w.tally(); after != before {
						t.Errorf("asks went from %+v to %+v over the post, want none", before, after)
					}
				})
			}
		}
	}
	if a := newWorld().ask(boundary.CraftingRequest{Craft: "crochet", Position: 1, FromNewest: 1, Size: 1}); a.status != http.StatusBadRequest {
		t.Errorf("a craft the module does not carry answered %d, want 400", a.status)
	}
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
	paddedTo := func(n int) []byte { return append(bytes.Clone(png), make([]byte, n-len(png))...) }
	for _, row := range []struct {
		name       string
		photo      served
		wantType   string
		wantFormat string
		wantCause  string
	}{
		{"a JPEG", served{body: encoded("image/jpeg", 80, 60), declared: "image/jpeg"}, "image/jpeg", "jpeg", ""},
		{"a PNG declared as a JPEG", served{body: png, declared: "image/jpeg"}, "image/png", "png", ""},
		{"an SVG", served{body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), declared: "image/svg+xml"}, "", "", "malformed-payload"},
		{"a GIF declared as a JPEG", served{body: []byte("GIF89a not a picture"), declared: "image/jpeg"}, "", "", "malformed-payload"},
		{"an empty body", served{declared: "image/jpeg"}, "", "", "malformed-payload"},
		{"shorter than a JPEG's opening", served{body: []byte("\xFF\xD8"), declared: "image/jpeg"}, "", "", "malformed-payload"},
		{"a PNG one byte over the download ceiling", served{body: paddedTo(2_359_297), declared: "image/png"}, "", "", "oversize"},
		{"a PNG at the download ceiling", served{body: paddedTo(2_359_296), declared: "image/png"}, "image/png", "png", ""},
		{"a photo refused by its status", served{body: png, declared: "image/png", status: http.StatusInternalServerError}, "", "", "upstream-status"},
	} {
		t.Run(row.name, func(t *testing.T) {
			w := newWorld()
			w.serve(photoURL("k1"), row.photo)

			first := w.ask(knittingFirst(60))
			w.ask(knittingFirst(60))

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
	for _, row := range []struct {
		name    string
		change  func(w *world)
		request boundary.CraftingRequest
		titles  []string
		asks    tally
	}{
		{"a smaller size", func(*world) {}, knittingFirst(10), []string{"k1"}, tally{}},
		{"a larger size", func(*world) {}, knittingFirst(80), []string{"k1"}, tally{}},
		{"another window", func(*world) {}, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 6, Size: filled}, []string{"k1"}, tally{}},
		{"a minute short of 24 h", func(*world) { time.Sleep(24*time.Hour - time.Minute) }, knittingFirst(filled), []string{"k1"}, tally{}},
		{"another place after the feed changed", func(w *world) { w.stageFeed(crafts[0].feedURL, plainItems("n", 6)...) },
			boundary.CraftingRequest{Craft: boundary.Knitting, Position: 2, FromNewest: 2, Size: filled}, []string{"n1", "n2"}, tally{1, 1}},
		{"a minute past 24 h", func(*world) { time.Sleep(24*time.Hour + time.Minute) }, knittingFirst(filled), []string{"k1"}, tally{1, 1}},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				if a := w.ask(knittingFirst(filled)); a.card == nil || a.card.title != "k1" {
					t.Fatalf("filling the place answered %+v, want k1", a)
				}
				before := w.tally()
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
				after := w.tally()
				if got := after.feeds - before.feeds; got != row.asks.feeds {
					t.Errorf("feed asks since the fill = %d, want %d", got, row.asks.feeds)
				}
				if got := after.photos - before.photos; got != row.asks.photos {
					t.Errorf("photo asks since the fill = %d, want %d", got, row.asks.photos)
				}
			})
		})
	}
}

func TestTST102_EachPlaceIsAnsweredWithAPostOfItsOwnCraftsWindowAndThatPostsOwnPhoto(t *testing.T) {
	k, s := boundary.Knitting, boundary.Sewing
	knittingFeed := crafts[0].feedURL
	onlyK1 := func(w *world) { w.serve(knittingFeed, served{body: feed(feedItem{title: "k1"})}) }
	var hostile []feedItem
	for i, address := range hostileAddresses {
		hostile = append(hostile, feedItem{title: "h" + string(rune('1'+i)), photo: address})
	}
	for _, row := range []struct {
		name     string
		stage    func(w *world)
		asks     []boundary.CraftingRequest
		want     []string
		feedAsks int
	}{
		{"a window as long as the places", func(*world) {}, requestsFor(k, 4, 4), []string{"k1", "k2", "k3", "k4"}, 4},
		{"a window longer than the feed", func(*world) {}, requestsFor(k, 6, 12), []string{"k1", "k2", "k3", "k4", "k5", "k6"}, 6},
		{"a feed of one post", onlyK1, []boundary.CraftingRequest{
			{Craft: k, Position: 1, FromNewest: 1, Size: ownSize}, {Craft: k, Position: 2, FromNewest: 2, Size: ownSize},
		}, []string{"k1", "none"}, 2},
		{"another craft's feed names the same post", func(w *world) {
			onlyK1(w)
			w.serve(crafts[1].feedURL, served{body: feed(feedItem{title: "k1"})})
		}, []boundary.CraftingRequest{
			{Craft: k, Position: 1, FromNewest: 1, Size: ownSize}, {Craft: s, Position: 1, FromNewest: 1, Size: ownSize},
		}, []string{"k1", "none"}, 1},
		{"a feed naming photos off the image host", func(w *world) {
			w.serve(knittingFeed, served{body: feed(append([]feedItem{{title: "k1"}}, hostile...)...)})
		}, requestsFor(k, 10, 10), []string{"k1", "none", "none", "none", "none", "none", "none", "none", "none", "none"}, 10},
		{"its feed refused", func(w *world) { w.serve(knittingFeed, served{status: http.StatusInternalServerError}) },
			everyCraft(2), []string{"s1", "s2", "q1", "q2", "upstream-status", "upstream-status"}, 1},
		{"its feed does not parse", func(w *world) { w.serve(knittingFeed, served{body: []byte("not a feed")}) },
			everyCraft(2), []string{"s1", "s2", "q1", "q2", "malformed-payload", "malformed-payload"}, 2},
		{"its feed read empty", func(w *world) { w.serve(knittingFeed, served{body: feed()}) },
			everyCraft(2), []string{"s1", "s2", "q1", "q2", "none", "none"}, 2},
	} {
		t.Run(row.name, func(t *testing.T) {
			w := newWorld()
			row.stage(w)

			var answers []answered
			for _, request := range row.asks {
				answers = append(answers, w.ask(request))
			}

			var got []string
			for _, a := range answers {
				got = append(got, a.outcome())
			}
			slices.Sort(got)
			if want := slices.Sorted(slices.Values(row.want)); !slices.Equal(got, want) {
				t.Errorf("outcomes = %v, want %v", got, want)
			}
			asked := map[string]bool{}
			for _, a := range answers {
				if a.card == nil {
					continue
				}
				asked[photoURL(a.card.title)] = true
				if want := w.dims[a.card.title]; a.card.photo.extent != want {
					t.Errorf("%s: photo is %+v, want its own %+v", a.card.title, a.card.photo.extent, want)
				}
			}
			for address, n := range w.asks {
				switch {
				case isFeed(address):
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
	for name, firstGivesUp := range map[string]bool{"the first stays": false, "the first gives up": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				w.serve(photoURL("k1"), served{body: encoded("image/jpeg", 400, 300), declared: "image/jpeg"})
				release := w.hold()
				defer release()

				var first, second answered
				var done sync.WaitGroup
				ctx1, cancel1 := context.WithCancel(context.Background())
				defer cancel1()
				done.Go(func() { first = w.askWithin(ctx1, knittingFirst(30)) })
				synctest.Wait()
				done.Go(func() { second = w.ask(knittingFirst(60)) })
				synctest.Wait()
				if firstGivesUp {
					cancel1()
					synctest.Wait()
				}
				release()
				done.Wait()
				third := w.ask(knittingFirst(90))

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
