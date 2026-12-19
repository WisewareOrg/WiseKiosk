package crafting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/hosttest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
)

// world is the fixture: every host the module may call, as one transport, and the module's route
// built over it as the assembly builds it. Each craft's feed is six plain posts titled by the
// craft's initial, and each post's photo is a square JPEG of a side no other staged photo has.
type world struct {
	*hosttest.World
	route http.HandlerFunc
}

func newWorld() *world {
	w := &world{World: hosttest.New()}
	for _, c := range crafts {
		w.stageFeed(c.feedURL, plainItems(string(c.key[:1]), 6)...)
	}
	w.route = NewRoute(w).PostApiCrafting
	return w
}

// stageFeed serves items as the feed at address, and each post's photo as a square JPEG whose
// side, at least 30, no other staged photo has.
func (w *world) stageFeed(address string, items ...feedItem) {
	w.Serve(address, hosttest.Served{Body: feed(items...)})
	for _, item := range items {
		side := 30 + w.Len()
		w.Serve(photoURL(item.title), hosttest.Served{Body: phototest.Encode(phototest.Ramp(side, side, 255), 75)})
	}
}

// answered is what one exchange with the route measured: its status; its outcome, the card's title
// for a 200, "none" for a 204, "unreadable" for a 200 that is not exactly a card, or the failure's
// cause; and a 200's card, read strictly so a field beyond the card's leaves it nil.
type answered struct {
	status  int
	outcome string
	card    *boundary.CraftingPayload
}

// ask posts body to the route as the page does, and measures the answer.
func (w *world) ask(body any) answered { return w.askWithin(context.Background(), body) }

func (w *world) askWithin(ctx context.Context, body any) answered {
	encoded, _ := json.Marshal(body)
	recorder := httptest.NewRecorder()
	w.route(recorder, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/crafting", bytes.NewReader(encoded)))

	got := answered{status: recorder.Code, outcome: "none"}
	var card boundary.CraftingPayload
	decoder := json.NewDecoder(recorder.Body)
	decoder.DisallowUnknownFields()
	switch {
	case recorder.Code == http.StatusOK && decoder.Decode(&card) == nil:
		got.card, got.outcome = &card, card.Title
	case recorder.Code == http.StatusOK:
		got.outcome = "unreadable"
	case recorder.Code != http.StatusNoContent:
		var failure struct{ Cause string }
		_ = json.Unmarshal(recorder.Body.Bytes(), &failure)
		got.outcome = failure.Cause
	}
	return got
}

// ownBox is the side of a square box larger than every staged photo, so a card asked at it comes
// out at its own photo's extent.
const ownBox = 1 << 30

var (
	own          = image.Pt(ownBox, ownBox)
	knittingFeed = crafts[0].feedURL
	photoHost    = "https://" + imageHost + "/"
)

// place is the request for a craft's place from a window, at box.
func place(craft boundary.CraftingCraft, position, window int, box image.Point) boundary.CraftingRequest {
	return boundary.CraftingRequest{Craft: craft, Position: position, FromNewest: window, Width: box.X, Height: box.Y}
}

// requestsFor is the requests for positions 1..n of a craft from a window, each at ownBox.
func requestsFor(craft boundary.CraftingCraft, n, window int) []boundary.CraftingRequest {
	requests := make([]boundary.CraftingRequest, n)
	for i := range requests {
		requests[i] = place(craft, i+1, window, own)
	}
	return requests
}

func TestTST094_ARequestOutsideItsBoundsIsRejectedBeforeAnythingIsAskedOrAnswered(t *testing.T) {
	rows := []struct {
		name     string
		body     map[string]any
		admitted bool
	}{
		{"place 1, window 1, box 1 × 1", map[string]any{"position": 1, "fromNewest": 1, "width": 1, "height": 1}, true},
		{"place 16, window 16", map[string]any{"position": 16, "fromNewest": 16, "width": 60, "height": 60}, true},
		{"place 1, window 50", map[string]any{"position": 1, "fromNewest": 50, "width": 60, "height": 60}, true},
		{"a box far above any the page asks", map[string]any{"position": 1, "fromNewest": 1, "width": math.MaxInt32, "height": math.MaxInt32}, true},
		{"place 0", map[string]any{"position": 0, "fromNewest": 5, "width": 60, "height": 60}, false},
		{"place 17", map[string]any{"position": 17, "fromNewest": 30, "width": 60, "height": 60}, false},
		{"window 0", map[string]any{"position": 1, "fromNewest": 0, "width": 60, "height": 60}, false},
		{"window 51", map[string]any{"position": 4, "fromNewest": 51, "width": 60, "height": 60}, false},
		{"window below place", map[string]any{"position": 5, "fromNewest": 4, "width": 60, "height": 60}, false},
		{"width 0", map[string]any{"position": 1, "fromNewest": 1, "width": 0, "height": 60}, false},
		{"height 0", map[string]any{"position": 1, "fromNewest": 1, "width": 60, "height": 0}, false},
		{"no width", map[string]any{"position": 1, "fromNewest": 1, "height": 60}, false},
		{"no height", map[string]any{"position": 1, "fromNewest": 1, "width": 60}, false},
	}
	for _, c := range crafts {
		for _, kept := range []bool{false, true} {
			for _, row := range rows {
				t.Run(fmt.Sprintf("%s %s, place kept %t", c.key, row.name, kept), func(t *testing.T) {
					w := newWorld()
					if kept && w.ask(place(c.key, 1, 1, image.Pt(60, 60))).card == nil {
						t.Fatal("filling place 1 answered no card")
					}
					body := maps.Clone(row.body)
					body["craft"] = c.key
					before := w.Asked("")

					a := w.ask(body)

					if admitted := a.status != http.StatusBadRequest; admitted != row.admitted {
						t.Fatalf("answered status %d, %q, want admitted %t", a.status, a.outcome, row.admitted)
					}
					if row.admitted {
						return
					}
					if a.outcome != "invalid-parameters" {
						t.Errorf("cause = %q, want invalid-parameters", a.outcome)
					}
					if after := w.Asked(""); after != before {
						t.Errorf("the hosts were asked %d times over the post, want none", after-before)
					}
				})
			}
		}
	}
	if a := newWorld().ask(place("crochet", 1, 1, image.Pt(1, 1))); a.status != http.StatusBadRequest {
		t.Errorf("a craft the module does not carry answered %d, want 400", a.status)
	}
}

// FuzzValidatePlace drives validatePlace with a craft, a position, a window and a box
// (`check-fuzz`, docs/CI.md § Backend fuzz) and asserts it returns without panicking or hanging.
func FuzzValidatePlace(f *testing.F) {
	f.Add("knitting", 1, 1, 1, 1)
	f.Add("crochet", 0, -1, 0, 0)

	f.Fuzz(func(t *testing.T, craft string, position, fromNewest, width, height int) {
		fuzztest.RunWithin(t, "FuzzValidatePlace", func() error {
			_, _ = validatePlace(boundary.CraftingRequest{Craft: boundary.CraftingCraft(craft), Position: position, FromNewest: fromNewest, Width: width, Height: height})
			return nil
		})
	})
}

// TestEachPlaceIsFilledFromItsWindowAndKeptUntilItsBoxChangesOrItsReselection runs each row in a
// fresh world under the module's own clock: the row's staging, then its requests in order, with its
// change made after the first. Each row's name opens with the items it performs.
func TestEachPlaceIsFilledFromItsWindowAndKeptUntilItsBoxChangesOrItsReselection(t *testing.T) {
	k, s := boundary.Knitting, boundary.Sewing
	k1 := place(k, 1, 1, own)
	feedAnswers := func(answer hosttest.Served) func(*world) { return func(w *world) { w.Serve(knittingFeed, answer) } }
	photoAnswers := func(answer hosttest.Served) func(*world) { return func(w *world) { w.Serve(photoURL("k1"), answer) } }
	waits := func(d time.Duration) func(*world) { return func(*world) { time.Sleep(d) } }
	onlyK1 := feedAnswers(hosttest.Served{Body: feed(feedItem{title: "k1"})})
	png := phototest.Encode(phototest.Ramp(80, 80, 255), phototest.Lossless)
	paddedTo := func(n int) []byte { return append(bytes.Clone(png), make([]byte, n-len(png))...) }
	var hostile []feedItem
	for i, address := range hostileAddresses {
		hostile = append(hostile, feedItem{title: fmt.Sprintf("h%d", i+1), photo: address})
	}
	var everyCraft []boundary.CraftingRequest
	for _, c := range crafts {
		everyCraft = append(everyCraft, requestsFor(c.key, 2, 2)...)
	}
	for _, row := range []struct {
		name          string
		stage, change func(w *world) // before the first request, and after it; nil for none
		requests      []boundary.CraftingRequest
		want          []string // the outcomes, in any order
		feeds, photos int      // knitting's feed asked, and every request that is not a feed
	}{
		{"TST098, TST093, TST108: a window as long as the places", nil, nil, requestsFor(k, 4, 4), []string{"k1", "k2", "k3", "k4"}, 4, 4},
		{"TST098: a window longer than the feed", nil, nil, requestsFor(k, 6, 12), []string{"k1", "k2", "k3", "k4", "k5", "k6"}, 6, 6},
		{"TST098, TST116: a feed of one post", onlyK1, nil, requestsFor(k, 2, 2), []string{"k1", "none"}, 2, 1},
		{"TST110, TST116: another craft's feed names the same post", func(w *world) {
			onlyK1(w)
			w.Serve(crafts[1].feedURL, hosttest.Served{Body: feed(feedItem{title: "k1"})})
		}, nil, []boundary.CraftingRequest{k1, place(s, 1, 1, own)}, []string{"k1", "none"}, 1, 1},
		{"TST093: a feed naming photos off the image host", feedAnswers(hosttest.Served{Body: feed(append([]feedItem{{title: "k1"}}, hostile...)...)}), nil,
			requestsFor(k, 10, 10), append([]string{"k1"}, slices.Repeat([]string{"none"}, 9)...), 10, 1},
		{"TST105, TST116: its feed refused", feedAnswers(hosttest.Served{Status: http.StatusInternalServerError}), nil,
			everyCraft, []string{"s1", "s2", "q1", "q2", "upstream-status", "upstream-status"}, 1, 4},
		{"TST105: its feed does not parse", feedAnswers(hosttest.Served{Body: []byte("not a feed")}), nil,
			everyCraft, []string{"s1", "s2", "q1", "q2", "malformed-payload", "malformed-payload"}, 2, 4},
		{"TST105, TST116: its feed read empty", feedAnswers(hosttest.Served{Body: feed()}), nil, everyCraft, []string{"s1", "s2", "q1", "q2", "none", "none"}, 2, 4},
		{"TST155: a PNG at the download ceiling", photoAnswers(hosttest.Served{Body: paddedTo(2_359_296)}), nil, []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST155, TST110: a PNG one byte over the download ceiling", photoAnswers(hosttest.Served{Body: paddedTo(2_359_297)}), nil,
			[]boundary.CraftingRequest{k1, k1}, []string{"oversize", "none"}, 2, 1},
		{"TST098, TST110: a photo that answers but will not decode", photoAnswers(hosttest.Served{Body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")}), nil,
			[]boundary.CraftingRequest{k1, k1}, []string{"malformed-payload", "none"}, 2, 1},
		{"pin: a photo refused by its status is fetched again", photoAnswers(hosttest.Served{Status: http.StatusInternalServerError}), nil,
			[]boundary.CraftingRequest{k1, k1}, []string{"upstream-status", "upstream-status"}, 2, 2},
		{"TST108: the same request asks nothing more", nil, nil, []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST107, TST108, TST110: 1 s short of its reselection", nil, waits(24*time.Hour - time.Second), []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST107: at its reselection, chosen afresh", nil, waits(24 * time.Hour), []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 2, 2},
		{"TST156, TST110: under another window", nil, nil, []boundary.CraftingRequest{k1, place(k, 1, 6, own)}, []string{"k1", "k1"}, 1, 1},
		{"TST156: its post has left the window", nil, feedAnswers(hosttest.Served{Body: feed(append([]feedItem{{title: "n1"}}, plainItems("k", 5)...)...)}),
			[]boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST156: its feed has changed", nil, func(w *world) { w.stageFeed(knittingFeed, plainItems("n", 6)...) }, []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST156: its feed has begun to fail", nil, feedAnswers(hosttest.Served{Status: http.StatusInternalServerError}), []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST156: every place at another box, its window equal to its count", nil, nil,
			append(requestsFor(k, 2, 2), place(k, 1, 2, image.Pt(10, 20)), place(k, 2, 2, image.Pt(10, 20))), []string{"k1", "k2", "k1", "k2"}, 4, 4},
		{"TST108: a read of a kept place and one with none asks once, and a read of both kept 1 s short of the reselection asks nothing", nil, waits(24*time.Hour - time.Second),
			[]boundary.CraftingRequest{k1, place(k, 1, 2, own), place(k, 2, 2, own), place(k, 1, 2, own), place(k, 2, 2, own)}, []string{"k1", "k1", "k2", "k1", "k2"}, 2, 2},
		{"TST109: a refused feed asked again 1 s short of five minutes later", feedAnswers(hosttest.Served{Status: http.StatusInternalServerError}), waits(5*time.Minute - time.Second),
			[]boundary.CraftingRequest{k1, k1}, []string{"upstream-status", "upstream-status"}, 1, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				if row.stage != nil {
					row.stage(w)
				}

				var answers []answered
				for i, request := range row.requests {
					if i == 1 && row.change != nil {
						row.change(w)
					}
					answers = append(answers, w.ask(request))
				}

				var got []string
				for i, a := range answers {
					got = append(got, a.outcome)
					if a.card == nil {
						continue
					}
					photo, format := phototest.Decoded(a.card.Photo)
					if format != "jpeg" {
						t.Errorf("%s's photo decodes as %q, want a JPEG", a.card.Title, format)
					}
					if want, _ := phototest.Decoded(w.Staged(photoURL(a.card.Title))); row.requests[i].Width == ownBox && photo.Bounds() != want.Bounds() {
						t.Errorf("%s is answered with a photo of %v, want its own post's, %v", a.card.Title, photo.Bounds(), want.Bounds())
					}
				}
				if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(row.want))) {
					t.Errorf("outcomes = %v, want %v in any order", got, row.want)
				}
				if got := w.Asked(knittingFeed); got != row.feeds {
					t.Errorf("the knitting feed was asked %d times, want %d", got, row.feeds)
				}
				notFeeds := w.Asked("") - w.Asked(crafts[0].feedURL) - w.Asked(crafts[1].feedURL) - w.Asked(crafts[2].feedURL)
				if notFeeds != row.photos {
					t.Errorf("the hosts were asked %d times for anything but a feed, want %d photos", notFeeds, row.photos)
				}
			})
		})
	}
}

func TestTST110_RequestsAtOnceForOnePlaceFetchItsPhotoOnceThoughTheFirstGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.Held, w.HeldPrefix = make(chan struct{}), photoHost
		k1 := place(boundary.Knitting, 1, 1, own)
		ctx, giveUp := context.WithCancel(context.Background())
		var second answered
		var both sync.WaitGroup
		both.Go(func() { w.askWithin(ctx, k1) })
		<-w.Held
		both.Go(func() { second = w.ask(k1) })
		synctest.Wait()

		giveUp()
		synctest.Wait()
		close(w.Held)
		both.Wait()

		if second.outcome != "k1" {
			t.Errorf("the second request answered %q, want k1", second.outcome)
		}
		if got := w.Asked(knittingFeed); got != 1 {
			t.Errorf("the knitting feed was asked %d times, want once: the fill given up on was not finished", got)
		}
		if got := w.Asked(photoHost); got != 1 {
			t.Errorf("k1's photo was fetched %d times, want once", got)
		}
	})
}

func TestTST154_EachPhotoIsAnsweredAtItsBoxOrAsLargeAsItsSourceAllowsWithinThePerceptualBoundAndTheByteCeiling(t *testing.T) {
	photograph, _ := phototest.Decoded(phototest.Photograph(t))
	// The bench's box, and the README's tallest third (582.0 × 254.8 CSS px) as the page asks it at
	// device ratio 2. Each source class is named for the bench photo it stands for, where one did.
	a, b := image.Pt(726, 490), image.Pt(1164, 509)
	phototest.RequireCheckCanFail(t, []image.Point{a, b})
	for _, box := range []struct {
		at, other image.Point
		sources   map[string]image.Point
	}{
		{a, b, map[string]image.Point{"larger on both sides (sewing)": {1000, 667}, "larger on one side only (quilting)": {726, 968},
			"one pixel larger on one side": {727, 490}, "exactly its size (knitting)": a, "one pixel smaller on one side": {725, 490}}},
		{b, a, map[string]image.Point{"larger on both sides": {1400, 700}, "larger on one side only": {1164, 800},
			"one pixel larger on one side": {1165, 509}, "exactly its size": b, "one pixel smaller on one side": {1163, 509}}},
	} {
		for class, size := range box.sources {
			source := phototest.Cover(photograph, size)
			for encoding, body := range map[string][]byte{"lossless": phototest.Encode(source, phototest.Lossless), "a JPEG over the ceiling": phototest.Encode(source, 100)} {
				t.Run(fmt.Sprintf("%v, %s, %s", box.at, class, encoding), func(t *testing.T) {
					if encoding != "lossless" && !phototest.OverByteCeiling(body, size) {
						t.Fatal("the source at quality 100 is not over the ceiling")
					}
					w := newWorld()
					w.Serve(knittingFeed, hosttest.Served{Body: feed(feedItem{title: "k1"})})
					w.Serve(photoURL("k1"), hosttest.Served{Body: body})

					answers := []answered{w.ask(place(boundary.Knitting, 1, 1, box.at)), w.ask(place(boundary.Knitting, 1, 1, box.other))}

					for i, asked := range []image.Point{box.at, box.other} {
						if answers[i].card == nil {
							t.Fatalf("at %v answered %q, want a card", asked, answers[i].outcome)
						}
						phototest.AssertShaped(t, answers[i].card.Photo, source, asked)
					}
				})
			}
		}
	}
}
