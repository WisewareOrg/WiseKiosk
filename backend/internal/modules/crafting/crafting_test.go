package crafting

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/fuzztest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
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

func titlesOf(projects []project) []string {
	titles := make([]string, len(projects))
	for i, p := range projects {
		titles[i] = p.title
	}
	return titles
}

func TestAPostFiledAsOtherThanAMadeProjectOrWithNoPhotoIsLeftOut(t *testing.T) {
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
		{title: "off the image host", categories: []string{"Free Patterns"}, photo: "https://example.com/a.jpg"},
		{title: "last", categories: []string{"Free Patterns"}},
	}
	candidates, err := parseFeed(feed(items...))
	if err != nil {
		t.Fatalf("parseFeed err = %v, want none", err)
	}
	if want := []string{"plain", "video tutorials", "longer than a name", "last"}; !slices.Equal(titlesOf(candidates), want) {
		t.Errorf("the candidates = %q, want %q", titlesOf(candidates), want)
	}

	// The categories PR #662 (the crafting module's requirements) captured from the live feeds as
	// holding no project, and Sew a Quilt, the sewing feed's cross-posted quilts (PR #682, the
	// crafting module's backend and frontend). Literals, so a name the code misses fails here.
	for _, category := range []string{
		"Knitting Tutorials", "Tips for Knitting", "Knitting Companies", "Knitting for Charity", "Knitting Collections",
		"Sewing Tips and Tricks", "Basics and Tutorials", "Reference Information", "Sewing Charity List", "Sewing Company Profiles", "Sewing Designers",
		"Beginner Basics", "Techniques & Videos", "Quilt Companies", "Organizing", "Quilt for Charity", "Monthly Quilting Favorites", "Sew a Quilt",
	} {
		if got, _ := parseFeed(feed(feedItem{title: "a post", categories: []string{category}})); len(got) != 0 {
			t.Errorf("a post filed under %q is a candidate, want it left out", category)
		}
	}
}

func TestATitleWordMarksAPostOnlyAsAWholeWord(t *testing.T) {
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
		{"New eBook: 15 Quilted Bags to Sew", []string{"Bags and Purses"}, false},
		{"Quilt Patterns (eBook)", nil, false},
		{"The eBook's Best Hats", nil, false},
		{"Free e-Book: Cosy Socks", nil, false},
		{"Pattern eBook/PDF", nil, false},
		{"Lookbook–Autumn", nil, false},
		{"Knit -eBook Collection", nil, false},
		{"Quilt eBook- Patterns", nil, false},
		{"E-Books", nil, false},
		{"lookbook!", nil, false},
		{"Facebook", nil, true},
		{"ebook-x", nil, true},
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
				if path, admitted := photo.HostPath("https://"+imageHost+p.photo, imageHost); !strings.HasPrefix(p.photo, "/") || !admitted || path != p.photo {
					return fmt.Errorf("the candidate %q carries %q, not a path on the image host", p.title, p.photo)
				}
			}
			return nil
		})
	})
}
