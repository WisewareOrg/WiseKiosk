package camping

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/hosttest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
)

const (
	// ownBox is the side of a square box larger than every staged photo, so a photo asked at it
	// comes out at its own extent.
	ownBox = 1 << 30

	photoHost   = "https://www.nps.gov/"
	parksPrefix = "https://developer.nps.gov/api/v1/parks"
	keyName     = "NPS_API_KEY"
	photoCount  = 14
)

var own = image.Pt(ownBox, ownBox)

// photoAt is the address the module asks the image host for the photo at path: a width of a
// thousand pixels and nothing else.
func photoAt(path string) string { return "https://www.nps.gov" + path + "?maxwidth=1000" }

// world is the fixture: every host the module may call, as one transport, and the module's route
// built over it as the assembly builds it, its key planted through its file. The standard staging
// is six campgrounds c1..c6, each with fourteen photos, in three parks p1..p3 of two each; each
// photo is a square JPEG of a side no other staged address has.
type world struct {
	*hosttest.World
	route  http.HandlerFunc
	script []int
	picked int
	// photos holds, for each campground staged, the addresses of its photos in list order.
	photos map[string][]string
}

func newWorld(t testing.TB) *world {
	return build(t, func(transport http.RoundTripper, pick func(int) int) CampingRoute { return newRoute(transport, pick) })
}

// newSeededWorld is the world with the route's draw a uniform pick from a seeded source, so a run
// repeats.
func newSeededWorld(t testing.TB) *world {
	return build(t, func(transport http.RoundTripper, _ func(int) int) CampingRoute {
		return newRoute(transport, rand.New(rand.NewPCG(1, 2)).IntN)
	})
}

func build(t testing.TB, route func(http.RoundTripper, func(int) int) CampingRoute) *world {
	canarytest.Plant(t, keyName)
	w := &world{World: hosttest.New(), photos: map[string][]string{}}
	w.route = route(w.World, w.pick).PostApiCamping
	records := make([]record, 6)
	for i := range records {
		records[i] = campgroundN(i + 1)
	}
	w.stage(records...)
	return w
}

// campgroundN is c<n>, in park p<(n+1)/2>, with photos /c<n>/p1.jpg to /c<n>/p14.jpg.
func campgroundN(n int) record {
	r := recordOf(fmt.Sprintf("c%d", n), fmt.Sprintf("p%d", (n+1)/2))
	r.images = nil
	for p := 1; p <= photoCount; p++ {
		r.images = append(r.images, photoAddress(fmt.Sprintf("/c%d/p%d.jpg", n, p)))
	}
	return r
}

// draws scripts the module's successive draws: each is the index into the options left, clipped
// to them, and every draw past the script is the first option.
func (w *world) draws(picks ...int) { w.script = picks }

func (w *world) pick(n int) int {
	i := 0
	if w.picked < len(w.script) {
		i = w.script[w.picked]
	}
	w.picked++
	return min(i, n-1)
}

// serveList answers the list request with records, staging nothing else.
func (w *world) serveList(records ...record) {
	w.Serve(listURL, hosttest.Served{Body: list(records...)})
}

// stage answers the list request with records, each record's park if none is staged, and each of
// its photos on the image host as a square JPEG whose side, at least 30, no other staged address
// has.
func (w *world) stage(records ...record) {
	w.serveList(records...)
	for _, r := range records {
		if w.Staged(parkURL(r.parkCode)) == nil {
			w.Serve(parkURL(r.parkCode), hosttest.Served{Body: parkRecord(r.parkCode, "Park "+r.parkCode, "About "+r.parkCode+".", "UT")})
		}
		w.photos[r.name] = nil
		for _, image := range r.images {
			path, ok := strings.CutPrefix(image, "https://www.nps.gov")
			if !ok {
				continue
			}
			path, _, _ = strings.Cut(path, "?")
			w.servePhoto(photoAt(path))
			w.photos[r.name] = append(w.photos[r.name], photoAt(path))
		}
	}
}

// servePhoto answers address with a square JPEG whose side, at least 30, no other staged address has.
func (w *world) servePhoto(address string) {
	side := 30 + w.Len()
	w.Serve(address, hosttest.Served{Body: phototest.Encode(phototest.Ramp(side, side, 255), 75)})
}

type answered = hosttest.Answered[boundary.CampingPayload]

// ask posts body to the route as the page does, and measures the answer.
func (w *world) ask(body any) answered {
	return hosttest.Ask(w.route, "/api/camping", func(card boundary.CampingPayload) string { return card.Name }, body)
}

// place is the request for the place at position, asking each campground for photos photos, at box.
func place(position, photos int, box image.Point) boundary.CampingRequest {
	return boundary.CampingRequest{Position: position, Photos: photos, Width: box.X, Height: box.Y}
}

// requestsFor is the requests for positions 1..n, each at ownBox.
func requestsFor(n, photos int) []boundary.CampingRequest {
	return hosttest.Positions(n, func(position int) boundary.CampingRequest { return place(position, photos, own) })
}

// photosAsked is the address of every request to the image host, sorted.
func (w *world) photosAsked() []string {
	var got []string
	for _, request := range w.Seen() {
		if strings.HasPrefix(request.URL, photoHost) {
			got = append(got, request.URL)
		}
	}
	slices.Sort(got)
	return got
}

// extentOf is the size of the image body, or false where it does not decode.
func extentOf(body []byte) (image.Point, bool) {
	config, _, err := image.DecodeConfig(bytes.NewReader(body))
	return image.Pt(config.Width, config.Height), err == nil
}

// extents is the size of each staged photo that decodes, in each campground's list order, as the
// hosts hold them now.
func (w *world) extents() map[string][]image.Point {
	out := map[string][]image.Point{}
	for name, addresses := range w.photos {
		for _, address := range addresses {
			if extent, ok := extentOf(w.Staged(address)); ok {
				out[name] = append(out[name], extent)
			}
		}
	}
	return out
}

// photosInListOrder reports the first fault of a card asked at ownBox: a photo that is not a JPEG
// or not one of the campground's own staged photos, or one out of the list's order.
func (w *world) photosInListOrder(card *boundary.CampingPayload, all map[string][]image.Point) string {
	staged := all[card.Name]
	next := 0
	for i, shaped := range card.Photos {
		photo, format := phototest.Decoded(shaped)
		if format != "jpeg" {
			return fmt.Sprintf("photo %d decodes as %q, want a JPEG", i+1, format)
		}
		at := slices.Index(staged[next:], photo.Bounds().Size())
		if at < 0 {
			return fmt.Sprintf("photo %d is %v, not one of %s's own photos after the one before it, in list order", i+1, photo.Bounds().Size(), card.Name)
		}
		next += at + 1
	}
	return ""
}

func TestARequestOutsideItsBoundsIsRefusedBeforeAnythingIsAskedOrAKeptPlaceAnswered(t *testing.T) {
	rows := []struct {
		name                            string
		position, photos, width, height int
		admitted                        bool
		echo                            string
	}{
		{"place 1", 1, 1, 60, 60, true, ""},
		{"place 24", 24, 1, 60, 60, true, ""},
		{"place 0", 0, 1, 60, 60, false, ""},
		{"place 25", 25, 1, 60, 60, false, ""},
		{"a place far above any the page asks", 987654321, 1, 60, 60, false, "987654321"},
		{"photos 14", 1, 14, 60, 60, true, ""},
		{"photos 0", 1, 0, 60, 60, false, ""},
		{"photos 15", 1, 15, 60, 60, false, ""},
		{"photos far above any the page asks", 1, 876543219, 60, 60, false, "876543219"},
		{"box 1 × 1", 1, 1, 1, 1, true, ""},
		{"width 0", 1, 1, 0, 60, false, ""},
		{"height 0", 1, 1, 60, 0, false, ""},
		{"a box far above any the page asks", 1, 1, math.MaxInt32, math.MaxInt32, true, ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			w := newWorld(t)
			if w.ask(place(1, 1, image.Pt(60, 60))).Card == nil {
				t.Fatal("filling place 1 answered no card")
			}
			before := w.Asked("")

			a := w.ask(place(row.position, row.photos, image.Pt(row.width, row.height)))

			refused := a.Status == http.StatusBadRequest && a.Outcome == "invalid-parameters"
			if refused == row.admitted {
				t.Fatalf("answered status %d, %q, want admitted %t", a.Status, a.Outcome, row.admitted)
			}
			if refused && w.Asked("") != before {
				t.Errorf("the hosts were asked %d times over the refused post, want none", w.Asked("")-before)
			}
			if refused && row.echo != "" && strings.Contains(a.Recorder.Body.String(), row.echo) {
				t.Errorf("the rejection %q echoes the input %s", a.Recorder.Body, row.echo)
			}
		})
	}
}

// FuzzValidatePlace drives validatePlace with a position, a photo number and a box
// (`check-fuzz`, docs/CI.md § Backend fuzz) and asserts it returns without panicking or hanging.
func FuzzValidatePlace(f *testing.F) {
	f.Add(1, 1, 1, 1)
	f.Add(0, -1, 0, 0)

	f.Fuzz(func(t *testing.T, position, photos, width, height int) {
		fuzztest.RunWithin(t, "FuzzValidatePlace", func() error {
			_ = validatePlace(boundary.CampingRequest{Position: position, Photos: photos, Width: width, Height: height})
			return nil
		})
	})
}

// TestEachPlaceIsFilledFromTheListAndKeptUntilItsBoxChangesOrItsReselection runs each row in a
// fresh world under the module's own clock: the row's staging, then one read of every place at one
// box. A row differs only in the staged world.
func TestEachPlaceIsFilledFromTheListAndKeptUntilItsBoxChangesOrItsReselection(t *testing.T) {
	const places, photos = 3, 2
	hostile, mixed := recordOf("hostile", "p1"), recordOf("mixed", "p1")
	refusedClasses := []string{
		"http://www.nps.gov/h1.jpg", "https://example.com/h2.jpg", "https://evil.example/www.nps.gov/h3.jpg",
		"https://www.nps.gov.evil.example/h4.jpg", "https://www.nps.gov:8443/h5.jpg",
	}
	hostile.images = refusedClasses
	mixed.images = append(slices.Clone(refusedClasses), "https://WWW.NPS.GOV/v1.jpg", photoAddress("/v2.jpg"), photoAddress("/v3.jpg"))
	firstTwo := func(campground string) []string {
		return []string{photoAt("/" + campground + "/p1.jpg"), photoAt("/" + campground + "/p2.jpg")}
	}
	for _, row := range []struct {
		name    string
		stage   func(w *world) // before the read
		draws   []int
		want    []string // the outcomes, in any order
		fetched []string // every request to the image host, in any order
	}{
		{name: "photos at addresses of each refused class", stage: func(w *world) {
			w.stage(hostile, mixed)
			w.servePhoto(photoAt("/v1.jpg"))
			w.photos["mixed"] = slices.Insert(w.photos["mixed"], 2, photoAt("/v1.jpg"))
		}, want: []string{"mixed", "none", "none"}, fetched: []string{photoAt("/v1.jpg"), photoAt("/v2.jpg")}},
		{name: "a park refused", stage: func(w *world) { w.Serve(parkURL("p1"), hosttest.Served{Status: http.StatusInternalServerError}) }, draws: []int{0, 2, 3},
			want: []string{"upstream-status", "c3", "c5"}, fetched: slices.Concat(firstTwo("c3"), firstTwo("c5"))},
		{name: "a park that will not parse", stage: func(w *world) { w.Serve(parkURL("p1"), hosttest.Served{Body: []byte("not json")}) }, draws: []int{0, 2, 3},
			want: []string{"malformed-payload", "c3", "c5"}, fetched: slices.Concat(firstTwo("c3"), firstTwo("c5"))},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.draws(row.draws...)
				row.stage(w)

				staged := w.extents()
				var got []string
				for _, request := range requestsFor(places, photos) {
					a := w.ask(request)
					got = append(got, a.Outcome)
					if a.Card == nil {
						continue
					}
					if a.Card.MediaType != "image/jpeg" {
						t.Errorf("%s's media type is %q, want image/jpeg", a.Card.Name, a.Card.MediaType)
					}
					if n := len(a.Card.Photos); n != photos {
						t.Errorf("%s carries %d photos, want the %d asked for", a.Card.Name, n, photos)
					}
					if fault := w.photosInListOrder(a.Card, staged); fault != "" {
						t.Errorf("%s: %s", a.Card.Name, fault)
					}
				}

				if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(row.want))) {
					t.Errorf("outcomes = %v, want %v in any order", got, row.want)
				}
				if got, want := w.photosAsked(), slices.Sorted(slices.Values(row.fetched)); !slices.Equal(got, want) {
					t.Errorf("the image host was asked %v, want %v", got, want)
				}
			})
		})
	}
}

func TestAFailingListOrParkIsAskedOnceInFiveMinutes(t *testing.T) {
	for _, row := range []struct {
		name         string
		stage        func(w *world)
		lists, parks int
	}{
		{"a list", func(w *world) { w.Serve(listURL, hosttest.Served{Status: http.StatusInternalServerError}) }, 1, 0},
		{"a park", func(w *world) {
			w.stage(campgroundN(1), campgroundN(2))
			w.Serve(parkURL("p1"), hosttest.Served{Status: http.StatusInternalServerError})
		}, 1, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				row.stage(w)

				w.ask(place(1, 1, own))
				w.ask(place(2, 1, own))
				time.Sleep(5*time.Minute - time.Second)
				w.ask(place(2, 1, own))

				if got := w.Asked(listURL); got != row.lists {
					t.Errorf("the list was asked %d times, want %d", got, row.lists)
				}
				if got := w.Asked(parksPrefix); got != row.parks {
					t.Errorf("the parks were asked %d times, want %d", got, row.parks)
				}
			})
		})
	}
}

func TestEachPhotoIsShapedAtTheBoxItsRequestAsks(t *testing.T) {
	w := newWorld(t)
	first, second := image.Pt(10, 20), image.Pt(24, 12)

	a, b := w.ask(place(1, 2, first)), w.ask(place(1, 2, second))

	for _, row := range []struct {
		name   string
		answer answered
		box    image.Point
	}{{"the first box", a, first}, {"the second box", b, second}} {
		if row.answer.Card == nil || len(row.answer.Card.Photos) == 0 {
			t.Fatalf("at %s the answer is %q, want a card with photos", row.name, row.answer.Outcome)
		}
		for i, shaped := range row.answer.Card.Photos {
			if photo, _ := phototest.Decoded(shaped); photo.Bounds().Size() != row.box {
				t.Errorf("at %s photo %d is %v, want the %v it was asked at", row.name, i+1, photo.Bounds().Size(), row.box)
			}
		}
	}
	for _, request := range w.Seen() {
		if strings.HasPrefix(request.URL, photoHost) && !strings.HasSuffix(request.URL, "?maxwidth=1000") {
			t.Errorf("the image host was asked %s, want a width of a thousand pixels and nothing else", request.URL)
		}
	}
}

func TestAPlaceWhoseFirstPhotoHangsIsAnsweredWithTheLaterPhotosWhileThePageWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Hang: true})

		a := w.ask(place(1, 3, own))

		if a.Card == nil {
			t.Fatalf("the place was answered %q, want c1 with the photos that answered", a.Outcome)
		}
		if n := len(a.Card.Photos); n != 2 {
			t.Errorf("the card carries %d photos, want the 2 that answered", n)
		}
		if fault := w.photosInListOrder(a.Card, w.extents()); fault != "" {
			t.Error(fault)
		}
	})
}

func TestAKeptCampgroundIsAnsweredWhileItsSourceFailsBeforeItsDayIsOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		if w.ask(place(1, 2, own)).Card == nil {
			t.Fatal("filling place 1 answered no card")
		}
		for _, address := range []string{listURL, parkURL("p1"), photoAt("/c1/p1.jpg"), photoAt("/c1/p2.jpg"), photoAt("/c1/p3.jpg")} {
			w.Serve(address, hosttest.Served{Status: http.StatusInternalServerError})
		}
		time.Sleep(24*time.Hour - time.Second)

		sameRequest, morePhotos := w.ask(place(1, 2, own)), w.ask(place(1, 3, own))

		for _, a := range []answered{sameRequest, morePhotos} {
			if a.Outcome != "c1" || a.Card == nil || len(a.Card.Photos) != 2 {
				t.Errorf("the kept place was answered %q with %v, want c1 with the 2 photos it holds", a.Outcome, a.Card)
			}
		}
	})
}

func TestAPhotoTimeoutWithAPhotoInHandEndsTheAskingAndTheNextRequestAsksTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c1/p2.jpg"), hosttest.Served{Hang: true})

		first := w.ask(place(1, 3, own))
		askedAfterFirst := w.Asked(photoAt("/c1/p3.jpg"))
		w.servePhoto(photoAt("/c1/p2.jpg"))
		second := w.ask(place(1, 3, own))

		if first.Card == nil || len(first.Card.Photos) != 1 {
			t.Fatalf("the first request was answered %q with %v, want c1 with the one photo that landed", first.Outcome, first.Card)
		}
		if askedAfterFirst != 0 {
			t.Errorf("the third photo was asked %d times after the second timed out with one in hand, want never", askedAfterFirst)
		}
		if second.Card == nil || len(second.Card.Photos) != 3 {
			t.Fatalf("the next request was answered %q with %v, want c1 with all 3 photos", second.Outcome, second.Card)
		}
		if fault := w.photosInListOrder(second.Card, w.extents()); fault != "" {
			t.Error(fault)
		}
	})
}

func TestUpToADayTheSourceIsAskedOnlyForWhatDrawnCampgroundsNeedAndNothingTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c4/p1.jpg"), hosttest.Served{Body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")})
		photoRequests := func(campground string) int { return w.Asked(photoHost + campground + "/") }

		w.ask(place(1, 2, own))

		if got := photoRequests("c1"); got != 2 || w.Asked(parksPrefix) != 1 || w.Asked(photoHost) != 2 || w.Asked(listURL) != 1 {
			t.Errorf("a drawn campground cost %d of its photos, %d parks, %d image-host requests and %d lists, want 2, 1, 2 and 1", got, w.Asked(parksPrefix), w.Asked(photoHost), w.Asked(listURL))
		}

		w.ask(place(1, 3, own))

		if got := photoRequests("c1"); got != 3 {
			t.Errorf("a request for another number of photos left c1's photos asked %d times in all, want 3: only the third is new", got)
		}

		parksBefore := w.Asked(parksPrefix)
		for _, request := range requestsFor(3, 2) {
			w.ask(request)
		}

		if got := w.Asked(parksPrefix) - parksBefore; got > 2 {
			t.Errorf("a read of 3 places, one keeping its campground, asked %d parks, want no more than the 2 places with none", got)
		}

		asked := w.Asked("")
		for _, request := range requestsFor(3, 2) {
			w.ask(request)
		}

		if got := w.Asked("") - asked; got != 0 {
			t.Errorf("a read in which every place keeps its campground asked the hosts %d times, want none", got)
		}

		time.Sleep(24*time.Hour - time.Second)
		w.ask(place(4, 2, own))
		w.ask(place(4, 2, own))
		w.ask(place(5, 2, own))

		if got := w.Asked(listURL); got != 1 {
			t.Errorf("several empty places asked the list %d times in all, 1 s short of a day, want once", got)
		}
		if got := w.Asked(photoAt("/c4/p1.jpg")); got != 1 {
			t.Errorf("a photo that answers but will not decode was asked %d times across two requests, want once", got)
		}

		time.Sleep(time.Second)
		w.ask(place(7, 2, own))

		if got := w.Asked(listURL); got != 2 {
			t.Errorf("at a day the list was asked %d times in all, want twice", got)
		}
	})
}

func TestACampgroundKeepsItsPlaceForADayAndThePlaceIsThenDrawnAfresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.ask(place(1, 6, own))

		fewer := w.ask(place(1, 3, own))
		for _, address := range []string{listURL, parkURL("p1")} {
			w.Serve(address, hosttest.Served{Status: http.StatusInternalServerError})
		}
		asked := w.Asked("")
		time.Sleep(24*time.Hour - time.Second)
		justShort := w.ask(place(1, 3, own))
		askedWhileKept := w.Asked("") - asked
		w.stage(recordOf("n1", "p9"))
		time.Sleep(time.Second)
		atTheDay := w.ask(place(1, 3, own))

		if fewer.Card == nil || fewer.Card.Name != "c1" || fewer.Card.Park != "Park p1" || fewer.Card.State != "UT" || len(fewer.Card.Photos) != 3 {
			t.Errorf("a kept place asked for fewer photos was answered %q with %+v, want c1, its park and state, and 3 photos", fewer.Outcome, fewer.Card)
		}
		if justShort.Outcome != "c1" || askedWhileKept != 0 {
			t.Errorf("1 s short of a day, its source failing, the place was answered %q after %d requests, want c1 and none", justShort.Outcome, askedWhileKept)
		}
		if atTheDay.Outcome != "n1" {
			t.Errorf("at a day the place was answered %q, want a campground drawn afresh, n1", atTheDay.Outcome)
		}
	})

	t.Run("a change of box", func(t *testing.T) {
		w := newWorld(t)
		box := image.Pt(10, 20)
		w.ask(place(1, 2, own))
		w.ask(place(2, 2, own))
		parks := w.Asked(parksPrefix)

		for _, position := range []int{1, 2} {
			a := w.ask(place(position, 2, box))

			if a.Card == nil {
				t.Fatalf("place %d at the new box was answered %q, want a campground", position, a.Outcome)
			}
			if photo, _ := phototest.Decoded(a.Card.Photos[0]); photo.Bounds().Size() != box {
				t.Errorf("place %d's photo is %v, want the new box %v", position, photo.Bounds().Size(), box)
			}
		}
		if got := w.Asked(parksPrefix) - parks; got != 2 {
			t.Errorf("a change of box asked %d parks, want 2: each place drawn afresh", got)
		}
	})
}

func TestEveryPlaceGetsADifferentCampgroundAndAShortListIsShownWholeOverDays(t *testing.T) {
	t.Run("more campgrounds than places", func(t *testing.T) {
		w := newSeededWorld(t)

		var got []string
		for _, request := range requestsFor(4, 1) {
			got = append(got, w.ask(request).Outcome)
		}

		slices.Sort(got)
		if len(slices.Compact(slices.Clone(got))) != 4 || slices.Contains(got, "none") {
			t.Errorf("four places over a list of six were answered %v, want four different campgrounds", got)
		}
	})

	t.Run("fewer campgrounds than places", func(t *testing.T) {
		w := newSeededWorld(t)
		w.serveList(campgroundN(1), campgroundN(2))

		var got []string
		for _, request := range requestsFor(3, 1) {
			got = append(got, w.ask(request).Outcome)
		}

		slices.Sort(got)
		if want := []string{"c1", "c2", "none"}; !slices.Equal(got, want) {
			t.Errorf("three places over a list of two were answered %v, want each campground in one place and the rest none", got)
		}
	})

	t.Run("a short list over many days", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := newSeededWorld(t)
			w.stage(campgroundN(1), campgroundN(2), campgroundN(3))

			shown := map[string]int{}
			for range 60 {
				shown[w.ask(place(1, 1, own)).Outcome]++
				time.Sleep(24 * time.Hour)
			}

			for _, name := range []string{"c1", "c2", "c3"} {
				if shown[name] == 0 {
					t.Errorf("%s was never shown to a place asked a day apart for 60 days over a list of three: %v", name, shown)
				}
			}
		})
	})
}

func TestAPlaceIsAnsweredWithItsOwnCampgroundsFieldsAndNothingElse(t *testing.T) {
	w := newWorld(t)
	var records []record
	for _, row := range []struct {
		n     int
		state string
	}{{1, "CO"}, {3, "NM"}, {5, "WY"}} {
		r := campgroundN(row.n)
		r.addresses = []address{{"Physical", row.state}, {"Mailing", "UT"}}
		records = append(records, r)
	}
	w.stage(records...)

	var answers []answered
	for _, request := range requestsFor(3, 3) {
		answers = append(answers, w.ask(request))
	}

	for i, a := range answers {
		place := records[i]
		t.Run(place.name, func(t *testing.T) {

			if a.Card == nil {
				t.Fatalf("answered %q, want a card read strictly, with no field beyond the card's", a.Outcome)
			}
			if a.Card.Name != place.name {
				t.Errorf("name = %q, want %q", a.Card.Name, place.name)
			}
			if want := "Park " + place.parkCode; a.Card.Park != want {
				t.Errorf("park = %q, want %q", a.Card.Park, want)
			}
			if want := place.addresses[0].state; a.Card.State != want {
				t.Errorf("state = %q, want %q, its physical address's", a.Card.State, want)
			}
			if want := "About " + place.parkCode + "."; a.Card.ParkDescription != want {
				t.Errorf("park description = %q, want %q", a.Card.ParkDescription, want)
			}
			if a.Card.Description != place.description {
				t.Errorf("description = %q, want %q", a.Card.Description, place.description)
			}
			if a.Card.MediaType != "image/jpeg" {
				t.Errorf("media type = %q, want image/jpeg", a.Card.MediaType)
			}
			if n := len(a.Card.Photos); n < 1 || n > 3 {
				t.Errorf("carries %d photos, want from 1 to the 3 asked for", n)
			}
			if fault := w.photosInListOrder(a.Card, w.extents()); fault != "" {
				t.Error(fault)
			}
			if strings.Contains(a.Recorder.Body.String(), "SENTINEL") {
				t.Errorf("the answer carries a field of the source's the card does not: %s", a.Recorder.Body)
			}
		})
	}
}

func TestAPhotoAndTheListAreAdmittedAtTheirCeilingsAndRefusedOneByteOverOrPastTheDecodeBound(t *testing.T) {
	padded := func(body []byte, size int, fill byte) []byte {
		return append(body, bytes.Repeat([]byte{fill}, size-len(body))...)
	}
	for _, row := range []struct {
		name    string
		stage   func(w *world, over int)
		size    int
		outcome string
	}{
		{"a photo", func(w *world, size int) {
			w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Body: padded(phototest.Encode(phototest.Ramp(40, 40, 255), phototest.Lossless), size, 0)})
		}, 1 << 20, "c1"},
		{"a list", func(w *world, size int) {
			w.Serve(listURL, hosttest.Served{Body: padded(list(campgroundN(1)), size, ' ')})
		}, 8 << 20, "c1"},
	} {
		for _, over := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s %d over", row.name, over), func(t *testing.T) {
				w := newWorld(t)
				row.stage(w, row.size+over)
				want := row.outcome
				if over == 1 {
					want = "oversize"
				}

				if got := w.ask(place(1, 1, own)).Outcome; got != want {
					t.Errorf("%s of %d bytes was answered %q, want %q", row.name, row.size+over, got, want)
				}
			})
		}
	}

	t.Run("a photo declaring more pixels than the decode bound", func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Body: phototest.Encode(phototest.Ramp(3, 666667, 255), phototest.Lossless)})

		if got := w.ask(place(1, 1, own)).Outcome; got != "malformed-payload" {
			t.Errorf("a photo declaring 2,000,001 pixels was answered %q, want malformed-payload", got)
		}
	})
}
