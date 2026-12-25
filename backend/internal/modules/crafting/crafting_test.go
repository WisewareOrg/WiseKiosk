package crafting

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/craftingtest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/test/fuzztest"
)

func titlesOf(projects []project) []string {
	titles := make([]string, len(projects))
	for i, p := range projects {
		titles[i] = p.title
	}
	return titles
}

func TestAPostFiledAsOtherThanAMadeProjectOrWithNoPhotoIsLeftOut(t *testing.T) {
	items := []craftingtest.Item{
		{Title: "plain", Categories: []string{"Free Patterns"}},
		{Title: "no photo", Categories: []string{"Free Patterns"}, Photo: craftingtest.NoPhoto},
		{Title: "named", Categories: []string{"Knitting Tutorials"}},
		{Title: "video tutorials", Categories: []string{"Video Tutorials"}},
		{Title: "shouted", Categories: []string{"KNITTING TUTORIALS"}},
		{Title: "longer than a name", Categories: []string{"Knitting Tutorials and More"}},
		{Title: "one named of two", Categories: []string{"Free Patterns", "Knitting Tutorials"}},
		{Title: "other name", Categories: []string{"Quilt Companies"}},
		{Title: "padded", Categories: []string{"\n  Knitting Tutorials  \n"}},
		{Title: "blank photo", Categories: []string{"Free Patterns"}, Photo: "   "},
		{Title: "off the image host", Categories: []string{"Free Patterns"}, Photo: "https://example.com/a.jpg"},
		{Title: "last", Categories: []string{"Free Patterns"}},
	}
	candidates, err := parseFeed(craftingtest.Feed(t, items...))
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
		if got := parsedPost(t, craftingtest.Item{Title: "a post", Categories: []string{category}}); len(got) != 0 {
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
		got := parsedPost(t, craftingtest.Item{Title: row.title, Categories: row.categories})

		if kept := len(got) == 1; kept != row.kept {
			t.Errorf("the title %q: kept = %t, want %t", row.title, kept, row.kept)
		}
	}
}

// parsedPost is the candidates parseFeed reads from a feed of the one post.
func parsedPost(t *testing.T, post craftingtest.Item) []project {
	t.Helper()

	got, err := parseFeed(craftingtest.Feed(t, post))
	if err != nil {
		t.Fatalf("parseFeed err = %v, want none", err)
	}
	return got
}

// FuzzParseFeed drives parseFeed with bytes (`check-fuzz`, docs/CI.md § Backend fuzz), seeded from
// a hand-written feed, and asserts two calls on the same bytes agree and every candidate's photo is
// a path on the image host.
func FuzzParseFeed(f *testing.F) {
	f.Add(craftingtest.Feed(f,
		craftingtest.Item{Title: "k1", Categories: []string{"Free Patterns"}},
		craftingtest.Item{Title: "k2", Categories: []string{"Knitting Tutorials"}},
		craftingtest.Item{Title: "k3", Photo: craftingtest.NoPhoto},
		craftingtest.Item{Title: "k4", Photo: "https://elsewhere.example/k4.jpg"},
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
