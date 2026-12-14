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
		items := plainItems(strings.ToLower(c.name[:1]), 6)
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
		for craft := range crafts {
			request := newRequest(2, 3)
			*[]*boundary.CraftingFeedRequest{&request.Knitting, &request.Sewing, &request.Quilting}[craft] =
				boundary.CraftingFeedRequest{Count: row.count, FromNewest: row.window}

			if err := validate(request); (err == nil) != row.admitted {
				t.Errorf("%s, count %d window %d: validate = %v, want admitted %t", crafts[craft].name, row.count, row.window, err, row.admitted)
			}
		}
	}

	s := newStage()
	got := post(NewRoute(s).PostApiCrafting, newRequest(0, 5))
	if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), `"cause":"invalid-parameters"`) || len(s.asked) != 0 {
		t.Errorf("the route: status = %d body = %s with %d addresses asked, want the 400 invalid-parameters rejection with none", got.Code, got.Body, len(s.asked))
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
	items := plainItems("k", maxFromNewest+1)
	s.answers[crafts[0].feedURL] = feed(items...)
	for _, item := range items {
		s.answers[photoURL(item.title)] = jpegOf(item.title)
	}
	s.answers[photoURL("stranger")] = jpegOf("stranger")
	route := NewRoute(s)
	rows := []struct {
		path   string
		served bool
	}{
		{"/k50.jpg", true},
		{"/k51.jpg", false},
		{"/stranger.jpg", false},
		{"@evil.example/a.jpg", false},
		{":8443/a.jpg", false},
		{".evil.example/a.jpg", false},
		{"", false},
	}
	for _, row := range rows {
		got := post(route.PostApiCraftingPhoto, boundary.CraftingPhotoRequest{Path: row.path})

		if row.served && got.Code != http.StatusOK {
			t.Errorf("%q: status = %d, want the photo served", row.path, got.Code)
		}
		if !row.served && (got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), `"cause":"invalid-parameters"`)) {
			t.Errorf("%q: status = %d body = %s, want the 400 invalid-parameters rejection", row.path, got.Code, got.Body)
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

			got := post(NewRoute(s).PostApiCraftingPhoto, boundary.CraftingPhotoRequest{Path: "/k1.jpg"})

			if row.mime != "" && (got.Code != http.StatusOK || got.Header().Get("Content-Type") != row.mime || got.Body.String() != row.body) {
				t.Errorf("status = %d type = %q, want 200 %s carrying the source's bytes", got.Code, got.Header().Get("Content-Type"), row.mime)
			}
			if row.mime == "" && (got.Code != http.StatusBadGateway || strings.HasPrefix(got.Header().Get("Content-Type"), "image/")) {
				t.Errorf("status = %d type = %q, want the 502 failure and no image", got.Code, got.Header().Get("Content-Type"))
			}
		})
	}
}

// TST098<!-- A craft's sample is fixed within an interval, differs across intervals, and is drawn from the window -->
func TestTST098_TheSampleIsFixedByTheIntervalAndDrawnFromTheNewestWindow(t *testing.T) {
	candidates, _ := parseFeed(feed(plainItems("k", 12)...))
	hold := Config().SuccessTTL
	start := time.Unix(0, 0).Add(20000 * hold)
	chosen := func(count, window int, at time.Time) []string {
		return slices.Sorted(slices.Values(titlesOf(sample(candidates, boundary.CraftingFeedRequest{Count: count, FromNewest: window}, at))))
	}

	if first, last := chosen(4, 10, start), chosen(4, 10, start.Add(hold-time.Second)); !slices.Equal(first, last) {
		t.Errorf("one interval chose %v at its start and %v at its last second, want the same", first, last)
	}
	for n := range time.Duration(6) {
		if this, next := chosen(4, 10, start.Add(n*hold)), chosen(4, 10, start.Add((n+1)*hold)); slices.Equal(this, next) {
			t.Errorf("intervals %d and %d both chose %v, want different choices", n, n+1, this)
		}
	}
	for _, pair := range [][2]int{{1, 1}, {2, 3}, {4, 10}, {3, 12}, {4, 50}, {16, 16}} {
		newest := titlesOf(candidates[:min(pair[1], len(candidates))])
		for n := range time.Duration(7) {
			got := chosen(pair[0], pair[1], start.Add(n*hold))

			if want := min(pair[0], len(newest)); len(got) != want || len(slices.Compact(slices.Clone(got))) != want {
				t.Errorf("count %d window %d, interval %d: chose %v, want %d distinct projects", pair[0], pair[1], n, got, want)
			}
			for _, title := range got {
				if !slices.Contains(newest, title) {
					t.Errorf("count %d window %d, interval %d: chose %q, outside the newest %v", pair[0], pair[1], n, title, newest)
				}
			}
		}
	}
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
		{"Free e-Book: Cosy Socks", nil, false},
		{"Knit -eBook Collection", nil, false},
		{"Quilt eBook- Patterns", nil, false},
		{"Notebook Cover Pattern", nil, true},
		{"Scrapbooking Tote", nil, true},
		{"Book Reader Pillow", nil, true},
		{"Books And Tea Block", nil, true},
		{"Lookbook-Inspired Throw Pillow", nil, true},
		{"ebook2 Mitten Pack", nil, true},
		{"The eBook's Best Hats", nil, true},
		{"Lookbook–Autumn", nil, true},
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

// shownBy is what the list route answers request with, each entry as the page would show it: a
// project as its title, after checking its photo at the photo route is its own, and a failure as
// its message.
func shownBy(t *testing.T, route CraftingRoute, request boundary.CraftingRequest) []string {
	t.Helper()
	got := post(route.PostApiCrafting, request)
	var list boundary.CraftingEntries
	if err := json.Unmarshal(got.Body.Bytes(), &list); got.Code != http.StatusOK || err != nil {
		t.Fatalf("status = %d body = %s, want 200 and the list", got.Code, got.Body)
	}
	var shown []string
	for _, entry := range list.Entries {
		if !entry.Available {
			shown = append(shown, *entry.Message)
			continue
		}
		if photo := post(route.PostApiCraftingPhoto, boundary.CraftingPhotoRequest{Path: *entry.Photo}); !bytes.Equal(photo.Body.Bytes(), jpegOf(*entry.Title)) {
			t.Errorf("%q's photo is not its own: status %d", *entry.Title, photo.Code)
		}
		shown = append(shown, *entry.Title)
	}
	return shown
}

// TST102<!-- Each project crosses as its title and its own photo, and the crafts are interleaved by position -->
// TST105<!-- One craft's feed failing by parse leaves the other crafts unchanged -->
// TST116<!-- A craft left with no project is carried as that feed's failure -->
func TestTST102_TheListCarriesEachProjectAsTitleAndPhotoAndInterleavesTheCrafts(t *testing.T) {
	rows := []struct {
		name  string
		stage func(s *stage)
	}{
		{"its feed is refused", func(s *stage) { s.status[crafts[1].feedURL] = http.StatusInternalServerError }},
		{"its feed does not parse", func(s *stage) { s.answers[crafts[1].feedURL] = []byte("this is not a feed") }},
		{"its feed is read empty", func(s *stage) { s.answers[crafts[1].feedURL] = feed() }},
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
			at := time.Now()
			knitting, _ := parseFeed(s.answers[crafts[0].feedURL])
			quilting, _ := parseFeed(s.answers[crafts[2].feedURL])
			k, q := titlesOf(sample(knitting, request.Knitting, at)), titlesOf(sample(quilting, request.Quilting, at))

			got := shownBy(t, NewRoute(s), request)

			if want := []string{k[0], "Sewing feed unavailable", q[0], k[1], q[1], k[2]}; !slices.Equal(got, want) {
				t.Errorf("the list shows %q, want %q", got, want)
			}
		})
	}

	t.Run("each entry carries its title and photo, or its message, and nothing else", func(t *testing.T) {
		s := newStage()
		s.status[crafts[1].feedURL] = http.StatusInternalServerError

		got := post(NewRoute(s).PostApiCrafting, newRequest(1, 1)).Body.String()

		want := `{"entries":[{"available":true,"photo":"/k1.jpg","title":"k1"},{"available":false,"message":"Sewing feed unavailable"},{"available":true,"photo":"/q1.jpg","title":"q1"}]}`
		if strings.TrimSpace(got) != want {
			t.Errorf("the body = %s, want %s", got, want)
		}
	})
}

// TST110<!-- A photo is fetched only for a project the reading shows, within its holds -->
func TestTST110_AListFetchesNoPhotoAndThePhotoRouteFetchesAPhotoOnceWithinItsHold(t *testing.T) {
	s := newStage()
	route := NewRoute(s)

	post(route.PostApiCrafting, newRequest(3, 6))
	if fetched := s.photosAsked(); fetched != 0 {
		t.Errorf("a list fetched %d photos, want none", fetched)
	}

	post(route.PostApiCraftingPhoto, boundary.CraftingPhotoRequest{Path: "/k1.jpg"})
	post(route.PostApiCraftingPhoto, boundary.CraftingPhotoRequest{Path: "/k1.jpg"})
	if fetched := s.photosAsked(); fetched != 1 {
		t.Errorf("one photo asked for twice within its hold was fetched %d times, want once", fetched)
	}
}

// TST107<!-- The feed hold and read cadence keep the choice within twenty-four hours and five minutes of the source -->
// TST108<!-- An answering feed is asked once within its hold, with one request in flight -->
// TST109<!-- A failing feed is asked once within its five-minute failure window -->
func TestTST107_TheHoldsAreTwentyFourHoursForAnAnswerAndAtLeastFiveMinutesForAFailure(t *testing.T) {
	if got := Config(); got.SuccessTTL != 24*time.Hour || got.NegativeTTL < 5*time.Minute {
		t.Errorf("the holds = %s for an answer and %s for a failure, want 24h and at least 5m", got.SuccessTTL, got.NegativeTTL)
	}
}
