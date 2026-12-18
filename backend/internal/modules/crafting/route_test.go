package crafting

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/image/draw"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
)

// served is one staged answer. A zero status means 200.
type served struct {
	body   []byte
	status int
}

// world is the fixture: every host the module may call, as one transport, and the module's route
// built over it as the assembly builds it. Each craft's feed is six plain posts titled by the
// craft's initial, and each post's photo is a square JPEG of a side no other staged photo has.
type world struct {
	mu      sync.Mutex
	answers map[string]served
	asks    map[string]int
	// held, where set, holds the first photo request until it is closed, after telling the case
	// the request has begun.
	held  chan struct{}
	route http.HandlerFunc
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

// stageFeed serves items as the feed at address, and each post's photo as a square JPEG whose
// side, at least 30, no other staged photo has.
func (w *world) stageFeed(address string, items ...feedItem) {
	w.serve(address, served{body: feed(items...)})
	for _, item := range items {
		side := 30 + len(w.answers)
		w.serve(photoURL(item.title), served{body: encode(ramp(side, side, 255), 75)})
	}
}

func (w *world) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	w.mu.Lock()
	w.asks[address]++
	first := w.asks[address] == 1
	answer, staged := w.answers[address]
	w.mu.Unlock()

	if w.held != nil && first && strings.HasPrefix(address, photoHost) {
		w.held <- struct{}{}
		<-w.held
	}
	status := http.StatusNotFound
	if staged {
		status = cmp.Or(answer.status, http.StatusOK)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(answer.body))}, nil
}

// asked is how many requests the hosts have had for addresses beginning with prefix.
func (w *world) asked(prefix string) int {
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

// staged is the body the host gives for address.
func (w *world) staged(address string) []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.answers[address].body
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
					before := w.asked("")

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
					if after := w.asked(""); after != before {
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
	feedAnswers := func(answer served) func(*world) { return func(w *world) { w.serve(knittingFeed, answer) } }
	photoAnswers := func(answer served) func(*world) { return func(w *world) { w.serve(photoURL("k1"), answer) } }
	waits := func(d time.Duration) func(*world) { return func(*world) { time.Sleep(d) } }
	onlyK1 := feedAnswers(served{body: feed(feedItem{title: "k1"})})
	png := encode(ramp(80, 80, 255), lossless)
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
			w.serve(crafts[1].feedURL, served{body: feed(feedItem{title: "k1"})})
		}, nil, []boundary.CraftingRequest{k1, place(s, 1, 1, own)}, []string{"k1", "none"}, 1, 1},
		{"TST093: a feed naming photos off the image host", feedAnswers(served{body: feed(append([]feedItem{{title: "k1"}}, hostile...)...)}), nil,
			requestsFor(k, 10, 10), append([]string{"k1"}, slices.Repeat([]string{"none"}, 9)...), 10, 1},
		{"TST105, TST116: its feed refused", feedAnswers(served{status: http.StatusInternalServerError}), nil,
			everyCraft, []string{"s1", "s2", "q1", "q2", "upstream-status", "upstream-status"}, 1, 4},
		{"TST105: its feed does not parse", feedAnswers(served{body: []byte("not a feed")}), nil,
			everyCraft, []string{"s1", "s2", "q1", "q2", "malformed-payload", "malformed-payload"}, 2, 4},
		{"TST105, TST116: its feed read empty", feedAnswers(served{body: feed()}), nil, everyCraft, []string{"s1", "s2", "q1", "q2", "none", "none"}, 2, 4},
		{"TST155: a PNG at the download ceiling", photoAnswers(served{body: paddedTo(2_359_296)}), nil, []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST155, TST110: a PNG one byte over the download ceiling", photoAnswers(served{body: paddedTo(2_359_297)}), nil,
			[]boundary.CraftingRequest{k1, k1}, []string{"oversize", "none"}, 2, 1},
		{"TST098, TST110: a photo that answers but will not decode", photoAnswers(served{body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")}), nil,
			[]boundary.CraftingRequest{k1, k1}, []string{"malformed-payload", "none"}, 2, 1},
		{"pin: a photo refused by its status is fetched again", photoAnswers(served{status: http.StatusInternalServerError}), nil,
			[]boundary.CraftingRequest{k1, k1}, []string{"upstream-status", "upstream-status"}, 2, 2},
		{"TST108: the same request asks nothing more", nil, nil, []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST107, TST108, TST110: 1 s short of its reselection", nil, waits(24*time.Hour - time.Second), []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST107: at its reselection, chosen afresh", nil, waits(24 * time.Hour), []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 2, 2},
		{"TST156, TST110: under another window", nil, nil, []boundary.CraftingRequest{k1, place(k, 1, 6, own)}, []string{"k1", "k1"}, 1, 1},
		{"TST156: its post has left the window", nil, feedAnswers(served{body: feed(append([]feedItem{{title: "n1"}}, plainItems("k", 5)...)...)}),
			[]boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST156: its feed has changed", nil, func(w *world) { w.stageFeed(knittingFeed, plainItems("n", 6)...) }, []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST156: its feed has begun to fail", nil, feedAnswers(served{status: http.StatusInternalServerError}), []boundary.CraftingRequest{k1, k1}, []string{"k1", "k1"}, 1, 1},
		{"TST156: every place at another box, its window equal to its count", nil, nil,
			append(requestsFor(k, 2, 2), place(k, 1, 2, image.Pt(10, 20)), place(k, 2, 2, image.Pt(10, 20))), []string{"k1", "k2", "k1", "k2"}, 4, 4},
		{"TST108: a read of a kept place and one with none asks once, and a read of both kept 1 s short of the reselection asks nothing", nil, waits(24*time.Hour - time.Second),
			[]boundary.CraftingRequest{k1, place(k, 1, 2, own), place(k, 2, 2, own), place(k, 1, 2, own), place(k, 2, 2, own)}, []string{"k1", "k1", "k2", "k1", "k2"}, 2, 2},
		{"TST109: a refused feed asked again 1 s short of five minutes later", feedAnswers(served{status: http.StatusInternalServerError}), waits(5*time.Minute - time.Second),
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
					photo, format := decoded(a.card.Photo)
					if format != "jpeg" {
						t.Errorf("%s's photo decodes as %q, want a JPEG", a.card.Title, format)
					}
					if want, _ := decoded(w.staged(photoURL(a.card.Title))); row.requests[i].Width == ownBox && photo.Bounds() != want.Bounds() {
						t.Errorf("%s is answered with a photo of %v, want its own post's, %v", a.card.Title, photo.Bounds(), want.Bounds())
					}
				}
				if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(row.want))) {
					t.Errorf("outcomes = %v, want %v in any order", got, row.want)
				}
				if got := w.asked(knittingFeed); got != row.feeds {
					t.Errorf("the knitting feed was asked %d times, want %d", got, row.feeds)
				}
				notFeeds := w.asked("") - w.asked(crafts[0].feedURL) - w.asked(crafts[1].feedURL) - w.asked(crafts[2].feedURL)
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
		w.held = make(chan struct{})
		k1 := place(boundary.Knitting, 1, 1, own)
		ctx, giveUp := context.WithCancel(context.Background())
		var second answered
		var both sync.WaitGroup
		both.Go(func() { w.askWithin(ctx, k1) })
		<-w.held
		both.Go(func() { second = w.ask(k1) })
		synctest.Wait()

		giveUp()
		synctest.Wait()
		close(w.held)
		both.Wait()

		if second.outcome != "k1" {
			t.Errorf("the second request answered %q, want k1", second.outcome)
		}
		if got := w.asked(knittingFeed); got != 1 {
			t.Errorf("the knitting feed was asked %d times, want once: the fill given up on was not finished", got)
		}
		if got := w.asked(photoHost); got != 1 {
			t.Errorf("k1's photo was fetched %d times, want once", got)
		}
	})
}

// TST154's two figures, each set on the fixture photograph at both boxes, the case's arrange showing
// each able to fail.
const (
	// byteCeiling is the most bytes per device pixel an answer may take: above Go's JPEG of the
	// photograph at quality 92 and every answer of a green run, and below every source at quality 100.
	byteCeiling = 0.681
	// perceptualBound is the least mean SSIM an answer may score against its lossless reference:
	// above the photograph at quality 30 and halved then enlarged, and below the lowest score a
	// green run of the module measures.
	perceptualBound = 0.912
)

func TestTST154_EachPhotoIsAnsweredAtItsBoxOrAsLargeAsItsSourceAllowsWithinThePerceptualBoundAndTheByteCeiling(t *testing.T) {
	fixture, err := os.ReadFile("testdata/photograph.jpg")
	photograph, format := decoded(fixture)
	if err != nil || format != "jpeg" {
		t.Fatalf("the fixture photograph reads as %q (%v), want a JPEG", format, err)
	}
	// The bench's box, and the README's tallest third (582.0 × 254.8 CSS px) as the page asks it at
	// device ratio 2. Each source class is named for the bench photo it stands for, where one did.
	a, b := image.Pt(726, 490), image.Pt(1164, 509)
	for _, box := range []struct {
		at, other image.Point
		sources   map[string]image.Point
	}{
		{a, b, map[string]image.Point{"larger on both sides (sewing)": {1000, 667}, "larger on one side only (quilting)": {726, 968},
			"one pixel larger on one side": {727, 490}, "exactly its size (knitting)": a, "one pixel smaller on one side": {725, 490}}},
		{b, a, map[string]image.Point{"larger on both sides": {1400, 700}, "larger on one side only": {1164, 800},
			"one pixel larger on one side": {1165, 509}, "exactly its size": b, "one pixel smaller on one side": {1163, 509}}},
	} {
		exact := cover(photograph, box.at)
		if got := bytesPerPixel(encode(exact, 92), box.at); got > byteCeiling {
			t.Fatalf("at %v the photograph at quality 92 takes %.3f B/px, over the ceiling %v", box.at, got, byteCeiling)
		}
		for name, defect := range map[string]image.Image{"at quality 30": reencoded(exact, 30), "halved then enlarged": cover(cover(exact, box.at.Div(2)), box.at)} {
			if got := ssim(defect, exact); got >= perceptualBound {
				t.Fatalf("at %v the photograph %s scores %.3f, not under the bound %v", box.at, name, got, perceptualBound)
			}
		}
		for class, size := range box.sources {
			source := cover(photograph, size)
			for encoding, body := range map[string][]byte{"lossless": encode(source, lossless), "a JPEG over the ceiling": encode(source, 100)} {
				t.Run(fmt.Sprintf("%v, %s, %s", box.at, class, encoding), func(t *testing.T) {
					if got := bytesPerPixel(body, size); encoding != "lossless" && got <= byteCeiling {
						t.Fatalf("the source at quality 100 takes %.3f B/px, not over the ceiling %v", got, byteCeiling)
					}
					w := newWorld()
					w.serve(knittingFeed, served{body: feed(feedItem{title: "k1"})})
					w.serve(photoURL("k1"), served{body: body})

					answers := []answered{w.ask(place(boundary.Knitting, 1, 1, box.at)), w.ask(place(boundary.Knitting, 1, 1, box.other))}

					for i, asked := range []image.Point{box.at, box.other} {
						if answers[i].card == nil {
							t.Fatalf("at %v answered %q, want a card", asked, answers[i].outcome)
						}
						photo, format := decoded(answers[i].card.Photo)
						if format != "jpeg" {
							t.Fatalf("at %v the photo decodes as %q, want a JPEG", asked, format)
						}
						got, want := photo.Bounds().Size(), largestWithin(size, asked)
						if got != want {
							t.Errorf("at %v the photo is %v, want exactly %v", asked, got, want)
						}
						if bpp := bytesPerPixel(answers[i].card.Photo, got); bpp > byteCeiling {
							t.Errorf("at %v the photo takes %.3f B/px, over the ceiling %v", asked, bpp, byteCeiling)
						}
						if similarity := ssim(photo, cover(source, got)); similarity < perceptualBound {
							t.Errorf("at %v the photo scores %.3f against its lossless reference, under the bound %v", asked, similarity, perceptualBound)
						}
					}
				})
			}
		}
	}
}

// largestWithin is box where source covers it, or else the largest rectangle of box's proportions
// inside source, in integers, its cut side rounded down and at least 1: the extent TST154 allows.
func largestWithin(source, box image.Point) image.Point {
	if source.X >= box.X && source.Y >= box.Y {
		return box
	}
	if source.X*box.Y <= source.Y*box.X {
		return image.Pt(source.X, max(source.X*box.Y/box.X, 1))
	}
	return image.Pt(max(source.Y*box.X/box.Y, 1), source.Y)
}

// cover is img cut about its centre to size's proportions and scaled to size, held without loss:
// the UI design spec's crop, done independently of the module's.
func cover(img image.Image, size image.Point) image.Image {
	from := img.Bounds().Size()
	cut := image.Pt(from.X, from.X*size.Y/size.X)
	if from.X*size.Y > from.Y*size.X {
		cut = image.Pt(from.Y*size.X/size.Y, from.Y)
	}
	at := img.Bounds().Min.Add(from.Sub(cut).Div(2))
	out := image.NewRGBA(image.Rectangle{Max: size})
	draw.CatmullRom.Scale(out, out.Rect, img, image.Rectangle{Min: at, Max: at.Add(cut)}, draw.Src, nil)
	return out
}

// reencoded is img as Go's JPEG at quality, decoded again.
func reencoded(img image.Image, quality int) image.Image {
	again, _ := decoded(encode(img, quality))
	return again
}

// bytesPerPixel is body's length over the pixels of extent.
func bytesPerPixel(body []byte, extent image.Point) float64 {
	return float64(len(body)) / float64(extent.X*extent.Y)
}

// ssim is the mean structural similarity of a and b's luma (Wang et al. 2004), or 0 where no window
// fits, over 8 × 8 windows at a stride of 4 with the paper's constants: ffmpeg's ssim windowing.
func ssim(a, b image.Image) float64 {
	luma := [2]*image.Gray{image.NewGray(image.Rectangle{Max: a.Bounds().Size()}), image.NewGray(image.Rectangle{Max: a.Bounds().Size()})}
	draw.Draw(luma[0], luma[0].Rect, a, a.Bounds().Min, draw.Src)
	draw.Draw(luma[1], luma[1].Rect, b, b.Bounds().Min, draw.Src)
	const c1, c2 = 6.5025, 58.5225 // (0.01 × 255)² and (0.03 × 255)²
	var sum float64
	var windows int
	for y := 0; y+8 <= luma[0].Rect.Dy(); y += 4 {
		for x := 0; x+8 <= luma[0].Rect.Dx(); x += 4 {
			var ma, mb, va, vb, cov float64
			for j := y; j < y+8; j++ {
				for i := x; i < x+8; i++ {
					p, q := float64(luma[0].GrayAt(i, j).Y), float64(luma[1].GrayAt(i, j).Y)
					ma, mb, va, vb, cov = ma+p, mb+q, va+p*p, vb+q*q, cov+p*q
				}
			}
			ma, mb = ma/64, mb/64
			va, vb, cov = va/64-ma*ma, vb/64-mb*mb, cov/64-ma*mb
			sum += (2*ma*mb + c1) * (2*cov + c2) / ((ma*ma + mb*mb + c1) * (va + vb + c2))
			windows++
		}
	}
	return sum / float64(max(windows, 1))
}
