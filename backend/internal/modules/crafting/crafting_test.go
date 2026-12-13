package crafting

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

const noPhoto = "\x00no photo"

// feedItem is one post of a hand-written feed, in the publisher's shape.
type feedItem struct {
	title      string
	categories []string
	// photo is the enclosure's address. It defaults to the image host's
	// <title>.jpg, and noPhoto writes no enclosure.
	photo string
}

func escaped(text string) string {
	var out bytes.Buffer
	_ = xml.EscapeText(&out, []byte(text))
	return out.String()
}

// feed writes an RSS feed of the items, newest first, in the publisher's shape:
// channel > item with title, category and enclosure@url.
func feed(items ...feedItem) []byte {
	var out bytes.Buffer
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>feed</title>`)
	for _, item := range items {
		out.WriteString("<item><title>" + escaped(item.title) + "</title>")
		for _, category := range item.categories {
			out.WriteString("<category>" + escaped(category) + "</category>")
		}
		photo := item.photo
		if photo == "" {
			photo = "https://irepo.primecp.com/" + item.title + ".jpg"
		}
		if photo != noPhoto {
			out.WriteString(`<enclosure url="` + escaped(photo) + `" type="image/jpeg" length="0"/>`)
		}
		out.WriteString("</item>")
	}
	out.WriteString("</channel></rss>")
	return out.Bytes()
}

// plainItems is n posts titled prefix1..prefixN, newest first.
func plainItems(prefix string, n int) []feedItem {
	items := make([]feedItem, n)
	for i := range items {
		items[i] = feedItem{title: fmt.Sprintf("%s%d", prefix, i+1)}
	}
	return items
}

// pictureOf is a small image whose pixel colour is the title's, so every
// title's photo bytes are distinct.
func pictureOf(title string) image.Image {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(title))
	sum := hash.Sum32()
	picture := image.NewRGBA(image.Rect(0, 0, 8, 8))
	fill := color.RGBA{R: byte(sum), G: byte(sum >> 8), B: byte(sum >> 16), A: 255}
	for x := range 8 {
		for y := range 8 {
			picture.Set(x, y, fill)
		}
	}
	return picture
}

func jpegOf(title string) []byte {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, pictureOf(title), nil); err != nil {
		panic(err)
	}
	return out.Bytes()
}

func pngOf(title string) []byte {
	var out bytes.Buffer
	if err := png.Encode(&out, pictureOf(title)); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// validateRow is one request, and whether SRS074<!-- The crafting module admits per craft a daily count of 1 to 16 and a recent window of 1 to 50 no smaller than the count --> admits it.
type validateRow struct {
	name     string
	request  boundary.CraftingRequest
	admitted bool
}

// validateRows is SRS074<!-- The crafting module admits per craft a daily count of 1 to 16 and a recent window of 1 to 50 no smaller than the count -->'s literals as request rows: a count of 1 to 16, a window
// of 1 to 50, a window no smaller than the count, a craft the module carries, and a slot from 0 to one
// less than the count. Each row names its own craft, and the count and window rows change craft from
// one row to the next.
var validateRows = []validateRow{
	{"the smallest count", boundary.CraftingRequest{Craft: boundary.Knitting, Slot: 0, PerDay: 1, FromNewest: 3}, true},
	{"the largest count", boundary.CraftingRequest{Craft: boundary.Sewing, Slot: 0, PerDay: 16, FromNewest: 20}, true},
	{"the smallest window", boundary.CraftingRequest{Craft: boundary.Quilting, Slot: 0, PerDay: 1, FromNewest: 1}, true},
	{"the largest window", boundary.CraftingRequest{Craft: boundary.Knitting, Slot: 0, PerDay: 4, FromNewest: 50}, true},
	{"a window equal to the count", boundary.CraftingRequest{Craft: boundary.Sewing, Slot: 0, PerDay: 7, FromNewest: 7}, true},
	{"slot 0", boundary.CraftingRequest{Craft: boundary.Quilting, Slot: 0, PerDay: 3, FromNewest: 5}, true},
	{"the last slot at the largest count", boundary.CraftingRequest{Craft: boundary.Knitting, Slot: 15, PerDay: 16, FromNewest: 20}, true},
	{"a count of zero", boundary.CraftingRequest{Craft: boundary.Sewing, Slot: 0, PerDay: 0, FromNewest: 5}, false},
	{"a count past the largest", boundary.CraftingRequest{Craft: boundary.Quilting, Slot: 0, PerDay: 17, FromNewest: 30}, false},
	{"a negative count", boundary.CraftingRequest{Craft: boundary.Knitting, Slot: 0, PerDay: -1, FromNewest: 5}, false},
	{"a window past the largest", boundary.CraftingRequest{Craft: boundary.Sewing, Slot: 0, PerDay: 4, FromNewest: 51}, false},
	{"a negative window", boundary.CraftingRequest{Craft: boundary.Quilting, Slot: 0, PerDay: 1, FromNewest: -1}, false},
	{"a window under the count", boundary.CraftingRequest{Craft: boundary.Knitting, Slot: 0, PerDay: 5, FromNewest: 4}, false},
	{"a craft the module does not carry", boundary.CraftingRequest{Craft: "crochet", Slot: 0, PerDay: 3, FromNewest: 5}, false},
	{"no craft", boundary.CraftingRequest{Craft: "", Slot: 0, PerDay: 3, FromNewest: 5}, false},
	{"a slot equal to the count", boundary.CraftingRequest{Craft: boundary.Sewing, Slot: 4, PerDay: 4, FromNewest: 6}, false},
	{"a negative slot", boundary.CraftingRequest{Craft: boundary.Quilting, Slot: -1, PerDay: 4, FromNewest: 6}, false},
}

// titlesOf is the titles of projects, in order.
func titlesOf(projects []project) []string {
	titles := make([]string, len(projects))
	for i, p := range projects {
		titles[i] = p.title
	}
	return titles
}

// parsed is the candidates a hand-written feed yields, failing the test where
// the feed does not parse.
func parsed(t *testing.T, items ...feedItem) []project {
	t.Helper()

	candidates, err := parseFeed(feed(items...))
	if err != nil {
		t.Fatalf("parseFeed on a well-formed feed returned %v", err)
	}
	return candidates
}

// TST093<!-- A photo address off the source's image host, or not over https, is refused -->
func TestTST093_APhotoAddressIsAdmittedOnlyOnTheImageHostOverHTTPS(t *testing.T) {
	rows := []struct {
		name    string
		address string
		want    bool
	}{
		{"an http scheme", "http://irepo.primecp.com/a.jpg", false},
		{"a loopback name", "https://localhost/a.jpg", false},
		{"a loopback address", "https://127.0.0.1/a.jpg", false},
		{"an internal address", "https://10.0.0.5/a.jpg", false},
		{"a private network address", "https://192.168.1.1/a.jpg", false},
		{"the userinfo trick", "https://irepo.primecp.com@evil.example/a.jpg", false},
		{"the suffix trick", "https://irepo.primecp.com.evil.example/a.jpg", false},
		{"another port", "https://irepo.primecp.com:8443/a.jpg", false},
		{"an explicit 443", "https://irepo.primecp.com:443/a.jpg", false},
		{"an unrelated name", "https://example.com/a.jpg", false},
		{"a public IP literal", "https://93.184.216.34/a.jpg", false},
		{"the image host in another case", "https://IREPO.PrimeCP.com/a.jpg", true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got := admitPhotoURL(row.address)

			if got != row.want {
				t.Errorf("admitPhotoURL(%q) = %t, want %t", row.address, got, row.want)
			}
		})
	}
}

// FuzzValidate drives validate with a craft, a slot, a count and a window
// (`check-fuzz`, docs/CI.md § Backend fuzz), seeded from validateRows, and asserts it
// returns without panicking or hanging, and that whatever it admits lies inside
// SRS074's bounds, written here as literals and not as the module's constants.
func FuzzValidate(f *testing.F) {
	for _, row := range validateRows {
		f.Add(string(row.request.Craft), row.request.Slot, row.request.PerDay, row.request.FromNewest)
	}

	f.Fuzz(func(t *testing.T, craft string, slot, perDay, fromNewest int) {
		fuzztest.RunWithin(t, "FuzzValidate", func() error {
			if validate(boundary.CraftingRequest{Craft: boundary.CraftingCraft(craft), Slot: slot, PerDay: perDay, FromNewest: fromNewest}) != nil {
				return nil
			}
			switch craft {
			case "knitting", "sewing", "quilting":
			default:
				return fmt.Errorf("admitted craft %q", craft)
			}
			if perDay < 1 || perDay > 16 || fromNewest < perDay || fromNewest > 50 || slot < 0 || slot >= perDay {
				return fmt.Errorf("admitted slot %d, perDay %d, fromNewest %d outside SRS074's bounds", slot, perDay, fromNewest)
			}
			return nil
		})
	})
}

// TST097<!-- The real shaping selects what the page's staged backend selects -->
func TestTST097_TheShapingSelectsWhatTheRenderTestsStageSelected(t *testing.T) {
	raw, err := os.ReadFile(filepath.FromSlash("testdata/selection.json"))
	if err != nil {
		t.Fatalf("reading the shared selection fixture: %v", err)
	}
	var fixture struct {
		Items []string `json:"items"`
		Rows  []struct {
			PerDay     int      `json:"perDay"`
			FromNewest int      `json:"fromNewest"`
			Date       string   `json:"date"`
			Titles     []string `json:"titles"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("reading the shared selection fixture: %v", err)
	}
	items := make([]feedItem, len(fixture.Items))
	for i, title := range fixture.Items {
		items[i] = feedItem{title: title}
	}
	candidates := parsed(t, items...)

	// A row whose titles are the newest perDay items would pass a shaping that never rotates.
	rotates := false
	for _, row := range fixture.Rows {
		newest := slices.Sorted(slices.Values(fixture.Items[:row.PerDay]))
		if !slices.Equal(slices.Sorted(slices.Values(row.Titles)), newest) {
			rotates = true
		}
	}
	if !rotates {
		t.Fatalf("every fixture row's titles are the newest count items, so none reaches a choice a shaping that never rotates would not also make")
	}

	for _, row := range fixture.Rows {
		t.Run(fmt.Sprintf("count %d window %d", row.PerDay, row.FromNewest), func(t *testing.T) {
			instants := []time.Time{
				time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC),
				time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC),
				time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC),
			}
			if row.Date != "" {
				day, err := time.Parse(time.DateOnly, row.Date)
				if err != nil {
					t.Fatalf("the fixture row's date %q: %v", row.Date, err)
				}
				instants = []time.Time{day}
			}
			for _, at := range instants {
				order := todaysOrder(candidates, boundary.CraftingRequest{Craft: boundary.Knitting, PerDay: row.PerDay, FromNewest: row.FromNewest}, at)

				if len(order) < row.PerDay {
					t.Fatalf("on %s the order has %d projects, want at least the count %d", at.Format(time.DateOnly), len(order), row.PerDay)
				}
				chosen := titlesOf(order[:row.PerDay])
				if !slices.Equal(chosen, row.Titles) {
					t.Errorf("on %s the day's choice = %v, want %v in that order", at.Format(time.DateOnly), chosen, row.Titles)
				}
			}
		})
	}
}

// storedZone is a fixed zone with a non-zero offset, so a reading of a date in UTC
// or in the host's zone disagrees with a reading in the instant's own zone.
var storedZone = time.FixedZone("five hours behind UTC", -5*60*60)

// TST098<!-- A craft's choice is fixed for a date, differs across dates, and is drawn from the window -->
func TestTST098_TheDaysChoiceIsFixedByTheDateAndDrawnFromTheNewestWindow(t *testing.T) {
	const (
		perDay     = 4
		fromNewest = 10
	)
	asked := boundary.CraftingRequest{Craft: boundary.Knitting, PerDay: perDay, FromNewest: fromNewest}
	candidates := parsed(t, plainItems("k", 12)...)
	choiceOn := func(at time.Time) []string {
		order := todaysOrder(candidates, asked, at)
		if len(order) < perDay {
			t.Fatalf("on %s the order has %d projects, want at least the count %d", at.Format(time.DateOnly), len(order), perDay)
		}
		chosen := titlesOf(order[:perDay])
		slices.Sort(chosen)
		return chosen
	}

	t.Run("the same date gives the same choice", func(t *testing.T) {
		morning := choiceOn(time.Date(2026, 12, 11, 1, 0, 0, 0, storedZone))
		night := choiceOn(time.Date(2026, 12, 11, 23, 0, 0, 0, storedZone))

		if !slices.Equal(morning, night) {
			t.Errorf("the choice at 01:00 = %v and at 23:00 on one date = %v, want the same", morning, night)
		}
	})

	t.Run("adjacent dates give different choices", func(t *testing.T) {
		for day := 10; day < 16; day++ {
			today := choiceOn(time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC))
			tomorrow := choiceOn(time.Date(2026, 12, day+1, 9, 0, 0, 0, time.UTC))

			if slices.Equal(today, tomorrow) {
				t.Errorf("2026-12-%d and 2026-12-%d both chose %v, want different choices", day, day+1, today)
			}
		}
	})

	t.Run("a feed shorter than the window gives every post, once", func(t *testing.T) {
		const window = 10
		rows := []struct{ posts, perDay int }{
			{3, 4},
			{3, 2},
			{0, 1},
		}
		for _, row := range rows {
			t.Run(fmt.Sprintf("%d posts, count %d", row.posts, row.perDay), func(t *testing.T) {
				short := parsed(t, plainItems("k", row.posts)...)
				want := slices.Sorted(slices.Values(titlesOf(short)))

				for day := 10; day <= 16; day++ {
					order := todaysOrder(short, boundary.CraftingRequest{Craft: boundary.Knitting, PerDay: row.perDay, FromNewest: window}, time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC))

					got := slices.Sorted(slices.Values(titlesOf(order)))
					if !slices.Equal(got, want) {
						t.Errorf("on 2026-12-%d the order = %v, want every post once: %v", day, got, want)
					}
				}
			})
		}
	})

	t.Run("the choice is the count, drawn only from the window's newest", func(t *testing.T) {
		window := titlesOf(candidates[:fromNewest])

		chosen := choiceOn(time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC))

		if len(slices.Compact(slices.Clone(chosen))) != perDay {
			t.Errorf("the choice = %v, want %d distinct projects", chosen, perDay)
		}
		for _, title := range chosen {
			if !slices.Contains(window, title) {
				t.Errorf("the choice %v holds %q, which is outside the window's newest %v", chosen, title, window)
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

	got := titlesOf(parsed(t, items...))

	want := []string{"plain", "video tutorials", "longer than a name", "last"}
	if !slices.Equal(got, want) {
		t.Errorf("the candidates = %q, want %q", got, want)
	}

	rows := []struct {
		name       string
		title      string
		categories []string
		kept       bool
	}{
		{"ebook, singular", "Free Knitting ebook", nil, false},
		{"ebooks, plural", "Two ebooks Of Mittens", nil, false},
		{"e-book, hyphenated", "Sewing e-book", nil, false},
		{"e-books, hyphenated plural", "Quilt e-books", nil, false},
		{"lookbook", "Spring lookbook", nil, false},
		{"lookbooks", "Autumn lookbooks", nil, false},
		{"upper case", "Free Knitting EBOOK", nil, false},
		{"under a project category", "Sewing ebook", []string{"Free Patterns"}, false},
		{"in brackets", "Quilt Patterns (eBook)", nil, false},
		{"before an apostrophe", "The eBook's Best Hats", nil, false},
		{"a hyphen before the word", "Knit -eBook Collection", nil, false},
		{"a hyphen after the word", "Quilt eBook- Patterns", nil, false},
		{"an unspaced en dash", "Lookbook\u2013Autumn", nil, false},
		{"a word inside a word", "Notebook Cover Pattern", nil, true},
		{"a listed word as a suffix", "Scrapbooking Tote", nil, true},
		{"a listed word's part", "Book Reader Pillow", nil, true},
		{"a plural of a part", "Books And Tea Block", nil, true},
		{"a hyphen joins the word", "Lookbook-Inspired Throw Pillow", nil, true},
		{"a digit joins the word", "ebook2 Mitten Pack", nil, true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got := titlesOf(parsed(t, feedItem{title: row.title, categories: row.categories}))

			if want := map[bool][]string{true: {row.title}, false: nil}[row.kept]; !slices.Equal(got, want) {
				t.Errorf("the title %q carried as %q, want %q", row.title, got, want)
			}
		})
	}
}

// TST101<!-- JPEG and PNG photos are admitted by their bytes, and every other type is refused -->
func TestTST101_APhotoIsTypedByItsBytesAndOnlyJPEGAndPNGAreAdmitted(t *testing.T) {
	t.Run("a JPEG or a PNG is admitted with the type its bytes give", func(t *testing.T) {
		rows := []struct {
			name string
			body []byte
			mime string
		}{
			{"a JPEG", jpegOf("a"), "image/jpeg"},
			{"a PNG", pngOf("a"), "image/png"},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				got, err := photoURI(row.body)

				if err != nil {
					t.Fatalf("photoURI refused %s: %v", row.name, err)
				}
				want := "data:" + row.mime + ";base64," + base64.StdEncoding.EncodeToString(row.body)
				if got != want {
					t.Errorf("photoURI = %.60q, want %.60q", got, want)
				}
			})
		}
	})

	t.Run("anything else is refused", func(t *testing.T) {
		rows := []struct {
			name string
			body []byte
		}{
			{"an SVG", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
			{"a WebP", []byte("RIFF\x24\x00\x00\x00WEBPVP8 ")},
			{"a GIF", []byte("GIF89a\x01\x00\x01\x00")},
			{"an empty body", nil},
			{"a body shorter than a JPEG's opening", []byte{0xFF, 0xD8}},
			{"a body shorter than a PNG's opening", []byte{0x89, 'P', 'N'}},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				got, err := photoURI(row.body)

				if err == nil {
					t.Errorf("photoURI admitted %s as %.60q, want it refused", row.name, got)
				}
			})
		}
	})
}

// FuzzParseFeed drives parseFeed with bytes (`check-fuzz`, docs/CI.md § Backend
// fuzz), seeded from a hand-written feed, and asserts two calls on the same
// bytes agree and every candidate carries a photo.
func FuzzParseFeed(f *testing.F) {
	f.Add(feed(
		feedItem{title: "k1", categories: []string{"Free Patterns"}},
		feedItem{title: "k2", categories: []string{"Knitting Tutorials"}},
		feedItem{title: "k3", photo: noPhoto},
	))

	f.Fuzz(func(t *testing.T, body []byte) {
		fuzztest.RunWithin(t, "FuzzParseFeed", func() error {
			first, firstErr := parseFeed(body)
			second, secondErr := parseFeed(body)

			if (firstErr == nil) != (secondErr == nil) {
				return fmt.Errorf("parseFeed is not deterministic: first = %v, second = %v", firstErr, secondErr)
			}
			if !reflect.DeepEqual(first, second) {
				return fmt.Errorf("parseFeed is not deterministic: %v vs %v", first, second)
			}
			for _, candidate := range first {
				if candidate.photo == "" {
					return fmt.Errorf("a candidate %q carries no photo", candidate.title)
				}
			}
			return nil
		})
	})
}

// titlePrefix is the letter each craft's standard titles start with.
var titlePrefix = map[boundary.CraftingCraft]string{boundary.Knitting: "k", boundary.Sewing: "s", boundary.Quilting: "q"}

// standardFeed is a craft's feed in the standard world: six plain posts, newest first.
func standardFeed(craft boundary.CraftingCraft) []byte {
	return feed(plainItems(titlePrefix[craft], 6)...)
}

// photoURL is where the standard world serves a title's photo.
func photoURL(title string) string { return "https://" + imageHost + "/" + title + ".jpg" }

// response is what the stage answers one URL with. The zero status is 200.
type response struct {
	status int
	body   []byte
	// delay holds the answer back, and ends early where the request's context ends.
	delay time.Duration
}

// stage is every host the module may call, as one transport. It holds the
// standard world until a test overrides a URL.
type stage struct {
	mu        sync.Mutex
	overrides map[string]response
	requests  []string
}

func newStage() *stage { return &stage{overrides: map[string]response{}} }

// answer replaces what the stage answers one URL with.
func (s *stage) answer(address string, replacement response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overrides[address] = replacement
}

// standardResponse is the standard world's answer for a URL, or 404 outside it.
func standardResponse(address string) response {
	for craft, feedURL := range crafts {
		if address == feedURL {
			return response{body: standardFeed(craft)}
		}
		for n := 1; n <= 6; n++ {
			title := fmt.Sprintf("%s%d", titlePrefix[craft], n)
			if address == photoURL(title) {
				return response{body: jpegOf(title)}
			}
		}
	}
	return response{status: http.StatusNotFound}
}

func (s *stage) responseFor(address string) response {
	s.mu.Lock()
	defer s.mu.Unlock()
	if override, ok := s.overrides[address]; ok {
		return override
	}
	return standardResponse(address)
}

func (s *stage) bodyOf(address string) []byte { return s.responseFor(address).body }

func (s *stage) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	s.mu.Lock()
	s.requests = append(s.requests, address)
	s.mu.Unlock()

	answered := s.responseFor(address)
	if answered.delay > 0 {
		timer := time.NewTimer(answered.delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	status := answered.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(answered.body))}, nil
}

func (s *stage) asked(address string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(s.requests), func(requested string) bool { return requested != address }))
}

func (s *stage) askedAnywhere() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// world is the route-test fixture: the staged hosts, the supplier the route
// runs over, and the route. It is always over the module's real Config.
type world struct {
	t        *testing.T
	stage    *stage
	supplier *upstream.Supplier
	route    CraftingRoute
}

// inWorld runs body in a synctest bubble over a fresh standard world.
func inWorld(t *testing.T, body func(t *testing.T, w *world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) { body(t, newWorld(t)) })
}

// newWorld builds the standard world. It must be called inside synctest.Test.
func newWorld(t *testing.T) *world {
	t.Helper()

	stage := newStage()
	supplier := upstream.NewSupplier(Config(), stage)
	// A read cut short leaves its supplier calls running, so the bubble is let
	// run until every call has met its own timeout.
	t.Cleanup(func() {
		time.Sleep(Config().Timeout)
		synctest.Wait()
	})
	return &world{t: t, stage: stage, supplier: supplier, route: routeOver(supplier)}
}

// post is one raw exchange with the route, the body written as the page would send it.
func (w *world) post(ctx context.Context, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/crafting", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	w.route.PostApiCrafting(recorder, request)
	return recorder
}

// reply is what one exchange measured.
type reply struct {
	status int
	slot   boundary.CraftingSlot
	body   string
}

// shown is the title of the project the reply carries where its photo is that title's own
// bytes, and otherwise the title with what is wrong with its photo; "" is no project.
func (r reply) shown() string {
	project := r.slot.Project
	if project == nil {
		return ""
	}
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(project.Photo, prefix) {
		return project.Title + " (photo missing)"
	}
	carried, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(project.Photo, prefix))
	if err != nil || len(carried) == 0 {
		return project.Title + " (photo missing)"
	}
	if !bytes.Equal(carried, jpegOf(project.Title)) {
		return project.Title + " (photo not " + project.Title + "'s)"
	}
	return project.Title
}

// body is the request as the page sends it. It fails the test on a request that does not marshal.
func (w *world) body(ask boundary.CraftingRequest) string {
	w.t.Helper()

	body, err := json.Marshal(ask)
	if err != nil {
		w.t.Fatalf("marshalling the request: %v", err)
	}
	return string(body)
}

// mustRead posts the request under a context that never ends and returns what came back. It fails
// the test on a 200 whose body does not decode as a slot.
func (w *world) mustRead(ask boundary.CraftingRequest) reply {
	w.t.Helper()

	recorder := w.post(context.Background(), w.body(ask))
	got := reply{status: recorder.Code, body: recorder.Body.String()}
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &got.slot); err != nil {
			w.t.Fatalf("a 200 whose body does not decode as a slot: %s: %v", recorder.Body, err)
		}
	}
	return got
}

// today is the day's order for the request's craft, as the route reads it: the staged feed and
// the same instant.
func (w *world) today(ask boundary.CraftingRequest) []project {
	w.t.Helper()

	candidates, err := parseFeed(w.stage.bodyOf(crafts[ask.Craft]))
	if err != nil {
		w.t.Fatalf("the staged feed does not parse: %v", err)
	}
	return todaysOrder(candidates, ask, time.Now())
}

// spendTokens takes n tokens of the route's own supplier, by n reads of distinct addresses the
// stage does not hold.
func (w *world) spendTokens(n int) {
	for i := range n {
		_, _ = upstream.Get(context.Background(), w.supplier, fmt.Sprintf("https://%s/spent-%d.jpg", imageHost, i),
			func(body []byte) ([]byte, error) { return body, nil })
	}
}

// TST094<!-- The backend admits a craft's count and window at their bounds and rejects them just past -->
func TestTST094_ARequestOutsideTheBoundsIsRejectedBeforeAnythingIsAskedUpstream(t *testing.T) {
	for _, row := range validateRows {
		t.Run(row.name, func(t *testing.T) {
			err := validate(row.request)

			if row.admitted && err != nil {
				t.Errorf("validate refused %+v with %v, want it admitted", row.request, err)
			}
			if !row.admitted && err == nil {
				t.Errorf("validate admitted %+v, want it refused", row.request)
			}
		})
	}

	t.Run("the route rejects a request outside the bounds before anything is asked", func(t *testing.T) {
		rows := []struct{ name, body string }{
			{"a count of zero", `{"craft":"knitting","slot":0,"perDay":0,"fromNewest":5}`},
			{"a craft the module does not carry", `{"craft":"crochet","slot":0,"perDay":1,"fromNewest":1}`},
			{"no slot", `{"craft":"knitting","perDay":1,"fromNewest":1}`},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				inWorld(t, func(t *testing.T, w *world) {
					recorder := w.post(context.Background(), row.body)

					if recorder.Code != http.StatusBadRequest {
						t.Errorf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
					}
					var fields map[string]any
					_ = json.Unmarshal(recorder.Body.Bytes(), &fields)
					if fields["cause"] != "invalid-parameters" {
						t.Errorf("cause = %v, want invalid-parameters", fields["cause"])
					}
					if asked := w.stage.askedAnywhere(); asked != 0 {
						t.Errorf("%d requests reached the stage, want nothing sent upstream", asked)
					}
				})
			})
		}
	})
}

// pageReadDeadline is the time the page gives one read, a literal named as the
// page's (SRS080<!-- The crafting module answers each read in the page's time, spread across the crafts, and later reads fill the rest -->).
const pageReadDeadline = 35 * time.Second

// TST104<!-- The route's filling time fits inside the page's read deadline with its reserve -->
func TestTST104_TheWalkEndsBeforeThePagesDeadline(t *testing.T) {
	if walkBudget >= pageReadDeadline {
		t.Errorf("the walk's budget = %s, want under the page's %s", walkBudget, pageReadDeadline)
	}
}

// TST107<!-- The feed hold and read cadence keep the choice within a day and five minutes of the source -->
func TestTST107_TheFeedHoldIsNoLongerThanADay(t *testing.T) {
	const day = 24 * time.Hour

	if hold := Config().SuccessTTL; hold > day {
		t.Errorf("the feed's success hold = %s, want no longer than %s", hold, day)
	}
}

// TST108<!-- An answering feed is asked once within its hold, with one request in flight -->
func TestTST108_TheFeedHoldIsNoShorterThanADay(t *testing.T) {
	if hold := Config().SuccessTTL; hold < 24*time.Hour {
		t.Errorf("the feed's success hold = %s, want at least 24h", hold)
	}
}

// TST109<!-- A failing feed is asked once within its five-minute failure window -->
func TestTST109_TheFailureWindowIsNoShorterThanFiveMinutes(t *testing.T) {
	if window := Config().NegativeTTL; window < 5*time.Minute {
		t.Errorf("the failure window = %s, want at least 5m", window)
	}
}

// knittingDay is the request most route cases read: three of the day's projects from the newest six.
var knittingDay = boundary.CraftingRequest{Craft: boundary.Knitting, PerDay: 3, FromNewest: 6}

// knittingOne is the request the budget, cache and rate-limit cases read: the day's first project from the newest six.
var knittingOne = boundary.CraftingRequest{Craft: boundary.Knitting, PerDay: 1, FromNewest: 6}

// TST102<!-- The crafting payload's shape, interleaving and failure entries from hand-written feeds -->
func TestTST102_ASlotCarriesAProjectAsTitleAndPhotoOrNothing(t *testing.T) {
	t.Run("a slot with a project", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			got := w.mustRead(knittingDay)

			if got.status != http.StatusOK {
				t.Fatalf("status = %d, want 200 (%s)", got.status, got.body)
			}
			var fields map[string]map[string]any
			if err := json.Unmarshal([]byte(got.body), &fields); err != nil {
				t.Fatalf("reading the body %s: %v", got.body, err)
			}
			if len(fields) != 1 || fields["project"] == nil {
				t.Errorf("the body's keys = %v, want exactly project", fields)
			}
			project := fields["project"]
			if len(project) != 2 || project["title"] == nil || project["photo"] == nil {
				t.Errorf("the project's keys = %v, want exactly title and photo", project)
			}
			if want := w.today(knittingDay)[0].title; got.shown() != want {
				t.Errorf("the slot shows %q, want %q", got.shown(), want)
			}
		})
	})

	t.Run("a slot with no project", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			w.stage.answer(crafts[boundary.Knitting], response{body: feed(feedItem{title: "k1"})})
			w.stage.answer(photoURL("k1"), response{status: http.StatusNotFound})

			got := w.mustRead(knittingDay)

			if got.status != http.StatusOK || got.body != "{}" {
				t.Errorf("the answer = %d %q, want 200 {}", got.status, got.body)
			}
		})
	})
}

// TST099<!-- A failed photo or a refused address is passed over, and a refusal by the rate limit ends that craft's filling without passing over -->
func TestTST099_SlotNIsTheNthCandidateWhosePhotoLoads(t *testing.T) {
	elsewhere := func(title string) string { return "https://elsewhere.example/" + title + ".jpg" }
	rows := []struct {
		name  string
		stage func(w *world, candidate project)
		asked int
	}{
		{"the address is off the image host", func(w *world, candidate project) {
			items := plainItems("k", 6)
			for i := range items {
				if items[i].title == candidate.title {
					items[i].photo = elsewhere(candidate.title)
				}
			}
			w.stage.answer(crafts[boundary.Knitting], response{body: feed(items...)})
		}, 0},
		{"the photo answers 404", func(w *world, candidate project) {
			w.stage.answer(candidate.photo, response{status: http.StatusNotFound})
		}, 1},
		{"the photo's wait runs past the supplier's timeout", func(w *world, candidate project) {
			w.stage.answer(candidate.photo, response{body: jpegOf(candidate.title), delay: Config().Timeout + time.Second})
		}, 1},
		{"the photo's bytes are a GIF", func(w *world, candidate project) {
			w.stage.answer(candidate.photo, response{body: []byte("GIF89a\x01\x00\x01\x00")})
		}, 1},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				ask := knittingDay
				row.stage(w, w.today(ask)[0])
				today := w.today(ask)

				first := w.mustRead(ask)
				ask.Slot = 1
				second := w.mustRead(ask)

				if first.shown() != today[1].title {
					t.Errorf("slot 0 shows %q, want %q, the second in the day's order", first.shown(), today[1].title)
				}
				if second.shown() != today[2].title {
					t.Errorf("slot 1 shows %q, want %q, the third in the day's order", second.shown(), today[2].title)
				}
				if asked := w.stage.asked(today[0].photo); asked != row.asked {
					t.Errorf("the defective photo %s was requested %d times, want %d", today[0].photo, asked, row.asked)
				}
			})
		})
	}

	t.Run("a slot past the last loadable candidate has no project", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := boundary.CraftingRequest{Craft: boundary.Knitting, Slot: 2, PerDay: 3, FromNewest: 3}
			w.stage.answer(w.today(ask)[0].photo, response{status: http.StatusNotFound})

			got := w.mustRead(ask)

			if got.status != http.StatusOK || got.body != "{}" {
				t.Errorf("the answer = %d %q, want 200 {}", got.status, got.body)
			}
		})
	})
}

// TST099<!-- A failed photo or a refused address is passed over, and a refusal by the rate limit ends that craft's filling without passing over -->
func TestTST099_TheRateLimitsRefusalAnswers429AndPassesNothingOver(t *testing.T) {
	ask := knittingOne

	t.Run("the refusal answers 429 and no later candidate is asked", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			w.spendTokens(Config().Burst - 1)

			got := w.mustRead(ask)

			if got.status != http.StatusTooManyRequests {
				t.Errorf("status = %d, want 429 (%s)", got.status, got.body)
			}
			for _, candidate := range w.today(ask) {
				if asked := w.stage.asked(candidate.photo); asked != 0 {
					t.Errorf("the photo %s was requested %d times, want none: the limiter refused the first", candidate.photo, asked)
				}
			}
		})
	})

	t.Run("the refused photo is shown once the limiter allows it", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			w.spendTokens(Config().Burst - 1)
			if refused := w.mustRead(ask); refused.status != http.StatusTooManyRequests {
				t.Fatalf("arrange: status = %d, want 429", refused.status)
			}
			time.Sleep(time.Minute)

			got := w.mustRead(ask)

			if want := w.today(ask)[0].title; got.shown() != want {
				t.Errorf("the slot shows %q, want %q, the first in the day's order", got.shown(), want)
			}
		})
	})
}

// TST103<!-- The read's filling stops on time and carries what filled across the crafts, and a failure is remembered no more than five minutes -->
func TestTST103_AFailedPhotoIsTakenByTheFirstReadAfterFiveMinutes(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		ask := knittingOne
		today := w.today(ask)
		w.stage.answer(today[0].photo, response{status: http.StatusNotFound})
		if got := w.mustRead(ask); got.shown() != today[1].title {
			t.Fatalf("arrange: slot 0 shows %q, want %q", got.shown(), today[1].title)
		}
		w.stage.answer(today[0].photo, response{body: jpegOf(today[0].title)})

		// The cache counts an entry expired at its expiry instant, so exactly five minutes is
		// five minutes or more.
		time.Sleep(5 * time.Minute)
		got := w.mustRead(ask)

		if got.shown() != today[0].title {
			t.Errorf("slot 0 shows %q, want %q, the photo that failed five minutes ago", got.shown(), today[0].title)
		}
	})
}

// TST104<!-- The route's filling time fits inside the page's read deadline with its reserve -->
func TestTST104_AWalkThatSpendsItsBudgetAnswersNoProjectAtTheBudget(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		ask := knittingOne
		today := w.today(ask)
		// A step under the supplier's timeout makes each photo a skip that costs a step. A step that
		// divides the budget would land an answer on the budget's instant, where two fake-clock
		// timers would race; candidate unreached is the first that could start only after it.
		const step = 7 * time.Second
		if walkBudget%step == 0 {
			t.Fatalf("arrange: the step %s divides the budget %s", step, walkBudget)
		}
		unreached := int(walkBudget/step) + 1
		if unreached >= len(today) {
			t.Fatalf("arrange: the budget %s needs %d candidates, the feed has %d", walkBudget, unreached+1, len(today))
		}
		for _, candidate := range today {
			w.stage.answer(candidate.photo, response{status: http.StatusNotFound, delay: step})
		}

		began := time.Now()
		got := w.mustRead(ask)
		elapsed := time.Since(began)
		synctest.Wait()

		if got.status != http.StatusOK || got.body != "{}" {
			t.Errorf("the answer = %d %q, want 200 {}", got.status, got.body)
		}
		if elapsed != walkBudget {
			t.Errorf("the walk took %s, want the budget %s", elapsed, walkBudget)
		}
		if asked := w.stage.asked(today[unreached].photo); asked != 0 {
			t.Errorf("candidate %d's photo was requested %d times, want none after the budget was spent", unreached, asked)
		}
	})
}

// TestACallerWhoLeavesEndsTheRequestAs503 is cited by no item: it is the route's half of the
// distinction between a spent budget, which answers no project, and a departed caller, which
// answers 503.
func TestACallerWhoLeavesEndsTheRequestAs503(t *testing.T) {
	rows := []struct {
		name  string
		stall func(w *world, order []project)
	}{
		{"the feed read is held", func(w *world, order []project) {
			w.stage.answer(crafts[boundary.Knitting], response{body: standardFeed(boundary.Knitting), delay: 10 * time.Second})
		}},
		{"the first photo read is held", func(w *world, order []project) {
			w.stage.answer(order[0].photo, response{body: jpegOf(order[0].title), delay: 10 * time.Second})
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				ask := knittingOne
				row.stall(w, w.today(ask))
				ctx, leave := context.WithCancel(context.Background())
				answered := make(chan *httptest.ResponseRecorder, 1)
				go func() { answered <- w.post(ctx, w.body(ask)) }()
				synctest.Wait()

				leave()
				recorder := <-answered

				if recorder.Code != http.StatusServiceUnavailable {
					t.Errorf("status = %d, want 503 (%s)", recorder.Code, recorder.Body)
				}
				if strings.Contains(recorder.Body.String(), "project") {
					t.Errorf("the failure carries a project: %s", recorder.Body)
				}
			})
		})
	}
}

// TST105<!-- One craft's feed failing by parse leaves the other crafts unchanged -->
func TestTST105_AFeedThatFailsToParseCostsOnlyItsCraft(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.stage.answer(crafts[boundary.Sewing], response{body: []byte("this is not a feed")})
		ask := func(craft boundary.CraftingCraft) boundary.CraftingRequest {
			return boundary.CraftingRequest{Craft: craft, PerDay: 1, FromNewest: 2}
		}

		sewing := w.mustRead(ask(boundary.Sewing))
		knitting := w.mustRead(ask(boundary.Knitting))
		quilting := w.mustRead(ask(boundary.Quilting))

		if sewing.status != http.StatusOK || sewing.body != "{}" {
			t.Errorf("sewing answered %d %q, want 200 {}", sewing.status, sewing.body)
		}
		if want := w.today(ask(boundary.Knitting))[0].title; knitting.shown() != want {
			t.Errorf("knitting shows %q, want %q", knitting.shown(), want)
		}
		if want := w.today(ask(boundary.Quilting))[0].title; quilting.shown() != want {
			t.Errorf("quilting shows %q, want %q", quilting.shown(), want)
		}
	})
}

// TST110<!-- A photo is fetched only to fill a craft's day, within its holds, and unread when declared oversize -->
func TestTST110_ASlotReadFetchesNothingPastItsSlotAndNothingItHolds(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		ask := boundary.CraftingRequest{Craft: boundary.Knitting, Slot: 1, PerDay: 4, FromNewest: 6}
		today := w.today(ask)
		w.stage.answer(today[0].photo, response{status: http.StatusNotFound})
		if got := w.mustRead(ask); got.shown() != today[2].title {
			t.Fatalf("arrange: slot 1 shows %q, want %q", got.shown(), today[2].title)
		}

		ask.Slot = 2
		got := w.mustRead(ask)

		if got.shown() != today[3].title {
			t.Errorf("slot 2 shows %q, want %q", got.shown(), today[3].title)
		}
		want := []int{1, 1, 1, 1, 0, 0}
		for i, wantAsked := range want {
			if asked := w.stage.asked(today[i].photo); asked != wantAsked {
				t.Errorf("candidate %d's photo was requested %d times, want %d", i, asked, wantAsked)
			}
		}
	})
}
