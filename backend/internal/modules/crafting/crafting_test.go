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
	"path"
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

// noPhoto marks a feed item written without an enclosure.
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

// boundsRow is one craft's count and window, and whether SRS074<!-- The crafting module admits per craft a daily count of 1 to 16 and a recent window of 1 to 50 no smaller than the count --> admits it.
type boundsRow struct {
	name     string
	feed     boundary.CraftingFeed
	admitted bool
}

// boundsRows is SRS074<!-- The crafting module admits per craft a daily count of 1 to 16 and a recent window of 1 to 50 no smaller than the count -->'s literals as request rows: a count of 1 to 16, a window
// of 1 to 50, and a window no smaller than the count.
var boundsRows = []boundsRow{
	{"the smallest count", boundary.CraftingFeed{PerDay: 1, FromNewest: 3}, true},
	{"the largest count", boundary.CraftingFeed{PerDay: 16, FromNewest: 20}, true},
	{"the smallest window", boundary.CraftingFeed{PerDay: 1, FromNewest: 1}, true},
	{"the largest window", boundary.CraftingFeed{PerDay: 4, FromNewest: 50}, true},
	{"a window equal to the count", boundary.CraftingFeed{PerDay: 7, FromNewest: 7}, true},
	{"a count of zero", boundary.CraftingFeed{PerDay: 0, FromNewest: 5}, false},
	{"a count past the largest", boundary.CraftingFeed{PerDay: 17, FromNewest: 30}, false},
	{"a negative count", boundary.CraftingFeed{PerDay: -1, FromNewest: 5}, false},
	{"a window past the largest", boundary.CraftingFeed{PerDay: 4, FromNewest: 51}, false},
	{"a negative window", boundary.CraftingFeed{PerDay: 1, FromNewest: -1}, false},
	{"a window under the count", boundary.CraftingFeed{PerDay: 5, FromNewest: 4}, false},
}

// titlesOf is the titles of projects, in order.
func titlesOf(projects []project) []string {
	titles := make([]string, len(projects))
	for i, p := range projects {
		titles[i] = p.title
	}
	return titles
}

// labelOf is what an entry shows: its title where it carries a project, its
// message where it is a craft's failure.
func labelOf(entry boundary.CraftingEntry) string {
	switch {
	case entry.Available && entry.Title != nil:
		return *entry.Title
	case !entry.Available && entry.Message != nil:
		return *entry.Message
	}
	return fmt.Sprintf("an entry carrying neither title nor message: %+v", entry)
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

// FuzzValidate drives validate with a count and a window for knitting beside
// valid crafts (`check-fuzz`, docs/CI.md § Backend fuzz), seeded from
// boundsRows, and asserts it returns without panicking or hanging.
func FuzzValidate(f *testing.F) {
	for _, row := range boundsRows {
		f.Add(row.feed.PerDay, row.feed.FromNewest)
	}

	f.Fuzz(func(t *testing.T, perDay, fromNewest int) {
		fuzztest.RunWithin(t, "FuzzValidate", func() error {
			valid := boundary.CraftingFeed{PerDay: 1, FromNewest: 1}
			_ = validate(boundary.CraftingRequest{
				Knitting: boundary.CraftingFeed{PerDay: perDay, FromNewest: fromNewest},
				Sewing:   valid,
				Quilting: valid,
			})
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
				order := todaysOrder(candidates, boundary.CraftingFeed{PerDay: row.PerDay, FromNewest: row.FromNewest}, at)

				if len(order) < row.PerDay {
					t.Fatalf("on %s the order has %d projects, want at least the count %d", at.Format(time.DateOnly), len(order), row.PerDay)
				}
				chosen := titlesOf(order[:row.PerDay])
				slices.Sort(chosen)
				want := slices.Sorted(slices.Values(row.Titles))
				if !slices.Equal(chosen, want) {
					t.Errorf("on %s the day's choice = %v, want %v", at.Format(time.DateOnly), chosen, want)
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
	asked := boundary.CraftingFeed{PerDay: perDay, FromNewest: fromNewest}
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
					order := todaysOrder(short, boundary.CraftingFeed{PerDay: row.perDay, FromNewest: window}, time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC))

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

// payloadJSON is what a payload marshals to, read back as untyped values so
// the keys it carries are the ones judged.
func payloadJSON(t *testing.T, payload boundary.CraftingPayload) []map[string]any {
	t.Helper()

	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshalling the payload: %v", err)
	}
	var decoded struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("reading back %s: %v", raw, err)
	}
	return decoded.Entries
}

// projectsOf is the project entries of the titles, each with its own photo.
func projectsOf(t *testing.T, titles ...string) []boundary.CraftingEntry {
	t.Helper()

	entries := make([]boundary.CraftingEntry, len(titles))
	for i, title := range titles {
		uri, err := photoURI(jpegOf(title))
		if err != nil {
			t.Fatalf("photoURI refused a JPEG: %v", err)
		}
		entries[i] = projectEntry(project{title: title}, uri)
	}
	return entries
}

// TST102<!-- The crafting payload's shape, interleaving and failure entries from hand-written feeds -->
func TestTST102_ThePayloadCarriesTheSpecifiedShapeAndInterleavesTheCrafts(t *testing.T) {
	t.Run("shape", func(t *testing.T) {
		knitted := projectsOf(t, "k1")
		uri := *knitted[0].Photo

		entries := payloadJSON(t, payloadOf([3][]boundary.CraftingEntry{
			knitted,
			nil,
			projectsOf(t, "q1"),
		}))

		wantProject := map[string]any{"available": true, "title": "k1", "photo": uri}
		wantFailure := map[string]any{"available": false, "message": failureOf[sewing]}
		if len(entries) != 3 {
			t.Fatalf("the payload has %d entries, want 3: %v", len(entries), entries)
		}
		if !reflect.DeepEqual(entries[0], wantProject) {
			t.Errorf("the project entry = %v, want %v", entries[0], wantProject)
		}
		if !reflect.DeepEqual(entries[1], wantFailure) {
			t.Errorf("the failure entry = %v, want %v", entries[1], wantFailure)
		}
		if photo, _ := entries[2]["photo"].(string); !strings.HasPrefix(photo, "data:image/jpeg;base64,") {
			t.Errorf("the quilting entry's photo = %.40q, want a data:image/jpeg;base64, URI", photo)
		}
	})

	t.Run("interleave", func(t *testing.T) {
		carried := [3][]boundary.CraftingEntry{
			projectsOf(t, "k1", "k2", "k3"),
			nil,
			projectsOf(t, "q1", "q2"),
		}

		payload := payloadOf(carried)

		var got []string
		for _, entry := range payload.Entries {
			got = append(got, labelOf(entry))
		}
		want := []string{"k1", failureOf[sewing], "q1", "k2", "q2", "k3"}
		if !slices.Equal(got, want) {
			t.Errorf("the payload's turns = %q, want %q", got, want)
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

// The crafts, as indexes into the arrays the module keeps in interleave order.
const (
	knitting = iota
	sewing
	quilting
)

// failureOf is the message a craft carries when its feed leaves it no project.
var failureOf = [3]string{"Knitting feed unavailable", "Sewing feed unavailable", "Quilting feed unavailable"}

// titlePrefix is the letter each craft's standard titles start with.
var titlePrefix = [3]string{"k", "s", "q"}

// standardFeed is a craft's feed in the standard world: six plain posts, newest first.
func standardFeed(craft int) []byte { return feed(plainItems(titlePrefix[craft], 6)...) }

// photoURL is where the standard world serves a title's photo.
func photoURL(title string) string { return "https://" + imageHost + "/" + title + ".jpg" }

// askingEvery asks every craft for the same count and window.
func askingEvery(perDay, fromNewest int) boundary.CraftingRequest {
	feed := boundary.CraftingFeed{PerDay: perDay, FromNewest: fromNewest}
	return boundary.CraftingRequest{Knitting: feed, Sewing: feed, Quilting: feed}
}

// standardAsk asks every craft for one project from a window of one.
var standardAsk = askingEvery(1, 1)

// setFeed replaces one craft's count and window in a request.
func setFeed(ask *boundary.CraftingRequest, craft int, replacement boundary.CraftingFeed) {
	switch craft {
	case knitting:
		ask.Knitting = replacement
	case sewing:
		ask.Sewing = replacement
	case quilting:
		ask.Quilting = replacement
	}
}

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
	for craft := range crafts {
		if address == crafts[craft].feedURL {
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

// post is one raw exchange with the route.
func (w *world) post(ctx context.Context, ask boundary.CraftingRequest) *httptest.ResponseRecorder {
	body, err := json.Marshal(ask)
	if err != nil {
		w.t.Fatalf("marshalling the request: %v", err)
	}
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/crafting", bytes.NewReader(body))
	recorder := httptest.NewRecorder()
	w.route.PostApiCrafting(recorder, request)
	return recorder
}

// mustRead posts under a context that never ends and returns each entry in
// order: a failure as its message, a project as its bare title where its photo
// is its own, and otherwise the title with what is wrong with its photo.
func (w *world) mustRead(ask boundary.CraftingRequest) []string {
	w.t.Helper()

	recorder := w.post(context.Background(), ask)
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("the read answered %d, want 200: %s", recorder.Code, recorder.Body)
	}
	var payload boundary.CraftingPayload
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		w.t.Fatalf("reading the reply %s: %v", recorder.Body, err)
	}
	labels := make([]string, len(payload.Entries))
	for i, entry := range payload.Entries {
		labels[i] = w.labelOf(entry)
	}
	return labels
}

func (w *world) labelOf(entry boundary.CraftingEntry) string {
	if !entry.Available || entry.Title == nil {
		return labelOf(entry)
	}
	title := *entry.Title
	const prefix = "data:image/jpeg;base64,"
	if entry.Photo == nil || !strings.HasPrefix(*entry.Photo, prefix) {
		return title + " (photo missing)"
	}
	carried, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(*entry.Photo, prefix))
	if err != nil || len(carried) == 0 {
		return title + " (photo missing)"
	}
	if !bytes.Equal(carried, jpegOf(title)) {
		return title + " (photo not " + title + "'s)"
	}
	return title
}

// today is the day's order for a craft, as the route reads it: the same feed
// body, the same instant and the same zone.
func (w *world) today(craft int, ask boundary.CraftingRequest) []project {
	w.t.Helper()

	candidates, err := parseFeed(w.stage.bodyOf(crafts[craft].feedURL))
	if err != nil {
		w.t.Fatalf("the staged feed does not parse: %v", err)
	}
	return todaysOrder(candidates, feedsAsked(ask)[craft], time.Now().In(time.Local))
}

// warm gets each URL through the route's own supplier, so its answer is held.
func (w *world) warm(addresses ...string) {
	for _, address := range addresses {
		_, _ = upstream.Get(context.Background(), w.supplier, address, func(body []byte) ([]byte, error) { return body, nil })
	}
}

// storedOn is the day a photo was stored, relative to the walk's start.
type storedOn int

const (
	never storedOn = iota
	heldToday
	heldYesterday
)

// photoStub is how the stub answers for one photo, keyed by its title.
type photoStub struct {
	stored  storedOn
	failure upstream.Outcome // zero: get answers
	wait    time.Duration    // get's time to answer; it ends early with its context
	onGet   func()           // runs as get is called (the caller-left case cancels its context here)
}

// stubSource stands in for the supplier behind walk's seam, and records what walk asked of it.
type stubSource struct {
	mu      sync.Mutex // walk calls get from each craft's goroutine
	start   time.Time  // the walk's start; get's start times are measured from it
	photos  map[string]photoStub
	wait    time.Duration   // get's time to answer a photo with no stub of its own
	fetched []string        // titles get was called for, in order
	starts  []time.Duration // when each get started, since start
}

// newStub starts a walk now, in the stored zone. It must be called inside synctest.Test.
func newStub(photos map[string]photoStub) *stubSource {
	return &stubSource{start: time.Now().In(storedZone), photos: photos}
}

func titleOf(photo string) string { return strings.TrimSuffix(path.Base(photo), ".jpg") }

// storedSince is HeldSince's contract over the stub: a hit only for a photo stored
// at or after since, as a failure where it was stored as one.
func (s *stubSource) storedSince(photo string, since time.Time) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	title := titleOf(photo)
	stub := s.photos[title]
	storedAt := dayStart(s.start)
	if stub.stored == heldYesterday {
		storedAt = storedAt.Add(-time.Hour)
	}
	if stub.stored == never || storedAt.Before(since) {
		return "", false, nil
	}
	if stub.failure != 0 {
		return "", true, &upstream.Error{Outcome: stub.failure}
	}
	return "data:" + title, true, nil
}

// get is Get's contract over the stub: ShuttingDown once its context ends, else the
// photo's failure, else its data URI.
func (s *stubSource) get(ctx context.Context, photo string) (string, error) {
	title := titleOf(photo)
	s.mu.Lock()
	stub, stubbed := s.photos[title]
	if !stubbed {
		stub.wait = s.wait
	}
	s.fetched = append(s.fetched, title)
	s.starts = append(s.starts, time.Since(s.start))
	s.mu.Unlock()

	if stub.onGet != nil {
		stub.onGet()
	}
	if stub.wait > 0 {
		timer := time.NewTimer(stub.wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	if ctx.Err() != nil {
		return "", &upstream.Error{Outcome: upstream.ShuttingDown}
	}
	if stub.failure != 0 {
		return "", &upstream.Error{Outcome: stub.failure}
	}
	return "data:" + title, nil
}

// walk runs the real walk over the stub from s.start and returns its entries.
func (s *stubSource) walk(ctx context.Context, orders [3][]project, asked [3]boundary.CraftingFeed) ([3][]boundary.CraftingEntry, error) {
	return walk(ctx, s.start, s.storedSince, s.get, orders, asked)
}

// fetchedByCraft is the fetched titles of each craft, in the order that craft fetched them.
func (s *stubSource) fetchedByCraft() [3][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out [3][]string
	for _, title := range s.fetched {
		craft := slices.Index(titlePrefix[:], title[:1])
		out[craft] = append(out[craft], title)
	}
	return out
}

// mustWalk walks every craft for perDay of the newest window and returns the carried titles.
func (s *stubSource) mustWalk(t *testing.T, orders [3][]project, perDay, window int) [3][]string {
	t.Helper()
	carried, err := s.walk(context.Background(), orders, feedsAsked(askingEvery(perDay, window)))
	if err != nil {
		t.Fatalf("walk returned %v", err)
	}
	return carriedTitles(carried)
}

func carriedTitles(entries [3][]boundary.CraftingEntry) [3][]string {
	var out [3][]string
	for i := range entries {
		out[i] = make([]string, len(entries[i]))
		for j, entry := range entries[i] {
			out[i][j] = labelOf(entry)
		}
	}
	return out
}

// orderOf is prefix1 … prefixN on the image host.
func orderOf(prefix string, n int) []project {
	order := make([]project, n)
	for i := range order {
		title := fmt.Sprintf("%s%d", prefix, i+1)
		order[i] = project{title: title, photo: photoURL(title)}
	}
	return order
}

// TST094<!-- The backend admits a craft's count and window at their bounds and rejects them just past -->
func TestTST094_ARequestOutsideTheBoundsIsRejectedBeforeAnythingIsAskedUpstream(t *testing.T) {
	for i, row := range boundsRows {
		t.Run(row.name, func(t *testing.T) {
			ask := standardAsk
			setFeed(&ask, i%len(crafts), row.feed)

			err := validate(ask)

			if row.admitted && err != nil {
				t.Errorf("validate refused %+v with %v, want it admitted", row.feed, err)
			}
			if !row.admitted && err == nil {
				t.Errorf("validate admitted %+v, want it refused", row.feed)
			}
		})
	}

	t.Run("the route rejects a request outside the bounds before anything is asked", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := standardAsk
			setFeed(&ask, knitting, boundary.CraftingFeed{PerDay: 0, FromNewest: 5})

			recorder := w.post(context.Background(), ask)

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

// pageReadDeadline is the time the page gives one read, a literal named as the
// page's (SRS080<!-- The crafting module answers each read in the page's time, spread across the crafts, and later reads fill the rest -->).
const pageReadDeadline = 35 * time.Second

// TST104<!-- The route's filling time fits inside the page's read deadline with its reserve -->
func TestTST104_TheFillingTimeFitsBetweenTheSourceWaitAndThePagesDeadline(t *testing.T) {
	const (
		sourceWait = 15 * time.Second
		reserve    = 15 * time.Second
	)

	if got := Config().Timeout; got != sourceWait {
		t.Errorf("the route's wait for its source = %s, want the %s the item states", got, sourceWait)
	}
	if fillBudget < Config().Timeout {
		t.Errorf("the filling time = %s, want no shorter than the %s the route waits for its source", fillBudget, Config().Timeout)
	}
	if fillBudget+reserve > pageReadDeadline {
		t.Errorf("the filling time %s plus a %s reserve = %s, want no longer than the page's %s",
			fillBudget, reserve, fillBudget+reserve, pageReadDeadline)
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

// TestDayStartIsTheMidnightOpeningTheInstantsOwnDay pins dayStart to the zone the instant is in.
func TestDayStartIsTheMidnightOpeningTheInstantsOwnDay(t *testing.T) {
	rows := []struct {
		name string
		at   time.Time
		want time.Time
	}{
		{"the midnight itself", time.Date(2026, 12, 12, 0, 0, 0, 0, storedZone), time.Date(2026, 12, 12, 0, 0, 0, 0, storedZone)},
		{"the last instant of the day, which is the next day in UTC", time.Date(2026, 12, 11, 23, 59, 59, 999999999, storedZone), time.Date(2026, 12, 11, 0, 0, 0, 0, storedZone)},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got := dayStart(row.at)

			if !got.Equal(row.want) {
				t.Errorf("dayStart(%s) = %s, want %s", row.at, got, row.want)
			}
		})
	}
}

// TST146<!-- Photos stored that day are taken first in the day's order, a substitute keeps its place, and a new day starts afresh -->
func TestTST146_PhotosStoredTodayAreTakenFirstInTheDaysOrderAndANewDayStartsAfresh(t *testing.T) {
	rows := []struct {
		name   string
		perDay int
		window int
		photos map[string]photoStub
		want   []string
	}{
		{"stored today is taken first, in day order, up to the count", 2, 4,
			map[string]photoStub{"k2": {stored: heldToday}, "k3": {stored: heldToday}, "k4": {stored: heldToday}}, []string{"k2", "k3"}},
		{"a substitute stored today keeps its place ahead of the project it replaced, at a read where its photo would answer", 1, 2,
			map[string]photoStub{"k2": {stored: heldToday}}, []string{"k2"}},
		{"a failure stored today takes no slot", 1, 3,
			map[string]photoStub{"k2": {stored: heldToday, failure: upstream.UpstreamStatus}, "k3": {stored: heldToday}}, []string{"k3"}},
		{"a craft's entries are in day order whichever pass took them", 2, 3,
			map[string]photoStub{"k3": {stored: heldToday}}, []string{"k1", "k3"}},
		{"a new day starts afresh: a photo stored yesterday is not taken first", 1, 2,
			map[string]photoStub{"k2": {stored: heldYesterday}}, []string{"k1"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := newStub(row.photos).mustWalk(t, [3][]project{orderOf("k", row.window)}, row.perDay, row.window)[knitting]

				if !slices.Equal(got, row.want) {
					t.Errorf("knitting carried %q, want %q", got, row.want)
				}
			})
		})
	}
}

// TST099<!-- A failed photo or a refused address is passed over, and a refusal by the rate limit ends that craft's filling without passing over -->
func TestTST099_AFailedPhotoOrARefusedAddressIsPassedOverAndTheRateLimitsRefusalEndsFilling(t *testing.T) {
	const elsewhere = "https://elsewhere.example/k1.jpg"
	offHost := []project{{title: "k1", photo: elsewhere}, orderOf("k", 2)[1]}

	rows := []struct {
		name        string
		orders      [3][]project
		photos      map[string]photoStub
		want        [3][]string
		wantFetched [3][]string
	}{
		{"a failed fetch is passed over for the next candidate",
			[3][]project{orderOf("k", 2)}, map[string]photoStub{"k1": {failure: upstream.UpstreamStatus}},
			[3][]string{{"k2"}, {}, {}}, [3][]string{{"k1", "k2"}}},
		{"an address the module refuses is passed over unfetched",
			[3][]project{offHost}, nil,
			[3][]string{{"k2"}, {}, {}}, [3][]string{{"k2"}}},
		{"an address the module refuses is not taken even where it was stored today",
			[3][]project{offHost}, map[string]photoStub{"k1": {stored: heldToday}},
			[3][]string{{"k2"}, {}, {}}, [3][]string{{"k2"}}},
		{"a fetch whose own wait ran out is passed over",
			[3][]project{orderOf("k", 2)}, map[string]photoStub{"k1": {failure: upstream.Timeout}},
			[3][]string{{"k2"}, {}, {}}, [3][]string{{"k1", "k2"}}},
		{"the backend's own rate refusal ends that craft's filling",
			[3][]project{orderOf("k", 2), orderOf("s", 1)}, map[string]photoStub{"k1": {failure: upstream.RateLimited}},
			[3][]string{{}, {"s1"}, {}}, [3][]string{{"k1"}, {"s1"}}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newStub(row.photos)

				got := s.mustWalk(t, row.orders, 1, 2)

				if !reflect.DeepEqual(got, row.want) {
					t.Errorf("carried %q, want %q", got, row.want)
				}
				if fetched := s.fetchedByCraft(); !reflect.DeepEqual(fetched, row.wantFetched) {
					t.Errorf("fetched %q, want %q", fetched, row.wantFetched)
				}
			})
		})
	}
}

// TST103<!-- The read's filling stops on time and carries what filled across the crafts, and a failure is remembered no more than five minutes -->
func TestTST103_FillingStopsAtTheBudgetAcrossTheCraftsAndAFailureIsRememberedNoLongerThanFiveMinutes(t *testing.T) {
	t.Run("filling stops at the budget, and one craft's hanging photo leaves the others filling", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := newStub(map[string]photoStub{"k1": {wait: 30 * time.Second}})
			s.wait = 8 * time.Second
			orders := [3][]project{orderOf("k", 3), orderOf("s", 3), orderOf("q", 3)}

			got := s.mustWalk(t, orders, 3, 3)

			if want := [3][]string{{}, {"s1", "s2"}, {"q1", "q2"}}; !reflect.DeepEqual(got, want) {
				t.Errorf("carried %q, want %q: the hanging craft costs the others nothing", got, want)
			}
			if fetched := s.fetchedByCraft()[knitting]; !slices.Equal(fetched, []string{"k1"}) {
				t.Errorf("knitting fetched %q, want only its hanging photo", fetched)
			}
			for _, began := range s.starts {
				if began >= fillBudget {
					t.Errorf("a fetch started at %s, want before the %s filling time", began, fillBudget)
				}
			}
			if elapsed := time.Since(s.start); elapsed != fillBudget {
				t.Errorf("the walk returned after %s, want at the filling time %s", elapsed, fillBudget)
			}
		})
	})

	t.Run("the failure memory is no longer than five minutes", func(t *testing.T) {
		if window := Config().NegativeTTL; window > 5*time.Minute {
			t.Errorf("the failure window = %s, want no longer than 5m", window)
		}
	})
}

// TST110<!-- A photo is fetched only to fill a craft's day, within its holds, and unread when declared oversize -->
func TestTST110_AFullCraftFetchesNothingAndFetchingStopsOnceItIsFull(t *testing.T) {
	rows := []struct {
		name        string
		perDay      int
		window      int
		photos      map[string]photoStub
		wantFetched []string
	}{
		{"a craft whose day is full fetches nothing", 1, 2, map[string]photoStub{"k1": {stored: heldToday}}, nil},
		{"fetching stops once the day is full", 1, 3, map[string]photoStub{"k1": {failure: upstream.UpstreamStatus}}, []string{"k1", "k2"}},
		{"a photo stored today is not fetched again while its craft's day fills", 2, 2, map[string]photoStub{"k1": {stored: heldToday}}, []string{"k2"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newStub(row.photos)

				s.mustWalk(t, [3][]project{orderOf("k", row.window)}, row.perDay, row.window)

				if !slices.Equal(s.fetched, row.wantFetched) {
					t.Errorf("fetched %q, want %q", s.fetched, row.wantFetched)
				}
			})
		})
	}
}

// TST116<!-- A craft left with no chosen project whose photo is held is carried as that feed's failure -->
func TestTST116_ACraftLeftWithNoPhotoIsCarriedAsItsFeedsFailure(t *testing.T) {
	rows := []struct {
		name   string
		order  []project
		photos map[string]photoStub
		want   []string
	}{
		{"every candidate failed", orderOf("k", 2),
			map[string]photoStub{"k1": {failure: upstream.UpstreamStatus}, "k2": {failure: upstream.UpstreamStatus}},
			[]string{failureOf[knitting], "s1", "q1"}},
		{"its filling ended by a refusal of the rate limit", orderOf("k", 1),
			map[string]photoStub{"k1": {stored: heldToday}, "s1": {failure: upstream.RateLimited}},
			[]string{"k1", failureOf[sewing], "q1"}},
		{"its feed read empty", nil, nil, []string{failureOf[knitting], "s1", "q1"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				orders := [3][]project{row.order, orderOf("s", 1), orderOf("q", 1)}

				carried, err := newStub(row.photos).walk(context.Background(), orders, feedsAsked(askingEvery(1, 2)))
				if err != nil {
					t.Fatalf("walk returned %v", err)
				}

				var got []string
				for _, entry := range payloadOf(carried).Entries {
					got = append(got, labelOf(entry))
				}
				if !slices.Equal(got, row.want) {
					t.Errorf("the payload = %q, want %q", got, row.want)
				}
			})
		})
	}
}

// TestAWalkWhoseCallerLeftFailsTheRead is cited by no item: it pins the walk's own seam
// contract, that a caller leaving ends the read as the caller's own ending.
func TestAWalkWhoseCallerLeftFailsTheRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, leave := context.WithCancel(context.Background())
		s := newStub(map[string]photoStub{"k1": {onGet: leave}})

		_, err := s.walk(ctx, [3][]project{orderOf("k", 2)}, feedsAsked(askingEvery(1, 2)))

		if !endedCaller(err) {
			t.Errorf("walk returned %v, want the caller's own ending", err)
		}
	})
}

// TST105<!-- One craft's feed failing by parse leaves the other crafts unchanged -->
func TestTST105_AFeedThatFailsToParseCostsOnlyItsCraft(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		ask := askingEvery(1, 2)
		w.stage.answer(crafts[sewing].feedURL, response{body: []byte("this is not a feed")})

		got := w.mustRead(ask)

		want := []string{w.today(knitting, ask)[0].title, failureOf[sewing], w.today(quilting, ask)[0].title}
		if !slices.Equal(got, want) {
			t.Errorf("the read = %q, want %q", got, want)
		}
	})
}

// TestTheRouteReachesTheSupplierThroughItsSeam is wiring, cited by no item: the
// route binds the walk's photo reads to HeldSince and Get on one supplier with
// photoURI, and a caller leaving during the feed read fails the request.
func TestTheRouteReachesTheSupplierThroughItsSeam(t *testing.T) {
	t.Run("a photo stored today is carried unfetched, and an empty slot is filled from the image host", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := askingEvery(1, 2)
			knittingOrder := w.today(knitting, ask)
			w.warm(knittingOrder[1].photo)

			got := w.mustRead(ask)

			want := []string{knittingOrder[1].title, w.today(sewing, ask)[0].title, w.today(quilting, ask)[0].title}
			if !slices.Equal(got, want) {
				t.Errorf("the read = %q, want %q", got, want)
			}
			if asked := w.stage.asked(knittingOrder[0].photo); asked != 0 {
				t.Errorf("knitting's first candidate was requested %d times, want none: its slot was filled from what was stored", asked)
			}
		})
	})

	t.Run("a caller who leaves while a feed is read fails the request", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			w.stage.answer(crafts[knitting].feedURL, response{body: standardFeed(knitting), delay: 10 * time.Second})
			ctx, leave := context.WithCancel(context.Background())
			answered := make(chan *httptest.ResponseRecorder, 1)
			go func() { answered <- w.post(ctx, standardAsk) }()
			synctest.Wait()

			leave()
			recorder := <-answered

			if recorder.Code != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want 503 (%s)", recorder.Code, recorder.Body)
			}
			var fields map[string]any
			_ = json.Unmarshal(recorder.Body.Bytes(), &fields)
			if _, carried := fields["entries"]; carried {
				t.Errorf("the failure carries a payload: %s", recorder.Body)
			}
		})
	})
}
