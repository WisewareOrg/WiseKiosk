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
// craft's initial, and each post's photo is a JPEG whose dimensions no other staged photo has.
type world struct {
	mu      sync.Mutex
	answers map[string]served
	asks    map[string]int
	latency time.Duration
	route   http.HandlerFunc
}

func newWorld() *world {
	w := &world{answers: map[string]served{}, asks: map[string]int{}}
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

// stageFeed serves items as the feed at address, and each post's photo as a JPEG of its own
// dimensions, its shorter side at least 30.
func (w *world) stageFeed(address string, items ...feedItem) {
	w.serve(address, served{body: feed(items...)})
	for _, item := range items {
		w.serve(photoURL(item.title), served{body: encoded("image/jpeg", 65+len(w.answers), 49+len(w.answers)), declared: "image/jpeg"})
	}
}

func (w *world) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	w.mu.Lock()
	w.asks[address]++
	answer, staged := w.answers[address]
	w.mu.Unlock()

	time.Sleep(w.latency)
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
		if slices.ContainsFunc(crafts, func(c craft) bool { return c.feedURL == address }) {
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

// staged is the body the host gives for address.
func (w *world) staged(address string) []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.answers[address].body
}

// answered is what one exchange with the route measured: its status, a failure's cause, and a
// 200's card, read strictly so a field beyond the card's leaves it nil.
type answered struct {
	status int
	cause  string
	card   *boundary.CraftingPayload
}

// outcome is the title for a 200, "none" for a 204, "unreadable" for a 200 that is not exactly a
// card, or the failure's cause.
func (a answered) outcome() string {
	switch {
	case a.status == http.StatusNoContent:
		return "none"
	case a.card != nil:
		return a.card.Title
	case a.status == http.StatusOK:
		return "unreadable"
	}
	return a.cause
}

// shorter is the decoded length of the card photo's shorter side, or -1 where there is no card.
func (a answered) shorter() int {
	if a.card == nil {
		return -1
	}
	_, size := decoded(a.card.Photo)
	return min(size.width, size.height)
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
	var card boundary.CraftingPayload
	decoder := json.NewDecoder(recorder.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&card) == nil {
		got.card = &card
	}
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

func TestTST123_AHeldProjectIsAnsweredForItsPlaceWithNothingAskedOfItsFeed(t *testing.T) {
	const filled = 20
	for _, row := range []struct {
		name      string
		fillTakes time.Duration // how long each answer to the fill takes
		change    func(w *world)
		request   boundary.CraftingRequest
		titles    []string
		asks      tally
	}{
		{"a smaller size", 0, func(*world) {}, knittingFirst(10), []string{"k1"}, tally{}},
		{"a larger size", 0, func(*world) {}, knittingFirst(80), []string{"k1"}, tally{}},
		{"another window", 0, func(*world) {}, boundary.CraftingRequest{Craft: boundary.Knitting, Position: 1, FromNewest: 6, Size: filled}, []string{"k1"}, tally{}},
		{"two minutes short of 24 h", 0, func(*world) { time.Sleep(24*time.Hour - 2*time.Minute) }, knittingFirst(filled), []string{"k1"}, tally{}},
		{"another place after the feed changed", 0, func(w *world) { w.stageFeed(crafts[0].feedURL, plainItems("n", 6)...) },
			boundary.CraftingRequest{Craft: boundary.Knitting, Position: 2, FromNewest: 2, Size: filled}, []string{"n1", "n2"}, tally{1, 1}},
		// The hold runs from the choice, before the fill's ten minutes, and ends at least the read's 35 s deadline short of
		// 24 h; the photo, answered within those 24 h, is not drawn again.
		{"thirty-five seconds short of 24 h from its choice", 5 * time.Minute, func(*world) { time.Sleep(24*time.Hour - 35*time.Second - 10*time.Minute) },
			knittingFirst(filled), []string{"none"}, tally{1, 0}},
		{"a minute past 24 h", 0, func(*world) { time.Sleep(24*time.Hour + time.Minute) }, knittingFirst(filled), []string{"k1"}, tally{1, 1}},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				w.latency = row.fillTakes
				fill := w.ask(knittingFirst(filled))
				if fill.outcome() != "k1" {
					t.Fatalf("filling the place answered %q, want k1", fill.outcome())
				}
				before := w.tally()
				row.change(w)

				a := w.ask(row.request)

				if !slices.Contains(row.titles, a.outcome()) {
					t.Errorf("answered %q, want one of %v", a.outcome(), row.titles)
				}
				if a.outcome() == "k1" && !bytes.Equal(a.card.Photo, fill.card.Photo) {
					t.Error("k1 is answered with a photo other than the one its fill served")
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

// TestTST102 asks a staged source for a sequence of places, each request at ownSize, and judges
// what came back: each card is its post's own photo, as fetched, decoding as the type it declares.
func TestTST102_EachPlaceIsAnsweredWithAPostOfItsOwnCraftsWindowAndThatPostsOwnPhoto(t *testing.T) {
	k, s := boundary.Knitting, boundary.Sewing
	knittingFeed := crafts[0].feedURL
	onlyK1 := func(w *world) { w.serve(knittingFeed, served{body: feed(feedItem{title: "k1"})}) }
	k1Answers := func(photo served) func(*world) { return func(w *world) { w.serve(photoURL("k1"), photo) } }
	png := encoded("image/png", 80, 60)
	paddedTo := func(n int) []byte { return append(bytes.Clone(png), make([]byte, n-len(png))...) }
	var hostile []feedItem
	for i, address := range hostileAddresses {
		hostile = append(hostile, feedItem{title: "h" + string(rune('1'+i)), photo: address})
	}
	twice := append(requestsFor(k, 1, 1), requestsFor(k, 1, 1)...)
	var everyCraft []boundary.CraftingRequest
	for _, c := range crafts {
		everyCraft = append(everyCraft, requestsFor(c.key, 2, 2)...)
	}
	for _, row := range []struct {
		name     string
		stage    func(w *world)
		asks     []boundary.CraftingRequest
		want     []string
		feedAsks int
		photos   int
	}{
		{"a window as long as the places", func(*world) {}, requestsFor(k, 4, 4), []string{"k1", "k2", "k3", "k4"}, 4, 4},
		{"a window longer than the feed", func(*world) {}, requestsFor(k, 6, 12), []string{"k1", "k2", "k3", "k4", "k5", "k6"}, 6, 6},
		{"a feed of one post", onlyK1, requestsFor(k, 2, 2), []string{"k1", "none"}, 2, 1},
		{"another craft's feed names the same post", func(w *world) {
			onlyK1(w)
			w.serve(crafts[1].feedURL, served{body: feed(feedItem{title: "k1"})})
		}, append(requestsFor(k, 1, 1), requestsFor(s, 1, 1)...), []string{"k1", "none"}, 1, 1},
		{"a feed naming photos off the image host", func(w *world) {
			w.serve(knittingFeed, served{body: feed(append([]feedItem{{title: "k1"}}, hostile...)...)})
		}, requestsFor(k, 10, 10), []string{"k1", "none", "none", "none", "none", "none", "none", "none", "none", "none"}, 10, 1},
		{"its feed refused", func(w *world) { w.serve(knittingFeed, served{status: http.StatusInternalServerError}) },
			everyCraft, []string{"s1", "s2", "q1", "q2", "upstream-status", "upstream-status"}, 1, 4},
		{"its feed does not parse", func(w *world) { w.serve(knittingFeed, served{body: []byte("not a feed")}) },
			everyCraft, []string{"s1", "s2", "q1", "q2", "malformed-payload", "malformed-payload"}, 2, 4},
		{"its feed read empty", func(w *world) { w.serve(knittingFeed, served{body: feed()}) },
			everyCraft, []string{"s1", "s2", "q1", "q2", "none", "none"}, 2, 4},
		{"a PNG declared as a JPEG", k1Answers(served{body: png, declared: "image/jpeg"}), twice, []string{"k1", "k1"}, 1, 1},
		{"a PNG at the download ceiling", k1Answers(served{body: paddedTo(2_359_296), declared: "image/png"}), twice, []string{"k1", "k1"}, 1, 1},
		{"a PNG one byte over the download ceiling", k1Answers(served{body: paddedTo(2_359_297), declared: "image/png"}), twice, []string{"none", "none"}, 2, 1},
		{"an SVG", k1Answers(served{body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), declared: "image/svg+xml"}), twice, []string{"none", "none"}, 2, 1},
		{"a GIF declared as a JPEG", k1Answers(served{body: []byte("GIF89a not a picture"), declared: "image/jpeg"}), twice, []string{"none", "none"}, 2, 1},
		{"an empty photo", k1Answers(served{declared: "image/jpeg"}), twice, []string{"none", "none"}, 2, 1},
		{"a photo shorter than a JPEG's opening", k1Answers(served{body: []byte("\xFF\xD8"), declared: "image/jpeg"}), twice, []string{"none", "none"}, 2, 1},
		{"a photo refused by its status", k1Answers(served{body: png, status: http.StatusInternalServerError}), twice, []string{"upstream-status", "upstream-status"}, 2, 2},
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
				if a.card == nil {
					continue
				}
				if !bytes.Equal(a.card.Photo, w.staged(photoURL(a.card.Title))) {
					t.Errorf("%s is answered with a photo other than its own, as fetched", a.card.Title)
				}
				if format, _ := decoded(a.card.Photo); "image/"+format != string(a.card.MediaType) {
					t.Errorf("%s declares %q, though its photo decodes as %q", a.card.Title, a.card.MediaType, format)
				}
			}

			if want := slices.Sorted(slices.Values(row.want)); !slices.Equal(slices.Sorted(slices.Values(got)), want) {
				t.Errorf("outcomes = %v, want %v in any order", got, want)
			}
			if got := w.asked(knittingFeed); got != row.feedAsks {
				t.Errorf("the knitting feed was asked %d times, want %d", got, row.feedAsks)
			}
			if got := w.tally().photos; got != row.photos {
				t.Errorf("photos were asked %d times, want %d", got, row.photos)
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
				w.latency = time.Second
				ctx, giveUp := context.WithCancel(context.Background())
				defer giveUp()

				var first, second answered
				var done sync.WaitGroup
				done.Go(func() { first = w.askWithin(ctx, knittingFirst(30)) })
				synctest.Wait()
				done.Go(func() { second = w.ask(knittingFirst(60)) })
				synctest.Wait()
				if firstGivesUp {
					giveUp()
				}
				done.Wait()

				if got := second.shorter(); got != 30 {
					t.Errorf("second's shorter side = %d (status %d), want 30", got, second.status)
				}
				if got := first.shorter(); !firstGivesUp && got != 30 {
					t.Errorf("first's shorter side = %d (status %d), want 30", got, first.status)
				}
				if got := w.tally(); got != (tally{feeds: 1, photos: 1}) {
					t.Errorf("asks = %+v, want the feed and k1's photo once each", got)
				}
			})
		})
	}
}
