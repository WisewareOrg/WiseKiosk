package camping

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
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

// flight is the transport every outbound request passes through on its way to the staged hosts,
// counting those in flight at once. delay holds each request that long, under a driven clock.
type flight struct {
	next      http.RoundTripper
	mu        sync.Mutex
	delay     time.Duration
	now, peak int
}

func (f *flight) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.now++
	f.peak = max(f.peak, f.now)
	delay := f.delay
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.now--
		f.mu.Unlock()
	}()
	if delay > 0 {
		time.Sleep(delay)
	}
	return f.next.RoundTrip(r)
}

func (f *flight) peakNow() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.peak
}

func (f *flight) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.peak = f.now
}

// world is the fixture: every host the module may call, as one transport, and the module's route
// built over it as the assembly builds it, its key planted through its file. The standard staging
// is six campgrounds c1..c6, each with fourteen photos, in three parks p1..p3 of two each; each
// photo is a square JPEG of a side no other staged address has.
type world struct {
	*hosttest.World
	route  http.HandlerFunc
	flight *flight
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
	w.flight = &flight{next: w.World}
	w.route = route(w.flight, w.pick).PostApiCamping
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

// answered is what one exchange with the route measured: its status; its outcome, the card's name
// for a 200, "none" for a 204, "unreadable" for a 200 that is not exactly a card, or the failure's
// cause; a 200's card, read strictly so a field beyond the card's leaves it nil; and the answer as
// the route wrote it.
type answered struct {
	status   int
	outcome  string
	card     *boundary.CampingPayload
	recorder *httptest.ResponseRecorder
}

// ask posts body to the route as the page does, and measures the answer.
func (w *world) ask(body any) answered { return w.askWithin(context.Background(), body) }

func (w *world) askWithin(ctx context.Context, body any) answered {
	encoded, _ := json.Marshal(body)
	recorder := httptest.NewRecorder()
	w.route(recorder, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/camping", bytes.NewReader(encoded)))

	got := answered{status: recorder.Code, outcome: "none", recorder: recorder}
	var card boundary.CampingPayload
	decoder := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes()))
	decoder.DisallowUnknownFields()
	switch {
	case recorder.Code == http.StatusOK && decoder.Decode(&card) == nil:
		got.card, got.outcome = &card, card.Name
	case recorder.Code == http.StatusOK:
		got.outcome = "unreadable"
	case recorder.Code != http.StatusNoContent:
		var failure struct{ Cause string }
		_ = json.Unmarshal(recorder.Body.Bytes(), &failure)
		got.outcome = failure.Cause
	}
	return got
}

// place is the request for the place at position, asking each campground for photos photos, at box.
func place(position, photos int, box image.Point) boundary.CampingRequest {
	return boundary.CampingRequest{Position: position, Photos: photos, Width: box.X, Height: box.Y}
}

// requestsFor is the requests for positions 1..n, each at ownBox.
func requestsFor(n, photos int) []boundary.CampingRequest {
	requests := make([]boundary.CampingRequest, n)
	for i := range requests {
		requests[i] = place(i+1, photos, own)
	}
	return requests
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

func TestTST122_ARequestOutsideItsBoundsIsRejectedBeforeAnythingIsAskedOrAnswered(t *testing.T) {
	const absent = -1
	body := func(position, photos, width, height int) map[string]any {
		m := map[string]any{"position": position, "photos": photos, "width": width, "height": height}
		for k, v := range m {
			if v == absent {
				delete(m, k)
			}
		}
		return m
	}
	rows := []struct {
		name     string
		body     map[string]any
		admitted bool
		echo     string
	}{
		{"place 1", body(1, 1, 60, 60), true, ""},
		{"place 24", body(24, 1, 60, 60), true, ""},
		{"place 0", body(0, 1, 60, 60), false, ""},
		{"place 25", body(25, 1, 60, 60), false, ""},
		{"no place", body(absent, 1, 60, 60), false, ""},
		{"a place far above any the page asks", body(987654321, 1, 60, 60), false, "987654321"},
		{"photos 14", body(1, 14, 60, 60), true, ""},
		{"photos 0", body(1, 0, 60, 60), false, ""},
		{"photos 15", body(1, 15, 60, 60), false, ""},
		{"no photos", body(1, absent, 60, 60), false, ""},
		{"photos far above any the page asks", body(1, 876543219, 60, 60), false, "876543219"},
		{"box 1 × 1", body(1, 1, 1, 1), true, ""},
		{"width 0", body(1, 1, 0, 60), false, ""},
		{"height 0", body(1, 1, 60, 0), false, ""},
		{"no width", body(1, 1, absent, 60), false, ""},
		{"no height", body(1, 1, 60, absent), false, ""},
		{"a box far above any the page asks", body(1, 1, math.MaxInt32, math.MaxInt32), true, ""},
	}
	for _, kept := range []bool{false, true} {
		for _, row := range rows {
			t.Run(fmt.Sprintf("%s, place kept %t", row.name, kept), func(t *testing.T) {
				w := newWorld(t)
				if kept && w.ask(place(1, 1, image.Pt(60, 60))).card == nil {
					t.Fatal("filling place 1 answered no card")
				}
				before := w.Asked("")

				a := w.ask(row.body)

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
				if row.echo != "" && strings.Contains(a.recorder.Body.String(), row.echo) {
					t.Errorf("the rejection %q echoes the input %s", a.recorder.Body, row.echo)
				}
			})
		}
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
// fresh world under the module's own clock: the row's staging, then its requests in order, with its
// change made after the first. Each row's name opens with the items it performs.
func TestEachPlaceIsFilledFromTheListAndKeptUntilItsBoxChangesOrItsReselection(t *testing.T) {
	c := func(n int) record { return campgroundN(n) }
	all := []record{c(1), c(2), c(3), c(4), c(5), c(6)}
	refused := func(address string) func(*world) {
		return func(w *world) { w.Serve(address, hosttest.Served{Status: http.StatusInternalServerError}) }
	}
	answers := func(address string, body []byte) func(*world) {
		return func(w *world) { w.Serve(address, hosttest.Served{Body: body}) }
	}
	waits := func(d time.Duration) func(*world) { return func(*world) { time.Sleep(d) } }
	png := phototest.Encode(phototest.Ramp(150, 150, 255), phototest.Lossless)
	paddedTo := func(body []byte, n int) []byte {
		return append(bytes.Clone(body), bytes.Repeat([]byte(" "), n-len(body))...)
	}
	pastDecodeBound := phototest.Encode(phototest.Ramp(3, 666667, 255), phototest.Lossless)
	undecodable := []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")
	ineligible := c(1)
	ineligible.rv, ineligible.trailer = "0", "0"
	hostile, mixed := recordOf("hostile", "p1"), recordOf("mixed", "p1")
	hostile.images = []string{"http://www.nps.gov/h1.jpg", "https://example.com/h2.jpg"}
	mixed.images = []string{"http://www.nps.gov/h1.jpg", "https://example.com/h2.jpg", photoAddress("/v1.jpg"), photoAddress("/v2.jpg"), photoAddress("/v3.jpg")}
	oneParkOnly := func(w *world) { w.stage(c(1), c(2)) }
	var later []record
	for _, name := range []string{"n1", "n2", "n3"} {
		later = append(later, recordOf(name, "p1"))
	}
	listAt := func(size int) func(*world) {
		return func(w *world) { w.Serve(listURL, hosttest.Served{Body: paddedTo(list(all...), size)}) }
	}
	box := image.Pt(10, 20)
	twice := func(photos int) []boundary.CampingRequest {
		return []boundary.CampingRequest{place(1, photos, own), place(1, photos, own)}
	}
	for _, row := range []struct {
		name          string
		stage, change func(w *world) // before the first request, and after it; nil for none
		draws         []int
		requests      []boundary.CampingRequest
		want          []string    // the outcomes, in any order
		counts        map[int]int // the photos each answered card, by request, carries
		never         []string    // addresses that must not be asked
		lists, parks  int         // the list asked, and the parks asked
		photos        int         // every request to the image host
	}{
		{name: "TST125, TST119: four places over a list of six", requests: requestsFor(4, 2), want: []string{"c1", "c2", "c3", "c4"}, lists: 1, parks: 4, photos: 8},
		{name: "TST125, TST133: a list of two, three places", stage: func(w *world) { w.serveList(c(1), c(2)) }, requests: requestsFor(3, 2),
			want: []string{"c1", "c2", "none"}, lists: 1, parks: 2, photos: 4},
		{name: "TST133, TST128, TST138: a list naming no eligible campground", stage: func(w *world) { w.serveList(ineligible) }, requests: requestsFor(2, 2),
			want: []string{"none", "none"}, lists: 1},
		{name: "TST133: its list refused", stage: refused(listURL), requests: requestsFor(1, 2), want: []string{"upstream-status"}, lists: 1},
		{name: "TST133, TST135: its park refused", stage: refused(parkURL("p1")), requests: requestsFor(1, 2), want: []string{"upstream-status"}, lists: 1, parks: 1},
		{name: "TST135: its park does not parse, and a later place is drawn afresh", stage: answers(parkURL("p1"), []byte("not json")), draws: []int{0, 2},
			requests: requestsFor(2, 2), want: []string{"malformed-payload", "c3"}, lists: 1, parks: 2, photos: 2},
		{name: "TST133, TST136: the second photo of the drawn campground not answering", stage: refused(photoAt("/c1/p2.jpg")), requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)},
			want: []string{"upstream-status", "c2"}, lists: 1, parks: 2, photos: 4},
		{name: "TST133: every photo of the drawn campground not answering", stage: func(w *world) {
			refused(photoAt("/c1/p1.jpg"))(w)
			refused(photoAt("/c1/p2.jpg"))(w)
		}, requests: twice(2), want: []string{"upstream-status", "upstream-status"}, lists: 1, parks: 2, photos: 2},
		{name: "TST125, TST133, TST136: every photo of the drawn campground answering but not decoding",
			stage: func(w *world) {
				answers(photoAt("/c1/p1.jpg"), undecodable)(w)
				answers(photoAt("/c1/p2.jpg"), undecodable)(w)
			},
			requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)}, want: []string{"malformed-payload", "c2"}, lists: 1, parks: 2, photos: 4},
		{name: "TST125: one photo among several not decoding", stage: answers(photoAt("/c1/p1.jpg"), undecodable), requests: requestsFor(1, 2),
			want: []string{"c1"}, counts: map[int]int{0: 1}, lists: 1, parks: 1, photos: 2},
		{name: "TST151: a PNG at the photo ceiling", stage: answers(photoAt("/c1/p1.jpg"), paddedTo(png, 1<<20)), requests: twice(1),
			want: []string{"c1", "c1"}, lists: 1, parks: 1, photos: 1},
		{name: "TST151: a PNG one byte over the photo ceiling", stage: answers(photoAt("/c1/p1.jpg"), paddedTo(png, 1<<20+1)), requests: twice(1),
			want: []string{"oversize", "c2"}, lists: 1, parks: 2, photos: 2},
		{name: "TST151: a PNG one pixel past the decode bound", stage: answers(photoAt("/c1/p1.jpg"), pastDecodeBound), requests: requestsFor(1, 2),
			want: []string{"c1"}, counts: map[int]int{0: 1}, lists: 1, parks: 1, photos: 2},
		{name: "TST151: a list at the records ceiling", stage: listAt(8 << 20), requests: requestsFor(1, 2), want: []string{"c1"}, lists: 1, parks: 1, photos: 2},
		{name: "TST151: a list one byte over the records ceiling", stage: listAt(8<<20 + 1), requests: requestsFor(2, 2), want: []string{"oversize", "oversize"}, lists: 1},
		{name: "TST119: a campground naming an http address and another host among valid photos", stage: func(w *world) { w.stage(hostile, mixed) }, requests: requestsFor(2, 2),
			want: []string{"mixed", "none"}, counts: map[int]int{0: 2}, never: []string{"http://", "https://example.com"}, lists: 1, parks: 1, photos: 2},
		{name: "TST137, TST136: 1 s short of its reselection, kept", draws: []int{0, 1}, change: waits(24*time.Hour - time.Second), requests: twice(2), want: []string{"c1", "c1"}, lists: 1, parks: 1, photos: 2},
		{name: "TST137, TST136: at its reselection, chosen afresh", draws: []int{0, 1}, change: waits(24 * time.Hour), requests: twice(2), want: []string{"c1", "c2"}, lists: 2, parks: 2, photos: 4},
		{name: "TST137: its campground has left the list", change: func(w *world) { w.serveList(c(2), c(3)) }, requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)},
			want: []string{"c1", "c1"}, lists: 1, parks: 1, photos: 2},
		{name: "TST137: the list has changed", change: func(w *world) { w.stage(later...) }, requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)},
			want: []string{"c1", "c1"}, lists: 1, parks: 1, photos: 2},
		{name: "TST137: its source has begun to fail", change: func(w *world) {
			refused(listURL)(w)
			refused(parkURL("p1"))(w)
			refused(photoAt("/c1/p1.jpg"))(w)
			refused(photoAt("/c1/p2.jpg"))(w)
		}, requests: []boundary.CampingRequest{place(1, 2, own), place(1, 2, own)}, want: []string{"c1", "c1"}, lists: 1, parks: 1, photos: 2},
		{name: "TST137, TST136: every place at another box", requests: append(requestsFor(2, 2), place(1, 2, box), place(2, 2, box)),
			want: []string{"c1", "c2", "c1", "c2"}, lists: 1, parks: 4, photos: 8},
		{name: "TST137, TST136: a kept campground asked for fewer photos", requests: []boundary.CampingRequest{place(1, 6, own), place(1, 3, own)},
			want: []string{"c1", "c1"}, counts: map[int]int{0: 6, 1: 3}, lists: 1, parks: 1, photos: 6},
		{name: "TST137, TST136: a kept campground asked for fewer photos, then for more", requests: []boundary.CampingRequest{place(1, 6, own), place(1, 3, own), place(1, 8, own)},
			want: []string{"c1", "c1", "c1"}, counts: map[int]int{0: 6, 1: 3, 2: 6}, lists: 1, parks: 1, photos: 6},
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
					if i == 1 && row.change != nil {
						staged = w.extents()
						row.change(w)
					}
					got = append(got, w.ask(request))
				}

				var outcomes []string
				for i, a := range got {
					outcomes = append(outcomes, a.outcome)
					if a.card == nil {
						continue
					}
					request := row.requests[i]
					if a.card.MediaType != "image/jpeg" {
						t.Errorf("%s's media type is %q, want image/jpeg", a.card.Name, a.card.MediaType)
					}
					if n := len(a.card.Photos); n < 1 || n > request.Photos {
						t.Errorf("%s carries %d photos, want from 1 to the %d asked for", a.card.Name, n, request.Photos)
					}
					if want, ok := row.counts[i]; ok && len(a.card.Photos) != want {
						t.Errorf("%s's answer %d carries %d photos, want %d", a.card.Name, i+1, len(a.card.Photos), want)
					}
					if request.Width == ownBox {
						if fault := w.photosInListOrder(a.card, staged); fault != "" {
							t.Errorf("%s's answer %d: %s", a.card.Name, i+1, fault)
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

	for _, row := range []struct {
		name    string
		refused string
		prefix  string
		after   time.Duration
		asked   int
	}{
		{"a refused list asked again 1 s short of five minutes", listURL, listURL, 5*time.Minute - time.Second, 1},
		{"a refused list asked again at five minutes", listURL, listURL, 5 * time.Minute, 2},
		{"a refused park, every campground of the list in it, asked again 1 s short of five minutes", parkURL("p1"), parksPrefix, 5*time.Minute - time.Second, 1},
		{"a refused park, every campground of the list in it, asked again at five minutes", parkURL("p1"), parksPrefix, 5 * time.Minute, 2},
	} {
		t.Run("TST139: "+row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				oneParkOnly(w)
				refused(row.refused)(w)

				w.ask(place(1, 2, own))
				time.Sleep(row.after)
				w.ask(place(1, 2, own))

				if got := w.Asked(row.prefix); got != row.asked {
					t.Errorf("%s was asked %d times, want %d", row.prefix, got, row.asked)
				}
			})
		})
	}
}

func TestTST136_RequestsAtOnceForOnePlaceFetchItsPhotosOnceThoughTheFirstGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Held, w.HeldPrefix = make(chan struct{}), photoHost
		request := place(1, 1, own)
		ctx, giveUp := context.WithCancel(context.Background())
		var second answered
		var both sync.WaitGroup
		both.Go(func() { w.askWithin(ctx, request) })
		<-w.Held
		both.Go(func() { second = w.ask(request) })
		synctest.Wait()

		giveUp()
		synctest.Wait()
		close(w.Held)
		both.Wait()

		if second.outcome != "c1" {
			t.Errorf("the second request answered %q, want c1", second.outcome)
		}
		if got := w.Asked(parksPrefix); got != 1 {
			t.Errorf("the park was asked %d times, want once: the fill given up on was not finished", got)
		}
		if got := w.Asked(photoHost); got != 1 {
			t.Errorf("c1's photo was fetched %d times, want once", got)
		}
	})
}

func TestARouteHasAtMostOneOutboundRequestInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.flight.delay = time.Second
		var all sync.WaitGroup
		for _, request := range requestsFor(3, 1) {
			all.Go(func() { w.ask(request) })
		}
		all.Wait()

		if peak := w.flight.peakNow(); peak != 1 {
			t.Errorf("the most requests in flight at once = %d, want exactly 1 (0 would mean none was seen)", peak)
		}

		w.flight.reset()
		for range 2 {
			all.Go(func() {
				request := httptest.NewRequest(http.MethodGet, photoAt("/c1/p1.jpg"), nil)
				_, _ = w.flight.RoundTrip(request)
			})
		}
		all.Wait()

		if peak := w.flight.peakNow(); peak != 2 {
			t.Errorf("two simultaneous requests sent straight through the counter read %d in flight, want 2: it cannot see an overlap", peak)
		}
	})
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

func TestTST138_ParksAreAskedOnlyForPlacesWithNoCampgroundKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)

		for _, request := range requestsFor(4, 1) {
			w.ask(request)
		}
		askedForFourEmptyPlaces := w.Asked(parksPrefix)

		time.Sleep(24*time.Hour - time.Second)
		for _, request := range requestsFor(4, 1) {
			w.ask(request)
		}
		askedAfterTheSameReadJustShortOfADay := w.Asked(parksPrefix)

		for _, request := range requestsFor(6, 1) {
			w.ask(request)
		}
		askedAfterFourKeptAndTwoEmpty := w.Asked(parksPrefix)

		if askedForFourEmptyPlaces != 4 {
			t.Errorf("a read of four empty places asked %d parks, want four", askedForFourEmptyPlaces)
		}
		if askedAfterTheSameReadJustShortOfADay != 4 {
			t.Errorf("the same read 1 s short of 24 h asked %d parks in all, want none more", askedAfterTheSameReadJustShortOfADay)
		}
		if askedAfterFourKeptAndTwoEmpty != 6 {
			t.Errorf("a read of four kept places and two empty asked %d parks in all, want two more", askedAfterFourKeptAndTwoEmpty)
		}
	})
}

func TestTST125_AnEmptyPlaceIsFilledWithTheCampgroundItsDrawSelects(t *testing.T) {
	w := newWorld(t)
	w.draws(2, 0, 1)

	var got []string
	for _, request := range requestsFor(3, 1) {
		got = append(got, w.ask(request).outcome)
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
			chosen[w.ask(place(1, 1, image.Pt(i+10, 40))).outcome]++
		}

		for _, name := range []string{"c1", "c2", "c3"} {
			if chosen[name] == 0 {
				t.Errorf("%s was never chosen over 200 fills of a list of three: %v", name, chosen)
			}
		}
	})
}

// travel is where the key went over the requests the staged reads caused.
type travel struct {
	records, image   int      // requests to each host
	recordsWithKey   int      // records requests carrying the key in X-Api-Key
	keyInAddress     []string // addresses carrying the key, to either host
	imageKeyInHeader int      // image requests carrying the key in any header
}

func (w *world) keyTravel() travel {
	var got travel
	for _, request := range w.Seen() {
		address, _ := url.Parse(request.URL)
		if strings.Contains(request.URL, canarytest.Value) {
			got.keyInAddress = append(got.keyInAddress, request.URL)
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
				for _, value := range values {
					if strings.Contains(value, canarytest.Value) {
						got.imageKeyInHeader++
					}
				}
			}
		}
	}
	return got
}

func TestTST121_TheKeyReachesOnlyTheRecordsHostAndNeverInAnAddress(t *testing.T) {
	w := newWorld(t)

	if a := w.ask(place(1, 2, own)); a.card == nil {
		t.Fatalf("a request for an empty place answered %q, want a card", a.outcome)
	}

	got := w.keyTravel()
	if got.records < 2 || got.image < 1 {
		t.Fatalf("the request caused %d requests to the records host and %d to the image host, want at least the list and a park and a photo", got.records, got.image)
	}
	if got.recordsWithKey != got.records {
		t.Errorf("%d of %d records requests carried the key in X-Api-Key, want every one", got.recordsWithKey, got.records)
	}
	if len(got.keyInAddress) > 0 {
		t.Errorf("the key is in the addresses %v, want it in no address", got.keyInAddress)
	}
	if got.imageKeyInHeader > 0 {
		t.Errorf("%d image requests carried the key in a header, want none", got.imageKeyInHeader)
	}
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

	for i, request := range requestsFor(3, 3) {
		place := records[i]
		t.Run(place.name, func(t *testing.T) {
			a := w.ask(request)

			if a.card == nil {
				t.Fatalf("answered %q, want a card read strictly, with no field beyond the card's", a.outcome)
			}
			if a.card.Name != place.name {
				t.Errorf("name = %q, want %q", a.card.Name, place.name)
			}
			if want := "Park " + place.parkCode; a.card.Park != want {
				t.Errorf("park = %q, want %q", a.card.Park, want)
			}
			if want := place.addresses[0].state; a.card.State != want {
				t.Errorf("state = %q, want %q, its physical address's", a.card.State, want)
			}
			if want := "About " + place.parkCode + "."; a.card.ParkDescription != want {
				t.Errorf("park description = %q, want %q", a.card.ParkDescription, want)
			}
			if a.card.Description != place.description {
				t.Errorf("description = %q, want %q", a.card.Description, place.description)
			}
			if a.card.MediaType != "image/jpeg" {
				t.Errorf("media type = %q, want image/jpeg", a.card.MediaType)
			}
			if n := len(a.card.Photos); n < 1 || n > 3 {
				t.Errorf("carries %d photos, want from 1 to the 3 asked for", n)
			}
			if fault := w.photosInListOrder(a.card, w.extents()); fault != "" {
				t.Error(fault)
			}
			if strings.Contains(a.recorder.Body.String(), "SENTINEL") {
				t.Errorf("the answer carries a field of the source's the card does not: %s", a.recorder.Body)
			}
		})
	}
}

func TestTST147_EachPhotoIsAnsweredAtItsBoxOrAsLargeAsItsSourceAllowsWithinThePerceptualBoundAndTheByteCeiling(t *testing.T) {
	photograph, _ := phototest.Decoded(phototest.Photograph(t))
	// The photo body of a column or bar region (582.0 × 557.0 CSS px) and of a third at its tallest
	// (582.0 × 229.8), at device ratio 1, the second rounded down as the page rounds: the largest a
	// lossless photograph's source can be and stay under the photo ceiling. Each source class is
	// named for its relation to the box.
	a, b := image.Pt(582, 557), image.Pt(582, 229)
	phototest.RequireCheckCanFail(t, []image.Point{a, b})
	for _, box := range []struct {
		at, other image.Point
		sources   map[string]image.Point
	}{
		{a, b, map[string]image.Point{"larger on both sides": {700, 650}, "larger on one side only": {582, 650},
			"one pixel larger on one side": {583, 557}, "exactly its size": a, "one pixel smaller on one side": {581, 557}}},
		{b, a, map[string]image.Point{"larger on both sides": {700, 300}, "larger on one side only": {582, 300},
			"one pixel larger on one side": {583, 229}, "exactly its size": b, "one pixel smaller on one side": {581, 229}}},
	} {
		for class, size := range box.sources {
			source := phototest.Cover(photograph, size)
			for encoding, body := range map[string][]byte{"lossless": phototest.Encode(source, phototest.Lossless), "a JPEG over the ceiling": phototest.Encode(source, 100)} {
				t.Run(fmt.Sprintf("%v, %s, %s", box.at, class, encoding), func(t *testing.T) {
					if encoding != "lossless" && !phototest.OverByteCeiling(body, size) {
						t.Fatal("the source at quality 100 is not over the ceiling")
					}
					w := newWorld(t)
					w.stage(campgroundN(1))
					w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Body: body})

					answers := []answered{w.ask(place(1, 1, box.at)), w.ask(place(1, 1, box.other))}

					for i, asked := range []image.Point{box.at, box.other} {
						if answers[i].card == nil || len(answers[i].card.Photos) != 1 {
							t.Fatalf("at %v answered %q, want a card of one photo", asked, answers[i].outcome)
						}
						phototest.AssertShaped(t, answers[i].card.Photos[0], source, asked)
					}
				})
			}
		}
	}
}

func TestTheImageHostIsAskedForEachPhotoAtAThousandPixelsWide(t *testing.T) {
	w := newWorld(t)
	listed := campgroundN(1)
	listed.images = []string{photoAddress("/c1/p1.jpg"), photoAddress("/c1/p2.jpg?maxwidth=5&x=1")}
	w.stage(listed)

	if a := w.ask(place(1, 2, image.Pt(100, 100))); a.card == nil || len(a.card.Photos) != 2 {
		t.Fatalf("the request answered %q, want a card of two photos", a.outcome)
	}

	asked := 0
	for _, request := range w.Seen() {
		address, err := url.Parse(request.URL)
		if err != nil || address.Host != "www.nps.gov" {
			continue
		}
		asked++
		if address.Scheme != "https" || address.RawQuery != "maxwidth=1000" || address.Fragment != "" || address.User != nil || address.Port() != "" {
			t.Errorf("the image host was asked %q, want one query, maxwidth=1000, and nothing else", request.URL)
		}
	}
	if asked != 2 {
		t.Errorf("the image host was asked %d times, want once for each of the two photos", asked)
	}
}
