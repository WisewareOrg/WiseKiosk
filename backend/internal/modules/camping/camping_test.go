package camping

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
)

// address is one entry of a campground record's addresses.
type address struct{ kind, state string }

// record is one campground of a hand-written list, in the source's shape. Its zero fields take
// the defaults newRecord gives: a recreational vehicle allowed, a description, a physical address
// in UT and one photo on the image host.
type record struct {
	id, name, parkCode, description string
	rv, trailer                     string
	addresses                       []address
	images                          []string
}

// photoAddress is the address a list names for a photo at path on the image host.
func photoAddress(path string) string { return "https://" + imageHost + path }

// recordOf is a campground eligible by default, named name, in park parkCode.
func recordOf(name, parkCode string) record {
	return record{
		id: "id-" + name, name: name, parkCode: parkCode, description: "A place to camp called " + name + ".",
		rv: "1", trailer: "0", addresses: []address{{"Physical", "UT"}, {"Mailing", "UT"}},
		images: []string{photoAddress("/" + name + "/p1.jpg")},
	}
}

func (r record) json() map[string]any {
	addresses := []map[string]any{}
	for _, a := range r.addresses {
		addresses = append(addresses, map[string]any{"type": a.kind, "stateCode": a.state, "city": "SENTINEL-CITY", "line1": "SENTINEL-STREET"})
	}
	images := []map[string]any{}
	for _, i := range r.images {
		images = append(images, map[string]any{"url": i, "credit": "SENTINEL-CREDIT", "title": "SENTINEL-TITLE", "altText": "SENTINEL-ALT", "caption": "SENTINEL-CAPTION"})
	}
	out := map[string]any{
		"id": r.id, "name": r.name, "parkCode": r.parkCode, "description": r.description,
		"accessibility": map[string]any{"rvAllowed": r.rv, "trailerAllowed": r.trailer},
		"addresses":     addresses, "images": images,
		"reservationUrl": "https://SENTINEL.example/reserve", "fees": []map[string]any{{"cost": "SENTINEL-FEE"}}, "operator": "SENTINEL-OPERATOR",
	}
	return out
}

// list writes the source's answer to the campgrounds request for records.
func list(records ...record) []byte {
	data := []map[string]any{}
	for _, r := range records {
		data = append(data, r.json())
	}
	body, _ := json.Marshal(map[string]any{"total": fmt.Sprint(len(data)), "limit": "1000", "start": "0", "data": data})
	return body
}

// parkRecord is one park of a hand-written answer to the parks request.
func parkRecord(code, fullName, description, states string) []byte {
	body, _ := json.Marshal(map[string]any{"total": "1", "limit": "1", "start": "0", "data": []map[string]any{
		{"id": "park-" + code, "parkCode": code, "fullName": fullName, "description": description, "states": states,
			"entranceFees": []map[string]any{{"cost": "SENTINEL-FEE"}}, "designation": "SENTINEL-DESIGNATION"},
	}})
	return body
}

func capture(t testing.TB, name string) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func namesOf(campgrounds []campground) []string {
	names := make([]string, len(campgrounds))
	for i, c := range campgrounds {
		names[i] = c.name
	}
	return names
}

func TestOnlyACampgroundTakingTrailersOrRVsWithItsOwnDescriptionAndAnImageHostPhotoIsACandidate(t *testing.T) {
	change := func(f func(*record)) record {
		r := recordOf("row", "dino")
		f(&r)
		return r
	}
	fifteen := make([]string, 15)
	var firstPaths []string
	for i := range fifteen {
		fifteen[i] = photoAddress(fmt.Sprintf("/row/%d.jpg?maxwidth=5", i+1))
		firstPaths = append(firstPaths, fmt.Sprintf("/row/%d.jpg", i+1))
	}
	rows := []struct {
		name     string
		record   record
		eligible bool
	}{
		{"neither a trailer nor an RV", change(func(r *record) { r.rv, r.trailer = "0", "0" }), false},
		{"a trailer only", change(func(r *record) { r.rv, r.trailer = "0", "1" }), true},
		{"an RV only", change(func(r *record) { r.rv, r.trailer = "1", "0" }), true},
		{"both", change(func(r *record) { r.rv, r.trailer = "1", "1" }), true},
		{"photos only off the image host", change(func(r *record) { r.images = []string{"https://example.com/a.jpg", "https://elsewhere.example/b.jpg"} }), false},
		{"photos only over http", change(func(r *record) { r.images = []string{"http://www.nps.gov/a.jpg"} }), false},
		{"no photos", change(func(r *record) { r.images = nil }), false},
		{"one photo on the image host among others", change(func(r *record) { r.images = []string{"https://example.com/a.jpg", photoAddress("/b.jpg")} }), true},
		{"an empty description", change(func(r *record) { r.description = "" }), false},
		{"a description of only whitespace", change(func(r *record) { r.description = " \t\n " }), false},
		{"fifteen photos on the image host", change(func(r *record) { r.images = fifteen }), true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got, err := parseCampgrounds(list(row.record))

			if err != nil {
				t.Fatal(err)
			}
			if eligible := len(got) == 1; eligible != row.eligible {
				t.Fatalf("eligible = %t (%q), want %t", eligible, namesOf(got), row.eligible)
			}
		})
	}

	t.Run("fifteen photos are kept in order with their query stripped", func(t *testing.T) {
		got, err := parseCampgrounds(list(change(func(r *record) { r.images = fifteen })))

		if err != nil || len(got) != 1 {
			t.Fatalf("parseCampgrounds = %v, %v, want the one campground", got, err)
		}
		if kept := got[0].photos; len(kept) == 0 || !slices.Equal(kept, firstPaths[:len(kept)]) {
			t.Errorf("the photos = %q, want a non-empty run of %q from its start", kept, firstPaths)
		}
	})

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
	physical, mailing := address{"Physical", "UT"}, address{"Mailing", "UT"}
	rows := []struct {
		name      string
		addresses []address
		states    string
		want      string
	}{
		{"a physical address", []address{physical, mailing}, "CO,UT", "UT"},
		{"none, in a park of one state", nil, "CO", "CO"},
		{"none, in a park of two states", nil, "CO,UT", ""},
		{"only a mailing address, in a park of two states", []address{mailing}, "CO,UT", ""},
		{"only a mailing address, in a park of one state", []address{{"Mailing", "UT"}}, "CO", "CO"},
		{"a physical address naming another state than the park's", []address{{"Physical", "CO"}, mailing}, "UT", "CO"},
		{"a physical address with no state, then one with", []address{{"Physical", ""}, {"Physical", "CO"}}, "CO,UT", "CO"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			r := recordOf("row", "dino")
			r.addresses = row.addresses
			campgrounds, err := parseCampgrounds(list(r))
			if err != nil || len(campgrounds) != 1 {
				t.Fatalf("parseCampgrounds = %v, %v, want the one campground", campgrounds, err)
			}
			p, err := parsePark(parkRecord("dino", "A Park", "A park.", row.states))
			if err != nil {
				t.Fatal(err)
			}

			if got := stateOf(campgrounds[0], p); got != row.want {
				t.Errorf("the state = %q, want %q", got, row.want)
			}
		})
	}

	t.Run("the captured campground and park", func(t *testing.T) {
		campgrounds, err := parseCampgrounds(capture(t, "campgrounds.json"))
		if err != nil || len(campgrounds) != 1 {
			t.Fatalf("parseCampgrounds = %v, %v, want the one campground", campgrounds, err)
		}
		p, err := parsePark(capture(t, "park.json"))
		if err != nil {
			t.Fatal(err)
		}

		if campgrounds[0].state != "UT" || stateOf(campgrounds[0], p) != "UT" {
			t.Errorf("the state = %q, want UT, the campground's own physical address", stateOf(campgrounds[0], p))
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
	captured, _ := os.ReadFile("testdata/campgrounds.json")
	f.Add(captured)
	hostile := recordOf("hostile", "dino")
	hostile.images = []string{"http://www.nps.gov/a.jpg", "https://example.com/b.jpg", "https://www.nps.gov/c.jpg?maxwidth=5"}
	f.Add(list(recordOf("a", "dino"), hostile))

	f.Fuzz(func(t *testing.T, body []byte) {
		fuzztest.RunWithin(t, "FuzzParseCampgrounds", func() error {
			first, firstErr := parseCampgrounds(body)
			second, secondErr := parseCampgrounds(body)
			if (firstErr == nil) != (secondErr == nil) || !reflect.DeepEqual(first, second) {
				return fmt.Errorf("parseCampgrounds is not deterministic: %v, %v then %v, %v", first, firstErr, second, secondErr)
			}
			for _, c := range first {
				for _, p := range c.photos {
					if path, admitted := photo.HostPath(photoAddress(p), imageHost); !strings.HasPrefix(p, "/") || strings.Contains(p, "?") || !admitted || path != p {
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
	captured, _ := os.ReadFile("testdata/park.json")
	f.Add(captured)
	f.Add(parkRecord("zion", "Zion National Park", "Canyons.", "UT"))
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
