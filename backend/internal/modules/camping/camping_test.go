package camping

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/campingtest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/fuzztest"
)

func capture(t testing.TB, name string) []byte {
	t.Helper()
	testdata, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := testdata.Close(); err != nil {
			t.Error(err)
		}
	}()
	body, err := testdata.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// soleCampground is the one campground the list body yields.
func soleCampground(t testing.TB, body []byte) campground {
	t.Helper()
	got, err := parseCampgrounds(body)
	if err != nil || len(got) != 1 {
		t.Fatalf("parseCampgrounds = %v, %v, want the one campground", got, err)
	}
	return got[0]
}

func namesOf(campgrounds []campground) []string {
	names := make([]string, len(campgrounds))
	for i, c := range campgrounds {
		names[i] = c.name
	}
	return names
}

func TestOnlyACampgroundTakingTrailersOrRVsWithItsOwnDescriptionAndAnImageHostPhotoIsACandidate(t *testing.T) {
	change := func(f func(*campingtest.Record)) campingtest.Record {
		r := campingtest.RecordOf("row", "dino")
		f(&r)
		return r
	}
	rows := []struct {
		name     string
		record   campingtest.Record
		eligible bool
	}{
		{"neither a trailer nor an RV", change(func(r *campingtest.Record) { r.RV, r.Trailer = "0", "0" }), false},
		{"a trailer only", change(func(r *campingtest.Record) { r.RV, r.Trailer = "0", "1" }), true},
		{"an RV only", change(func(r *campingtest.Record) { r.RV, r.Trailer = "1", "0" }), true},
		{"both", change(func(r *campingtest.Record) { r.RV, r.Trailer = "1", "1" }), true},
		{"photos only off the image host", change(func(r *campingtest.Record) {
			r.Images = []string{"https://example.com/a.jpg", "https://elsewhere.example/b.jpg"}
		}), false},
		{"photos only over http", change(func(r *campingtest.Record) { r.Images = []string{"http://www.nps.gov/a.jpg"} }), false},
		{"no photos", change(func(r *campingtest.Record) { r.Images = nil }), false},
		{"one photo on the image host among others", change(func(r *campingtest.Record) {
			r.Images = []string{"https://example.com/a.jpg", campingtest.PhotoAddress("/b.jpg")}
		}), true},
		{"an empty description", change(func(r *campingtest.Record) { r.Description = "" }), false},
		{"a description of only whitespace", change(func(r *campingtest.Record) { r.Description = " \t\n " }), false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got, err := parseCampgrounds(campingtest.List(t, row.record))

			if err != nil {
				t.Fatal(err)
			}
			if eligible := len(got) == 1; eligible != row.eligible {
				t.Fatalf("eligible = %t (%q), want %t", eligible, namesOf(got), row.eligible)
			}
		})
	}

	t.Run("the captured answer keeps the campground taking an RV and leaves out the one taking neither", func(t *testing.T) {
		got, err := parseCampgrounds(capture(t, "campgrounds.json"))

		if err != nil {
			t.Fatalf("parseCampgrounds err = %v, want none", err)
		}
		if want := []string{"Rainbow Park Campground"}; !slices.Equal(namesOf(got), want) {
			t.Errorf("the candidates = %q, want %q", namesOf(got), want)
		}
	})
}

func TestACampgroundKeepsItsFirstFourteenPhotosAndNoMore(t *testing.T) {
	record := campingtest.RecordOf("row", "dino")
	record.Images = nil
	for photo := 1; photo <= 20; photo++ {
		record.Images = append(record.Images, campingtest.PhotoAddress(fmt.Sprintf("/row/p%d.jpg", photo)))
	}

	got := soleCampground(t, campingtest.List(t, record)).photos

	if len(got) != 14 {
		t.Fatalf("photos = %q (%d), want 14 of them", got, len(got))
	}
	if got[0] != "/row/p1.jpg" {
		t.Errorf("first photo = %q, want /row/p1.jpg", got[0])
	}
	if got[13] != "/row/p14.jpg" {
		t.Errorf("last photo = %q, want /row/p14.jpg", got[13])
	}
}

func TestANameLosesItsTailsAndKeepsItsInnerMarks(t *testing.T) {
	rows := []struct{ name, published, want string }{
		{"surrounding whitespace", "  Rainbow Park \t", "Rainbow Park"},
		{"a hyphen-minus tail", "Rainbow Park - Group Sites", "Rainbow Park"},
		{"an en dash tail", "Rainbow Park – Group Sites", "Rainbow Park"},
		{"an em dash tail", "Rainbow Park — Group Sites", "Rainbow Park"},
		{"a run of two hyphen-minus", "Rainbow Park -- Group Sites", "Rainbow Park"},
		{"a hyphen-minus then an en dash", "Rainbow Park -– Group Sites", "Rainbow Park"},
		{"two dashes, cut from the first", "Rainbow Park - Group Sites - Annex", "Rainbow Park"},
		{"a milepost tail, lower case", "Rainbow Park, milepost 12", "Rainbow Park"},
		{"a milepost tail, upper case", "Rainbow Park, MILEPOST 12", "Rainbow Park"},
		{"a milepost tail, mixed case", "Rainbow Park, MilePost 12", "Rainbow Park"},
		{"a milepost tail with no space after the comma", "Rainbow Park,Milepost 12", "Rainbow Park"},
		{"a final parenthetical", "Rainbow Park (Closed)", "Rainbow Park"},
		{"tails stacked to none left", "Rainbow Park (Closed) - Group Sites, Milepost 4 (Annex)", "Rainbow Park"},
		{"a hyphen in a word", "Black-Canyon Campground", "Black-Canyon Campground"},
		{"a dash without whitespace on either side", "Rainbow Park-Group Sites", "Rainbow Park-Group Sites"},
		{"a dash with whitespace on one side only", "Rainbow Park -Group Sites", "Rainbow Park -Group Sites"},
		{"a parenthetical inside the name", "Rainbow (Annex) Park", "Rainbow (Annex) Park"},
		{"a comma not followed by milepost", "Rainbow Park, North", "Rainbow Park, North"},
		{"a name the removals would empty", "(Closed)", "(Closed)"},
		{"a name the removals would empty, after a dash", "(Closed) - Group Sites", "(Closed) - Group Sites"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if got := trimName(row.published); got != row.want {
				t.Errorf("trimName(%q) = %q, want %q", row.published, got, row.want)
			}
		})
	}
}

func TestTheStateIsThePhysicalAddressElseTheParksSoleStateElseNone(t *testing.T) {
	physical, mailing := campingtest.Physical("UT"), campingtest.Mailing("UT")
	rows := []struct {
		name      string
		addresses []campingtest.Address
		states    string
		want      string
	}{
		{"a physical address", []campingtest.Address{physical, mailing}, "CO,UT", "UT"},
		{"none, in a park of one state", nil, "CO", "CO"},
		{"none, in a park of two states", nil, "CO,UT", ""},
		{"only a mailing address, in a park of two states", []campingtest.Address{mailing}, "CO,UT", ""},
		{"only a mailing address, in a park of one state", []campingtest.Address{campingtest.Mailing("UT")}, "CO", "CO"},
		{"a physical address naming another state than the park's", []campingtest.Address{campingtest.Physical("CO"), mailing}, "UT", "CO"},
		{"a physical address with no state, then one with", []campingtest.Address{campingtest.Physical(""), campingtest.Physical("CO")}, "CO,UT", "CO"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			r := campingtest.RecordOf("row", "dino")
			r.Addresses = row.addresses
			campground := soleCampground(t, campingtest.List(t, r))
			p, err := parsePark(campingtest.Park(t, "dino", "A Park", "A park.", row.states))
			if err != nil {
				t.Fatal(err)
			}

			if got := stateOf(campground, p); got != row.want {
				t.Errorf("the state = %q, want %q", got, row.want)
			}
		})
	}

	t.Run("the captured campground and park", func(t *testing.T) {
		campground := soleCampground(t, capture(t, "campgrounds.json"))
		p, err := parsePark(capture(t, "park.json"))
		if err != nil {
			t.Fatal(err)
		}

		if campground.state != "UT" {
			t.Errorf("the campground's own state = %q, want UT, its physical address's", campground.state)
		}
		if got := stateOf(campground, p); got != "UT" {
			t.Errorf("the state = %q, want UT, the campground's own", got)
		}
		if p.state != "" {
			t.Errorf("the park's state = %q, want none for CO,UT", p.state)
		}
	})
}

// FuzzParseCampgrounds drives parseCampgrounds with bytes (`check-fuzz`, docs/CI.md § Backend fuzz),
// seeded from the captured list and a constructed one, and asserts two calls on the same bytes agree
// and every photo of a candidate is a path on the image host.
func FuzzParseCampgrounds(f *testing.F) {
	captured := capture(f, "campgrounds.json")
	f.Add(captured)
	hostile := campingtest.RecordOf("hostile", "dino")
	hostile.Images = []string{"http://www.nps.gov/a.jpg", "https://example.com/b.jpg", "https://www.nps.gov/c.jpg?maxwidth=5"}
	f.Add(campingtest.List(f, campingtest.RecordOf("a", "dino"), hostile))

	f.Fuzz(func(t *testing.T, body []byte) {
		fuzztest.RunWithin(t, "FuzzParseCampgrounds", func() error {
			first, firstErr := parseCampgrounds(body)
			second, secondErr := parseCampgrounds(body)
			if (firstErr == nil) != (secondErr == nil) || !reflect.DeepEqual(first, second) {
				return fmt.Errorf("parseCampgrounds is not deterministic: %v, %v then %v, %v", first, firstErr, second, secondErr)
			}
			for _, c := range first {
				for _, p := range c.photos {
					if path, admitted := photo.HostPath(campingtest.PhotoAddress(p), imageHost); !strings.HasPrefix(p, "/") || strings.Contains(p, "?") || !admitted || path != p {
						return fmt.Errorf("the campground %q carries the photo %q, not a bare path on the image host", c.name, p)
					}
				}
			}
			return nil
		})
	})
}

// FuzzParsePark drives parsePark with bytes (`check-fuzz`, docs/CI.md § Backend fuzz), seeded from
// the captured park, and asserts two calls on the same bytes agree.
func FuzzParsePark(f *testing.F) {
	captured := capture(f, "park.json")
	f.Add(captured)
	f.Add(campingtest.Park(f, "zion", "Zion National Park", "Canyons.", "UT"))
	f.Add([]byte(`{"data":[]}`))

	f.Fuzz(func(t *testing.T, body []byte) {
		fuzztest.RunWithin(t, "FuzzParsePark", func() error {
			first, firstErr := parsePark(body)
			second, secondErr := parsePark(body)
			if (firstErr == nil) != (secondErr == nil) || first != second {
				return fmt.Errorf("parsePark is not deterministic: %v, %v then %v, %v", first, firstErr, second, secondErr)
			}
			return nil
		})
	})
}
