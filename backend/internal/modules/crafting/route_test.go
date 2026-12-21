package crafting

import (
	"fmt"
	"image"
	"math"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/hosttest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/modules/crafting/craftingtest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
)

// world is the fixture: every host the module may call, and the module's route built over them as
// the assembly builds it. Each craft's feed is six plain posts titled by the craft's initial.
type world struct {
	*hosttest.Route[boundary.CraftingRequest, boundary.CraftingPayload]
}

func newWorld() *world {
	w := &world{hosttest.NewRoute[boundary.CraftingRequest](func(hosts http.RoundTripper) http.HandlerFunc { return NewRoute(hosts).PostApiCrafting },
		"/api/crafting", func(card boundary.CraftingPayload) string { return card.Title })}
	for _, c := range crafts {
		w.stageFeed(c.feedURL, craftingtest.PlainItems(string(c.key[:1]), 6)...)
	}
	return w
}

// stageFeed serves items as the feed at address, and each post's photo.
func (w *world) stageFeed(address string, items ...craftingtest.Item) {
	w.Serve(address, hosttest.Served{Body: craftingtest.Feed(items...)})
	for _, item := range items {
		w.ServePhoto(craftingtest.PhotoURL(item.Title))
	}
}

var (
	own          = hosttest.Own
	knittingFeed = crafts[0].feedURL
	imagePrefix  = "https://" + imageHost + "/"
)

// place is the request for a craft's place from a window, at box.
func place(craft boundary.CraftingCraft, position, window int, box image.Point) boundary.CraftingRequest {
	return boundary.CraftingRequest{Craft: craft, Position: position, FromNewest: window, Width: box.X, Height: box.Y}
}

// knitting is the request for the knitting place at position from window, at box.
func knitting(position, window int, box image.Point) boundary.CraftingRequest {
	return place(boundary.Knitting, position, window, box)
}

// requestsFor is the requests for positions 1..n of a craft from a window, each at the World's own box.
func requestsFor(craft boundary.CraftingCraft, n, window int) []boundary.CraftingRequest {
	return hosttest.Positions(n, func(position int) boundary.CraftingRequest { return place(craft, position, window, own) })
}

// photosTitled is the staged addresses of the photos of the posts titled titles, sorted.
func photosTitled(titles ...string) []string {
	var got []string
	for _, title := range titles {
		got = append(got, craftingtest.PhotoURL(title))
	}
	slices.Sort(got)
	return got
}

func TestARequestOutsideItsBoundsIsRefusedBeforeAnythingIsAskedOrAKeptPlaceAnswered(t *testing.T) {
	box := image.Pt(60, 60)
	for _, c := range crafts {
		for _, row := range []struct {
			name     string
			request  any
			admitted bool
		}{
			{"place 1, window 1, box 1 × 1", place(c.key, 1, 1, image.Pt(1, 1)), true},
			{"place 16, window 16", place(c.key, 16, 16, box), true},
			{"place 1, window 50", place(c.key, 1, 50, box), true},
			{"a box far above any the page asks", place(c.key, 1, 1, image.Pt(math.MaxInt32, math.MaxInt32)), true},
			{"place 0", place(c.key, 0, 5, box), false},
			{"place 17", place(c.key, 17, 30, box), false},
			{"window 0", place(c.key, 1, 0, box), false},
			{"window 51", place(c.key, 4, 51, box), false},
			{"window below place", place(c.key, 5, 4, box), false},
			{"width 0", place(c.key, 1, 1, image.Pt(0, 60)), false},
			{"height 0", place(c.key, 1, 1, image.Pt(60, 0)), false},
			{"a craft the module does not carry", place("crochet", 1, 1, box), false},
			{"window absent", map[string]any{"craft": c.key, "position": 1, "width": 60, "height": 60}, false},
		} {
			t.Run(fmt.Sprintf("%s %s", c.key, row.name), func(t *testing.T) {
				filled, a, asked := newWorld().AfterKept(place(c.key, 1, 1, box), row.request)

				if !filled {
					t.Fatal("filling place 1 answered no card")
				}
				if a.Refused() == row.admitted {
					t.Fatalf("answered status %d, %q, want admitted %t", a.Status, a.Outcome, row.admitted)
				}
				if a.Refused() && asked != 0 {
					t.Errorf("the hosts were asked %d times over the refused post, want none", asked)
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

// TestOneReadOfEveryPlaceAnswersEachFromItsWindowAndAsksOnlyItsPhotos runs each row in a
// fresh world under the module's own clock: the row's staging, then one read of every place of every
// craft. A row differs only in the staged world.
func TestOneReadOfEveryPlaceAnswersEachFromItsWindowAndAsksOnlyItsPhotos(t *testing.T) {
	feedAnswers := func(answer hosttest.Served) func(*world) { return func(w *world) { w.Serve(knittingFeed, answer) } }
	others := []string{"s1", "s2", "s3", "q1", "q2", "q3"}
	refusedClasses := []craftingtest.Item{{Title: "plain", Photo: "http://" + imageHost + "/plain.jpg"}}
	for _, row := range []struct {
		name    string
		stage   func(w *world) // before the read; nil for none
		want    []string       // the outcomes, in any order
		fetched []string       // the photos of these titles are asked of the image host, each once
	}{
		{"a photo over http beside one in capitals on the image host, and posts beyond the window", func(w *world) {
			items := slices.Concat([]craftingtest.Item{{Title: "k1"}}, refusedClasses, []craftingtest.Item{{Title: "k2"}, {Title: "k3", Photo: "https://IREPO.PrimeCP.com/k3.jpg"}, {Title: "k4"}, {Title: "k5"}})
			w.stageFeed(knittingFeed, items...)
		}, []string{"k1", "k2", "k3", "s1", "s2", "s3", "q1", "q2", "q3"}, append([]string{"k1", "k2", "k3"}, others...)},
		{"a feed of distinct posts, one shorter than its window", func(w *world) { w.stageFeed(knittingFeed, craftingtest.PlainItems("k", 2)...) },
			[]string{"k1", "k2", "none", "s1", "s2", "s3", "q1", "q2", "q3"}, append([]string{"k1", "k2"}, others...)},
		{"one craft's feed refused", feedAnswers(hosttest.Served{Status: http.StatusInternalServerError}),
			[]string{"upstream-status", "upstream-status", "upstream-status", "s1", "s2", "s3", "q1", "q2", "q3"}, others},
		{"one craft's feed not parsing", feedAnswers(hosttest.Served{Body: []byte("not a feed")}),
			[]string{"malformed-payload", "malformed-payload", "malformed-payload", "s1", "s2", "s3", "q1", "q2", "q3"}, others},
		{"one craft's feed read empty", feedAnswers(hosttest.Served{Body: craftingtest.Feed()}),
			[]string{"none", "none", "none", "s1", "s2", "s3", "q1", "q2", "q3"}, others},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				if row.stage != nil {
					row.stage(w)
				}

				var got, photos, ownPhotos []string
				for _, request := range slices.Concat(requestsFor(boundary.Knitting, 3, 3), requestsFor(boundary.Sewing, 3, 3), requestsFor(boundary.Quilting, 3, 3)) {
					a := w.Ask(request)
					got = append(got, a.Outcome)
					if a.Card != nil {
						photos, ownPhotos = append(photos, w.PhotoOf(a.Card.Photo)), append(ownPhotos, craftingtest.PhotoURL(a.Card.Title))
					}
				}

				if !slices.Equal(photos, ownPhotos) {
					t.Errorf("the cards were answered with the JPEGs served at %v, want each its own post's, %v", photos, ownPhotos)
				}
				if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(row.want))) {
					t.Errorf("outcomes = %v, want %v in any order", got, row.want)
				}
				if got, want := w.AskedOf(imagePrefix), photosTitled(row.fetched...); !slices.Equal(got, want) {
					t.Errorf("the image host was asked %v, want %v", got, want)
				}
			})
		})
	}
}

func TestAnUndecodablePhotoFailsItsPlaceAndThePlaceIsChosenAfreshNext(t *testing.T) {
	w := newWorld()
	w.Serve(craftingtest.PhotoURL("k1"), hosttest.Served{Body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")})

	first, second := w.Ask(knitting(1, 1, own)), w.Ask(knitting(1, 1, own))

	if first.Outcome != "malformed-payload" {
		t.Errorf("the place was first answered %q, want malformed-payload", first.Outcome)
	}
	if second.Outcome != "none" {
		t.Errorf("the place was next answered %q, want none: the post is not asked again", second.Outcome)
	}
	if got := w.AskedOf(imagePrefix); !slices.Equal(got, photosTitled("k1")) {
		t.Errorf("the image host was asked %v, want the photo that answered but would not decode, once", got)
	}
}

func TestAKeptProjectHoldsItsPlaceUntilItsReselectionOrABoxChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		kept := w.Ask(knitting(1, 1, own))
		asked := w.Asked("")
		w.Serve(knittingFeed, hosttest.Served{Status: http.StatusInternalServerError})

		underAnotherWindow := w.Ask(knitting(1, 6, own))
		time.Sleep(24*time.Hour - 2*time.Second)
		justShortFailing := w.Ask(knitting(1, 1, own))
		w.stageFeed(knittingFeed, craftingtest.Item{Title: "n1"})
		time.Sleep(time.Second)
		justShort := w.Ask(knitting(1, 1, own))
		askedWhileKept := w.Asked("") - asked
		time.Sleep(time.Second)
		atTheHold := w.Ask(knitting(1, 1, own))

		if kept.Outcome != "k1" {
			t.Errorf("the place was first answered %q, want k1", kept.Outcome)
		}
		if underAnotherWindow.Outcome != "k1" {
			t.Fatalf("under another window, its feed failing, the place was answered %q, want its kept project k1", underAnotherWindow.Outcome)
		}
		if got := w.PhotoOf(underAnotherWindow.Card.Photo); got != craftingtest.PhotoURL("k1") {
			t.Errorf("under another window the kept project carries the JPEG served at %q, want its own, %q", got, craftingtest.PhotoURL("k1"))
		}
		if justShortFailing.Outcome != "k1" {
			t.Errorf("2 s short of 24 hours, its feed failing, the place was answered %q, want its kept project k1", justShortFailing.Outcome)
		}
		if justShort.Outcome != "k1" {
			t.Errorf("1 s short of 24 hours, its feed naming other posts and not k1, the place was answered %q, want its kept project k1", justShort.Outcome)
		}
		if askedWhileKept != 0 {
			t.Errorf("the hosts were asked %d times for a place kept 1 s short of 24 hours, want none", askedWhileKept)
		}
		if atTheHold.Outcome != "n1" {
			t.Errorf("the place at 24 hours was answered %q, want a project chosen afresh from the window's newest, n1", atTheHold.Outcome)
		}
	})

	t.Run("a change of box", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld()
			kept := w.Outcomes(requestsFor(boundary.Knitting, 2, 2)...)
			time.Sleep(time.Hour)
			w.stageFeed(knittingFeed, craftingtest.Item{Title: "n1"}, craftingtest.Item{Title: "n2"})

			atTheOldBox := w.Outcomes(requestsFor(boundary.Knitting, 2, 2)...)
			atTheNewBox := w.Outcomes(knitting(1, 2, image.Pt(10, 20)), knitting(2, 2, image.Pt(10, 20)))

			if slices.Sort(kept); !slices.Equal(kept, []string{"k1", "k2"}) {
				t.Fatalf("the places were first answered %v, want k1 and k2", kept)
			}
			if slices.Sort(atTheOldBox); !slices.Equal(atTheOldBox, []string{"k1", "k2"}) {
				t.Errorf("an hour on, at the same box, the places were answered %v, want their kept k1 and k2", atTheOldBox)
			}
			if slices.Sort(atTheNewBox); !slices.Equal(atTheNewBox, []string{"n1", "n2"}) {
				t.Errorf("at another box, the places were answered %v, want projects chosen afresh from the feed, n1 and n2", atTheNewBox)
			}
		})
	})
}

func TestUpToADayAFeedIsAskedOnlyForPlacesWithNoneAndAPhotoNotTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.Outcomes(knitting(1, 4, own), knitting(2, 4, own))
		feedsBefore, photosBefore := w.Asked(knittingFeed), len(w.AskedOf(imagePrefix))

		got := w.Outcomes(requestsFor(boundary.Knitting, 4, 4)...)
		time.Sleep(24*time.Hour - time.Second)
		feedsAfterFirstRead, photosAfterFirstRead := w.Asked(knittingFeed), len(w.AskedOf(imagePrefix))
		w.Outcomes(append(requestsFor(boundary.Knitting, 4, 4), knitting(1, 6, own))...)

		if slices.Sort(got); !slices.Equal(got, []string{"k1", "k2", "k3", "k4"}) {
			t.Errorf("the places were answered %v, want a staged project in each, k1 to k4", got)
		}
		if asked := feedsAfterFirstRead - feedsBefore; asked > 2 {
			t.Errorf("a read of 4 places, 2 of them with none, asked the feed %d times, want no more than 2", asked)
		}
		if w.Asked(knittingFeed) != feedsAfterFirstRead {
			t.Errorf("a read in which every place keeps a project asked the feed %d more times, want none", w.Asked(knittingFeed)-feedsAfterFirstRead)
		}
		if got := photosAfterFirstRead - photosBefore; got != 2 {
			t.Errorf("the image host was asked %d photos for the first read, want the 2 new ones", got)
		}
		if got := len(w.AskedOf(imagePrefix)) - photosAfterFirstRead; got != 0 {
			t.Errorf("the image host was asked %d photos for the second read and place 1 under another window, want none again", got)
		}
	})

	t.Run("another craft's feed naming a post whose photo answered", func(t *testing.T) {
		w := newWorld()
		w.Serve(crafts[1].feedURL, hosttest.Served{Body: craftingtest.Feed(craftingtest.Item{Title: "k1"})})
		w.Ask(knitting(1, 1, own))
		asked := len(w.AskedOf(imagePrefix))

		a := w.Ask(place(boundary.Sewing, 1, 1, own))

		if a.Outcome != "none" {
			t.Errorf("the sewing place was answered %q, want none", a.Outcome)
		}
		if got := len(w.AskedOf(imagePrefix)) - asked; got != 0 {
			t.Errorf("the sewing place asked %d more photos, want none: the photo answered once", got)
		}
	})
}

func TestAFailingFeedIsAskedOnceInFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.Serve(knittingFeed, hosttest.Served{Status: http.StatusInternalServerError})

		w.Outcomes(knitting(1, 2, own), knitting(2, 2, own))
		time.Sleep(5*time.Minute - time.Second)
		w.Ask(knitting(2, 2, own))

		if got := w.Asked(knittingFeed); got != 1 {
			t.Errorf("the feed was asked %d times within five minutes of its failure, want once", got)
		}
	})
}

func TestAPlaceWhoseWindowIsAllKeptElsewhereIsAnsweredNone(t *testing.T) {
	w := newWorld()
	w.Serve(knittingFeed, hosttest.Served{Body: craftingtest.Feed(craftingtest.Item{Title: "k1"})})

	first, second := w.Ask(knitting(1, 2, own)), w.Ask(knitting(2, 2, own))

	if first.Outcome != "k1" {
		t.Errorf("the first place was answered %q, want k1", first.Outcome)
	}
	if second.Outcome != "none" {
		t.Errorf("the second place was answered %q, want none: the window's only post is kept in the first", second.Outcome)
	}
}

func TestEachPhotoIsShapedAtTheBoxItsRequestAsks(t *testing.T) {
	w := newWorld()

	for _, box := range []image.Point{image.Pt(10, 20), image.Pt(24, 12)} {
		a := w.Ask(knitting(1, 1, box))

		if a.Card == nil {
			t.Fatalf("at %v the answer is %q, want a card", box, a.Outcome)
		}
		if photo, _ := phototest.Decoded(a.Card.Photo); photo.Bounds().Size() != box {
			t.Errorf("at %v the photo is %v, want the box it was asked at", box, photo.Bounds().Size())
		}
	}
}

func TestAPhotoIsAdmittedAtItsCeilingAndRefusedOneByteOver(t *testing.T) {
	ceiling := int(photoConfig().MaxBytes)
	for over, want := range []string{"k1", "oversize"} {
		t.Run(fmt.Sprintf("%d over the ceiling", over), func(t *testing.T) {
			w := newWorld()
			w.Serve(craftingtest.PhotoURL("k1"), hosttest.Served{Body: phototest.Padded(phototest.Encode(phototest.Ramp(40, 40, 255), phototest.Lossless), ceiling+over, 0)})

			if got := w.Ask(knitting(1, 1, own)).Outcome; got != want {
				t.Errorf("a photo of %d bytes was answered %q, want %q", ceiling+over, got, want)
			}
		})
	}
}
