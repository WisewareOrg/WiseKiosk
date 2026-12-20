package camping

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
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

func TestTST119_APhotoAddressIsAdmittedOnlyOnTheImageHostOverHTTPS(t *testing.T) {
	admitted := recordOf("admitted", "dino")
	admitted.images = []string{"https://WWW.NPS.Gov/a.jpg"}
	refused := recordOf("refused", "dino")
	refused.images = []string{"https://example.com/a.jpg"}
	query := recordOf("query", "dino")
	query.images = []string{"https://www.nps.gov/a.jpg?maxwidth=5&x=1"}

	got, err := parseCampgrounds(list(admitted, refused, query))

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"admitted", "query"}; !slices.Equal(namesOf(got), want) {
		t.Fatalf("the eligible campgrounds = %q, want %q: only the one whose photo is on the image host over https each", namesOf(got), want)
	}
	for _, c := range got {
		if want := []string{"/a.jpg"}; !slices.Equal(c.photos, want) {
			t.Errorf("%s's photos = %q, want %q: the host's letter case is not the path's, and a query is cut off", c.name, c.photos, want)
		}
	}
}

func TestTST128_CampgroundsThatTakeNeitherTrailersNorRVsOrLackAFetchablePhotoOrADescriptionAreLeftOut(t *testing.T) {
	change := func(f func(*record)) record {
		r := recordOf("row", "dino")
		f(&r)
		return r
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
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got, err := parseCampgrounds(list(row.record))

			if err != nil {
				t.Fatal(err)
			}
			if eligible := len(got) == 1; eligible != row.eligible {
				t.Errorf("eligible = %t (%q), want %t", eligible, namesOf(got), row.eligible)
			}
		})
	}

}

func TestTST129_ANameIsTrimmedOfItsAdministrativeTails(t *testing.T) {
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

func TestTST129_TheStateIsTheCampgroundsPhysicalAddressesElseTheParksSoleState(t *testing.T) {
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
}

func TestParseCampgroundsReadsTheCapturedAnswer(t *testing.T) {
	campgrounds, err := parseCampgrounds(capture(t, "campgrounds.json"))
	if err != nil {
		t.Fatalf("parseCampgrounds err = %v, want none", err)
	}
	if want := []string{"Rainbow Park Campground"}; !slices.Equal(namesOf(campgrounds), want) {
		t.Fatalf("the eligible campgrounds = %q, want %q: Rainbow Park takes an RV, Echo Park takes neither", namesOf(campgrounds), want)
	}
	rainbow := campgrounds[0]
	if rainbow.id != "7AFE0D29-866B-4025-A403-3BCE20E4CF32" {
		t.Errorf("the id = %q, want the record's own", rainbow.id)
	}
	if rainbow.parkCode != "dino" {
		t.Errorf("the park code = %q, want dino", rainbow.parkCode)
	}
	if rainbow.state != "UT" {
		t.Errorf("the state = %q, want UT", rainbow.state)
	}
	if !strings.HasPrefix(rainbow.description, "Rainbow Park Campground is closed due to significant storm damage") {
		t.Errorf("the description = %q, want the record's own", rainbow.description)
	}
	if len(rainbow.photos) != 4 {
		t.Errorf("the photos = %q, want the record's four image paths", rainbow.photos)
	}
	if wantFirst := "/common/uploads/structured_data/54B8CECA-DCFA-EBF4-4F09966ACD493402.jpg"; rainbow.photos[0] != wantFirst {
		t.Errorf("the first photo = %q, want %q: list order", rainbow.photos[0], wantFirst)
	}
}

func TestParseCampgroundsKeepsTheFirstFourteenPhotosOfARecordInOrder(t *testing.T) {
	many := recordOf("many", "dino")
	many.images = nil
	for i := range 15 {
		many.images = append(many.images, photoAddress(fmt.Sprintf("/many/%d.jpg", i+1)))
	}

	got, err := parseCampgrounds(list(many))

	if err != nil || len(got) != 1 {
		t.Fatalf("parseCampgrounds = %v, %v, want the one campground", got, err)
	}
	if len(got[0].photos) != 14 {
		t.Errorf("a record of 15 images keeps %d, want 14", len(got[0].photos))
	}
	if got[0].photos[len(got[0].photos)-1] != "/many/14.jpg" {
		t.Errorf("the last photo kept = %q, want /many/14.jpg: the first 14 in order", got[0].photos[len(got[0].photos)-1])
	}
}

func TestParkDecodesTheCapturedRecord(t *testing.T) {
	dino, err := parsePark(capture(t, "park.json"))

	if err != nil {
		t.Fatalf("parsePark err = %v, want none", err)
	}
	if dino.name != "Dinosaur National Monument" {
		t.Errorf("the name = %q, want the full name", dino.name)
	}
	if !strings.HasPrefix(dino.description, "150 million years ago") {
		t.Errorf("the description = %q, want the record's own", dino.description)
	}
	if dino.state != "" {
		t.Errorf("the state = %q, want none for CO,UT", dino.state)
	}
}

func TestParsersRefuseAnAnswerThatIsNotTheSourcesShape(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":              "not json at all",
		"data not an array":     `{"data":"a string"}`,
		"an empty body":         "",
		"JSON of another shape": `["a","b"]`,
		"a bare number":         "42",
	} {
		t.Run("campgrounds, "+name, func(t *testing.T) {
			if got, err := parseCampgrounds([]byte(body)); err == nil {
				t.Errorf("parseCampgrounds answered %v and no error, want a decode error", got)
			}
		})
		t.Run("park, "+name, func(t *testing.T) {
			if got, err := parsePark([]byte(body)); err == nil {
				t.Errorf("parsePark answered %+v and no error, want a decode error", got)
			}
		})
	}
	t.Run("park, an empty data array", func(t *testing.T) {
		if got, err := parsePark([]byte(`{"total":"0","data":[]}`)); err == nil {
			t.Errorf("parsePark answered %+v and no error, want a decode error", got)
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

func TestTST139_TheShippedRecordsPolicyHoldsAFailureAtLeastFiveMinutes(t *testing.T) {
	if got := Config().NegativeTTL; got < 5*time.Minute {
		t.Errorf("the records hold a failure %s, want no less than 5m", got)
	}
}

func TestTST121_TheShippedPhotosPolicyNamesNoSecretAndNoInjector(t *testing.T) {
	photos := photoConfig()

	if photos.Secret != "" || photos.Inject != nil {
		t.Errorf("the photos' policy names the secret %q and an injector (%t), want neither: the key cannot reach the image host", photos.Secret, photos.Inject != nil)
	}
}

func TestTheShippedPolicyFiguresHoldNoSuccessBurstsAndOneColdReading(t *testing.T) {
	records, photos := Config(), photoConfig()

	if records.SuccessTTL != 0 || photos.SuccessTTL != 0 {
		t.Errorf("success holds = records %s, photos %s, want neither supplier to hold a success", records.SuccessTTL, photos.SuccessTTL)
	}
	if photos.NegativeTTL != 0 {
		t.Errorf("the photos hold a failure %s, want none", photos.NegativeTTL)
	}
	if records.Burst != 25 {
		t.Errorf("the records' Burst = %d, want 25: the list and a park for each of 24 places", records.Burst)
	}
	if photos.Burst != 24 {
		t.Errorf("the photos' Burst = %d, want 24: one photo for each of 24 places", photos.Burst)
	}
}

func TestTST121_TheShippedRecordsPolicyPlacesTheKeyInAHeaderAlone(t *testing.T) {
	records := Config()

	if records.Secret != "NPS_API_KEY" {
		t.Errorf("the records' secret = %q, want NPS_API_KEY", records.Secret)
	}
	request, _ := http.NewRequest(http.MethodGet, listURL, nil)
	before := request.URL.String()
	if records.Inject == nil {
		t.Fatal("the records place no secret")
	}
	records.Inject(request, "a-key-value")
	if got := request.Header.Get("X-Api-Key"); got != "a-key-value" {
		t.Errorf("the records' secret is placed in X-Api-Key = %q, want the value", got)
	}
	if request.URL.String() != before {
		t.Errorf("the records' secret changed the address: %s to %s, want it in the header alone", before, request.URL)
	}
}

func TestTST151_TheShippedDownloadCeilingsAre8MiBForTheRecordsAnd1MiBForThePhotos(t *testing.T) {
	if got := Config().MaxBytes; got != 8<<20 {
		t.Errorf("the records' download ceiling = %d, want %d", got, 8<<20)
	}
	if got := photoConfig().MaxBytes; got != 1<<20 {
		t.Errorf("the photos' download ceiling = %d, want %d", got, 1<<20)
	}
}

func TestPhotoTargetAsksTheImageHostForThePathAtAThousandPixelsWide(t *testing.T) {
	if got, want := photoTarget("/a.jpg", photoWidth), "https://www.nps.gov/a.jpg?maxwidth=1000"; got != want {
		t.Errorf("photoTarget = %q, want %q", got, want)
	}
}

func TestParkURLEscapesItsParkCode(t *testing.T) {
	address, err := url.Parse(parkURL("a&b=c d#e"))
	if err != nil {
		t.Fatal(err)
	}

	query := address.Query()
	if got := query["parkCode"]; len(got) != 1 || got[0] != "a&b=c d#e" || len(query) != 1 {
		t.Errorf("the parameters = %v, want one parkCode holding the code whole and nothing else", query)
	}
	if address.Fragment != "" {
		t.Errorf("the address carries the fragment %q, want the code's # escaped", address.Fragment)
	}
}

func TestCandidatesLeaveOutACampgroundAnyOfWhosePhotosWasAnswered(t *testing.T) {
	campgrounds := []campground{
		{name: "a", photos: []string{"/a1", "/a2", "/a3"}},
		{name: "b", photos: []string{"/b1", "/b2", "/b3"}},
		{name: "c", photos: []string{"/c1", "/c2", "/c3"}},
	}
	for _, row := range []struct {
		name     string
		answered []string
		want     []string
	}{
		{"the second of b's first two answered", []string{"/b2"}, []string{"a", "c"}},
		{"the last of b's photos answered", []string{"/b3"}, []string{"a", "c"}},
		{"every campground partly answered", []string{"/a1", "/b1", "/c2"}, []string{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := namesOf(candidates(campgrounds, func(path string) bool { return slices.Contains(row.answered, path) }))

			if !slices.Equal(got, row.want) {
				t.Errorf("candidates = %q, want %q", got, row.want)
			}
		})
	}
}

func TestTST133_TheShippedPoliciesGiveBothSuppliersTheDefaultTimeoutAndThePhotosOneAskForEachPlace(t *testing.T) {
	if got := Config().Timeout; got != upstream.DefaultTimeout {
		t.Errorf("the records' timeout = %s, want the default %s", got, upstream.DefaultTimeout)
	}
	if got := photoConfig().Timeout; got != upstream.DefaultTimeout {
		t.Errorf("the photos' timeout = %s, want the default %s: a cold place asks one photo", got, upstream.DefaultTimeout)
	}
}
