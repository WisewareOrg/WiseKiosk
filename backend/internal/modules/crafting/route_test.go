package crafting

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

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

type answered = hosttest.Answered[boundary.CraftingPayload]

// ask posts body to the route as the page does, and measures the answer.
func (w *world) ask(body any) answered {
	return hosttest.Ask(w.route, "/api/crafting", func(card boundary.CraftingPayload) string { return card.Title }, body)
}

// ownBox is the side of a square box larger than every staged photo, so a card asked at it comes
// out at its own photo's extent.
const ownBox = 1 << 30

var (
	own          = image.Pt(ownBox, ownBox)
	knittingFeed = crafts[0].feedURL
)

// place is the request for a craft's place from a window, at box.
func place(craft boundary.CraftingCraft, position, window int, box image.Point) boundary.CraftingRequest {
	return boundary.CraftingRequest{Craft: craft, Position: position, FromNewest: window, Width: box.X, Height: box.Y}
}

// requestsFor is the requests for positions 1..n of a craft from a window, each at ownBox.
func requestsFor(craft boundary.CraftingCraft, n, window int) []boundary.CraftingRequest {
	return hosttest.Positions(n, func(position int) boundary.CraftingRequest { return place(craft, position, window, own) })
}

func TestTST094_ValidatePlaceAdmitsEachBoundAndRefusesJustPast(t *testing.T) {
	rows := []struct {
		name                            string
		position, window, width, height int
		admitted                        bool
	}{
		{"place 1, window 1, box 1 × 1", 1, 1, 1, 1, true},
		{"place 16, window 16", 16, 16, 60, 60, true},
		{"place 1, window 50", 1, 50, 60, 60, true},
		{"a box far above any the page asks", 1, 1, math.MaxInt32, math.MaxInt32, true},
		{"place 0", 0, 5, 60, 60, false},
		{"place 17", 17, 30, 60, 60, false},
		{"window 0", 1, 0, 60, 60, false},
		{"window 51", 4, 51, 60, 60, false},
		{"window below place", 5, 4, 60, 60, false},
		{"width 0", 1, 1, 0, 60, false},
		{"height 0", 1, 1, 60, 0, false},
	}
	for i, c := range crafts {
		for _, row := range rows {
			t.Run(fmt.Sprintf("%s %s", c.key, row.name), func(t *testing.T) {
				at, err := validatePlace(boundary.CraftingRequest{Craft: c.key, Position: row.position, FromNewest: row.window, Width: row.width, Height: row.height})

				if admitted := err == nil; admitted != row.admitted {
					t.Fatalf("validatePlace returned %d, %v, want admitted %t", at, err, row.admitted)
				}
				if row.admitted && at != i {
					t.Errorf("validatePlace returned craft index %d, want %d", at, i)
				}
			})
		}
	}
	if _, err := validatePlace(place("crochet", 1, 1, image.Pt(1, 1))); err == nil {
		t.Error("a craft the module does not carry was admitted")
	}
}

func TestTST094_AnInvalidRequestIsRefusedBeforeItsKeptPlaceIsAnsweredOrAnythingAsked(t *testing.T) {
	w := newWorld()
	if w.ask(place(boundary.Knitting, 1, 1, image.Pt(60, 60))).Card == nil {
		t.Fatal("filling place 1 answered no card")
	}
	before := w.Asked("")

	a := w.ask(place(boundary.Knitting, 0, 5, image.Pt(60, 60)))

	if a.Status != http.StatusBadRequest || a.Outcome != "invalid-parameters" {
		t.Errorf("answered status %d, %q, want 400 invalid-parameters", a.Status, a.Outcome)
	}
	if after := w.Asked(""); after != before {
		t.Errorf("the hosts were asked %d times over the post, want none", after-before)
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
	onlyK1 := feedAnswers(hosttest.Served{Body: feed(feedItem{title: "k1"})})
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
		{"TST105, TST116: its feed refused", feedAnswers(hosttest.Served{Status: http.StatusInternalServerError}), nil,
			everyCraft, []string{"s1", "s2", "q1", "q2", "upstream-status", "upstream-status"}, 1, 4},
		{"TST105: its feed not parsing", feedAnswers(hosttest.Served{Body: []byte("not a feed")}), nil,
			everyCraft, []string{"s1", "s2", "q1", "q2", "malformed-payload", "malformed-payload"}, 2, 4},
		{"TST105: its feed read empty", feedAnswers(hosttest.Served{Body: feed()}), nil,
			everyCraft, []string{"s1", "s2", "q1", "q2", "none", "none"}, 2, 4},
		{"TST098, TST110: a photo that answers but will not decode", photoAnswers(hosttest.Served{Body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")}), nil,
			[]boundary.CraftingRequest{k1, k1}, []string{"malformed-payload", "none"}, 2, 1},
		{"TST156, TST110: under another window", nil, nil, []boundary.CraftingRequest{k1, place(k, 1, 6, own)}, []string{"k1", "k1"}, 1, 1},
		{"TST156: every place at another box, its window equal to its count", nil, nil,
			append(requestsFor(k, 2, 2), place(k, 1, 2, image.Pt(10, 20)), place(k, 2, 2, image.Pt(10, 20))), []string{"k1", "k2", "k1", "k2"}, 4, 4},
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
					got = append(got, a.Outcome)
					if a.Card == nil {
						continue
					}
					photo, format := phototest.Decoded(a.Card.Photo)
					if format != "jpeg" {
						t.Errorf("%s's photo decodes as %q, want a JPEG", a.Card.Title, format)
					}
					request := row.requests[i]
					if want, _ := phototest.Decoded(w.Staged(photoURL(a.Card.Title))); request.Width == ownBox && photo.Bounds() != want.Bounds() {
						t.Errorf("%s is answered with a photo of %v, want its own post's, %v", a.Card.Title, photo.Bounds(), want.Bounds())
					}
					if box := image.Pt(request.Width, request.Height); request.Width != ownBox && photo.Bounds().Size() != box {
						t.Errorf("%s is answered with a photo of %v, want the %v box it was asked at, the staged photo being larger", a.Card.Title, photo.Bounds().Size(), box)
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

func TestTST155_ARouteAnswersAPhotoAtTheDownloadCeilingAndRefusesOneByteOver(t *testing.T) {
	for _, row := range []struct {
		name    string
		size    int
		outcome string
	}{
		{"at the ceiling", 2359296, "k1"},
		{"one byte over", 2359296 + 1, "oversize"},
	} {
		t.Run(row.name, func(t *testing.T) {
			w := newWorld()
			body := png40()
			w.Serve(photoURL("k1"), hosttest.Served{Body: append(body, make([]byte, row.size-len(body))...)})

			if got := w.ask(place(boundary.Knitting, 1, 1, own)).Outcome; got != row.outcome {
				t.Errorf("a photo of %d bytes was answered %q, want %q", row.size, got, row.outcome)
			}
		})
	}
}

// png40 is a 40 x 40 PNG, the format whose trailing bytes a decoder ignores, so padded to a size it still decodes.
func png40() []byte {
	var out bytes.Buffer
	_ = png.Encode(&out, phototest.Ramp(40, 40, 255))
	return out.Bytes()
}
