package camping

import (
	"context"
	"fmt"
	"image"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/hosttest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/modules/camping/campingtest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/phototest"
)

const (
	parksPrefix = "https://developer.nps.gov/api/v1/parks"
	keyName     = "NPS_API_KEY"
)

// photoHost is the image host's address, as the host log prefixes it.
var photoHost = campingtest.PhotoAddress("/")

var own = hosttest.Own

// photoAt is the address the module asks the image host for the photo at path: a width of a
// thousand pixels and nothing else.
func photoAt(path string) string { return campingtest.PhotoAddress(path) + "?maxwidth=1000" }

// photosAt is the addresses of campground's photos numbered numbers.
func photosAt(campground string, numbers ...int) []string {
	var got []string
	for _, n := range numbers {
		got = append(got, photoAt(fmt.Sprintf("/%s/p%d.jpg", campground, n)))
	}
	return got
}

// world is the fixture: every host the module may call, and the module's route built over them as
// the assembly builds it, its key planted through its file. The standard staging is six
// campgrounds c1..c6, each with fourteen photos, in three parks p1..p3 of two each.
type world struct {
	*hosttest.Route[boundary.CampingRequest, boundary.CampingPayload]
	script []int
}

// newWorld is the world whose draws are scripted by draws.
func newWorld(t testing.TB) *world { return build(t, nil) }

// newSeededWorld is the world whose draws are a uniform pick from a seeded source, so a run repeats.
func newSeededWorld(t testing.TB) *world { return build(t, rand.New(rand.NewPCG(1, 2)).IntN) }

func build(t testing.TB, pick func(int) int) *world {
	canarytest.Plant(t, keyName)
	w := &world{}
	if pick == nil {
		pick = w.pick
	}
	w.Route = hosttest.NewRoute[boundary.CampingRequest](func(hosts http.RoundTripper) http.HandlerFunc { return newRoute(hosts, pick).PostApiCamping },
		"/api/camping", func(card boundary.CampingPayload) string { return card.Name })
	w.stage(campingtest.CampgroundN(1), campingtest.CampgroundN(2), campingtest.CampgroundN(3), campingtest.CampgroundN(4), campingtest.CampgroundN(5), campingtest.CampgroundN(6))
	return w
}

// draws scripts the module's next draws: each is the index into the options left, clipped to them,
// and every draw past the script is the first option.
func (w *world) draws(picks ...int) { w.script = picks }

func (w *world) pick(n int) int {
	i := 0
	if len(w.script) > 0 {
		i, w.script = w.script[0], w.script[1:]
	}
	return min(i, n-1)
}

// stage answers the list request with records, each record's park if none is staged, and each of
// its photos on the image host.
func (w *world) stage(records ...campingtest.Record) {
	w.Serve(listURL, hosttest.Served{Body: campingtest.List(records...)})
	for _, r := range records {
		if w.Staged(parkURL(r.ParkCode)) == nil {
			w.Serve(parkURL(r.ParkCode), hosttest.Served{Body: campingtest.Park(r.ParkCode, "Park "+r.ParkCode, "About "+r.ParkCode+".", "UT")})
		}
		for _, image := range r.Images {
			if path, ok := strings.CutPrefix(image, campingtest.PhotoAddress("")); ok {
				path, _, _ = strings.Cut(path, "?")
				w.ServePhoto(photoAt(path))
			}
		}
	}
}

// cardOf is the card a staged record is answered with, without its photos: its park as stage serves
// it, and the state of its first address, the physical one.
func cardOf(r campingtest.Record) boundary.CampingPayload {
	return boundary.CampingPayload{
		Name: r.Name, Park: "Park " + r.ParkCode, State: r.Addresses[0].State,
		ParkDescription: "About " + r.ParkCode + ".", Description: r.Description, MediaType: "image/jpeg",
	}
}

// place is the request for the place at position, asking each campground for photos photos, at box.
func place(position, photos int, box image.Point) boundary.CampingRequest {
	return boundary.CampingRequest{Position: position, Photos: photos, Width: box.X, Height: box.Y}
}

// requestsFor is the requests for positions 1..n, each at the World's own box.
func requestsFor(n, photos int) []boundary.CampingRequest {
	return hosttest.Positions(n, func(position int) boundary.CampingRequest { return place(position, photos, own) })
}

// photosOf is the address of each photo card carries, as the hosts served it.
func (w *world) photosOf(card *boundary.CampingPayload) []string {
	var got []string
	for _, photo := range card.Photos {
		got = append(got, w.PhotoOf(photo))
	}
	return got
}

func TestARequestOutsideItsBoundsIsRefusedBeforeAnythingIsAskedOrAKeptPlaceAnswered(t *testing.T) {
	box := image.Pt(60, 60)
	for _, row := range []struct {
		name     string
		request  any
		admitted bool
		echo     string
	}{
		{"place 1", place(1, 1, box), true, ""},
		{"place 24", place(24, 1, box), true, ""},
		{"place 0", place(0, 1, box), false, ""},
		{"place 25", place(25, 1, box), false, ""},
		{"a place far above any the page asks", place(987654321, 1, box), false, "987654321"},
		{"photos 14", place(1, 14, box), true, ""},
		{"photos 0", place(1, 0, box), false, ""},
		{"photos 15", place(1, 15, box), false, ""},
		{"photos far above any the page asks", place(1, 876543219, box), false, "876543219"},
		{"box 1 × 1", place(1, 1, image.Pt(1, 1)), true, ""},
		{"width 0", place(1, 1, image.Pt(0, 60)), false, ""},
		{"height 0", place(1, 1, image.Pt(60, 0)), false, ""},
		{"a box far above any the page asks", place(1, 1, image.Pt(math.MaxInt32, math.MaxInt32)), true, ""},
		{"photos absent", map[string]int{"position": 1, "width": 60, "height": 60}, false, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			filled, a, asked := newWorld(t).AfterKept(place(1, 1, box), row.request)

			if !filled {
				t.Fatal("filling place 1 answered no card")
			}
			if a.Refused() == row.admitted {
				t.Fatalf("answered status %d, %q, want admitted %t", a.Status, a.Outcome, row.admitted)
			}
			if row.admitted && a.Card == nil {
				t.Errorf("the admitted request was answered %d, %q, want a card", a.Status, a.Outcome)
			}
			if a.Refused() && asked != 0 {
				t.Errorf("the hosts were asked %d times over the refused post, want none", asked)
			}
			if a.Refused() && row.echo != "" && strings.Contains(a.Recorder.Body.String(), row.echo) {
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

// TestOneReadOfEveryPlaceAnswersEachFromTheStagedListAndAsksOnlyItsPhotos runs each row in a
// fresh world under the module's own clock: the row's staging, then one read of three places of two
// photos at one box. A row differs only in the staged world.
func TestOneReadOfEveryPlaceAnswersEachFromTheStagedListAndAsksOnlyItsPhotos(t *testing.T) {
	refusedClasses := []string{"http://www.nps.gov/h1.jpg"}
	hostile, mixed := campingtest.RecordOf("hostile", "p1"), campingtest.RecordOf("mixed", "p1")
	hostile.Images = refusedClasses
	mixed.Images = append(slices.Clone(refusedClasses), "https://WWW.NPS.GOV/v1.jpg", campingtest.PhotoAddress("/v2.jpg"), campingtest.PhotoAddress("/v3.jpg"))
	firstTwo := func(campground string) []string {
		return []string{photoAt("/" + campground + "/p1.jpg"), photoAt("/" + campground + "/p2.jpg")}
	}
	for _, row := range []struct {
		name    string
		stage   func(w *world)
		draws   []int
		want    []string // the outcomes, in any order
		fetched []string // every request to the image host, in any order
	}{
		{name: "a photo over http beside one in capitals on the image host", stage: func(w *world) {
			w.stage(hostile, mixed)
			w.ServePhoto(photoAt("/v1.jpg"))
		}, want: []string{"mixed", "none", "none"}, fetched: []string{photoAt("/v1.jpg"), photoAt("/v2.jpg")}},
		{name: "a list that will not parse", stage: func(w *world) { w.Serve(listURL, hosttest.Served{Body: []byte("not json")}) },
			want: []string{"malformed-payload", "malformed-payload", "malformed-payload"}, fetched: nil},
		{name: "a campground's first photo not answering", stage: func(w *world) { w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Hang: true}) },
			want: []string{"c1", "c2", "c3"}, fetched: slices.Concat(firstTwo("c1"), firstTwo("c2"), firstTwo("c3"))},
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

				got := w.Outcomes(requestsFor(3, 2)...)

				if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(row.want))) {
					t.Errorf("outcomes = %v, want %v in any order", got, row.want)
				}
				if got, want := w.AskedOf(photoHost), slices.Sorted(slices.Values(row.fetched)); !slices.Equal(got, want) {
					t.Errorf("the image host was asked %v, want %v", got, want)
				}
			})
		})
	}
}

func TestAFailingListOrParkIsAskedOnceInFiveMinutes(t *testing.T) {
	for _, row := range []struct {
		name         string
		failing      string
		lists, parks int
	}{{"a list", listURL, 1, 0}, {"a park", parkURL("p1"), 1, 1}} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.Serve(row.failing, hosttest.Served{Status: http.StatusInternalServerError})

				w.Outcomes(place(1, 1, own), place(2, 1, own))
				time.Sleep(5*time.Minute - time.Second)
				w.Ask(place(2, 1, own))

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

	for _, box := range []image.Point{image.Pt(10, 20), image.Pt(24, 12)} {
		a := w.Ask(place(1, 2, box))

		if a.Card == nil {
			t.Fatalf("at %v the answer is %q, want a card", box, a.Outcome)
		}
		if len(a.Card.Photos) == 0 {
			t.Fatalf("at %v the card carries no photo, want photos to shape", box)
		}
		for i, shaped := range a.Card.Photos {
			if photo, _ := phototest.Decoded(shaped); photo.Bounds().Size() != box {
				t.Errorf("at %v photo %d is %v, want the box it was asked at", box, i+1, photo.Bounds().Size())
			}
		}
	}
}

func TestAPlaceWhoseFirstPhotoHangsIsAnsweredWithTheLaterPhotosWhileThePageWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Hang: true})

		a := w.Ask(place(1, 3, own))

		if a.Card == nil {
			t.Fatalf("the place was answered %q, want c1 with the photos that answered", a.Outcome)
		}
		if got, want := w.photosOf(a.Card), photosAt("c1", 2, 3); !slices.Equal(got, want) {
			t.Errorf("the card carries %v, want the photos that answered, %v, in list order", got, want)
		}
	})
}

func TestAPlaceWhoseFirstPhotoTimesOutAfterThePageHasGivenUpAsksNoLaterPhoto(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c1/p1.jpg"), hosttest.Served{Hang: true})
		ctx, giveUp := context.WithCancel(context.Background())
		answered := make(chan struct{})
		go func() {
			defer close(answered)
			w.AskWithin(ctx, place(1, 3, own))
		}()
		synctest.Wait()

		giveUp()
		<-answered

		if asked := w.Asked(photoAt("/c1/p2.jpg")) + w.Asked(photoAt("/c1/p3.jpg")); asked != 0 {
			t.Errorf("the later photos were asked %d times after the first timed out with the page gone, want never", asked)
		}
	})
}

func TestAPhotoTimeoutWithAPhotoInHandEndsTheAskingAndTheNextRequestAsksTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c1/p2.jpg"), hosttest.Served{Hang: true})

		first := w.Ask(place(1, 3, own))
		askedAfterFirst := w.Asked(photoAt("/c1/p3.jpg"))
		w.ServePhoto(photoAt("/c1/p2.jpg"))
		second := w.Ask(place(1, 3, own))

		if first.Card == nil {
			t.Fatalf("the first request was answered %q, want c1", first.Outcome)
		}
		if got, want := w.photosOf(first.Card), photosAt("c1", 1); !slices.Equal(got, want) {
			t.Errorf("the first request carries %v, want the one photo that landed, %v", got, want)
		}
		if askedAfterFirst != 0 {
			t.Errorf("the third photo was asked %d times after the second timed out with one in hand, want never", askedAfterFirst)
		}
		if second.Card == nil {
			t.Fatalf("the next request was answered %q, want c1", second.Outcome)
		}
		if got, want := w.photosOf(second.Card), photosAt("c1", 1, 2, 3); !slices.Equal(got, want) {
			t.Errorf("the next request carries %v, want all 3 photos, %v, in list order", got, want)
		}
	})
}

func TestUpToADayAPhotoIsAskedOnceAtItsBox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Serve(photoAt("/c2/p1.jpg"), hosttest.Served{Body: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")})

		w.Outcomes(place(1, 2, own), place(1, 2, own), place(1, 3, own))
		time.Sleep(24*time.Hour - time.Second)
		w.Outcomes(place(1, 3, own), place(2, 2, own), place(2, 2, own))

		if got, want := w.AskedOf(photoHost+"c1/"), photosAt("c1", 1, 2, 3); !slices.Equal(got, want) {
			t.Errorf("c1's photos were asked %v up to 1 s short of a day, at one box and another number of photos, want each once, %v", got, want)
		}
		if got := w.Asked(photoAt("/c2/p1.jpg")); got != 1 {
			t.Errorf("a photo that answers but will not decode was asked %d times across two requests, want once", got)
		}
	})
}

func TestADrawAsksOnlyWhatItsCampgroundNeedsAndTheListOnceADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)

		w.Ask(place(1, 2, own))
		drawn := map[string]int{"c1's photos": w.Asked(photoHost + "c1/"), "parks": w.Asked(parksPrefix), "image-host requests": w.Asked(photoHost), "lists": w.Asked(listURL)}
		parks := w.Asked(parksPrefix)
		w.Outcomes(requestsFor(3, 2)...)
		parksForOneKept := w.Asked(parksPrefix) - parks
		asked := w.Asked("")
		w.Outcomes(requestsFor(3, 2)...)
		askedForAllKept := w.Asked("") - asked
		time.Sleep(24*time.Hour - time.Second)
		w.Outcomes(place(4, 2, own), place(4, 2, own), place(5, 2, own))
		listsShortOfADay := w.Asked(listURL)
		time.Sleep(time.Second)
		w.Ask(place(7, 2, own))

		for cost, want := range map[string]int{"c1's photos": 2, "parks": 1, "image-host requests": 2, "lists": 1} {
			if drawn[cost] != want {
				t.Errorf("a drawn campground cost %d %s, want %d", drawn[cost], cost, want)
			}
		}
		if parksForOneKept > 2 {
			t.Errorf("a read of 3 places, one keeping its campground, asked %d parks, want no more than the 2 places with none", parksForOneKept)
		}
		if askedForAllKept != 0 {
			t.Errorf("a read in which every place keeps its campground asked the hosts %d times, want none", askedForAllKept)
		}
		if listsShortOfADay != 1 {
			t.Errorf("several empty places asked the list %d times in all, 1 s short of a day, want once", listsShortOfADay)
		}
		if got := w.Asked(listURL); got != 2 {
			t.Errorf("at a day the list was asked %d times in all, want twice", got)
		}
	})
}

func TestACampgroundKeepsItsPlaceForADayAndThePlaceIsThenDrawnAfresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.Ask(place(1, 6, own))

		fewer := w.Ask(place(1, 3, own))
		w.Serve(listURL, hosttest.Served{Status: http.StatusInternalServerError})
		w.Serve(parkURL("p1"), hosttest.Served{Status: http.StatusInternalServerError})
		asked := w.Asked("")
		time.Sleep(24*time.Hour - time.Second)
		justShort := w.Ask(place(1, 3, own))
		askedWhileKept := w.Asked("") - asked
		w.stage(campingtest.RecordOf("n1", "p9"))
		time.Sleep(time.Second)
		atTheDay := w.Ask(place(1, 3, own))

		if fewer.Card == nil {
			t.Fatalf("a kept place asked for fewer photos was answered %q, want a card", fewer.Outcome)
		}
		if n := len(fewer.Card.Photos); n != 3 {
			t.Errorf("a kept place asked for fewer photos carries %d photos, want 3", n)
		}
		kept, want := *fewer.Card, cardOf(campingtest.CampgroundN(1))
		if kept.Photos = nil; !reflect.DeepEqual(kept, want) {
			t.Errorf("a kept place asked for fewer photos carries %+v without its photos, want %+v", kept, want)
		}
		if justShort.Outcome != "c1" {
			t.Errorf("1 s short of a day, its source failing, the place was answered %q, want c1", justShort.Outcome)
		}
		if askedWhileKept != 0 {
			t.Errorf("1 s short of a day, the hosts were asked %d times for the kept place, want none", askedWhileKept)
		}
		if atTheDay.Outcome != "n1" {
			t.Errorf("at a day the place was answered %q, want a campground drawn afresh, n1", atTheDay.Outcome)
		}
	})
}

func TestAKeptCampgroundIsAnsweredAfterTheListItCameFromHasExpiredAndTheSourceDropsOrChangesIt(t *testing.T) {
	renamed := campingtest.CampgroundN(2)
	renamed.Name, renamed.Description = "renamed", "A place to camp, described afresh."
	for _, row := range []struct {
		name  string
		after []campingtest.Record
	}{
		{"drops it", []campingtest.Record{campingtest.CampgroundN(1), campingtest.CampgroundN(3), campingtest.CampgroundN(4), campingtest.CampgroundN(5), campingtest.CampgroundN(6)}},
		{"changes it", []campingtest.Record{campingtest.CampgroundN(1), renamed, campingtest.CampgroundN(3), campingtest.CampgroundN(4), campingtest.CampgroundN(5), campingtest.CampgroundN(6)}},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.Ask(place(1, 1, own))
				time.Sleep(23 * time.Hour)
				first := w.Ask(place(2, 1, own))
				time.Sleep(time.Hour)
				w.stage(row.after...)
				time.Sleep(time.Hour)

				listAsked := w.Asked(listURL)
				w.Ask(place(1, 1, own))
				listExpired := w.Asked(listURL) > listAsked
				again := w.Ask(place(2, 1, own))

				if !listExpired {
					t.Fatal("the first place, a day old, was answered without asking the list again, so the list had not expired")
				}
				if first.Outcome != "c2" {
					t.Fatalf("the second place was first answered %q, want c2", first.Outcome)
				}
				if again.Outcome != "c2" {
					t.Errorf("the place, kept for a day, was answered %q after the list it came from expired and the source %s it, want c2", again.Outcome, row.name)
				}
			})
		})
	}
}

func TestEveryPlaceGetsADifferentCampgroundAndAShortListIsShownWholeOverDays(t *testing.T) {
	t.Run("more campgrounds than places", func(t *testing.T) {
		got := newSeededWorld(t).Outcomes(requestsFor(4, 1)...)

		if staged := []string{"c1", "c2", "c3", "c4", "c5", "c6"}; slices.ContainsFunc(got, func(outcome string) bool { return !slices.Contains(staged, outcome) }) {
			t.Errorf("four places over a list of six were answered %v, want one of the staged campgrounds in each", got)
		}
		if slices.Sort(got); len(slices.Compact(slices.Clone(got))) != 4 {
			t.Errorf("four places over a list of six were answered %v, want four different campgrounds", got)
		}
	})

	t.Run("fewer campgrounds than places", func(t *testing.T) {
		w := newSeededWorld(t)
		w.Serve(listURL, hosttest.Served{Body: campingtest.List(campingtest.CampgroundN(1), campingtest.CampgroundN(2))})

		got := w.Outcomes(requestsFor(3, 1)...)

		if slices.Sort(got); !slices.Equal(got, []string{"c1", "c2", "none"}) {
			t.Errorf("three places over a list of two were answered %v, want each campground in one place and the rest none", got)
		}
	})

	t.Run("a short list over many days", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := newSeededWorld(t)
			w.stage(campingtest.CampgroundN(1), campingtest.CampgroundN(2), campingtest.CampgroundN(3))

			shown := map[string]int{}
			for range 60 {
				shown[w.Ask(place(1, 1, own)).Outcome]++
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

func TestAPlaceIsAnsweredWithTheNameAndStateTheModulesRulesGiveAndNeverAnIneligibleCampground(t *testing.T) {
	w := newWorld(t)
	tailed, mailed, ineligible := campingtest.RecordOf("c1", "p1"), campingtest.RecordOf("c2", "p1"), campingtest.RecordOf("c3", "p1")
	tailed.Name = "Tailed Camp (Loop A)"
	mailed.Addresses = []campingtest.Address{campingtest.Mailing("WY")}
	ineligible.RV, ineligible.Trailer = "0", "0"
	w.stage(tailed, mailed, ineligible)

	answered := map[string]*boundary.CampingPayload{}
	for _, request := range requestsFor(3, 1) {
		a := w.Ask(request)
		if a.Card != nil {
			answered[a.Card.Name] = a.Card
		}
	}

	if _, ok := answered["Tailed Camp"]; !ok {
		t.Errorf("a campground published as %q was answered under %v, want its name without the parenthetical, Tailed Camp", tailed.Name, slices.Sorted(maps.Keys(answered)))
	}
	if answered["c2"] == nil {
		t.Error("a campground with a mailing address alone was not answered, want its card")
	} else if got := answered["c2"].State; got != "UT" {
		t.Errorf("a campground with a mailing address alone was answered state %q, want its park's, UT", got)
	}
	if _, ok := answered[ineligible.Name]; ok {
		t.Errorf("a campground that takes neither trailers nor RVs was answered, want it left out")
	}
}

func TestAPlaceIsAnsweredWithItsOwnCampgroundsFieldsAndNothingElse(t *testing.T) {
	w := newWorld(t)
	records := []campingtest.Record{campingtest.CampgroundN(1), campingtest.CampgroundN(3), campingtest.CampgroundN(5)}
	for i, state := range []string{"CO", "NM", "WY"} {
		records[i].Addresses = []campingtest.Address{campingtest.Physical(state), campingtest.Mailing("UT")}
	}
	w.stage(records...)

	for i, request := range requestsFor(3, 3) {
		a, r := w.Ask(request), records[i]

		if a.Card == nil {
			t.Fatalf("%s answered %q, want a card read strictly, with no field beyond the card's", r.Name, a.Outcome)
		}
		fields, want := *a.Card, cardOf(r)
		if fields.Photos = nil; !reflect.DeepEqual(fields, want) {
			t.Errorf("%s without its photos = %+v, want %+v, the state its physical address's", r.Name, fields, want)
		}
		if got, want := w.photosOf(a.Card), photosAt(r.Name, 1, 2, 3); !slices.Equal(got, want) {
			t.Errorf("%s carries %v, want its own first 3 photos, %v, in list order", r.Name, got, want)
		}
		if strings.Contains(a.Recorder.Body.String(), "SENTINEL") {
			t.Errorf("%s's answer carries a field of the source's the card does not: %s", r.Name, a.Recorder.Body)
		}
	}
}

func TestAPhotoAndTheListAreAdmittedAtTheirCeilingsAndRefusedOneByteOver(t *testing.T) {
	for _, row := range []struct {
		name, address string
		body          []byte
		fill          byte
		ceiling       int64
	}{
		{"a photo", photoAt("/c1/p1.jpg"), phototest.Encode(phototest.Ramp(40, 40, 255), phototest.Lossless), 0, photoConfig().MaxBytes},
		{"a list", listURL, campingtest.List(campingtest.CampgroundN(1)), ' ', Config().MaxBytes},
	} {
		for over, want := range []string{"c1", "oversize"} {
			t.Run(fmt.Sprintf("%s %d over", row.name, over), func(t *testing.T) {
				w := newWorld(t)
				size := int(row.ceiling) + over
				w.Serve(row.address, hosttest.Served{Body: phototest.Padded(row.body, size, row.fill)})

				if got := w.Ask(place(1, 1, own)).Outcome; got != want {
					t.Errorf("%s of %d bytes was answered %q, want %q", row.name, size, got, want)
				}
			})
		}
	}

}
