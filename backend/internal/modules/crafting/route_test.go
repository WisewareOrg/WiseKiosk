package crafting

import (
	"fmt"
	"image"
	"math"
	"net/http"
	"slices"
	"strings"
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

// photosAsked is the addresses of every request to the image host, sorted.
func (w *world) photosAsked() []string {
	var got []string
	for _, request := range w.Seen() {
		if strings.HasPrefix(request.URL, "https://"+imageHost+"/") {
			got = append(got, request.URL)
		}
	}
	slices.Sort(got)
	return got
}

// photosOf is the staged addresses of the photos of the posts titled titles, sorted.
func photosOf(titles ...string) []string {
	var got []string
	for _, title := range titles {
		got = append(got, photoURL(title))
	}
	slices.Sort(got)
	return got
}

func TestARequestOutsideItsBoundsIsRefusedBeforeAnythingIsAskedOrAKeptPlaceAnswered(t *testing.T) {
	rows := []struct {
		name                            string
		craft                           boundary.CraftingCraft
		position, window, width, height int
		admitted                        bool
	}{
		{"place 1, window 1, box 1 × 1", "", 1, 1, 1, 1, true},
		{"place 16, window 16", "", 16, 16, 60, 60, true},
		{"place 1, window 50", "", 1, 50, 60, 60, true},
		{"a box far above any the page asks", "", 1, 1, math.MaxInt32, math.MaxInt32, true},
		{"place 0", "", 0, 5, 60, 60, false},
		{"place 17", "", 17, 30, 60, 60, false},
		{"window 0", "", 1, 0, 60, 60, false},
		{"window 51", "", 4, 51, 60, 60, false},
		{"window below place", "", 5, 4, 60, 60, false},
		{"width 0", "", 1, 1, 0, 60, false},
		{"height 0", "", 1, 1, 60, 0, false},
		{"a craft the module does not carry", "crochet", 1, 1, 60, 60, false},
	}
	for _, c := range crafts {
		for _, row := range rows {
			t.Run(fmt.Sprintf("%s %s", c.key, row.name), func(t *testing.T) {
				w := newWorld()
				if w.ask(place(c.key, 1, 1, image.Pt(60, 60))).Card == nil {
					t.Fatal("filling place 1 answered no card")
				}
				before := w.Asked("")
				craft := c.key
				if row.craft != "" {
					craft = row.craft
				}

				a := w.ask(boundary.CraftingRequest{Craft: craft, Position: row.position, FromNewest: row.window, Width: row.width, Height: row.height})

				refused := a.Status == http.StatusBadRequest && a.Outcome == "invalid-parameters"
				if refused == row.admitted {
					t.Fatalf("answered status %d, %q, want admitted %t", a.Status, a.Outcome, row.admitted)
				}
				if refused && w.Asked("") != before {
					t.Errorf("the hosts were asked %d times over the refused post, want none", w.Asked("")-before)
				}
			})
		}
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
// fresh world under the module's own clock: the row's staging, then one read of every place of every
// craft. A row differs only in the staged world.
func TestEachPlaceIsFilledFromItsWindowAndKeptUntilItsBoxChangesOrItsReselection(t *testing.T) {
	const places = 3
	feedAnswers := func(answer hosttest.Served) func(*world) { return func(w *world) { w.Serve(knittingFeed, answer) } }
	others := []string{"s1", "s2", "s3", "q1", "q2", "q3"}
	refusedClasses := []feedItem{
		{title: "plain", photo: "http://" + imageHost + "/plain.jpg"},
		{title: "loopback", photo: "https://127.0.0.1/a.jpg"},
		{title: "internal", photo: "https://10.0.0.5/a.jpg"},
		{title: "userinfo", photo: "https://" + imageHost + "@evil.example/a.jpg"},
		{title: "extended", photo: "https://" + imageHost + ".evil.example/a.jpg"},
		{title: "port", photo: "https://" + imageHost + ":8443/a.jpg"},
		{title: "unrelated", photo: "https://example.com/a.jpg"},
		{title: "literal", photo: "https://93.184.216.34/a.jpg"},
	}
	for _, row := range []struct {
		name    string
		stage   func(w *world) // before the read; nil for none
		want    []string       // the outcomes, in any order
		fetched []string       // the photos of these titles are asked of the image host, each once
	}{
		{"photos at addresses of each refused class, and posts beyond the window", func(w *world) {
			items := slices.Concat([]feedItem{{title: "k1"}}, refusedClasses, []feedItem{{title: "k2"}, {title: "k3", photo: "https://IREPO.PrimeCP.com/k3.jpg"}, {title: "k4"}, {title: "k5"}})
			w.stageFeed(knittingFeed, items...)
		}, []string{"k1", "k2", "k3", "s1", "s2", "s3", "q1", "q2", "q3"}, append([]string{"k1", "k2", "k3"}, others...)},
		{"a feed of distinct posts, one shorter than its window", func(w *world) { w.stageFeed(knittingFeed, plainItems("k", 2)...) },
			[]string{"k1", "k2", "none", "s1", "s2", "s3", "q1", "q2", "q3"}, append([]string{"k1", "k2"}, others...)},
		{"one craft's feed refused", feedAnswers(hosttest.Served{Status: http.StatusInternalServerError}),
			[]string{"upstream-status", "upstream-status", "upstream-status", "s1", "s2", "s3", "q1", "q2", "q3"}, others},
		{"one craft's feed not parsing", feedAnswers(hosttest.Served{Body: []byte("not a feed")}),
			[]string{"malformed-payload", "malformed-payload", "malformed-payload", "s1", "s2", "s3", "q1", "q2", "q3"}, others},
		{"one craft's feed read empty", feedAnswers(hosttest.Served{Body: feed()}),
			[]string{"none", "none", "none", "s1", "s2", "s3", "q1", "q2", "q3"}, others},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				if row.stage != nil {
					row.stage(w)
				}

				var requests []boundary.CraftingRequest
				for _, c := range crafts {
					requests = append(requests, requestsFor(c.key, places, places)...)
				}
				var got []string
				for _, request := range requests {
					a := w.ask(request)
					got = append(got, a.Outcome)
					if a.Card == nil {
						continue
					}
					photo, format := phototest.Decoded(a.Card.Photo)
					if format != "jpeg" {
						t.Errorf("%s's photo decodes as %q, want a JPEG", a.Card.Title, format)
					}
					if want, _ := phototest.Decoded(w.Staged(photoURL(a.Card.Title))); photo.Bounds() != want.Bounds() {
						t.Errorf("%s is answered with a photo of %v, want its own post's, %v", a.Card.Title, photo.Bounds(), want.Bounds())
					}
				}

				if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(row.want))) {
					t.Errorf("outcomes = %v, want %v in any order", got, row.want)
				}
				if got, want := w.photosAsked(), photosOf(row.fetched...); !slices.Equal(got, want) {
					t.Errorf("the image host was asked %v, want %v", got, want)
				}
			})
		})
	}
}

// knitting asks for the knitting place at position from window, at box.
func (w *world) knitting(position, window int, box image.Point) answered {
	return w.ask(place(boundary.Knitting, position, window, box))
}

func TestAnUndecodablePhotoFailsItsPlaceAndThePlaceIsChosenAfreshNext(t *testing.T) {
	w := newWorld()
	w.Serve(photoURL("k1"), hosttest.Served{Body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")})

	first, second := w.knitting(1, 1, own), w.knitting(1, 1, own)

	if first.Outcome != "malformed-payload" || second.Outcome != "none" {
		t.Errorf("the place was answered %q then %q, want malformed-payload then none: the post is not asked again", first.Outcome, second.Outcome)
	}
	if got := w.photosAsked(); !slices.Equal(got, photosOf("k1")) {
		t.Errorf("the image host was asked %v, want the photo that answered but would not decode, once", got)
	}
}

func TestAKeptProjectHoldsItsPlaceUntilItsReselectionOrABoxChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		kept := w.knitting(1, 1, own)
		asked := w.Asked("")
		w.Serve(knittingFeed, hosttest.Served{Status: http.StatusInternalServerError})

		underAnotherWindow := w.knitting(1, 6, own)
		time.Sleep(24*time.Hour - time.Second)
		justShort := w.knitting(1, 1, own)
		askedWhileKept := w.Asked("") - asked
		w.stageFeed(knittingFeed, feedItem{title: "n1"})
		time.Sleep(time.Second)
		atTheHold := w.knitting(1, 1, own)

		if kept.Outcome != "k1" || underAnotherWindow.Outcome != "k1" || justShort.Outcome != "k1" {
			t.Errorf("the place was answered %q, %q and %q, want its kept project k1 each time, its feed failing and its window changed", kept.Outcome, underAnotherWindow.Outcome, justShort.Outcome)
		}
		if askedWhileKept != 0 {
			t.Errorf("the hosts were asked %d times for a place kept 1 s short of 24 hours, want none", askedWhileKept)
		}
		if atTheHold.Outcome != "n1" {
			t.Errorf("the place at 24 hours was answered %q, want a project chosen afresh from the window's newest, n1", atTheHold.Outcome)
		}
	})

	t.Run("a change of box", func(t *testing.T) {
		w := newWorld()
		box := image.Pt(10, 20)
		for _, request := range requestsFor(boundary.Knitting, 2, 2) {
			w.ask(request)
		}

		var got []string
		for _, position := range []int{1, 2} {
			a := w.knitting(position, 2, box)
			got = append(got, a.Outcome)
			if a.Card != nil {
				if photo, _ := phototest.Decoded(a.Card.Photo); photo.Bounds().Size() != box {
					t.Errorf("%s is answered at %v, want the box %v it was asked at", a.Card.Title, photo.Bounds().Size(), box)
				}
			}
		}

		if slices.Sort(got); !slices.Equal(got, []string{"k1", "k2"}) {
			t.Errorf("the places were answered %v at the new box, want k1 and k2 chosen afresh", got)
		}
	})
}

func TestUpToADayAFeedIsAskedOnlyForPlacesWithNoneAndAPhotoNotTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.knitting(1, 4, own)
		w.knitting(2, 4, own)
		feedsBefore, photosBefore := w.Asked(knittingFeed), len(w.photosAsked())

		var got []string
		for _, request := range requestsFor(boundary.Knitting, 4, 4) {
			got = append(got, w.ask(request).Outcome)
		}
		time.Sleep(24*time.Hour - time.Second)
		feedsAfterFirstRead, photosAfterFirstRead := w.Asked(knittingFeed), len(w.photosAsked())
		for _, request := range requestsFor(boundary.Knitting, 4, 4) {
			w.ask(request)
		}

		if len(got) != 4 || slices.Contains(got, "none") {
			t.Errorf("the places were answered %v, want a project in each", got)
		}
		if asked := feedsAfterFirstRead - feedsBefore; asked > 2 {
			t.Errorf("a read of 4 places, 2 of them with none, asked the feed %d times, want no more than 2", asked)
		}
		if w.Asked(knittingFeed) != feedsAfterFirstRead {
			t.Errorf("a read in which every place keeps a project asked the feed %d more times, want none", w.Asked(knittingFeed)-feedsAfterFirstRead)
		}
		if len(w.photosAsked()) != photosAfterFirstRead || photosAfterFirstRead-photosBefore != 2 {
			t.Errorf("the image host was asked %d photos for the first read and %d more for the second, want the 2 new ones and none again", photosAfterFirstRead-photosBefore, len(w.photosAsked())-photosAfterFirstRead)
		}
	})

	t.Run("another craft's feed naming a post whose photo answered", func(t *testing.T) {
		w := newWorld()
		w.Serve(crafts[1].feedURL, hosttest.Served{Body: feed(feedItem{title: "k1"})})
		w.knitting(1, 1, own)
		asked := len(w.photosAsked())

		a := w.ask(place(boundary.Sewing, 1, 1, own))

		if a.Outcome != "none" || len(w.photosAsked()) != asked {
			t.Errorf("the sewing place was answered %q with %d more photo requests, want none and no photo asked again", a.Outcome, len(w.photosAsked())-asked)
		}
	})
}

func TestAFailingFeedIsAskedOnceInFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.Serve(knittingFeed, hosttest.Served{Status: http.StatusInternalServerError})

		w.knitting(1, 2, own)
		w.knitting(2, 2, own)
		time.Sleep(5*time.Minute - time.Second)
		w.knitting(2, 2, own)

		if got := w.Asked(knittingFeed); got != 1 {
			t.Errorf("the feed was asked %d times within five minutes of its failure, want once", got)
		}
	})
}

func TestAPlaceWhoseWindowIsAllKeptElsewhereIsAnsweredNone(t *testing.T) {
	w := newWorld()
	w.Serve(knittingFeed, hosttest.Served{Body: feed(feedItem{title: "k1"})})

	first, second := w.knitting(1, 2, own), w.knitting(2, 2, own)

	if first.Outcome != "k1" || second.Outcome != "none" {
		t.Errorf("the places were answered %q and %q, want k1 and none: the window's only post is kept in the first", first.Outcome, second.Outcome)
	}
}

func TestEachPhotoIsShapedAtTheBoxItsRequestAsks(t *testing.T) {
	w := newWorld()
	first, second := image.Pt(10, 20), image.Pt(24, 12)

	a, b := w.knitting(1, 1, first), w.knitting(1, 1, second)

	for _, row := range []struct {
		name   string
		answer answered
		box    image.Point
	}{{"the first box", a, first}, {"the second box", b, second}} {
		if row.answer.Card == nil {
			t.Fatalf("at %s the answer is %q, want a card", row.name, row.answer.Outcome)
		}
		if photo, _ := phototest.Decoded(row.answer.Card.Photo); photo.Bounds().Size() != row.box {
			t.Errorf("at %s the photo is %v, want the %v it was asked at", row.name, photo.Bounds().Size(), row.box)
		}
	}
}

func TestAPhotoIsAdmittedAtItsCeilingAndRefusedOneByteOverOrPastTheDecodeBound(t *testing.T) {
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
			body := phototest.Encode(phototest.Ramp(40, 40, 255), phototest.Lossless)
			w.Serve(photoURL("k1"), hosttest.Served{Body: append(body, make([]byte, row.size-len(body))...)})

			if got := w.knitting(1, 1, own).Outcome; got != row.outcome {
				t.Errorf("a photo of %d bytes was answered %q, want %q", row.size, got, row.outcome)
			}
		})
	}

	t.Run("a photo declaring more pixels than the decode bound", func(t *testing.T) {
		w := newWorld()
		w.Serve(photoURL("k1"), hosttest.Served{Body: phototest.Encode(phototest.Ramp(3, 666667, 255), phototest.Lossless)})

		if got := w.knitting(1, 1, own).Outcome; got != "malformed-payload" {
			t.Errorf("a photo declaring 2,000,001 pixels was answered %q, want malformed-payload", got)
		}
	})
}
