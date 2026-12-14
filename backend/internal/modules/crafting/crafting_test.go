package crafting

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
)

// noPhoto marks a feed item written without an enclosure.
const noPhoto = "\x00no photo"

// feedItem is one post of a hand-written feed, in the publisher's shape. Its photo defaults to
// photoURL(title), and noPhoto writes no enclosure.
type feedItem struct {
	title      string
	categories []string
	photo      string
}

func escaped(text string) string {
	var out bytes.Buffer
	_ = xml.EscapeText(&out, []byte(text))
	return out.String()
}

// feed writes an RSS feed of the items, newest first: channel > item with title, category and
// enclosure@url.
func feed(items ...feedItem) []byte {
	var out bytes.Buffer
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel>`)
	for _, item := range items {
		out.WriteString("<item><title>" + escaped(item.title) + "</title>")
		for _, category := range item.categories {
			out.WriteString("<category>" + escaped(category) + "</category>")
		}
		if item.photo == "" {
			item.photo = photoURL(item.title)
		}
		if item.photo != noPhoto {
			out.WriteString(`<enclosure url="` + escaped(item.photo) + `"/>`)
		}
		out.WriteString("</item>")
	}
	out.WriteString("</channel></rss>")
	return out.Bytes()
}

func photoURL(title string) string { return "https://" + imageHost + "/" + title + ".jpg" }

// plainItems is n posts titled prefix1..prefixN, newest first.
func plainItems(prefix string, n int) []feedItem {
	items := make([]feedItem, n)
	for i := range items {
		items[i] = feedItem{title: fmt.Sprintf("%s%d", prefix, i+1)}
	}
	return items
}

// jpegOf is bytes that open as a JPEG and are the title's own.
func jpegOf(title string) []byte { return []byte("\xFF\xD8\xFF" + title) }

func titlesOf(projects []project) []string {
	titles := make([]string, len(projects))
	for i, p := range projects {
		titles[i] = p.title
	}
	return titles
}

func newRequest(count, window int) boundary.CraftingRequest {
	pair := boundary.CraftingFeedRequest{Count: count, FromNewest: window}
	return boundary.CraftingRequest{Knitting: pair, Sewing: pair, Quilting: pair}
}

// stage is every host the module may call, as one transport: each URL's body, or its status where
// one is set, and 404 for any other, with the type declared where one is set. It counts the requests
// each URL receives.
type stage struct {
	mu       sync.Mutex
	answers  map[string][]byte
	status   map[string]int
	declared map[string]string
	asked    map[string]int
}

// newStage is each craft's feed of six plain posts, titled by the craft's initial, and each post's
// photo.
func newStage() *stage {
	s := &stage{answers: map[string][]byte{}, status: map[string]int{}, declared: map[string]string{}, asked: map[string]int{}}
	for _, c := range crafts {
		items := plainItems(string(c.key[:1]), 6)
		s.answers[c.feedURL] = feed(items...)
		for _, item := range items {
			s.answers[photoURL(item.title)] = jpegOf(item.title)
		}
	}
	return s
}

func (s *stage) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	address := r.URL.String()
	s.asked[address]++
	body, staged := s.answers[address]
	status := s.status[address]
	switch {
	case status != 0:
	case staged:
		status = http.StatusOK
	default:
		status = http.StatusNotFound
	}
	header := http.Header{}
	if declared := s.declared[address]; declared != "" {
		header.Set("Content-Type", declared)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

// photosAsked is how many requests reached the image host.
func (s *stage) photosAsked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for address, n := range s.asked {
		if strings.HasPrefix(address, "https://"+imageHost+"/") {
			total += n
		}
	}
	return total
}

// post is one exchange with a route, the body written as the page sends it.
func post(route http.HandlerFunc, body any) *httptest.ResponseRecorder {
	encoded, _ := json.Marshal(body)
	recorder := httptest.NewRecorder()
	route(recorder, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(encoded)))
	return recorder
}

// requestPairOf is the count and window request holds for the craft keyed key.
func requestPairOf(request *boundary.CraftingRequest, key boundary.CraftingCraft) *boundary.CraftingFeedRequest {
	switch key {
	case boundary.Knitting:
		return &request.Knitting
	case boundary.Sewing:
		return &request.Sewing
	default:
		return &request.Quilting
	}
}

// askPhoto is one exchange with route's photo route, for path among craft's newest window.
func askPhoto(route CraftingRoute, craftKey boundary.CraftingCraft, window int, path string) *httptest.ResponseRecorder {
	return post(route.PostApiCraftingPhoto, boundary.CraftingPhotoRequest{Craft: craftKey, FromNewest: window, Path: path})
}

// craftOf is the module's craft keyed key.
func craftOf(key boundary.CraftingCraft) craft {
	return crafts[slices.IndexFunc(crafts, func(c craft) bool { return c.key == key })]
}

// assertRefusedAsInvalid asserts got is the framework's 400 invalid-parameters answer, as two checks
// so a failure names which one broke.
func assertRefusedAsInvalid(t *testing.T, got *httptest.ResponseRecorder, what string) {
	t.Helper()
	if got.Code != http.StatusBadRequest {
		t.Errorf("%s: status = %d body = %s, want 400", what, got.Code, got.Body)
	}
	if !strings.Contains(got.Body.String(), `"cause":"invalid-parameters"`) {
		t.Errorf("%s: body = %s, want the invalid-parameters cause", what, got.Body)
	}
}

// assertServedPhoto asserts got is the photo, served.
func assertServedPhoto(t *testing.T, got *httptest.ResponseRecorder, what string) {
	t.Helper()
	if got.Code != http.StatusOK {
		t.Errorf("%s: status = %d body = %s, want the photo served", what, got.Code, got.Body)
	}
}

// TST094<!-- The backend admits a request's count and window at their bounds and rejects them just past -->
func TestTST094_ARequestOutsideTheBoundsIsRejectedBeforeAnythingIsAskedUpstream(t *testing.T) {
	rows := []struct {
		count, window int
		admitted      bool
	}{
		{1, 1, true}, {16, 16, true}, {1, 50, true}, {7, 7, true},
		{0, 5, false}, {17, 30, false}, {1, 0, false}, {4, 51, false}, {5, 4, false},
	}
	for _, row := range rows {
		for _, c := range crafts {
			request := newRequest(2, 3)
			*requestPairOf(&request, c.key) = boundary.CraftingFeedRequest{Count: row.count, FromNewest: row.window}

			if err := validate(request); (err == nil) != row.admitted {
				t.Errorf("%s, count %d window %d: validate = %v, want admitted %t", c.key, row.count, row.window, err, row.admitted)
			}
		}
	}

	s := newStage()
	got := post(NewRoute(s).PostApiCrafting, newRequest(0, 5))
	assertRefusedAsInvalid(t, got, "the route")
	if len(s.asked) != 0 {
		t.Errorf("the route: %d addresses asked, want none", len(s.asked))
	}

	for _, row := range []struct {
		window   int
		admitted bool
	}{{1, true}, {50, true}, {0, false}, {51, false}} {
		s := newStage()
		what := fmt.Sprintf("the photo route, window %d", row.window)
		got := askPhoto(NewRoute(s), boundary.Knitting, row.window, "/k1.jpg")

		if row.admitted {
			assertServedPhoto(t, got, what)
			continue
		}
		assertRefusedAsInvalid(t, got, what)
		if len(s.asked) != 0 {
			t.Errorf("%s: %d addresses asked, want none", what, len(s.asked))
		}
	}
}

// FuzzValidate drives validate with a count and a window for each craft (`check-fuzz`,
// docs/CI.md § Backend fuzz) and asserts it returns without panicking or hanging.
func FuzzValidate(f *testing.F) {
	f.Add(1, 1, 16, 50, 5, 4)
	f.Add(0, -1, 17, 51, 1, 0)

	f.Fuzz(func(t *testing.T, kc, kw, sc, sw, qc, qw int) {
		fuzztest.RunWithin(t, "FuzzValidate", func() error {
			_ = validate(boundary.CraftingRequest{
				Knitting: boundary.CraftingFeedRequest{Count: kc, FromNewest: kw},
				Sewing:   boundary.CraftingFeedRequest{Count: sc, FromNewest: sw},
				Quilting: boundary.CraftingFeedRequest{Count: qc, FromNewest: qw},
			})
			return nil
		})
	})
}

// TST093<!-- A photo off the source's image host, not over https, or named by no post in the feeds is refused -->
func TestTST093_APhotoAddressIsAdmittedOnlyOnTheImageHostOverHTTPS(t *testing.T) {
	for _, address := range []string{
		"http://irepo.primecp.com/a.jpg",
		"https://127.0.0.1/a.jpg",
		"https://10.0.0.5/a.jpg",
		"https://irepo.primecp.com@evil.example/a.jpg",
		"https://irepo.primecp.com.evil.example/a.jpg",
		"https://irepo.primecp.com:8443/a.jpg",
		"https://irepo.primecp.com:443/a.jpg",
		"https://example.com/a.jpg",
		"https://93.184.216.34/a.jpg",
		"",
	} {
		if path, admitted := photoPath(address); admitted {
			t.Errorf("photoPath(%q) admitted %q, want it refused", address, path)
		}
	}
	if path, admitted := photoPath("https://IREPO.PrimeCP.com/a.jpg?w=1"); !admitted || path != "/a.jpg?w=1" {
		t.Errorf("the image host in another case: photoPath = %q, %t, want /a.jpg?w=1 admitted", path, admitted)
	}

	s := newStage()
	s.answers[photoURL("stranger")] = jpegOf("stranger")
	route := NewRoute(s)
	rows := []struct {
		craft     boundary.CraftingCraft
		path      string
		served    bool
		feedFails bool // the craft's feed is failing when the photo is asked for
	}{
		{boundary.Knitting, "/k1.jpg", true, false},
		{boundary.Knitting, "/stranger.jpg", false, false},
		{boundary.Knitting, "@evil.example/a.jpg", false, false},
		{boundary.Knitting, ":8443/a.jpg", false, false},
		{boundary.Knitting, ".evil.example/a.jpg", false, false},
		{boundary.Knitting, "", false, false},
		{boundary.Knitting, "/k1.jpg", false, true},
	}
	for _, row := range rows {
		if row.feedFails {
			failing := newStage()
			failing.status[craftOf(row.craft).feedURL] = http.StatusInternalServerError
			got := askPhoto(NewRoute(failing), row.craft, 6, row.path)
			what := fmt.Sprintf("%s %q with its feed failing", row.craft, row.path)
			if got.Code != http.StatusBadGateway {
				t.Errorf("%s: status = %d body = %s, want the feed's own failure, 502", what, got.Code, got.Body)
			}
			if !strings.Contains(got.Body.String(), `"cause":"upstream-status"`) {
				t.Errorf("%s: body = %s, want the feed's upstream-status cause", what, got.Body)
			}
			if fetched := failing.photosAsked(); fetched != 0 {
				t.Errorf("%s: the image host was asked %d times, want none", what, fetched)
			}
			continue
		}
		got := askPhoto(route, row.craft, 6, row.path)

		if row.served {
			assertServedPhoto(t, got, fmt.Sprintf("%s %q", row.craft, row.path))
		} else {
			assertRefusedAsInvalid(t, got, fmt.Sprintf("%s %q", row.craft, row.path))
		}
	}
	if fetched := s.photosAsked(); fetched != 1 {
		t.Errorf("the image host was asked %d times, want once, for the one photo served", fetched)
	}
}

// TST101<!-- JPEG and PNG photos are served by their bytes, and every other type is refused -->
func TestTST101_APhotoIsTypedByItsBytesAndOnlyJPEGAndPNGAreAdmitted(t *testing.T) {
	rows := []struct {
		name, body, declared string
		mime                 string // "" where the photo is refused
	}{
		{"a JPEG", "\xFF\xD8\xFF\xE0 rest", "", "image/jpeg"},
		{"a PNG", "\x89PNG\r\n\x1a\n rest", "", "image/png"},
		{"a PNG declared as a JPEG", "\x89PNG\r\n\x1a\n rest", "image/jpeg", "image/png"},
		{"an SVG", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, "image/svg+xml", ""},
		{"a GIF declared as a JPEG", "GIF89a\x01\x00\x01\x00", "image/jpeg", ""},
		{"a WebP", "RIFF\x24\x00\x00\x00WEBPVP8 ", "", ""},
		{"an empty body", "", "image/jpeg", ""},
		{"a body shorter than a JPEG's opening", "\xFF\xD8", "image/jpeg", ""},
		{"a body shorter than a PNG's opening", "\x89PN", "", ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			s := newStage()
			s.answers[photoURL("k1")] = []byte(row.body)
			s.declared[photoURL("k1")] = row.declared

			got := askPhoto(NewRoute(s), boundary.Knitting, 1, "/k1.jpg")

			if row.mime != "" {
				if got.Code != http.StatusOK {
					t.Errorf("status = %d, want 200", got.Code)
				}
				if got.Header().Get("Content-Type") != row.mime {
					t.Errorf("type = %q, want %s", got.Header().Get("Content-Type"), row.mime)
				}
				if got.Body.String() != row.body {
					t.Errorf("body = %q, want the source's bytes %q", got.Body.String(), row.body)
				}
				return
			}
			if got.Code != http.StatusBadGateway {
				t.Errorf("status = %d, want the 502 failure", got.Code)
			}
			if strings.HasPrefix(got.Header().Get("Content-Type"), "image/") {
				t.Errorf("type = %q, want no image", got.Header().Get("Content-Type"))
			}
		})
	}
}

// listedTitles is each project's title, of craft, in the list the route answers request with.
func listedTitles(t *testing.T, route CraftingRoute, request boundary.CraftingRequest, craft boundary.CraftingCraft) []string {
	t.Helper()
	var list boundary.CraftingEntries
	if got := post(route.PostApiCrafting, request); got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &list) != nil {
		t.Fatalf("status = %d body = %s, want 200 and the list", got.Code, got.Body)
	}
	var titles []string
	for _, entry := range list.Entries {
		if entry.Craft == craft && entry.Available {
			titles = append(titles, *entry.Title)
		}
	}
	return titles
}

// TST098<!-- A held photo keeps its place across reads, and a place with no held photo is drawn from the window -->
func TestTST098_AHeldPhotoKeepsItsPlaceAndTheRestAreDrawnFromTheWindow(t *testing.T) {
	hold := func(route CraftingRoute, title string) {
		askPhoto(route, boundary.Knitting, 6, "/"+title+".jpg")
	}

	t.Run("a held photo keeps its place on every read", func(t *testing.T) {
		route := NewRoute(newStage())
		hold(route, "k5")
		for read := range 20 {
			got := listedTitles(t, route, newRequest(2, 6), boundary.Knitting)
			if len(got) != 2 || !slices.Contains(got, "k5") || got[0] == got[1] {
				t.Errorf("read %d: knitting = %q, want k5 and one other project", read, got)
			}
		}
	})

	t.Run("a held photo keeps its place until twenty-four hours after it loaded and no longer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			route := NewRoute(newStage())
			hold(route, "k5")

			time.Sleep(24*time.Hour - time.Minute)
			if got := listedTitles(t, route, newRequest(1, 6), boundary.Knitting); !slices.Equal(got, []string{"k5"}) {
				t.Errorf("a minute short of twenty-four hours: knitting = %q, want k5 kept", got)
			}

			time.Sleep(2 * time.Minute)
			kept := 0
			for range 30 {
				if slices.Equal(listedTitles(t, route, newRequest(1, 6), boundary.Knitting), []string{"k5"}) {
					kept++
				}
			}
			if kept == 30 {
				t.Errorf("a minute past twenty-four hours: k5 held the place on all 30 reads, want it drawn afresh")
			}
		})
	})

	t.Run("a feed with fewer projects than the window is sampled from the whole feed", func(t *testing.T) {
		route := NewRoute(newStage())
		for read := range 20 {
			got := listedTitles(t, route, newRequest(3, 12), boundary.Knitting)
			if len(got) != 3 || len(slices.Compact(slices.Sorted(slices.Values(got)))) != 3 {
				t.Errorf("read %d: knitting = %q, want 3 distinct projects from the feed's six", read, got)
			}
		}
	})

	t.Run("a held answer that is not a photo is not held", func(t *testing.T) {
		s := newStage()
		s.answers[photoURL("k1")] = []byte("not a photo")
		route := NewRoute(s)
		hold(route, "k1")
		hold(route, "k2")
		if got := listedTitles(t, route, newRequest(1, 6), boundary.Knitting); !slices.Equal(got, []string{"k2"}) {
			t.Errorf("knitting = %q, want k2, the one held photo", got)
		}
	})

	t.Run("with no photo held, each read draws distinct projects from the window", func(t *testing.T) {
		route := NewRoute(newStage())
		window := []string{"k1", "k2", "k3", "k4"}
		for read := range 20 {
			got := listedTitles(t, route, newRequest(3, 4), boundary.Knitting)
			if len(got) != 3 || len(slices.Compact(slices.Sorted(slices.Values(got)))) != 3 {
				t.Errorf("read %d: knitting = %q, want 3 distinct projects", read, got)
			}
			for _, title := range got {
				if !slices.Contains(window, title) {
					t.Errorf("read %d: knitting chose %q, outside the newest %q", read, title, window)
				}
			}
		}
	})
}

// TST100<!-- Posts with no photo, in a named category or titled as an eBook or lookbook are dropped, and lookalikes are kept -->
func TestTST100_PostsInANamedCategoryOrWithNoPhotoAreDroppedFromTheCandidates(t *testing.T) {
	items := []feedItem{
		{title: "plain", categories: []string{"Free Patterns"}},
		{title: "no photo", categories: []string{"Free Patterns"}, photo: noPhoto},
		{title: "named", categories: []string{"Knitting Tutorials"}},
		{title: "video tutorials", categories: []string{"Video Tutorials"}},
		{title: "shouted", categories: []string{"KNITTING TUTORIALS"}},
		{title: "longer than a name", categories: []string{"Knitting Tutorials and More"}},
		{title: "one named of two", categories: []string{"Free Patterns", "Knitting Tutorials"}},
		{title: "other name", categories: []string{"Quilt Companies"}},
		{title: "padded", categories: []string{"\n  Knitting Tutorials  \n"}},
		{title: "blank photo", categories: []string{"Free Patterns"}, photo: "   "},
		{title: "last", categories: []string{"Free Patterns"}},
	}
	candidates, err := parseFeed(feed(items...))
	if want := []string{"plain", "video tutorials", "longer than a name", "last"}; err != nil || !slices.Equal(titlesOf(candidates), want) {
		t.Errorf("the candidates = %q (%v), want %q", titlesOf(candidates), err, want)
	}

	rows := []struct {
		title      string
		categories []string
		kept       bool
	}{
		{"Free Knitting ebook", nil, false},
		{"Two ebooks Of Mittens", nil, false},
		{"Sewing e-book", nil, false},
		{"Quilt e-books", nil, false},
		{"Spring lookbook", nil, false},
		{"Autumn lookbooks", nil, false},
		{"Free Knitting EBOOK", nil, false},
		{"Sewing ebook", []string{"Free Patterns"}, false},
		{"Quilt Patterns (eBook)", nil, false},
		{"The eBook's Best Hats", nil, false},
		{"Free e-Book: Cosy Socks", nil, false},
		{"Pattern eBook/PDF", nil, false},
		{"Lookbook–Autumn", nil, false},
		{"Knit -eBook Collection", nil, false},
		{"Quilt eBook- Patterns", nil, false},
		{"Notebook Cover Pattern", nil, true},
		{"Scrapbooking Tote", nil, true},
		{"Book Reader Pillow", nil, true},
		{"Books And Tea Block", nil, true},
		{"Lookbook-Inspired Throw Pillow", nil, true},
		{"ebook2 Mitten Pack", nil, true},
	}
	for _, row := range rows {
		got, _ := parseFeed(feed(feedItem{title: row.title, categories: row.categories}))

		if kept := len(got) == 1; kept != row.kept {
			t.Errorf("the title %q: kept = %t, want %t", row.title, kept, row.kept)
		}
	}
}

// FuzzParseFeed drives parseFeed with bytes (`check-fuzz`, docs/CI.md § Backend fuzz), seeded from
// a hand-written feed, and asserts two calls on the same bytes agree and every candidate's photo is
// a path on the image host.
func FuzzParseFeed(f *testing.F) {
	f.Add(feed(
		feedItem{title: "k1", categories: []string{"Free Patterns"}},
		feedItem{title: "k2", categories: []string{"Knitting Tutorials"}},
		feedItem{title: "k3", photo: noPhoto},
		feedItem{title: "k4", photo: "https://elsewhere.example/k4.jpg"},
	))

	f.Fuzz(func(t *testing.T, body []byte) {
		fuzztest.RunWithin(t, "FuzzParseFeed", func() error {
			first, firstErr := parseFeed(body)
			second, secondErr := parseFeed(body)
			if (firstErr == nil) != (secondErr == nil) || !reflect.DeepEqual(first, second) {
				return fmt.Errorf("parseFeed is not deterministic: %v, %v then %v, %v", first, firstErr, second, secondErr)
			}
			for _, p := range first {
				if path, admitted := photoPath("https://" + imageHost + p.photo); !strings.HasPrefix(p.photo, "/") || !admitted || path != p.photo {
					return fmt.Errorf("the candidate %q carries %q, not a path on the image host", p.title, p.photo)
				}
			}
			return nil
		})
	})
}

// assertOwnPhotos asserts the list route answers request, and that each project's photo, asked for
// at the photo route under its craft's window, is its own. It returns each entry as the page would
// show it: a project as its title and a failure as its message.
func assertOwnPhotos(t *testing.T, route CraftingRoute, request boundary.CraftingRequest) []string {
	t.Helper()
	got := post(route.PostApiCrafting, request)
	var list boundary.CraftingEntries
	if err := json.Unmarshal(got.Body.Bytes(), &list); got.Code != http.StatusOK || err != nil {
		t.Fatalf("status = %d body = %s, want 200 and the list", got.Code, got.Body)
	}
	var shown []string
	for _, entry := range list.Entries {
		if !entry.Available {
			shown = append(shown, string(*entry.Message))
			continue
		}
		window := craftOf(entry.Craft).asked(request).FromNewest
		if photo := askPhoto(route, entry.Craft, window, *entry.Photo); !bytes.Equal(photo.Body.Bytes(), jpegOf(*entry.Title)) {
			t.Errorf("%q's photo is not its own: status %d", *entry.Title, photo.Code)
		}
		shown = append(shown, *entry.Title)
	}
	return shown
}

// TST102<!-- Each project crosses as its title and its own photo, and the crafts are interleaved by position -->
// TST105<!-- One craft's feed failing by parse leaves the other crafts unchanged -->
// TST116<!-- A craft left with no project, or with no photo that comes back, is shown as that feed's failure -->
func TestTST102_TheListCarriesEachProjectAsTitleAndPhotoAndInterleavesTheCrafts(t *testing.T) {
	sewing := craftOf(boundary.Sewing)
	rows := []struct {
		name  string
		stage func(s *stage)
	}{
		{"its feed is refused", func(s *stage) { s.status[sewing.feedURL] = http.StatusInternalServerError }},
		{"its feed does not parse", func(s *stage) { s.answers[sewing.feedURL] = []byte("this is not a feed") }},
		{"its feed is read empty", func(s *stage) { s.answers[sewing.feedURL] = feed() }},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			s := newStage()
			row.stage(s)
			request := boundary.CraftingRequest{
				Knitting: boundary.CraftingFeedRequest{Count: 3, FromNewest: 6},
				Sewing:   boundary.CraftingFeedRequest{Count: 1, FromNewest: 6},
				Quilting: boundary.CraftingFeedRequest{Count: 2, FromNewest: 6},
			}
			route := NewRoute(s)
			got := assertOwnPhotos(t, route, request)

			if want := []string{"k", "Sewing feed unavailable", "q", "k", "q", "k"}; len(got) != len(want) ||
				!slices.EqualFunc(got, want, func(shown, prefix string) bool { return strings.HasPrefix(shown, prefix) }) {
				t.Errorf("the list shows %q, want knitting, the sewing failure, quilting, knitting, quilting, knitting", got)
			}

		})
		t.Run(row.name+": each feed is asked once over two lists (TST108, TST109)", func(t *testing.T) {
			s := newStage()
			row.stage(s)
			request := newRequest(3, 6)
			route := NewRoute(s)
			post(route.PostApiCrafting, request)
			post(route.PostApiCrafting, request)
			for _, c := range crafts {
				if asked := s.asked[c.feedURL]; asked != 1 {
					t.Errorf("%s's feed was asked %d times over two lists, want once", c.key, asked)
				}
			}
		})
	}

	t.Run("each craft's failure carries its craft and its own wording", func(t *testing.T) {
		for _, row := range []struct {
			craft   boundary.CraftingCraft
			wording boundary.CraftingFailureMessage
		}{
			{boundary.Knitting, boundary.KnittingFeedUnavailable},
			{boundary.Sewing, boundary.SewingFeedUnavailable},
			{boundary.Quilting, boundary.QuiltingFeedUnavailable},
		} {
			s := newStage()
			s.status[craftOf(row.craft).feedURL] = http.StatusInternalServerError
			var list boundary.CraftingEntries
			_ = json.Unmarshal(post(NewRoute(s).PostApiCrafting, newRequest(1, 1)).Body.Bytes(), &list)

			failed := slices.IndexFunc(list.Entries, func(e boundary.CraftingEntry) bool { return !e.Available })
			if failed < 0 || list.Entries[failed].Craft != row.craft || *list.Entries[failed].Message != row.wording {
				t.Errorf("%s's feed failing: the list = %+v, want its failure carrying %q", row.craft, list.Entries, row.wording)
			}
		}
	})

	t.Run("each entry carries its title and photo, or its message, and nothing else", func(t *testing.T) {
		s := newStage()
		s.status[sewing.feedURL] = http.StatusInternalServerError

		got := post(NewRoute(s).PostApiCrafting, newRequest(1, 1)).Body.String()

		want := `{"entries":[{"available":true,"craft":"knitting","photo":"/k1.jpg","title":"k1"},{"available":false,"craft":"sewing","message":"Sewing feed unavailable"},{"available":true,"craft":"quilting","photo":"/q1.jpg","title":"q1"}]}`
		if strings.TrimSpace(got) != want {
			t.Errorf("the body = %s, want %s", got, want)
		}
	})
}

// TST110<!-- A photo is fetched only among the newest posts its craft samples from, within its hold -->
func TestTST110_APhotoIsFetchedOnlyAmongItsCraftsNewestAndOnceWithinItsHold(t *testing.T) {
	s := newStage()
	route := NewRoute(s)
	for _, row := range []struct {
		craft  boundary.CraftingCraft
		path   string
		served bool
	}{
		{boundary.Knitting, "/k3.jpg", true},
		{boundary.Knitting, "/k4.jpg", false},
		{boundary.Knitting, "/s1.jpg", false},
		{"crochet", "/k1.jpg", false},
	} {
		got := askPhoto(route, row.craft, 3, row.path)

		if row.served {
			assertServedPhoto(t, got, fmt.Sprintf("%s %q in a window of 3", row.craft, row.path))
		} else {
			assertRefusedAsInvalid(t, got, fmt.Sprintf("%s %q in a window of 3", row.craft, row.path))
		}
	}
	if fetched := s.photosAsked(); fetched != 1 {
		t.Errorf("the image host was asked %d times, want once, for the one photo served", fetched)
	}

	s = newStage()
	route = NewRoute(s)

	post(route.PostApiCrafting, newRequest(3, 6))
	if fetched := s.photosAsked(); fetched != 0 {
		t.Errorf("a list fetched %d photos, want none", fetched)
	}

	askPhoto(route, boundary.Knitting, 6, "/k1.jpg")
	askPhoto(route, boundary.Knitting, 6, "/k1.jpg")
	if fetched := s.photosAsked(); fetched != 1 {
		t.Errorf("one photo asked for twice within its hold was fetched %d times, want once", fetched)
	}

	s.status[photoURL("k2")] = http.StatusInternalServerError
	askPhoto(route, boundary.Knitting, 6, "/k2.jpg")
	askPhoto(route, boundary.Knitting, 6, "/k2.jpg")
	if fetched := s.asked[photoURL("k2")]; fetched != 2 {
		t.Errorf("one failing photo asked for twice was fetched %d times, want twice, its failure not held", fetched)
	}
}

// TST107<!-- The feed hold and read cadence keep the choice within twenty-four hours and five minutes of the source -->
// TST108<!-- An answering feed is asked once within its hold, with one request in flight -->
// TST109<!-- A failing feed is asked once within its five-minute failure window -->
func TestTST107_TheHoldsAreTwentyFourHoursForAnAnswerAndAtLeastFiveMinutesForAFailure(t *testing.T) {
	got := Config()
	// The literal is spelled on purpose: TST107 bounds the hold above and TST108 below, so equality serves both.
	if got.SuccessTTL != 24*time.Hour {
		t.Errorf("the hold for an answer = %s, want 24h", got.SuccessTTL)
	}
	if got.NegativeTTL < 5*time.Minute {
		t.Errorf("the hold for a failure = %s, want at least 5m", got.NegativeTTL)
	}
}
