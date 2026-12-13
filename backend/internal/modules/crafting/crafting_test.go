package crafting

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// oversizeJPEG is a response one byte over the size ceiling that begins as a JPEG.
func oversizeJPEG() response {
	body := make([]byte, Config().MaxBytes+1)
	copy(body, []byte{0xFF, 0xD8, 0xFF})
	return response{body: body}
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
		fuzztest.RunWithin(t, fuzztest.HangBudget, "FuzzValidate", func() error {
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

	type titled struct {
		name       string
		title      string
		categories []string
	}
	dropped := []titled{
		{"ebook, singular", "Free Knitting ebook", nil},
		{"ebooks, plural", "Two ebooks Of Mittens", nil},
		{"e-book, hyphenated", "Sewing e-book", nil},
		{"e-books, hyphenated plural", "Quilt e-books", nil},
		{"lookbook", "Spring lookbook", nil},
		{"lookbooks", "Autumn lookbooks", nil},
		{"upper case", "Free Knitting EBOOK", nil},
		{"under a project category", "Sewing ebook", []string{"Free Patterns"}},
		{"in brackets", "Quilt Patterns (eBook)", nil},
		{"before an apostrophe", "The eBook's Best Hats", nil},
		{"a hyphen before the word", "Knit -eBook Collection", nil},
		{"a hyphen after the word", "Quilt eBook- Patterns", nil},
		{"an unspaced en dash", "Lookbook\u2013Autumn", nil},
	}
	for _, row := range dropped {
		t.Run("dropped: "+row.name, func(t *testing.T) {
			got := titlesOf(parsed(t, feedItem{title: row.title, categories: row.categories}))
			if len(got) != 0 {
				t.Errorf("the title %q (%s) is carried, want it dropped", row.title, row.name)
			}
		})
	}

	kept := []titled{
		{"a word inside a word", "Notebook Cover Pattern", nil},
		{"a listed word as a suffix", "Scrapbooking Tote", nil},
		{"a listed word's part", "Book Reader Pillow", nil},
		{"a plural of a part", "Books And Tea Block", nil},
		{"a hyphen joins the word", "Lookbook-Inspired Throw Pillow", nil},
		{"a digit joins the word", "ebook2 Mitten Pack", nil},
	}
	for _, row := range kept {
		t.Run("kept: "+row.name, func(t *testing.T) {
			got := titlesOf(parsed(t, feedItem{title: row.title, categories: row.categories}))
			if len(got) != 1 || got[0] != row.title {
				t.Errorf("the title %q (%s) = %q, want it kept", row.title, row.name, got)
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

	t.Run("a body declared as another type is judged on its bytes", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			w.stage.answer(photoURL("k1"), response{body: pngOf("k1"), contentType: "image/jpeg"})

			recorder := w.post(context.Background(), standardAsk)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (%s)", recorder.Code, recorder.Body)
			}
			var payload boundary.CraftingPayload
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatalf("reading the reply %s: %v", recorder.Body, err)
			}
			if len(payload.Entries) == 0 || payload.Entries[0].Photo == nil {
				t.Fatalf("the first entry carries no photo: %s", recorder.Body)
			}
			want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngOf("k1"))
			if got := *payload.Entries[0].Photo; got != want {
				t.Errorf("the first entry's photo = %.60q, want %.60q", got, want)
			}
		})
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
		uri, err := photoURI(jpegOf("k1"))
		if err != nil {
			t.Fatalf("photoURI refused a JPEG: %v", err)
		}

		entries := payloadJSON(t, payloadOf([3][]boundary.CraftingEntry{
			projectsOf(t, "k1"),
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
		fuzztest.RunWithin(t, fuzztest.HangBudget, "FuzzParseFeed", func() error {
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

// response is what the stage answers one URL with. The zero status is 200.
type response struct {
	status   int
	body     []byte
	location string
	// contentType is the Content-Type the answer declares; empty declares none.
	contentType string
	// delay holds the answer back, and ends early where the request's context ends.
	delay time.Duration
	// hang never answers, until the request's context ends.
	hang bool
	// unreachable fails the request itself, as a refused connection does.
	unreachable bool
}

// stagedRequest is one request the stage received, in bubble time since the
// stage was built. An end of -1 is a request still open.
type stagedRequest struct {
	url, host  string
	start, end time.Duration
}

// stage is every host the module may call, as one transport. It holds the
// standard world until a test overrides a URL.
type stage struct {
	mu        sync.Mutex
	origin    time.Time
	overrides map[string]response
	requests  []stagedRequest
	sent      map[string][]byte
}

func newStage() *stage {
	return &stage{origin: time.Now(), overrides: map[string]response{}, sent: map[string][]byte{}}
}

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

// bodyOf is the body the stage currently answers a URL with.
func (s *stage) bodyOf(address string) []byte { return s.responseFor(address).body }

func (s *stage) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	s.mu.Lock()
	index := len(s.requests)
	s.requests = append(s.requests, stagedRequest{url: address, host: r.URL.Hostname(), start: time.Since(s.origin), end: -1})
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.requests[index].end = time.Since(s.origin)
		s.mu.Unlock()
	}()

	answered := s.responseFor(address)
	if answered.unreachable {
		return nil, errors.New("connection refused")
	}
	if answered.hang {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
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
	header := http.Header{}
	if answered.location != "" {
		header.Set("Location", answered.location)
	}
	if answered.contentType != "" {
		header.Set("Content-Type", answered.contentType)
	}
	s.mu.Lock()
	s.sent[address] = answered.body
	s.mu.Unlock()
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(answered.body))}, nil
}

// where is the requests the stage received that match.
func (s *stage) where(match func(stagedRequest) bool) []stagedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var matched []stagedRequest
	for _, r := range s.requests {
		if match(r) {
			matched = append(matched, r)
		}
	}
	return matched
}

func atHost(host string) func(stagedRequest) bool {
	return func(r stagedRequest) bool { return r.host == host }
}

// asked is how many requests the stage received for a URL.
func (s *stage) asked(address string) int {
	return len(s.where(func(r stagedRequest) bool { return r.url == address }))
}

// askedHost is how many requests the stage received at a host.
func (s *stage) askedHost(host string) int { return len(s.where(atHost(host))) }

// askedAnywhere is how many requests the stage received at all.
func (s *stage) askedAnywhere() int { return len(s.where(func(stagedRequest) bool { return true })) }

// mostAtOnce is the most requests at a host that were open together at the
// instant one of them started.
func (s *stage) mostAtOnce(host string) int {
	atTheHost := s.where(atHost(host))
	most := 0
	for i, r := range atTheHost {
		open := 0
		for j, other := range atTheHost {
			if j == i || (other.start <= r.start && (other.end == -1 || r.start < other.end)) {
				open++
			}
		}
		most = max(most, open)
	}
	return most
}

// lastStart is the bubble time from the stage's construction to the latest
// request start at a host.
func (s *stage) lastStart(host string) time.Duration {
	var latest time.Duration
	for _, r := range s.where(atHost(host)) {
		latest = max(latest, r.start)
	}
	return latest
}

// served is the bytes the stage last answered a URL with, nil where it never did.
func (s *stage) served(address string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent[address]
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
// is the one the stage served for that title, and otherwise the title with
// what is wrong with its photo.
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
	if !bytes.Equal(carried, w.stage.served(photoURL(title))) {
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

// warmFeeds gets each craft's feed through the route's own supplier.
func (w *world) warmFeeds() {
	w.warm(crafts[knitting].feedURL, crafts[sewing].feedURL, crafts[quilting].feedURL)
}

// spendRateLimit gets throwaway photos until the supplier refuses one for want
// of a token. No time passes meanwhile, so the limit is still spent after it.
func (w *world) spendRateLimit() {
	w.t.Helper()

	for n := range 1000 {
		_, err := upstream.Get(context.Background(), w.supplier, fmt.Sprintf("https://%s/throwaway/%d", imageHost, n),
			func(body []byte) ([]byte, error) { return body, nil })
		var failure *upstream.Error
		if errors.As(err, &failure) && failure.Outcome == upstream.RateLimited {
			return
		}
	}
	w.t.Fatal("the supplier never refused a request for want of a token")
}

// hostOf is the host of an address.
func hostOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		panic(err)
	}
	return parsed.Hostname()
}

// TST094<!-- The backend admits a craft's count and window at their bounds and rejects them just past -->
func TestTST094_ARequestOutsideTheBoundsIsRejectedBeforeAnythingIsAskedUpstream(t *testing.T) {
	for craft := range crafts {
		t.Run("admitted, "+crafts[craft].name, func(t *testing.T) {
			for _, row := range boundsRows {
				if !row.admitted {
					continue
				}
				t.Run(row.name, func(t *testing.T) {
					inWorld(t, func(t *testing.T, w *world) {
						ask := standardAsk
						setFeed(&ask, craft, row.feed)

						recorder := w.post(context.Background(), ask)

						if recorder.Code != http.StatusOK {
							t.Errorf("status = %d, want 200 (%s)", recorder.Code, recorder.Body)
						}
					})
				})
			}
		})
		t.Run("rejected, "+crafts[craft].name, func(t *testing.T) {
			for _, row := range boundsRows {
				if row.admitted {
					continue
				}
				t.Run(row.name, func(t *testing.T) {
					inWorld(t, func(t *testing.T, w *world) {
						ask := standardAsk
						setFeed(&ask, craft, row.feed)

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
		})
	}
}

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

// pageReadDeadline is the time the page gives one read, a literal named as the
// page's (SRS080<!-- The crafting module answers each read within the page's time for one read, however slowly its source answers -->).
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

// TST099<!-- A failed photo is passed over, an unwell host ends the fill, a day's set holds across reads, and a rate-limited photo ends the fill -->
func TestTST099_AFailedPhotoIsPassedOverAnUnwellHostEndsFillingAndARefusalByTheRateLimitEndsFilling(t *testing.T) {
	const elsewhere = "elsewhere.example"

	t.Run("pass-over", func(t *testing.T) {
		rows := []struct {
			name    string
			arrange func(w *world, first project)
			// offHost is a host no request may reach.
			offHost string
			// endsFilling is whether the failure finds the image host unwell, which
			// ends that read's filling; a photo refused on its own account, or an
			// address refused before any request, is passed over for the next
			// candidate and the walk goes on in the same read.
			endsFilling bool
		}{
			{"a server error", func(w *world, first project) {
				w.stage.answer(first.photo, response{status: http.StatusInternalServerError})
			}, "", true},
			{"a status asking the module to wait", func(w *world, first project) {
				w.stage.answer(first.photo, response{status: http.StatusTooManyRequests})
			}, "", true},
			{"the host timing the request out (408)", func(w *world, first project) {
				w.stage.answer(first.photo, response{status: http.StatusRequestTimeout})
			}, "", true},
			{"the connection failing", func(w *world, first project) {
				w.stage.answer(first.photo, response{unreachable: true})
			}, "", true},
			{"a bad gateway", func(w *world, first project) {
				w.stage.answer(first.photo, response{status: http.StatusBadGateway})
			}, "", true},
			{"a missing photo", func(w *world, first project) {
				w.stage.answer(first.photo, response{status: http.StatusNotFound})
			}, "", false},
			{"a refused type", func(w *world, first project) {
				w.stage.answer(first.photo, response{body: []byte("GIF89a\x01\x00\x01\x00")})
			}, "", false},
			{"one byte over the size ceiling", func(w *world, first project) {
				w.stage.answer(first.photo, oversizeJPEG())
			}, "", false},
			{"a refused host", func(w *world, first project) {
				items := plainItems("k", 6)
				for i := range items {
					if items[i].title == first.title {
						items[i].photo = "https://" + elsewhere + "/a.jpg"
					}
				}
				w.stage.answer(crafts[knitting].feedURL, response{body: feed(items...)})
			}, elsewhere, false},
			{"a redirect to another host", func(w *world, first project) {
				w.stage.answer(first.photo, response{status: http.StatusFound, location: "https://" + elsewhere + "/a.jpg"})
			}, elsewhere, false},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				inWorld(t, func(t *testing.T, w *world) {
					ask := askingEvery(1, 2)
					order := w.today(knitting, ask)
					first, second := order[0], order[1]
					sewingFirst, quiltingFirst := w.today(sewing, ask)[0], w.today(quilting, ask)[0]
					want := []string{second.title, sewingFirst.title, quiltingFirst.title}
					row.arrange(w, first)

					read := w.mustRead(ask)

					// A fill-ending failure leaves nothing held, so every craft is carried as
					// its failure, the same oracle as TST116's first row.
					wantFirstRead := want
					if row.endsFilling {
						wantFirstRead = []string{failureOf[knitting], failureOf[sewing], failureOf[quilting]}
					}
					if !slices.Equal(read, wantFirstRead) {
						t.Errorf("the read that met the failure = %q, want %q", read, wantFirstRead)
					}
					wantNextAsked := 1
					if row.endsFilling {
						wantNextAsked = 0
					}
					if asked := w.stage.asked(second.photo); asked != wantNextAsked {
						t.Errorf("the next candidate was requested %d times by the read that met the failure, want %d", asked, wantNextAsked)
					}
					firstAsked := w.stage.asked(first.photo)

					later := w.mustRead(ask)

					if !slices.Equal(later, want) {
						t.Errorf("the later read = %q, want %q: the failed first passed over for the next", later, want)
					}
					if asked := w.stage.asked(first.photo); asked != firstAsked {
						t.Errorf("the failed photo was requested %d times by the later read, want none", asked-firstAsked)
					}
					if asked := w.stage.asked(second.photo); asked != 1 {
						t.Errorf("the next candidate was requested %d times over both reads, want 1", asked)
					}
					if row.offHost != "" {
						if asked := w.stage.askedHost(row.offHost); asked != 0 {
							t.Errorf("%d requests reached %s, want none", asked, row.offHost)
						}
					}
				})
			})
		}
	})

	t.Run("a cold read whose first sewing candidate is over the size ceiling fills every craft", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := askingEvery(1, 2)
			knittingFirst := w.today(knitting, ask)[0]
			sewingOrder := w.today(sewing, ask)
			quiltingFirst := w.today(quilting, ask)[0]
			w.stage.answer(sewingOrder[0].photo, oversizeJPEG())

			got := w.mustRead(ask)

			want := []string{knittingFirst.title, sewingOrder[1].title, quiltingFirst.title}
			if !slices.Equal(got, want) {
				t.Errorf("the cold read = %q, want %q: sewing's next candidate and quilting filled in the same read", got, want)
			}
		})
	})

	t.Run("two reads in one day carry the same set", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := askingEvery(2, 3)

			first := w.mustRead(ask)
			second := w.mustRead(ask)

			if !slices.Equal(first, second) {
				t.Errorf("the second read = %q, want the first's %q", second, first)
			}
		})
	})

	t.Run("a photo the rate limit refused ends that read's filling", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := standardAsk
			sewingChosen := w.today(sewing, ask)[0]
			quiltingChosen := w.today(quilting, ask)[0]
			w.warmFeeds()
			// Sewing's photo is in flight, which Get joins and Held reads as a miss.
			w.stage.answer(sewingChosen.photo, response{body: jpegOf(sewingChosen.title), delay: 10 * time.Second})
			go w.warm(sewingChosen.photo)
			synctest.Wait()
			w.spendRateLimit()
			start := time.Now()

			w.mustRead(ask)

			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("the read took %s of bubble time, want none: filling should have ended at the refusal", elapsed)
			}
			if asked := w.stage.asked(quiltingChosen.photo); asked != 0 {
				t.Errorf("quilting's chosen photo was requested %d times, want none after the refusal", asked)
			}
		})
	})
}

// TST103<!-- The read's filling stops on time against a slow source and carries what it filled -->
func TestTST103_FillingStopsWithinTheFillTimeAndCarriesWhatWasFilled(t *testing.T) {
	t.Run("slow", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := askingEvery(2, 2)
			for craft := range crafts {
				for n := 1; n <= 6; n++ {
					title := fmt.Sprintf("%s%d", titlePrefix[craft], n)
					w.stage.answer(photoURL(title), response{body: jpegOf(title), delay: 8 * time.Second})
				}
			}
			knittingFirst := w.today(knitting, ask)[0].title
			sewingFirst := w.today(sewing, ask)[0].title
			start := time.Now()

			got := w.mustRead(ask)

			elapsed := time.Since(start)
			if last := w.stage.lastStart(imageHost); last >= fillBudget {
				t.Errorf("the last photo fetch started at %s, want before the %s filling time", last, fillBudget)
			}
			if elapsed != fillBudget {
				t.Errorf("the read returned after %s, want at the filling time %s, not at the cut photo's own end", elapsed, fillBudget)
			}
			want := []string{knittingFirst, sewingFirst, failureOf[quilting]}
			if !slices.Equal(got, want) {
				t.Errorf("the read = %q, want %q: the photos filled, spread across the crafts in turn", got, want)
			}
		})
	})

	t.Run("timeout", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := askingEvery(1, 2)
			order := w.today(knitting, ask)
			w.stage.answer(order[0].photo, response{hang: true})

			w.mustRead(ask)
			askedInTheFirstRead := w.stage.asked(order[1].photo)
			w.mustRead(ask)
			askedByTheSecondRead := w.stage.asked(order[1].photo)

			if askedInTheFirstRead != 0 {
				t.Errorf("the next candidate was requested %d times in the read where the first timed out, want none", askedInTheFirstRead)
			}
			if askedByTheSecondRead != 1 {
				t.Errorf("the next candidate was requested %d times by the second read, want 1", askedByTheSecondRead)
			}
		})
	})
}

// TST105<!-- One craft's feed failing by status or by parse leaves the other crafts unchanged -->
func TestTST105_AFeedThatFailsByStatusOrByParseCostsOnlyItsCraft(t *testing.T) {
	rows := []struct {
		name     string
		response response
	}{
		{"by status", response{status: http.StatusInternalServerError}},
		{"by parse", response{body: []byte("this is not a feed")}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				w.stage.answer(crafts[sewing].feedURL, row.response)

				got := w.mustRead(standardAsk)

				want := []string{"k1", failureOf[sewing], "q1"}
				if !slices.Equal(got, want) {
					t.Errorf("the read = %q, want %q", got, want)
				}
			})
		})
	}
}

// TST106<!-- A feed one byte over the size ceiling fails that craft alone -->
func TestTST106_AFeedOneByteOverTheSizeCeilingFailsOnlyItsCraft(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		body := standardFeed(sewing)
		body = append(body, bytes.Repeat([]byte(" "), int(Config().MaxBytes)+1-len(body))...)
		w.stage.answer(crafts[sewing].feedURL, response{body: body})

		got := w.mustRead(standardAsk)

		want := []string{"k1", failureOf[sewing], "q1"}
		if !slices.Equal(got, want) {
			t.Errorf("the read = %q, want %q", got, want)
		}
	})
}

// TST108<!-- An answering feed is asked once within its hold, with one request in flight -->
func TestTST108_AFeedIsAskedOncePerHoldAndNeverConcurrently(t *testing.T) {
	t.Run("repeated reads ask each feed once", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			for range 5 {
				w.mustRead(standardAsk)
			}

			for _, c := range crafts {
				if asked := w.stage.asked(c.feedURL); asked != 1 {
					t.Errorf("%s's feed was requested %d times by 5 reads, want 1", c.name, asked)
				}
			}
		})
	})

	t.Run("simultaneous reads never overlap at a feed host", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			for craft := range crafts {
				w.stage.answer(crafts[craft].feedURL, response{body: standardFeed(craft), delay: time.Second})
			}
			recorders := make([]*httptest.ResponseRecorder, 5)
			var finished sync.WaitGroup
			for i := range recorders {
				finished.Go(func() { recorders[i] = w.post(context.Background(), standardAsk) })
			}

			finished.Wait()

			for i, recorder := range recorders {
				if recorder.Code != http.StatusOK {
					t.Errorf("simultaneous read %d answered %d, want 200", i, recorder.Code)
				}
			}
			for _, c := range crafts {
				feedHost := hostOf(c.feedURL)
				if most := w.stage.mostAtOnce(feedHost); most > 1 {
					t.Errorf("%d requests were in flight at %s at once, want at most 1", most, feedHost)
				}
			}
		})
	})

	t.Run("the success hold is no shorter than a day", func(t *testing.T) {
		if hold := Config().SuccessTTL; hold < 24*time.Hour {
			t.Errorf("the feed's success hold = %s, want at least 24h", hold)
		}
	})
}

// TST109<!-- A failing feed is asked once within its five-minute failure window -->
func TestTST109_AFailingFeedIsAskedOncePerFailureWindow(t *testing.T) {
	t.Run("repeated reads ask a failing feed once", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			w.stage.answer(crafts[knitting].feedURL, response{status: http.StatusInternalServerError})

			for range 20 {
				w.mustRead(standardAsk)
			}

			if asked := w.stage.asked(crafts[knitting].feedURL); asked != 1 {
				t.Errorf("the failing feed was requested %d times by 20 reads, want 1", asked)
			}
		})
	})

	t.Run("the failure window is no shorter than five minutes", func(t *testing.T) {
		if window := Config().NegativeTTL; window < 5*time.Minute {
			t.Errorf("the failure window = %s, want at least 5m", window)
		}
	})
}

// TST110<!-- A photo that answered is asked once a day, and photo requests within a read never overlap -->
func TestTST110_AChosenPhotoIsRequestedOnceAndNeverConcurrently(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		ask := askingEvery(3, 6)
		var chosen []project
		for craft := range crafts {
			chosen = append(chosen, w.today(craft, ask)[:3]...)
		}
		for _, p := range chosen {
			w.stage.answer(p.photo, response{body: jpegOf(p.title), delay: time.Second})
		}

		w.mustRead(ask)

		for _, p := range chosen {
			if asked := w.stage.asked(p.photo); asked != 1 {
				t.Errorf("%s's photo was requested %d times, want 1", p.title, asked)
			}
		}
		if most := w.stage.mostAtOnce(imageHost); most != 1 {
			t.Errorf("%d photo requests were in flight at once, want 1", most)
		}
	})
}

// TST116<!-- A craft left with no chosen project whose photo is held is carried as that feed's failure -->
func TestTST116_ACraftWithNoPhotoHeldIsCarriedAsItsFeedsFailure(t *testing.T) {
	rows := []struct {
		name    string
		arrange func(w *world)
		// reads is how many reads the row makes; the last is judged. A fresh photo
		// failure ends a read's filling, so the second read is the first to step
		// past the held failure.
		reads int
		want  []string
	}{
		{
			"filling ended before any of the craft's photos was fetched",
			func(w *world) {
				w.warmFeeds()
				w.warm(photoURL("k1"))
				w.spendRateLimit()
			},
			1,
			[]string{"k1", failureOf[sewing], failureOf[quilting]},
		},
		{
			"every candidate passed over, once its failure is held",
			func(w *world) {
				for n := 1; n <= 6; n++ {
					w.stage.answer(photoURL(fmt.Sprintf("s%d", n)), response{status: http.StatusNotFound})
				}
			},
			2,
			[]string{"k1", failureOf[sewing], "q1"},
		},
		{
			"the feed read empty",
			func(w *world) { w.stage.answer(crafts[sewing].feedURL, response{body: feed()}) },
			1,
			[]string{"k1", failureOf[sewing], "q1"},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				row.arrange(w)

				var got []string
				for range row.reads {
					got = w.mustRead(standardAsk)
				}

				if !slices.Equal(got, row.want) {
					t.Errorf("the read = %q, want %q", got, row.want)
				}
			})
		})
	}
}

// TST146<!-- A chosen project whose photo is held is carried though the read's filling stopped before reaching it -->
// A project a rate-limited read did not fetch but the supplier holds is still
// carried (SRS079<!-- The crafting module puts each craft's chosen projects, or that craft's failure, across the boundary -->), and a held failure takes no slot.
func TestTST146_AHeldPhotoPastWhereFillingStoppedIsCarried(t *testing.T) {
	rows := []struct {
		name       string
		perDay     int
		failedHeld bool
		wantCarry  bool
	}{
		{"the count leaves room for the held photo", 3, false, true},
		{"a rate-limited project keeps its slot, so the count has no room", 2, false, false},
		{"a held failure takes no slot", 2, true, true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				ask := askingEvery(row.perDay, 3)
				order := w.today(knitting, ask)
				heldFailure, heldPhoto := order[1], order[2]
				w.warmFeeds()
				if row.failedHeld {
					w.stage.answer(heldFailure.photo, response{status: http.StatusInternalServerError})
					w.warm(heldFailure.photo)
				}
				w.warm(heldPhoto.photo)
				w.spendRateLimit()

				got := w.mustRead(ask)

				first := failureOf[knitting]
				if row.wantCarry {
					first = heldPhoto.title
				}
				want := []string{first, failureOf[sewing], failureOf[quilting]}
				if !slices.Equal(got, want) {
					t.Errorf("the read = %q, want %q", got, want)
				}
			})
		})
	}
}

func TestACallerWhoseContextEndedFailsTheRequestNotACraft(t *testing.T) {
	rows := []struct {
		name    string
		arrange func(w *world)
	}{
		{"while a feed is delayed", func(w *world) {
			w.stage.answer(crafts[knitting].feedURL, response{body: standardFeed(knitting), delay: 10 * time.Second})
		}},
		{"while a photo is delayed", func(w *world) {
			w.warmFeeds()
			w.stage.answer(photoURL("k1"), response{body: jpegOf("k1"), delay: 10 * time.Second})
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				row.arrange(w)
				ctx, end := context.WithCancel(context.Background())
				answered := make(chan *httptest.ResponseRecorder, 1)
				go func() { answered <- w.post(ctx, standardAsk) }()
				synctest.Wait()

				end()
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
}

// TST111<!-- A photo's outcome is held until the backend's day ends, and a feed's is left to its fixed-time holds -->
func TestTST111_TheDayHoldCoversPhotosAndLeavesFeedsToTheirTTLs(t *testing.T) {
	storedAt := []time.Time{
		time.Date(2026, 12, 11, 0, 0, 0, 0, storedZone),
		time.Date(2026, 12, 11, 13, 30, 0, 0, storedZone),
		time.Date(2026, 12, 11, 23, 59, 59, 999999999, storedZone),
	}

	t.Run("a photo is held to the next midnight in the zone it was stored in", func(t *testing.T) {
		for _, stored := range storedAt {
			until, ok := Config().HoldUntil(photoURL("k1"), stored)

			if !ok {
				t.Fatalf("a photo stored at %s has no day hold", stored)
			}
			if !until.After(stored) {
				t.Errorf("a photo stored at %s is held until %s, want after it", stored, until)
			}
			if until.Sub(stored) > 24*time.Hour {
				t.Errorf("a photo stored at %s is held until %s, want no more than 24h ahead", stored, until)
			}
			if there := until.In(storedZone); there.Hour() != 0 || there.Minute() != 0 || there.Second() != 0 || there.Nanosecond() != 0 {
				t.Errorf("a photo stored at %s is held until %s, want 00:00:00.000 in %s", stored, until.In(storedZone), storedZone)
			}
		}
	})

	t.Run("a feed is left to its TTLs", func(t *testing.T) {
		_, ok := Config().HoldUntil(crafts[knitting].feedURL, storedAt[1])

		if ok {
			t.Error("a feed has a day hold, want it left to the TTLs")
		}
	})
}
