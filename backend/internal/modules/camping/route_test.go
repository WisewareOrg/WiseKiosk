package camping

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"net/http"
	"net/url"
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
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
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
			side := 30 + w.Len()
			w.Serve(photoAt(path), hosttest.Served{Body: phototest.Encode(phototest.Ramp(side, side, 255), 75)})
			w.photos[r.name] = append(w.photos[r.name], photoAt(path))
		}
	}
}

type answered = hosttest.Answered[boundary.CampingPayload]

// ask posts body to the route as the page does, and measures the answer.
func (w *world) ask(body any) answered {
	return hosttest.Ask(w.route, "/api/camping", func(card boundary.CampingPayload) string { return card.Name }, body)
}

// place is the request for the place at position, asking for the campground's photo at photoPosition, at box.
func place(position, photoPosition int, box image.Point) boundary.CampingRequest {
	return boundary.CampingRequest{Position: position, PhotoPosition: photoPosition, Width: box.X, Height: box.Y}
}

// requestsFor is the requests for positions 1..n, each for photoPosition at ownBox.
func requestsFor(n, photoPosition int) []boundary.CampingRequest {
	return hosttest.Positions(n, func(position int) boundary.CampingRequest { return place(position, photoPosition, own) })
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

// photoPosition is the position, counted from 1, of the campground's own staged photo the card
// carries at ownBox, or 0 where it carries no JPEG of one of them.
func (w *world) photoPosition(card *boundary.CampingPayload, all map[string][]image.Point) int {
	photo, format := phototest.Decoded(card.Photo)
	if format != "jpeg" {
		return 0
	}
	return slices.Index(all[card.Name], photo.Bounds().Size()) + 1
}

func TestTST122_ValidatePlaceAdmitsEachBoundAndRefusesJustPastWithoutEchoingIt(t *testing.T) {
	rows := []struct {
		name                                   string
		position, photoPosition, width, height int
		admitted                               bool
		echo                                   string
	}{
		{"place 1", 1, 1, 60, 60, true, ""},
		{"place 24", 24, 1, 60, 60, true, ""},
		{"place 0", 0, 1, 60, 60, false, ""},
		{"place 25", 25, 1, 60, 60, false, ""},
		{"a place far above any the page asks", 987654321, 1, 60, 60, false, "987654321"},
		{"photo position 1", 1, 1, 60, 60, true, ""},
		{"photo position 14", 1, 14, 60, 60, true, ""},
		{"photo position 0", 1, 0, 60, 60, false, ""},
		{"photo position 15", 1, 15, 60, 60, false, ""},
		{"photo position far above any the page asks", 1, 876543219, 60, 60, false, "876543219"},
		{"box 1 × 1", 1, 1, 1, 1, true, ""},
		{"width 0", 1, 1, 0, 60, false, ""},
		{"height 0", 1, 1, 60, 0, false, ""},
		{"a box far above any the page asks", 1, 1, math.MaxInt32, math.MaxInt32, true, ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			err := validatePlace(boundary.CampingRequest{Position: row.position, PhotoPosition: row.photoPosition, Width: row.width, Height: row.height})

			if admitted := err == nil; admitted != row.admitted {
				t.Fatalf("validatePlace returned %v, want admitted %t", err, row.admitted)
			}
			if err != nil && row.echo != "" && strings.Contains(err.Error(), row.echo) {
				t.Errorf("the rejection %q echoes the input %s", err, row.echo)
			}
		})
	}
}

func TestTST122_AnInvalidRequestIsRefusedBeforeItsKeptPlaceIsAnsweredOrAnythingAsked(t *testing.T) {
	w := newWorld(t)
	if w.ask(place(1, 1, image.Pt(60, 60))).Card == nil {
		t.Fatal("filling place 1 answered no card")
	}
	before := w.Asked("")

	a := w.ask(place(0, 1, image.Pt(60, 60)))

	if a.Status != http.StatusBadRequest || a.Outcome != "invalid-parameters" {
		t.Errorf("answered status %d, %q, want 400 invalid-parameters", a.Status, a.Outcome)
	}
	if after := w.Asked(""); after != before {
		t.Errorf("the hosts were asked %d times over the post, want none", after-before)
	}
}

// FuzzValidatePlace drives validatePlace with a position, a photo position and a box
// (`check-fuzz`, docs/CI.md § Backend fuzz) and asserts it returns without panicking or hanging.
func FuzzValidatePlace(f *testing.F) {
	f.Add(1, 1, 1, 1)
	f.Add(0, -1, 0, 0)

	f.Fuzz(func(t *testing.T, position, photoPosition, width, height int) {
		fuzztest.RunWithin(t, "FuzzValidatePlace", func() error {
			_ = validatePlace(boundary.CampingRequest{Position: position, PhotoPosition: photoPosition, Width: width, Height: height})
			return nil
		})
	})
}

// TestEachPlaceIsFilledFromTheListAndKeptUntilItsBoxChangesOrItsReselection runs each row in a
// fresh world under the module's own clock: the row's staging, then its requests in order. Each row's name opens with the items it performs.
func TestEachPlaceIsFilledFromTheListAndKeptUntilItsBoxChangesOrItsReselection(t *testing.T) {
	c := func(n int) record { return campgroundN(n) }
	refused := func(address string) func(*world) {
		return func(w *world) { w.Serve(address, hosttest.Served{Status: http.StatusInternalServerError}) }
	}
	hangs := func(address string) func(*world) {
		return func(w *world) { w.Serve(address, hosttest.Served{Hang: true}) }
	}
	answers := func(address string, body []byte) func(*world) {
		return func(w *world) { w.Serve(address, hosttest.Served{Body: body}) }
	}
	undecodable := []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")
	hostile, mixed := recordOf("hostile", "p1"), recordOf("mixed", "p1")
	hostile.images = []string{"http://www.nps.gov/h1.jpg", "https://example.com/h2.jpg"}
	mixed.images = []string{"http://www.nps.gov/h1.jpg", "https://example.com/h2.jpg", photoAddress("/v1.jpg"), photoAddress("/v2.jpg"), photoAddress("/v3.jpg")}
	three, twenty := campgroundN(1), campgroundN(1)
	three.images = three.images[:3]
	for p := photoCount + 1; p <= 20; p++ {
		twenty.images = append(twenty.images, photoAddress(fmt.Sprintf("/c1/p%d.jpg", p)))
	}
	box := image.Pt(10, 20)
	for _, row := range []struct {
		name         string
		stage        func(w *world) // before the first request; nil for none
		draws        []int
		requests     []boundary.CampingRequest
		want         []string    // the outcomes, in any order
		carries      map[int]int // the position of the photo each answered card carries, by request, at ownBox
		counts       map[int]int // the photoCount each answered card carries, by request
		never        []string    // addresses that must not be asked
		lists, parks int         // the list asked, and the parks asked
		photos       int         // every request to the image host
	}{
		{name: "TST125, TST119: four places over a list of six", requests: requestsFor(4, 1), want: []string{"c1", "c2", "c3", "c4"}, lists: 1, parks: 4, photos: 4},
		{name: "TST125, TST133: a list of two, three places", stage: func(w *world) { w.serveList(c(1), c(2)) }, requests: requestsFor(3, 1),
			want: []string{"c1", "c2", "none"}, lists: 1, parks: 2, photos: 2},
		{name: "TST135: its park does not parse, and a later place is drawn afresh", stage: answers(parkURL("p1"), []byte("not json")), draws: []int{0, 2},
			requests: requestsFor(2, 1), want: []string{"malformed-payload", "c3"}, lists: 1, parks: 2, photos: 1},
		{name: "TST139: a refused list, a request and another", stage: refused(listURL), requests: requestsFor(2, 1),
			want: []string{"upstream-status", "upstream-status"}, lists: 1},
		{name: "TST139: a refused park, a request and another", stage: func(w *world) {
			w.stage(c(1), c(2))
			refused(parkURL("p1"))(w)
		}, requests: requestsFor(2, 1), want: []string{"upstream-status", "upstream-status"}, lists: 1, parks: 1},
		{name: "TST138: one place keeping a campground and two with none", requests: slices.Concat(requestsFor(1, 1), requestsFor(3, 1), requestsFor(3, 1)),
			want: []string{"c1", "c1", "c2", "c3", "c1", "c2", "c3"}, lists: 1, parks: 3, photos: 3},
		{name: "TST125, TST136: an empty place asked for one photo asks the list, its park and that photo alone", requests: requestsFor(1, 3),
			want: []string{"c1"}, carries: map[int]int{0: 3}, counts: map[int]int{0: photoCount}, lists: 1, parks: 1, photos: 1},
		{name: "TST136: a kept place asked for another photo asks that photo alone, and asked again asks nothing",
			requests: []boundary.CampingRequest{place(1, 1, own), place(1, 2, own), place(1, 2, own), place(1, 1, own)},
			want:     []string{"c1", "c1", "c1", "c1"}, carries: map[int]int{0: 1, 1: 2, 2: 2, 3: 1}, lists: 1, parks: 1, photos: 2},
		{name: "TST136: a photo position past the campground's photos wraps to its first", stage: func(w *world) { w.stage(three) },
			requests: []boundary.CampingRequest{place(1, 1, own), place(1, 3, own), place(1, 4, own), place(1, 5, own)},
			want:     []string{"c1", "c1", "c1", "c1"}, carries: map[int]int{0: 1, 1: 3, 2: 1, 3: 2}, counts: map[int]int{0: 3, 1: 3, 2: 3, 3: 3}, lists: 1, parks: 1, photos: 3},
		{name: "TST136: the fourteenth photo of fourteen", requests: requestsFor(1, photoCount),
			want: []string{"c1"}, carries: map[int]int{0: photoCount}, counts: map[int]int{0: photoCount}, lists: 1, parks: 1, photos: 1},
		{name: "TST125: a campground naming twenty photos carries a count of fourteen", stage: func(w *world) { w.stage(twenty) }, requests: requestsFor(1, 1),
			want: []string{"c1"}, carries: map[int]int{0: 1}, counts: map[int]int{0: photoCount}, lists: 1, parks: 1, photos: 1},
		{name: "TST133, TST136: a kept campground's other photo refused, asked for twice, the held photo answering each time",
			stage:    refused(photoAt("/c1/p2.jpg")),
			requests: []boundary.CampingRequest{place(1, 1, own), place(1, 2, own), place(1, 2, own)},
			want:     []string{"c1", "c1", "c1"}, carries: map[int]int{0: 1, 1: 1, 2: 1}, lists: 1, parks: 1, photos: 3},
		{name: "TST133: a kept campground's other photo timing out, the held photo answering",
			stage:    hangs(photoAt("/c1/p2.jpg")),
			requests: []boundary.CampingRequest{place(1, 1, own), place(1, 2, own)},
			want:     []string{"c1", "c1"}, carries: map[int]int{0: 1, 1: 1}, lists: 1, parks: 1, photos: 2},
		{name: "TST133, TST136: a kept campground's other photo not decoding, asked for twice, the held photo answering and the photo asked once",
			stage:    answers(photoAt("/c1/p2.jpg"), undecodable),
			requests: []boundary.CampingRequest{place(1, 1, own), place(1, 2, own), place(1, 2, own)},
			want:     []string{"c1", "c1", "c1"}, carries: map[int]int{0: 1, 1: 1, 2: 1}, lists: 1, parks: 1, photos: 2},
		{name: "TST133: the photo of an empty place refused", stage: refused(photoAt("/c1/p1.jpg")), requests: requestsFor(1, 1),
			want: []string{"upstream-status"}, lists: 1, parks: 1, photos: 1},
		{name: "TST125, TST133, TST136: the photo of an empty place not decoding, and the place asked again",
			stage:    answers(photoAt("/c1/p1.jpg"), undecodable),
			requests: []boundary.CampingRequest{place(1, 1, own), place(1, 1, own)}, want: []string{"malformed-payload", "c2"}, lists: 1, parks: 2, photos: 2},
		{name: "TST119: a campground naming an http address and another host among valid photos", stage: func(w *world) { w.stage(hostile, mixed) }, requests: requestsFor(2, 1),
			want: []string{"mixed", "none"}, counts: map[int]int{0: 3}, never: []string{"http://", "https://example.com"}, lists: 1, parks: 1, photos: 1},
		{name: "TST137, TST136: every place at another box", requests: append(requestsFor(2, 1), place(1, 1, box), place(2, 1, box)),
			want: []string{"c1", "c2", "c1", "c2"}, lists: 1, parks: 4, photos: 4},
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
				for _, request := range row.requests {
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
					if want, ok := row.counts[i]; ok && a.Card.PhotoCount != want {
						t.Errorf("%s's answer %d carries a photo count of %d, want %d", a.Card.Name, i+1, a.Card.PhotoCount, want)
					}
					if request.Width == ownBox {
						at := w.photoPosition(a.Card, staged)
						if at == 0 {
							t.Errorf("%s's answer %d carries no JPEG of one of its own staged photos", a.Card.Name, i+1)
						}
						if want, ok := row.carries[i]; ok && at != want {
							t.Errorf("%s's answer %d carries its photo %d, want photo %d", a.Card.Name, i+1, at, want)
						}
						continue
					}
					if photo, _ := phototest.Decoded(a.Card.Photo); photo.Bounds().Size() != image.Pt(request.Width, request.Height) {
						t.Errorf("%s's photo of answer %d is %v, want the %dx%d box it was asked at, the staged photos being larger",
							a.Card.Name, i+1, photo.Bounds().Size(), request.Width, request.Height)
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

// travel is how many requests went to the records host and how many of them carried the key in
// X-Api-Key, how many requests to any host carried it in their address, and how many went to the
// image host and how many of those carried it in any header.
type travel struct{ records, recordsWithKey, keyInAddress, image, imageKeyInHeader int }

func (w *world) keyTravel() travel {
	var got travel
	for _, request := range w.Seen() {
		address, _ := url.Parse(request.URL)
		if strings.Contains(request.URL, canarytest.Value) {
			got.keyInAddress++
		}
		switch address.Host {
		case "developer.nps.gov":
			got.records++
			if request.Header.Get("X-Api-Key") == canarytest.Value {
				got.recordsWithKey++
			}
		case "www.nps.gov":
			got.image++
			for _, values := range request.Header {
				if slices.ContainsFunc(values, func(v string) bool { return strings.Contains(v, canarytest.Value) }) {
					got.imageKeyInHeader++
					break
				}
			}
		}
	}
	return got
}

func TestTST162_APlaceIsAnsweredWithItsOwnCampgroundsFieldsAndNothingElse(t *testing.T) {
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
	for _, request := range requestsFor(3, 1) {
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
			if at := w.photoPosition(a.Card, w.extents()); at != 1 {
				t.Errorf("carries the campground's photo %d, want its first, the one asked for", at)
			}
			if a.Card.PhotoCount != photoCount {
				t.Errorf("photo count = %d, want %d, the campground's photos", a.Card.PhotoCount, photoCount)
			}
			if strings.Contains(a.Recorder.Body.String(), "SENTINEL") {
				t.Errorf("the answer carries a field of the source's the card does not: %s", a.Recorder.Body)
			}
		})
	}
}

func TestTST151_ARouteAnswersAPhotoAndAListAtTheirDownloadCeilingsAndRefusesOneByteOver(t *testing.T) {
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
}

func TestTST133_AnEmptyPlaceWhoseOnlyAskedPhotoHangsFailsAsATimeoutAtTheDefaultDeadlineAndIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Hang: true})

		start := time.Now()
		first := w.ask(place(1, 1, own))
		waited := time.Since(start)
		second := w.ask(place(1, 1, own))

		if first.Outcome != "timeout" || second.Outcome != "timeout" {
			t.Errorf("the place was answered %q then %q, want timeout each time", first.Outcome, second.Outcome)
		}
		if waited != upstream.DefaultTimeout {
			t.Errorf("the first answer came after %s, want the photo supplier's %s deadline", waited, upstream.DefaultTimeout)
		}
		if got := w.Asked(photoHost); got != 2 {
			t.Errorf("the image host was asked %d times, want 2: nothing was kept to answer from", got)
		}
	})
}
