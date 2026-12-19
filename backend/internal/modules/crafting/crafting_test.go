package crafting

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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

// TST093<!-- A photo is fetched only for a post in its craft's window, at an https address on the source's image host -->
func TestTST093_APhotoAddressIsAdmittedOnlyOnTheImageHostOverHTTPS(t *testing.T) {
	if path, admitted := photo.HostPath("https://example.com/a.jpg", imageHost); admitted {
		t.Errorf("photo.HostPath admitted %q for another host, want it refused", path)
	}
	if path, admitted := photo.HostPath("https://IREPO.PrimeCP.com/a.jpg?w=1", imageHost); !admitted || path != "/a.jpg?w=1" {
		t.Errorf("the image host in another case: photo.HostPath = %q, %t, want /a.jpg?w=1 admitted", path, admitted)
	}
}

// TST100<!-- A post its source files as other than a made project, or with no photo, is left out -->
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

// hostileAddresses are the photo addresses a feed can name that the module must never fetch.
// "" is not among them: feed() cannot write it.
var hostileAddresses = []string{
	"http://irepo.primecp.com/a.jpg",
	"https://127.0.0.1/a.jpg",
	"https://10.0.0.5/a.jpg",
	"https://irepo.primecp.com@evil.example/a.jpg",
	"https://irepo.primecp.com.evil.example/a.jpg",
	"https://irepo.primecp.com:8443/a.jpg",
	"https://irepo.primecp.com:443/a.jpg",
	"https://example.com/a.jpg",
	"https://93.184.216.34/a.jpg",
}

func TestTST109_TheShippedPolicyHoldsNoSuccessBurstsOneColdReadingAndHoldsAFailureFiveMinutes(t *testing.T) {
	feeds, photos := Config(), photoConfig()

	if feeds.SuccessTTL != 0 || photos.SuccessTTL != 0 {
		t.Errorf("success holds = feeds %s, photos %s, want neither supplier to hold a success", feeds.SuccessTTL, photos.SuccessTTL)
	}
	if feeds.NegativeTTL < 5*time.Minute {
		t.Errorf("the feeds hold a failure %s, want at least 5m", feeds.NegativeTTL)
	}
	if photos.NegativeTTL != 0 {
		t.Errorf("the photos hold a failure %s, want none", photos.NegativeTTL)
	}
	if feeds.Burst != 48 {
		t.Errorf("Burst = %d, want 48: the largest cold reading, 3 crafts of 16 places", feeds.Burst)
	}
}
