package crafting

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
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

// fuzzHangBudget is the per-input wall-clock deadline runWithin enforces.
const fuzzHangBudget = time.Second

// runWithin fails the test if fn has not returned within budget, naming the
// target that hung, or if fn returns a non-nil error. fn runs on its own
// goroutine and reports through its return value: FailNow must be called
// only from the goroutine running the test.
func runWithin(t *testing.T, budget time.Duration, name string, fn func() error) {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		done <- fn()
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	case <-time.After(budget):
		t.Fatalf("%s did not return within %s", name, budget)
	}
}

// boundsRow is one craft's count and window, and whether SRS074 admits it.
type boundsRow struct {
	name     string
	feed     boundary.CraftingFeed
	admitted bool
}

// boundsRows is SRS074's literals as request rows: a count of 1 to 16, a window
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

// TST093<!-- photo host test -->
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
// boundsRows, and holds its answer to SRS074's bounds.
func FuzzValidate(f *testing.F) {
	for _, row := range boundsRows {
		f.Add(row.feed.PerDay, row.feed.FromNewest)
	}

	f.Fuzz(func(t *testing.T, perDay, fromNewest int) {
		runWithin(t, fuzzHangBudget, "FuzzValidate", func() error {
			valid := boundary.CraftingFeed{PerDay: 1, FromNewest: 1}
			err := validate(boundary.CraftingRequest{
				Knitting: boundary.CraftingFeed{PerDay: perDay, FromNewest: fromNewest},
				Sewing:   valid,
				Quilting: valid,
			})

			admitted := 1 <= perDay && perDay <= 16 && perDay <= fromNewest && fromNewest <= 50
			if admitted != (err == nil) {
				return fmt.Errorf("count %d window %d: error = %v, want admitted = %t", perDay, fromNewest, err, admitted)
			}
			return nil
		})
	})
}

// TST097<!-- selection agrees with the render test's stage -->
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

	for _, row := range fixture.Rows {
		t.Run(fmt.Sprintf("count %d window %d", row.PerDay, row.FromNewest), func(t *testing.T) {
			for _, day := range []int{11, 12, 13} {
				at := time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC)

				order := todaysOrder(candidates, boundary.CraftingFeed{PerDay: row.PerDay, FromNewest: row.FromNewest}, at)

				if len(order) < row.PerDay {
					t.Fatalf("on 2026-12-%d the order has %d projects, want at least the count %d", day, len(order), row.PerDay)
				}
				chosen := titlesOf(order[:row.PerDay])
				slices.Sort(chosen)
				want := slices.Sorted(slices.Values(row.Titles))
				if !slices.Equal(chosen, want) {
					t.Errorf("on 2026-12-%d the day's choice = %v, want %v", day, chosen, want)
				}
			}
		})
	}
}

// TST098<!-- day's choice -->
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
		morning := choiceOn(time.Date(2026, 12, 11, 1, 0, 0, 0, time.UTC))
		night := choiceOn(time.Date(2026, 12, 11, 23, 0, 0, 0, time.UTC))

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

// TST100<!-- feed exclusions -->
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
		{title: "last", categories: []string{"Free Patterns"}},
	}

	got := titlesOf(parsed(t, items...))

	want := []string{"plain", "video tutorials", "longer than a name", "last"}
	if !slices.Equal(got, want) {
		t.Errorf("the candidates = %q, want %q", got, want)
	}
}

// TST101<!-- photo type by bytes -->
func TestTST101_APhotoIsTypedByItsBytesAndOnlyJPEGAndPNGAreAdmitted(t *testing.T) {
	t.Run("a JPEG or a PNG is admitted with the type its bytes give", func(t *testing.T) {
		rows := []struct {
			name string
			body []byte
			mime string
		}{
			{"a JPEG", jpegOf("a"), "image/jpeg"},
			{"a PNG", pngOf("a"), "image/png"},
			{"JPEG bytes from a body declared as a PNG", jpegOf("declared.png"), "image/jpeg"},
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

// TST102<!-- payload shape and interleave -->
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
		wantFailure := map[string]any{"available": false, "message": "Sewing feed unavailable"}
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
		want := []string{"k1", "Sewing feed unavailable", "q1", "k2", "q2", "k3"}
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
		runWithin(t, fuzzHangBudget, "FuzzParseFeed", func() error {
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
