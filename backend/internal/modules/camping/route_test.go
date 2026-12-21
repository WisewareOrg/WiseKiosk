package camping

import (
	"bytes"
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

// newUndrivenWorld is the world with the route built as the assembly builds it, its draw left to
// chance.
func newUndrivenWorld(t testing.TB) *world {
	return build(t, func(transport http.RoundTripper, _ func(int) int) CampingRoute { return NewRoute(transport) })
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
// fresh world under the module's own clock: the row's staging, then its requests in order. Each row's name opens with the items it performs.
func TestEachPlaceIsFilledFromTheListAndKeptUntilItsBoxChangesOrItsReselection(t *testing.T) {
	c := func(n int) record { return campgroundN(n) }
	serving := func(served hosttest.Served) func(...string) func(*world) {
		return func(addresses ...string) func(*world) {
			return func(w *world) {
				for _, address := range addresses {
					w.Serve(address, served)
				}
			}
		}
	}
	refused := serving(hosttest.Served{Status: http.StatusInternalServerError})
	hangs := serving(hosttest.Served{Hang: true})
	answers := func(address string, body []byte) func(*world) {
		return func(w *world) { w.Serve(address, hosttest.Served{Body: body}) }
	}
	undecodable := []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")
	hostile, mixed := recordOf("hostile", "p1"), recordOf("mixed", "p1")
	refusedClasses := []string{
		"http://www.nps.gov/h1.jpg", "https://example.com/h2.jpg", "https://evil.example/www.nps.gov/h3.jpg",
		"https://www.nps.gov.evil.example/h4.jpg", "https://www.nps.gov:8443/h5.jpg",
	}
	hostile.images = refusedClasses
	mixed.images = append(slices.Clone(refusedClasses), "https://WWW.NPS.GOV/v1.jpg", photoAddress("/v2.jpg"), photoAddress("/v3.jpg"))
	box := image.Pt(10, 20)
	for _, row := range []struct {
		name         string
		stage        func(w *world) // before the first request; nil for none
		then         func(w *world) // after the first request, before the next; nil for none
		draws        []int
		requests     []boundary.CampingRequest
		want         []string    // the outcomes, in any order
		counts       map[int]int // the photos each answered card, by request, carries
		never        []string    // addresses that must not be asked
		lists, parks int         // the list asked, and the parks asked
		photos       int         // every request to the image host
	}{
		{name: "TST125, TST119: four places over a list of six", requests: requestsFor(4, 2), want: []string{"c1", "c2", "c3", "c4"}, lists: 1, parks: 4, photos: 8},
		{name: "TST125, TST133: a list of two, three places", stage: func(w *world) { w.serveList(c(1), c(2)) }, requests: requestsFor(3, 2),
			want: []string{"c1", "c2", "none"}, lists: 1, parks: 2, photos: 4},
		{name: "TST135: its park does not parse, and a later place is drawn afresh", stage: answers(parkURL("p1"), []byte("not json")), draws: []int{0, 2},
			requests: requestsFor(2, 2), want: []string{"malformed-payload", "c3"}, lists: 1, parks: 2, photos: 2},
		{name: "TST138: one place keeping a campground and two with none", requests: slices.Concat(requestsFor(1, 2), requestsFor(3, 2), requestsFor(3, 2)),
			want: []string{"c1", "c1", "c2", "c3", "c1", "c2", "c3"}, lists: 1, parks: 3, photos: 6},
		{name: "TST133, TST136: the second photo of the drawn campground refused, and a place asked again", stage: refused(photoAt("/c1/p2.jpg")),
			requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)},
			want:     []string{"c1", "c1"}, counts: map[int]int{0: 1, 1: 1}, lists: 1, parks: 1, photos: 3},
		{name: "TST133: the first photo of the drawn campground timing out ends its fill and fails the place", stage: hangs(photoAt("/c1/p1.jpg")), requests: requestsFor(1, 2),
			want: []string{"timeout"}, never: []string{photoAt("/c1/p2.jpg")}, lists: 1, parks: 1, photos: 1},
		{name: "TST133: a later photo of the drawn campground timing out ends its fill and keeps the photo that landed, and a place asked again asks that photo again and no other",
			stage: hangs(photoAt("/c1/p2.jpg")), requests: []boundary.CampingRequest{place(1, 3, own), place(1, 3, own)},
			want: []string{"c1", "c1"}, counts: map[int]int{0: 1, 1: 1}, never: []string{photoAt("/c1/p3.jpg")}, lists: 1, parks: 1, photos: 3},
		{name: "a refused photo of a kept campground answering on a later request is added in its list position",
			stage: refused(photoAt("/c1/p1.jpg")), then: func(w *world) { w.servePhoto(photoAt("/c1/p1.jpg")) },
			requests: []boundary.CampingRequest{place(1, 3, own), place(1, 3, own)},
			want:     []string{"c1", "c1"}, counts: map[int]int{0: 2, 1: 3}, lists: 1, parks: 1, photos: 4},
		{name: "a later photo of a kept campground timing out, then answering, is added in its list position after the photo that landed",
			stage: hangs(photoAt("/c1/p2.jpg")), then: func(w *world) { w.servePhoto(photoAt("/c1/p2.jpg")) },
			requests: []boundary.CampingRequest{place(1, 3, own), place(1, 3, own)},
			want:     []string{"c1", "c1"}, counts: map[int]int{0: 1, 1: 3}, lists: 1, parks: 1, photos: 4},
		{name: "TST133: every photo of the drawn campground refused", stage: refused(photoAt("/c1/p1.jpg"), photoAt("/c1/p2.jpg")),
			requests: requestsFor(1, 2), want: []string{"upstream-status"}, lists: 1, parks: 1, photos: 2},
		{name: "TST125, TST133, TST136: every photo of the drawn campground answering but not decoding",
			stage: func(w *world) {
				answers(photoAt("/c1/p1.jpg"), undecodable)(w)
				answers(photoAt("/c1/p2.jpg"), undecodable)(w)
			},
			requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)}, want: []string{"malformed-payload", "c2"}, lists: 1, parks: 2, photos: 4},
		{name: "TST125: one photo among several not decoding", stage: answers(photoAt("/c1/p1.jpg"), undecodable), requests: requestsFor(1, 2),
			want: []string{"c1"}, counts: map[int]int{0: 1}, lists: 1, parks: 1, photos: 2},
		{name: "TST133: a kept campground asked for fewer photos than the one still missing is answered from the photos it holds",
			stage: refused(photoAt("/c1/p1.jpg")), requests: []boundary.CampingRequest{place(1, 3, own), place(1, 1, own)},
			want: []string{"c1", "c1"}, counts: map[int]int{0: 2, 1: 1}, lists: 1, parks: 1, photos: 4},
		{name: "TST136: one photo of a kept campground not decoding, and a place asked again", stage: answers(photoAt("/c1/p1.jpg"), undecodable),
			requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)}, want: []string{"c1", "c1"}, counts: map[int]int{0: 1, 1: 1}, lists: 1, parks: 1, photos: 2},
		{name: "photos at addresses of each refused class", stage: func(w *world) {
			w.stage(hostile, mixed)
			w.servePhoto(photoAt("/v1.jpg"))
			w.photos["mixed"] = slices.Insert(w.photos["mixed"], 2, photoAt("/v1.jpg"))
		}, requests: requestsFor(2, 2), want: []string{"mixed", "none"}, counts: map[int]int{0: 2},
			never: []string{"http://", "https://example.com", "https://evil.example", "https://www.nps.gov.", "https://www.nps.gov:"}, lists: 1, parks: 1, photos: 2},
		{name: "TST137, TST136: every place at another box", requests: append(requestsFor(2, 2), place(1, 2, box), place(2, 2, box)),
			want: []string{"c1", "c2", "c1", "c2"}, lists: 1, parks: 4, photos: 8},
		{name: "TST137, TST136: a kept campground asked for fewer photos, then for more", requests: []boundary.CampingRequest{place(1, 6, own), place(1, 3, own), place(1, 8, own)},
			want: []string{"c1", "c1", "c1"}, counts: map[int]int{0: 6, 1: 3, 2: 8}, lists: 1, parks: 1, photos: 8},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.draws(row.draws...)
				if row.stage != nil {
					row.stage(w)
				}

				var got []answered
				staged := w.extents()
				for i, request := range row.requests {
					if i == 1 && row.then != nil {
						row.then(w)
						staged = w.extents()
					}
					got = append(got, w.ask(request))
				}

				var outcomes []string
				for i, a := range got {
					outcomes = append(outcomes, a.Outcome)
					if a.Card == nil {
						continue
					}
					request := row.requests[i]
					if a.Card.MediaType != "image/jpeg" {
						t.Errorf("%s's media type is %q, want image/jpeg", a.Card.Name, a.Card.MediaType)
					}
					if n := len(a.Card.Photos); n < 1 || n > request.Photos {
						t.Errorf("%s carries %d photos, want from 1 to the %d asked for", a.Card.Name, n, request.Photos)
					}
					if want, ok := row.counts[i]; ok && len(a.Card.Photos) != want {
						t.Errorf("%s's answer %d carries %d photos, want %d", a.Card.Name, i+1, len(a.Card.Photos), want)
					}
					if request.Width == ownBox {
						if fault := w.photosInListOrder(a.Card, staged); fault != "" {
							t.Errorf("%s's answer %d: %s", a.Card.Name, i+1, fault)
						}
						continue
					}
					for j, shaped := range a.Card.Photos {
						if photo, _ := phototest.Decoded(shaped); photo.Bounds().Size() != image.Pt(request.Width, request.Height) {
							t.Errorf("%s's photo %d of answer %d is %v, want the %dx%d box it was asked at, the staged photos being larger",
								a.Card.Name, j+1, i+1, photo.Bounds().Size(), request.Width, request.Height)
						}
					}
				}
				if !slices.Equal(slices.Sorted(slices.Values(outcomes)), slices.Sorted(slices.Values(row.want))) {
					t.Errorf("outcomes = %v, want %v in any order", outcomes, row.want)
				}
				if got := w.Asked(listURL); got != row.lists {
					t.Errorf("the list was asked %d times, want %d", got, row.lists)
				}
				if got := w.Asked(parksPrefix); got != row.parks {
					t.Errorf("the parks were asked %d times, want %d", got, row.parks)
				}
				if got := w.Asked(photoHost); got != row.photos {
					t.Errorf("the image host was asked %d times, want %d", got, row.photos)
				}
				for _, prefix := range row.never {
					if got := w.Asked(prefix); got != 0 {
						t.Errorf("%s was asked %d times, want never", prefix, got)
					}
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

func TestTST138_TheListIsAskedOnceADayForAnyNumberOfEmptyPlaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.serveList(campgroundN(1))

		for _, request := range requestsFor(3, 1) {
			w.ask(request)
		}
		askedAfterThreePlaces := w.Asked(listURL)

		time.Sleep(24*time.Hour - time.Second)
		w.ask(place(2, 1, own))
		w.ask(place(3, 1, own))
		askedJustShortOfADay := w.Asked(listURL)

		time.Sleep(time.Second)
		w.ask(place(2, 1, own))
		w.ask(place(3, 1, own))
		askedAtADay := w.Asked(listURL)

		if askedAfterThreePlaces != 1 {
			t.Errorf("one card and two places with none asked the list %d times, want once", askedAfterThreePlaces)
		}
		if askedJustShortOfADay != 1 {
			t.Errorf("1 s short of 24 h later the list was asked %d times in all, want still once", askedJustShortOfADay)
		}
		if askedAtADay != 2 {
			t.Errorf("at 24 h the list was asked %d times in all, want twice", askedAtADay)
		}
	})
}

func TestTST125_AnEmptyPlaceIsFilledWithTheCampgroundItsDrawSelects(t *testing.T) {
	w := newWorld(t)
	w.draws(2, 0, 1)

	var got []string
	for _, request := range requestsFor(3, 1) {
		got = append(got, w.ask(request).Outcome)
	}

	if want := []string{"c3", "c1", "c4"}; !slices.Equal(got, want) {
		t.Errorf("the places are answered %v, want %v: each the campground its draw selects among those no place holds", got, want)
	}
}

func TestTST125_AnUndrivenDrawChoosesEveryEligibleCampgroundGivenManyFills(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newUndrivenWorld(t)
		w.stage(campgroundN(1), campgroundN(2), campgroundN(3))

		chosen := map[string]int{}
		for i := range 200 {
			time.Sleep(7 * time.Second)
			chosen[w.ask(place(1, 1, image.Pt(i+10, 40))).Outcome]++
		}

		for _, name := range []string{"c1", "c2", "c3"} {
			if chosen[name] == 0 {
				t.Errorf("%s was never chosen over 200 fills of a list of three: %v", name, chosen)
			}
		}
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
