package crafting

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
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
	_ "time/tzdata"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
)

// The module's day is the backend's local day. TestMain pins the process zone to
// UTC so that no test's outcome depends on the host's zone; the day functions'
// zone cases build their own zones, and the one route case that turns on the
// zone sets and restores time.Local itself.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

// sampleFeed is one feed shaped as the source writes one, with synthetic content.
// Its pubDates disagree with document order, so an order taken from dates is told
// apart from one taken from the document.
const sampleFeed = "testdata/feed.xml"

// The excluded categories, literally, from the module's requirement for them
// (PR #662's list): a deliberate pin, so a category dropped from the module's own
// list fails here.
var excludedCategories = []string{
	"Knitting Tutorials", "Tips for Knitting", "Knitting Companies", "Knitting for Charity", "Knitting Collections",
	"Sewing Tips and Tricks", "Basics and Tutorials", "Reference Information", "Sewing Charity List", "Sewing Company Profiles", "Sewing Designers",
	"Beginner Basics", "Techniques & Videos", "Quilt Companies", "Organizing", "Quilt for Charity", "Monthly Quilting Favorites",
}

func readTestdata(t testing.TB, path string) []byte {
	t.Helper()

	body, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return body
}

func titlesOf(cs []candidate) []string {
	titles := make([]string, 0, len(cs))
	for _, c := range cs {
		titles = append(titles, c.title)
	}
	return titles
}

// feedItem is one <item> of a synthesised feed. photo is the enclosure's url, and no
// enclosure is written when it is nil.
type feedItem struct {
	title    string
	category string
	// alsoIn are further categories the post is filed under, after category.
	alsoIn  []string
	photo   *string
	pubDate string
}

func photoAt(address string) *string { return &address }

const aPhoto = "https://irepo.primecp.com/synthetic/case.jpg"

func escaped(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// rss writes a feed holding the items in the order given.
func rss(items ...feedItem) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Synthetic</title>`)
	for _, it := range items {
		b.WriteString("<item><title>" + escaped(it.title) + "</title>")
		b.WriteString("<pubDate>" + it.pubDate + "</pubDate>")
		if it.category != "" {
			b.WriteString("<category>" + escaped(it.category) + "</category>")
		}
		for _, c := range it.alsoIn {
			b.WriteString("<category>" + escaped(c) + "</category>")
		}
		if it.photo != nil {
			b.WriteString(`<enclosure url="` + escaped(*it.photo) + `" length="0" type="image/jpeg"></enclosure>`)
		}
		b.WriteString("</item>")
	}
	b.WriteString("</channel></rss>")
	return []byte(b.String())
}

// numbered is n candidates, each with a title and a photo of its own.
func numbered(n int) []candidate {
	out := make([]candidate, 0, n)
	for i := range n {
		out = append(out, candidate{
			title: fmt.Sprintf("Project %02d", i+1),
			photo: fmt.Sprintf("https://irepo.primecp.com/synthetic/numbered/%02d.jpg", i+1),
		})
	}
	return out
}

func day(d int) time.Time { return time.Date(2026, time.December, d, 0, 0, 0, 0, time.UTC) }

// TST100 and SRS077: the posts a feed leaves as candidates.

// The sample keeps items 1, 4, 5, 7 and 8. It drops item 2 for its excluded
// category, item 3 for having no enclosure and item 6 for an excluded category
// beside a kept one. Item 5's pubDate is not a date and item 7 carries the newest
// date, so the list being in document order is TST098's "whatever dates the posts
// carry".
func TestTST100_TST098_TheSampleFeedLeavesItsProjectsInDocumentOrder(t *testing.T) {
	want := []candidate{
		{title: "Cabled Wrap Cardigan", photo: "https://irepo.primecp.com/synthetic/sample/01.jpg?v=1"},
		{title: "Hats & Mittens Set", photo: "https://irepo.primecp.com/synthetic/sample/04.jpg?v=4"},
		{title: "Lace Edged Shawl", photo: "https://irepo.primecp.com/synthetic/sample/05.jpg?v=5"},
		{title: "Striped Winter Scarf", photo: "https://irepo.primecp.com/synthetic/sample/07.jpg?v=7"},
		{title: "Two Color Brioche Video", photo: "https://irepo.primecp.com/synthetic/sample/08.jpg?v=8"},
	}

	got, err := candidates(readTestdata(t, sampleFeed))

	if err != nil {
		t.Fatalf("candidates returned an error for the sample feed: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the sample feed's candidates, in document order, are\n  %q\nwant\n  %q", got, want)
	}
}

// Each row's post follows a control post that is always kept, so a row that
// drops its post is told apart from one that drops everything.
func TestTST100_APostIsKeptOrDroppedByItsPhotoAndCategories(t *testing.T) {
	type post struct {
		name string
		item feedItem
		kept bool
	}
	posts := []post{
		{"no enclosure", feedItem{category: "Knit Hats"}, false},
		{"an empty url", feedItem{category: "Knit Hats", photo: photoAt("")}, false},
		{"a blank url", feedItem{category: "Knit Hats", photo: photoAt("   ")}, false},
		{"the excluded category last", feedItem{category: "Knit Hats", alsoIn: []string{"Knitting Tutorials"}, photo: photoAt(aPhoto)}, false},
		{"the excluded category first", feedItem{category: "Knitting Tutorials", alsoIn: []string{"Knit Hats"}, photo: photoAt(aPhoto)}, false},
		{"in upper case", feedItem{category: "KNITTING TUTORIALS", photo: photoAt(aPhoto)}, false},
		{"in lower case", feedItem{category: "knitting tutorials", photo: photoAt(aPhoto)}, false},
		{"with spaces around it", feedItem{category: "  Knitting Tutorials  ", photo: photoAt(aPhoto)}, false},
		{"with an ampersand, in upper case", feedItem{category: "TECHNIQUES & VIDEOS", photo: photoAt(aPhoto)}, false},
	}
	for _, category := range excludedCategories {
		posts = append(posts, post{"excluded: " + category, feedItem{category: category, photo: photoAt(aPhoto)}, false})
	}
	for _, category := range []string{
		"Knitting Video Tutorials", "Sewing Video Tutorials", "Knitting Tutorials Extra",
		"Advanced Knitting Tutorials", "Tutorials", "Knitting",
	} {
		posts = append(posts, post{"similar: " + category, feedItem{category: category, photo: photoAt(aPhoto)}, true})
	}
	for _, p := range posts {
		t.Run(p.name, func(t *testing.T) {
			p.item.title = "Under test"
			want := []string{"Kept"}
			if p.kept {
				want = append(want, p.item.title)
			}

			got, err := candidates(rss(feedItem{title: "Kept", category: "Knit Hats", photo: photoAt(aPhoto)}, p.item))

			if err != nil {
				t.Fatalf("candidates returned an error: %v", err)
			}
			if !slices.Equal(titlesOf(got), want) {
				t.Errorf("a post filed under %q and %q left candidates %q, want %q", p.item.category, p.item.alsoIn, titlesOf(got), want)
			}
		})
	}
}

func TestTST100_AFeedIsAnErrorOnlyWhereItDoesNotDecodeAsXML(t *testing.T) {
	sample := readTestdata(t, sampleFeed)
	bodies := []struct {
		name    string
		body    []byte
		wantErr bool
	}{
		{"an empty body", []byte{}, true},
		{"text", []byte("this is not a feed"), true},
		{"the sample cut in half", sample[:len(sample)/2], true},
		{"an unclosed tag", []byte(`<rss version="2.0"><channel><item><title>x</title>`), true},
		{"a feed with no items", rss(), false},
	}
	for _, c := range bodies {
		t.Run(c.name, func(t *testing.T) {
			got, err := candidates(c.body)

			if (err != nil) != c.wantErr {
				t.Errorf("candidates returned error %v for %s, want an error: %t", err, c.name, c.wantErr)
			}
			if len(got) != 0 {
				t.Errorf("candidates returned %q for %s, want none", titlesOf(got), c.name)
			}
		})
	}
}

// TST098 and SRS076: the choice for a date.

func TestTST098_TheSameFeedWindowAndDateGiveTheSameOrder(t *testing.T) {
	feed := numbered(12)

	first := dayOrder(feed, 5, day(10))
	second := dayOrder(slices.Clone(feed), 5, day(10))

	if !slices.Equal(first, second) {
		t.Errorf("the same feed, window and date gave %q and then %q", titlesOf(first), titlesOf(second))
	}
}

func TestTST098_DifferentDatesGiveDifferentChoicesWhereTheWindowIsLargerThanTheCount(t *testing.T) {
	const count, window = 2, 5
	feed := numbered(12)

	choices := map[string]bool{}
	for d := 1; d <= 31; d++ {
		choices[strings.Join(titlesOf(dayOrder(feed, window, day(d))[:count]), "|")] = true
	}

	if len(choices) < 2 {
		t.Errorf("31 consecutive dates gave %d distinct choice of %d from a window of %d, want more than one", len(choices), count, window)
	}
}

func TestTST098_TheOrderHoldsExactlyTheWindowsNewest(t *testing.T) {
	windows := []struct {
		name   string
		feed   int
		window int
	}{
		{"a window inside the feed", 12, 5},
		{"a window larger than the feed", 3, 50},
	}
	for _, w := range windows {
		t.Run(w.name, func(t *testing.T) {
			feed := numbered(w.feed)
			newest := titlesOf(feed[:min(w.window, w.feed)])
			slices.Sort(newest)

			for d := 1; d <= 31; d++ {
				got := titlesOf(dayOrder(feed, w.window, day(d)))

				slices.Sort(got)
				if !slices.Equal(got, newest) {
					t.Errorf("on December %d a window of %d over %d candidates holds %q, want exactly the newest %q, each once", d, w.window, w.feed, got, newest)
				}
			}
		})
	}
}

func TestTST098_PostsBeyondTheWindowDoNotChangeTheOrder(t *testing.T) {
	const window = 5
	feed := numbered(12)
	changedTail := slices.Clone(feed)
	for i := window; i < len(changedTail); i++ {
		changedTail[i] = candidate{title: fmt.Sprintf("Replaced %d", i), photo: changedTail[i].photo}
	}

	for d := 1; d <= 31; d++ {
		want := titlesOf(dayOrder(feed, window, day(d)))
		got := titlesOf(dayOrder(changedTail, window, day(d)))

		if !slices.Equal(got, want) {
			t.Errorf("on December %d, changing the posts beyond the window changed the order from %q to %q", d, want, got)
		}
	}
}

func TestTST098_OrderingLeavesTheCandidatesItWasGivenAlone(t *testing.T) {
	feed := numbered(12)
	before := slices.Clone(feed)

	_ = dayOrder(feed, 5, day(10))

	if !slices.Equal(feed, before) {
		t.Errorf("dayOrder changed the slice it was given: now %q, was %q", titlesOf(feed), titlesOf(before))
	}
}

// TST097 and SRS075: the shared payload fixture. The page's staged route answers
// from the same file, so the page draws what the real shaping selects; the
// stage throws on a row the file lacks.

const sharedPayload = "testdata/shared-payload.json"

// sharedFeeds is each craft's newest eight posts, the only copy of the feeds the
// shared payload was selected from.
var sharedFeeds = map[string][]candidate{
	"knitting": {
		sharedPost("knitting", "Hourglass Cable Stitch", 1), sharedPost("knitting", "Early Morning Hat", 2),
		sharedPost("knitting", "Snowman Christmas Beanie", 4), sharedPost("knitting", "Lacy Spring Shawl", 6),
		sharedPost("knitting", "Casting On Step by Step", 7), sharedPost("knitting", "Cozy Cabled Mittens", 8),
		sharedPost("knitting", "Seed Stitch Washcloth", 10), sharedPost("knitting", "Garter Stitch Scarf", 11),
	},
	"sewing": {
		sharedPost("sewing", "Wrap Skirt in One Hour", 1), sharedPost("sewing", "Tote Bag with Pockets", 2),
		sharedPost("sewing", "Pillowcase Dress", 4), sharedPost("sewing", "Pressing Seams Video", 7),
		sharedPost("sewing", "Zipper Pouch", 8), sharedPost("sewing", "Apron With Ruffles", 12),
		sharedPost("sewing", "Quilted Table Runner", 14), sharedPost("sewing", "Reusable Snack Bags", 15),
	},
	"quilting": {
		sharedPost("quilting", "Winter Star Block", 1), sharedPost("quilting", "Nine Patch Baby Quilt", 2),
		sharedPost("quilting", "Table Topper in Reds", 4), sharedPost("quilting", "Scrappy Log Cabin", 10),
		sharedPost("quilting", "Flying Geese Runner", 12), sharedPost("quilting", "Hexagon Pillow", 13),
		sharedPost("quilting", "Rail Fence Throw", 14), sharedPost("quilting", "Postage Stamp Mini", 15),
	},
}

func sharedPost(craft, title string, photo int) candidate {
	return candidate{title: title, photo: fmt.Sprintf("https://irepo.primecp.com/synthetic/%s/%03d.jpg?v=%d", craft, photo, photo)}
}

type payloadRow struct {
	PerDay     int                 `json:"perDay"`
	FromNewest int                 `json:"fromNewest"`
	Date       string              `json:"date"`
	Titles     map[string][]string `json:"titles"`
}

func TestTST097_TheRealShapingSelectsTheTitlesTheSharedPayloadHolds(t *testing.T) {
	var file struct {
		Rows []payloadRow `json:"rows"`
	}
	if err := json.Unmarshal(readTestdata(t, sharedPayload), &file); err != nil {
		t.Fatalf("decoding %s: %v", sharedPayload, err)
	}

	for _, row := range file.Rows {
		date, err := time.Parse(time.DateOnly, row.Date)
		if err != nil {
			t.Fatalf("a row's date %q is not a date: %v", row.Date, err)
		}
		for _, craft := range crafts {
			t.Run(fmt.Sprintf("%s/%d of %d on %s", craft, row.PerDay, row.FromNewest, row.Date), func(t *testing.T) {
				held := row.Titles[craft]
				if len(held) != row.PerDay {
					t.Fatalf("the shared payload holds %d titles for %s, want the row's count of %d", len(held), craft, row.PerDay)
				}
				items := make([]feedItem, 0, len(sharedFeeds[craft]))
				for _, c := range sharedFeeds[craft] {
					items = append(items, feedItem{title: c.title, category: "Projects", photo: photoAt(c.photo)})
				}
				listed, err := candidates(rss(items...))
				if err != nil {
					t.Fatalf("the %s feed does not parse: %v", craft, err)
				}

				got := titlesOf(dayOrder(listed, row.FromNewest, date)[:row.PerDay])

				if !slices.Equal(got, held) {
					t.Errorf("the real shaping selects %q, the shared payload holds %q", got, held)
				}
			})
		}
	}
}

// TST093 and SRS073: the photo address judgement. The integration half, that the walk
// requests the judged address and never the refused one, is the route's.

func TestTST093_AnAddressOffTheImageHostOrNotOverHTTPSIsRefused(t *testing.T) {
	refused := []struct{ name, address string }{
		{"an http scheme", "http://irepo.primecp.com/synthetic/a.jpg"},
		{"a loopback address", "https://127.0.0.1/a.jpg"},
		{"a loopback name", "https://localhost/a.jpg"},
		{"an IPv6 loopback", "https://[::1]/a.jpg"},
		{"a private address", "https://10.0.0.1/a.jpg"},
		{"the image host before an at-sign and another host after it", "https://irepo.primecp.com@evil.example/a.jpg"},
		{"the image host as the user name and a password", "https://irepo.primecp.com:secret@evil.example/a.jpg"},
		{"a user name before the image host itself", "https://someone@irepo.primecp.com/a.jpg"},
		{"the image host followed by another domain", "https://irepo.primecp.com.evil.example/a.jpg"},
		{"a different port", "https://irepo.primecp.com:8443/a.jpg"},
		{"an unrelated host", "https://example.com/a.jpg"},
		{"a public IP literal", "https://93.184.216.34/a.jpg"},
		{"a scheme-relative address", "//irepo.primecp.com/a.jpg"},
		{"a path with no host", "/synthetic/a.jpg"},
		{"an empty address", ""},
		{"text that is no address", "not an address"},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			target, ok := photoTarget(c.address)

			if ok {
				t.Errorf("photoTarget(%q) admitted it as %q, want it refused", c.address, target)
			}
		})
	}
}

func TestTST093_TheImageHostOverHTTPSIsAdmittedAndTheAddressToRequestKeepsItsPathAndQuery(t *testing.T) {
	admitted := []struct{ name, address string }{
		{"a dated path with a query", "https://irepo.primecp.com/synthetic/2026/12/000001/photo_1.jpg?v=1"},
		{"without a query", "https://irepo.primecp.com/synthetic/a.jpg"},
		{"the host in upper case", "https://IREPO.PRIMECP.COM/synthetic/a.jpg?v=1"},
		{"the host in mixed case", "https://Irepo.PrimeCP.com/synthetic/a.jpg?v=1"},
	}
	for _, c := range admitted {
		t.Run(c.name, func(t *testing.T) {
			named, err := url.Parse(c.address)
			if err != nil {
				t.Fatalf("the case's own address %q does not parse: %v", c.address, err)
			}

			target, ok := photoTarget(c.address)

			if !ok {
				t.Fatalf("photoTarget(%q) refused it, want it admitted", c.address)
			}
			got, err := url.Parse(target)
			if err != nil {
				t.Fatalf("the address to request, %q, does not parse: %v", target, err)
			}
			if got.Scheme != "https" {
				t.Errorf("the address to request %q has scheme %q, want https", target, got.Scheme)
			}
			if !strings.EqualFold(got.Host, "irepo.primecp.com") {
				t.Errorf("the address to request %q has host %q, want irepo.primecp.com", target, got.Host)
			}
			if got.Path != named.Path {
				t.Errorf("the address to request %q has path %q, want the feed's %q", target, got.Path, named.Path)
			}
			if got.RawQuery != named.RawQuery {
				t.Errorf("the address to request %q has query %q, want the feed's %q", target, got.RawQuery, named.RawQuery)
			}
		})
	}
}

func TestTST093_TheAddressToRequestIsAdmittedUnchangedWhenJudgedAgain(t *testing.T) {
	first, ok := photoTarget("https://IREPO.PRIMECP.COM/synthetic/a.jpg?v=1")
	if !ok {
		t.Fatal("the image host in upper case was refused")
	}

	second, ok := photoTarget(first)

	if !ok {
		t.Fatalf("the address to request, %q, was refused when judged again", first)
	}
	if second != first {
		t.Errorf("judging the address to request %q again gave %q, want it unchanged", first, second)
	}
}

// TST101 and SRS078: a photo is judged on its bytes.

var (
	jpegBytes = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
	pngBytes  = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D, 'I', 'H', 'D', 'R', 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x02, 0x00, 0x00, 0x00}
)

func TestTST101_AJPEGAndAPNGAreAdmittedAsTheTypeTheirBytesShow(t *testing.T) {
	cases := []struct {
		name     string
		body     []byte
		mimeType string
	}{
		{"a JPEG", jpegBytes, "image/jpeg"},
		{"a PNG", pngBytes, "image/png"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := photoData(c.body)

			if err != nil {
				t.Fatalf("photoData refused %s: %v", c.name, err)
			}
			prefix := "data:" + c.mimeType + ";base64,"
			if !strings.HasPrefix(got, prefix) {
				t.Fatalf("photoData gave %q, want a data: URI beginning %q", got, prefix)
			}
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(got, prefix))
			if err != nil {
				t.Fatalf("the data: URI's payload is not standard base64: %v", err)
			}
			if !bytes.Equal(decoded, c.body) {
				t.Errorf("the data: URI carries %x, want the body's own bytes %x", decoded, c.body)
			}
		})
	}
}

func TestTST101_AnyOtherBodyIsRefused(t *testing.T) {
	refused := []struct {
		name string
		body []byte
	}{
		{"an SVG", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>`)},
		{"an SVG with an XML prolog", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
		{"a WebP", []byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00\x30\x01\x00\x9d\x01\x2a\x01\x00\x01\x00")},
		{"a GIF89a", []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff;")},
		{"a GIF87a", []byte("GIF87a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff;")},
		{"an HTML page", []byte("<!doctype html><title>not a photo</title>")},
		{"an empty body", []byte{}},
		{"a nil body", nil},
		{"a body shorter than a JPEG's opening bytes", jpegBytes[:2]},
		{"a body shorter than a PNG's opening bytes", pngBytes[:7]},
		{"a PNG's opening bytes cut at the signature's first four", pngBytes[:4]},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			got, err := photoData(c.body)

			if err == nil {
				t.Errorf("photoData admitted %s as %q, want it refused", c.name, got)
			}
		})
	}
}

// The feed declares every enclosure image/jpeg; photoData is given the bytes alone.
func TestTST101_ABodyIsJudgedOnItsBytesWhateverTheFeedDeclared(t *testing.T) {
	declaredJPEG := map[string][]byte{"PNG bytes": pngBytes, "WebP bytes": []byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00")}

	gotPNG, errPNG := photoData(declaredJPEG["PNG bytes"])
	_, errWebP := photoData(declaredJPEG["WebP bytes"])

	if errPNG != nil {
		t.Errorf("PNG bytes declared as a JPEG were refused: %v, want them admitted as a PNG", errPNG)
	}
	if !strings.HasPrefix(gotPNG, "data:image/png;base64,") {
		t.Errorf("PNG bytes declared as a JPEG gave %.40q, want a data: URI carrying image/png", gotPNG)
	}
	if errWebP == nil {
		t.Error("WebP bytes declared as a JPEG were admitted, want them refused")
	}
}

// The backend's day, which a photo's hold ends with (SRS085): the start of the
// day in the time's own zone, and the start of the next.

func zone(t *testing.T, name string) *time.Location {
	t.Helper()

	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("loading zone %s: %v", name, err)
	}
	return loc
}

// A day's length is the end less the start, so the rows on the days the clocks
// change hold a 23- and a 25-hour day.
func TestTheBackendDayRunsFromMidnightToTheNextMidnightInTheTimesOwnZone(t *testing.T) {
	newYork := zone(t, "America/New_York")
	at := func(y int, m time.Month, d, h int, loc *time.Location) time.Time { return time.Date(y, m, d, h, 0, 0, 0, loc) }
	cases := []struct {
		name      string
		at        time.Time
		wantStart time.Time
		wantEnd   time.Time
	}{
		{"mid-afternoon in UTC", time.Date(2026, time.December, 10, 15, 4, 5, 123, time.UTC), at(2026, time.December, 10, 0, time.UTC), at(2026, time.December, 11, 0, time.UTC)},
		{"midnight itself, which ends a day later", at(2026, time.December, 10, 0, time.UTC), at(2026, time.December, 10, 0, time.UTC), at(2026, time.December, 11, 0, time.UTC)},
		{"the last instant of a day", time.Date(2026, time.December, 10, 23, 59, 59, 999999999, time.UTC), at(2026, time.December, 10, 0, time.UTC), at(2026, time.December, 11, 0, time.UTC)},
		{"the last day of a year", at(2026, time.December, 31, 12, time.UTC), at(2026, time.December, 31, 0, time.UTC), at(2027, time.January, 1, 0, time.UTC)},
		{"the last day of February in a leap year", at(2028, time.February, 28, 12, time.UTC), at(2028, time.February, 28, 0, time.UTC), at(2028, time.February, 29, 0, time.UTC)},
		{"an ordinary day west of UTC", at(2026, time.December, 10, 15, newYork), at(2026, time.December, 10, 0, newYork), at(2026, time.December, 11, 0, newYork)},
		{"an instant that is still the previous evening west of UTC", at(2026, time.December, 10, 3, time.UTC).In(newYork), at(2026, time.December, 9, 0, newYork), at(2026, time.December, 10, 0, newYork)},
		{"the day the clocks go forward", at(2026, time.March, 8, 12, newYork), at(2026, time.March, 8, 0, newYork), at(2026, time.March, 9, 0, newYork)},
		{"the day the clocks go back", at(2026, time.November, 1, 12, newYork), at(2026, time.November, 1, 0, newYork), at(2026, time.November, 2, 0, newYork)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, end := backendDay(c.at), dayEnd(c.at)

			if !start.Equal(c.wantStart) {
				t.Errorf("backendDay(%s) = %s, want %s", c.at, start, c.wantStart)
			}
			if start.Location().String() != c.at.Location().String() {
				t.Errorf("backendDay(%s) is in zone %s, want the time's own zone %s", c.at, start.Location(), c.at.Location())
			}
			if !end.Equal(c.wantEnd) {
				t.Errorf("dayEnd(%s) = %s, want %s", c.at, end, c.wantEnd)
			}
		})
	}
}

func TestTheBackendDayEndIsTheSameForEveryInstantOfTheDay(t *testing.T) {
	newYork := zone(t, "America/New_York")
	start := time.Date(2026, time.November, 1, 0, 0, 0, 0, newYork)
	end := dayEnd(start)

	for _, offset := range []time.Duration{0, time.Hour, 90 * time.Minute, 2 * time.Hour, 12 * time.Hour, end.Sub(start) - time.Nanosecond} {
		at := start.Add(offset)

		if got := dayEnd(at); !got.Equal(end) {
			t.Errorf("dayEnd(%s) = %s, want %s, the same as for the day's first instant", at, got, end)
		}
		if got := backendDay(at); !got.Equal(start) {
			t.Errorf("backendDay(%s) = %s, want %s, the same as for the day's first instant", at, got, start)
		}
	}
	if next := backendDay(end); !next.Equal(end) {
		t.Errorf("backendDay(%s), the day's end, = %s, want the next day to start there", end, next)
	}
}

// FuzzCandidates drives candidates with feed bodies (`check-fuzz`, docs/CI.md
// § Backend fuzz), seeded from the sample feed and from built feeds, and asserts
// every candidate has a photo address.
func FuzzCandidates(f *testing.F) {
	f.Add(readTestdata(f, sampleFeed))
	f.Add(rss())
	f.Add(rss(
		feedItem{title: "Kept", category: "Knit Hats", photo: photoAt(aPhoto)},
		feedItem{title: "Blank", category: "Knit Hats", photo: photoAt("   ")},
		feedItem{title: "Excluded", category: "Knitting Tutorials", photo: photoAt(aPhoto)},
	))

	f.Fuzz(func(t *testing.T, body []byte) {
		runWithin(t, fuzzHangBudget, "FuzzCandidates", func() error {
			listed, err := candidates(body)
			if err != nil {
				return nil
			}
			for _, c := range listed {
				if strings.TrimSpace(c.photo) == "" {
					return fmt.Errorf("candidate %q has no photo address, want such posts dropped", c.title)
				}
			}
			return nil
		})
	})
}

const fuzzHangBudget = time.Second

// fn runs on its own goroutine: FailNow may be called only from the test's.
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

// Every route test runs in a synctest bubble, so the timeout, the filling time
// and the day's holds pass on the bubble's clock.

// TST094 and SRS074: the bounds the backend admits.

// The bounds SRS074 states, declared here rather than read from the module's own
// constants, so a moved bound fails the bounds table and the fuzz oracle alike.
const (
	mostPerDay     = 16
	mostFromNewest = 50
)

// countAndWindowBounds is each case applied to one craft while the others ask for
// anAdmittedFeed.
var countAndWindowBounds = []struct {
	name       string
	feed       feedRequest
	wantStatus int
}{
	{"a count of 1", feedRequest{PerDay: 1, FromNewest: 1}, http.StatusOK},
	{"a count of 16", feedRequest{PerDay: mostPerDay, FromNewest: mostPerDay}, http.StatusOK},
	{"a window of 50", feedRequest{PerDay: 4, FromNewest: mostFromNewest}, http.StatusOK},
	{"a window equal to the count", feedRequest{PerDay: 7, FromNewest: 7}, http.StatusOK},
	{"a count of 0", feedRequest{PerDay: 0, FromNewest: 30}, http.StatusBadRequest},
	{"a count of 17", feedRequest{PerDay: mostPerDay + 1, FromNewest: mostFromNewest}, http.StatusBadRequest},
	{"a negative count", feedRequest{PerDay: -1, FromNewest: 30}, http.StatusBadRequest},
	{"a window of 51", feedRequest{PerDay: 4, FromNewest: mostFromNewest + 1}, http.StatusBadRequest},
	{"a negative window", feedRequest{PerDay: 4, FromNewest: -1}, http.StatusBadRequest},
	{"a window below the count", feedRequest{PerDay: 5, FromNewest: 4}, http.StatusBadRequest},
}

func rejectionCause(t *testing.T, body string) string {
	t.Helper()

	var rejection struct {
		Cause string `json:"cause"`
	}
	if err := json.Unmarshal([]byte(body), &rejection); err != nil {
		t.Fatalf("the rejection does not decode: %v\n%s", err, body)
	}
	return rejection.Cause
}

// A craft the body leaves out decodes to a count and window of 0, which the
// bounds refuse.
func TestTST094_TheBackendJudgesACraftsCountAndWindowAtAndJustPastTheirBounds(t *testing.T) {
	type bound struct {
		name       string
		body       string
		wantStatus int
	}
	var bounds []bound
	for _, craft := range crafts {
		for _, c := range countAndWindowBounds {
			bounds = append(bounds, bound{craft + "/" + c.name, withFeed(craft, c.feed).encoded(), c.wantStatus})
		}
		bounds = append(bounds, bound{craft + "/left out", bodyLeavingOut(craft), http.StatusBadRequest})
	}
	for _, c := range bounds {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newRouteFixture(t)
				f.failEveryFeed()

				got := f.readBody(c.body)

				if got.status != c.wantStatus {
					t.Fatalf("%s: status = %d, want %d (%s)", c.name, got.status, c.wantStatus, got.body)
				}
				if c.wantStatus == http.StatusOK {
					return
				}
				if cause := rejectionCause(t, got.body); cause != "invalid-parameters" {
					t.Errorf("%s: cause = %q, want %q", c.name, cause, "invalid-parameters")
				}
				if sent := f.source.requestCount(); sent != 0 {
					t.Errorf("%s: %d requests reached the source, want none", c.name, sent)
				}
			})
		})
	}
}

// FuzzValidate drives the module's request judgement with the counts and windows
// a decoded request carries (`check-fuzz`, docs/CI.md § Backend fuzz), seeded from
// the bounds table above, against an oracle spelled from SRS074's own figures.
func FuzzValidate(f *testing.F) {
	for _, c := range countAndWindowBounds {
		f.Add(c.feed.PerDay, c.feed.FromNewest, anAdmittedFeed.PerDay, anAdmittedFeed.FromNewest, anAdmittedFeed.PerDay, anAdmittedFeed.FromNewest)
	}

	f.Fuzz(func(t *testing.T, knittingPerDay, knittingFromNewest, sewingPerDay, sewingFromNewest, quiltingPerDay, quiltingFromNewest int) {
		request := boundary.CraftingRequest{
			Knitting: boundary.CraftingFeedRequest{PerDay: knittingPerDay, FromNewest: knittingFromNewest},
			Sewing:   boundary.CraftingFeedRequest{PerDay: sewingPerDay, FromNewest: sewingFromNewest},
			Quilting: boundary.CraftingFeedRequest{PerDay: quiltingPerDay, FromNewest: quiltingFromNewest},
		}
		runWithin(t, fuzzHangBudget, "FuzzValidate", func() error {
			want := true
			for _, asked := range []boundary.CraftingFeedRequest{request.Knitting, request.Sewing, request.Quilting} {
				if asked.PerDay < 1 || asked.PerDay > mostPerDay || asked.FromNewest < asked.PerDay || asked.FromNewest > mostFromNewest {
					want = false
				}
			}
			err := validate(request)
			if (err == nil) != want {
				return fmt.Errorf("validate(%+v) = %v, want admitted = %t", request, err, want)
			}
			if err != nil && err.Error() == "" {
				return fmt.Errorf("validate(%+v) rejected with an empty message", request)
			}
			return nil
		})
	})
}

// The route's policy.

// The day-end hold governs exactly the photo addresses the judge admits; a feed
// keeps the success and failure holds (SRS085, SRS083, SRS084).
func TestTheConfigHoldsAPhotoUntilTheDayEndsAndLeavesAFeedOnItsHolds(t *testing.T) {
	hold := Config().HoldUntil
	if hold == nil {
		t.Fatal("the route's Config sets no HoldUntil, want photos held until the day ends")
	}
	// Stored late on the 10th in a zone west of UTC, already the 11th in UTC: the day
	// it ends is the one in the stored instant's own zone.
	westOfUTC := time.FixedZone("west of UTC", -5*60*60)
	stored := time.Date(2026, time.December, 10, 22, 4, 5, 0, westOfUTC)
	dayEnds := time.Date(2026, time.December, 11, 0, 0, 0, 0, westOfUTC)
	judged, ok := photoTarget("https://IREPO.PRIMECP.COM/synthetic/a.jpg?v=1")
	if !ok {
		t.Fatal("the case's own photo address was refused by the judge")
	}

	until, governs := hold(judged, stored)

	if !governs {
		t.Errorf("HoldUntil(%q) does not govern a judged photo address, want it held until the day ends", judged)
	} else if !until.Equal(dayEnds) {
		t.Errorf("HoldUntil(%q, %s) = %s, want the end of the day it was stored in, %s", judged, stored, until, dayEnds)
	}
	for _, craft := range crafts {
		if _, governs := hold(feedURL[craft], stored); governs {
			t.Errorf("HoldUntil governs the %s feed %s, want it left on the success and failure holds", craft, feedURL[craft])
		}
	}
	if _, governs := hold("https://"+elsewhereHost+"/synthetic/a.jpg", stored); governs {
		t.Error("HoldUntil governs an address the judge refuses, want only judged photo addresses")
	}
}

// TST104 and SRS080: the filling time against the page's read deadline. The
// figures the check holds the route to are stated here, not read from the route.
func TestTST104_TheFillingTimeFitsInsideThePagesReadDeadlineWithItsReserve(t *testing.T) {
	const (
		sourceWait       = 15 * time.Second
		reserve          = 15 * time.Second
		pageReadDeadline = 35 * time.Second
	)

	if fillBudget < sourceWait {
		t.Errorf("the filling time %s is shorter than the %s the route waits for its source", fillBudget, sourceWait)
	}
	if fillBudget < Config().Timeout {
		t.Errorf("the filling time %s is shorter than the route's declared source wait %s", fillBudget, Config().Timeout)
	}
	if fillBudget+reserve > pageReadDeadline {
		t.Errorf("the filling time %s plus the %s reserve is %s, longer than the page's %s read deadline", fillBudget, reserve, fillBudget+reserve, pageReadDeadline)
	}
}

// TST107, TST108 and TST109: the feed's holds read from the route's declared
// policy against figures stated here. The read cadence is TST107's render half.
func TestTST107_TST108_TST109_TheFeedHoldsMeetTheirStatedFigures(t *testing.T) {
	figures := []struct {
		name  string
		hold  time.Duration
		bound time.Duration
		// longest is true where the bound is the longest the hold may be, false
		// where it is the shortest.
		longest bool
	}{
		{"TST107: the success hold is no longer than a day", Config().SuccessTTL, 24 * time.Hour, true},
		{"TST108: the success hold is no shorter than a day", Config().SuccessTTL, 24 * time.Hour, false},
		{"TST109: the failure window is no shorter than five minutes", Config().NegativeTTL, 5 * time.Minute, false},
	}
	for _, c := range figures {
		t.Run(c.name, func(t *testing.T) {
			if c.longest && c.hold > c.bound {
				t.Errorf("the hold is %s, longer than %s", c.hold, c.bound)
			}
			if !c.longest && c.hold < c.bound {
				t.Errorf("the hold is %s, shorter than %s", c.hold, c.bound)
			}
		})
	}
}

// TST108, SRS083, TST110 and SRS085: within a day, each feed that answered and
// each photo that answered is asked once, across reads at TST110's schedule.
func TestTST108_TST110_AFeedAndAPhotoThatAnsweredAreEachAskedOnceWithinADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		staged := f.stageEveryCraft(3)

		for _, after := range []time.Duration{0, time.Hour, 11 * time.Hour, 12*time.Hour - time.Second} {
			time.Sleep(after)
			f.assertServed(everyCraft(3, 3))
		}

		for _, craft := range crafts {
			if n := f.source.requestsFor(feedURL[craft]); n != 1 {
				t.Errorf("the %s feed was asked %d times across reads within a day, want once", craft, n)
			}
			for _, c := range staged[craft] {
				if n := f.source.requestsFor(c.photo); n != 1 {
					t.Errorf("the photo of %q was requested %d times within a day, want once", c.title, n)
				}
			}
		}
	})
}

// One request per feed across every simultaneous read is also no more than one
// in flight at each feed's host.
func TestTST108_SimultaneousReadsHaveNoMoreThanOneRequestPerFeedInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageEveryCraft(3)
		for _, craft := range crafts {
			f.source.answer(feedURL[craft], stagedAnswer{body: f.feeds[craft], after: 2 * time.Second})
		}
		const readers = 5

		var wg sync.WaitGroup
		for range readers {
			wg.Go(func() { f.read(everyCraft(1, 3)) })
		}
		wg.Wait()

		for _, craft := range crafts {
			if n := f.source.requestsFor(feedURL[craft]); n != 1 {
				t.Errorf("the %s feed was asked %d times by %d simultaneous reads, want once", craft, n, readers)
			}
		}
	})
}

// TST109 and SRS084: a failing feed is asked once within its failure window.
func TestTST109_AFailingFeedIsAskedOnceWithinItsFailureWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.failEveryFeed()
		const reads = 50

		for range reads {
			f.assertServed(everyCraft(1, 3))
			time.Sleep(5 * time.Second)
		}

		for _, craft := range crafts {
			if n := f.source.requestsFor(feedURL[craft]); n != 1 {
				t.Errorf("the failing %s feed was asked %d times over %d reads within its failure window, want once", craft, n, reads)
			}
		}
	})
}

// TST110 and SRS085: photo requests within one read are one at a time.
func TestTST110_PhotoRequestsWithinOneReadAreNeverConcurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		for craft, staged := range f.stageEveryCraft(3) {
			for i, c := range staged {
				f.source.answer(c.photo, stagedAnswer{body: jpegNumbered(craft, i), after: time.Second})
			}
		}

		f.assertServed(everyCraft(3, 3))

		if asked := len(f.source.requestsTo(imageHostName)); asked < 2 {
			t.Fatalf("the read requested %d photos, want several, so that an overlap could show", asked)
		}
		if most := f.source.mostInFlightAt(imageHostName); most != 1 {
			t.Errorf("the image host had %d photo requests in flight at once within one read, want one at a time", most)
		}
	})
}

// TST093, SRS073, TST099 and SRS076: the walk passes a photo on a refused host
// over for the next candidate without contacting that host, and requests the
// judged address. The refused host is staged to answer, so a request to it would
// carry its photo rather than fail unseen.
func TestTST093_TST099_TheWalkPassesOverARefusedPhotoHostWithoutContactingItAndRequestsTheJudgedAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		refused := feedItem{title: "Knitting project on another host", photo: photoAt("https://" + elsewhereHost + "/synthetic/refused.jpg")}
		admitted := feedItem{title: "Knitting project from the image host", photo: photoAt("https://IREPO.PRIMECP.COM/synthetic/admitted.jpg?v=2")}
		judged, ok := photoTarget(*admitted.photo)
		if !ok {
			t.Fatalf("the judge refused the case's own admitted address %q", *admitted.photo)
		}
		f.stageFeed("knitting", rss(refused, admitted))
		f.source.answer(*refused.photo, stagedAnswer{body: jpegNumbered("refused", 0)})
		f.source.answer(judged, stagedAnswer{body: jpegNumbered("knitting", 0)})
		request := f.onlyKnitting(1, 2)
		if order := f.todaysOrder("knitting", 2); order[0].title != refused.title {
			t.Fatalf("the day's order puts %q first, so the case would pass nothing over; re-title the staged items", order[0].title)
		}

		got := f.assertServed(request)

		if contacted := f.source.requestsTo(elsewhereHost); len(contacted) != 0 {
			t.Errorf("the refused host received %d requests, want none: first %s", len(contacted), contacted[0].url)
		}
		var asked []string
		for _, r := range f.source.requestsTo(imageHostName) {
			asked = append(asked, r.url)
		}
		if !slices.Equal(asked, []string{judged}) {
			t.Errorf("the image host was asked for %q, want only the judged address %q", asked, judged)
		}
		if titles := got.payload.titles("knitting"); !slices.Equal(titles, []string{admitted.title}) {
			t.Errorf("a photo on a refused host: knitting carries %q, want the next candidate %q", titles, admitted.title)
		}
	})
}

// TST099 and SRS076: a failed photo is passed over for the next candidate.

func TestTST099_AFailedPhotoIsPassedOverForTheNextCandidate(t *testing.T) {
	cases := []struct {
		name string
		// fail stages the first candidate's photo to fail one way.
		fail func(f *routeFixture, first candidate)
	}{
		{"by status", func(f *routeFixture, first candidate) {
			f.source.answer(first.photo, stagedAnswer{status: http.StatusNotFound})
		}},
		{"by a refused type", func(f *routeFixture, first candidate) {
			f.source.answer(first.photo, stagedAnswer{body: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>`)})
		}},
		{"by being one byte over the route's size ceiling", func(f *routeFixture, first candidate) {
			over := make([]byte, Config().MaxBytes+1)
			copy(over, jpegBytes)
			f.source.answer(first.photo, stagedAnswer{body: over})
		}},
		{"by the image host redirecting to another host", func(f *routeFixture, first candidate) {
			elsewhere := "https://" + elsewhereHost + "/synthetic/redirected.jpg"
			f.source.answer(first.photo, stagedAnswer{status: http.StatusFound, location: elsewhere})
			f.source.answer(elsewhere, stagedAnswer{body: jpegNumbered("redirected", 0)})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newRouteFixture(t)
				staged := f.stageProjects("knitting", 2)
				request := f.onlyKnitting(1, 2)
				order := f.todaysOrder("knitting", 2)
				first, next := order[0], order[1]
				c.fail(f, first)

				got := f.assertServed(request)

				if titles := got.payload.titles("knitting"); !slices.Equal(titles, []string{next.title}) {
					t.Fatalf("a photo failing %s: knitting carries %q, want the next candidate %q", c.name, titles, next.title)
				}
				wantPhoto := dataURIOf(jpegNumbered("knitting", slices.Index(staged, next)))
				if photo := got.payload.photoOf(next.title); photo != wantPhoto {
					t.Errorf("the next candidate's photo is %.60q…, want its own staged JPEG", photo)
				}
				if contacted := f.source.requestsTo(elsewhereHost); len(contacted) != 0 {
					t.Errorf("another host received %d requests, want none", len(contacted))
				}
			})
		})
	}
}

func TestTST099_TwoReadsInOneDayAgainstTheSameHeldFeedCarryTheSameSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageEveryCraft(8)
		request := everyCraft(3, 8)

		first := f.assertServed(request)
		time.Sleep(9 * time.Hour)
		second := f.assertServed(request)

		for _, craft := range crafts {
			a, b := first.payload.titles(craft), second.payload.titles(craft)
			if len(a) != 3 {
				t.Errorf("the first read carries %d %s projects, want the count of 3", len(a), craft)
			}
			if !slices.Equal(a, b) {
				t.Errorf("%s: the first read carries %q, a later read the same day %q, want the same set", craft, a, b)
			}
		}
	})
}

// The refused candidate keeps its slot: a later candidate whose photo is already
// held does not fill it in that read, and a later read carries the refused one
// once the limit has room. Knitting's day order is A then B, B first in the feed's
// document order; a window of one fetches B, the other crafts' failing photos
// empty the bucket, and a window of two then meets the limit at A.
func TestTST099_APhotoTheRateLimitRefusedEndsThatReadsFilling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageFeed("knitting", rss(
			feedItem{title: "Knitting project first", photo: photoAt("https://" + imageHostName + "/synthetic/knitting/first.jpg")},
			feedItem{title: "Knitting project second", photo: photoAt("https://" + imageHostName + "/synthetic/knitting/second.jpg")},
		))
		knitting := f.candidatesOf("knitting")
		for i, c := range knitting {
			f.source.answer(c.photo, stagedAnswer{body: jpegNumbered("knitting", i)})
		}
		heldFirst, refusedFirst := knitting[0], knitting[1]
		if order := f.todaysOrder("knitting", 2); order[0] != refusedFirst {
			t.Fatalf("the day's order puts %q first, so the refused candidate would not come ahead of the held one; re-title the staged items", order[0].title)
		}
		const window = 50
		for _, craft := range []string{"sewing", "quilting"} {
			for _, c := range f.stageProjects(craft, window) {
				f.source.answer(c.photo, stagedAnswer{status: http.StatusNotFound})
			}
		}
		request := func(knittingWindow int) craftingRequest {
			return craftingRequest{
				Knitting: feedRequest{PerDay: 1, FromNewest: knittingWindow},
				Sewing:   feedRequest{PerDay: 1, FromNewest: window},
				Quilting: feedRequest{PerDay: 1, FromNewest: window},
			}
		}
		tokens := Config().Burst - len(crafts) - 1
		if 2*window <= tokens {
			t.Fatalf("the staged feeds name %d failing photos, no more than the %d tokens left after the feeds and the first photo, so the limit would never refuse one", 2*window, tokens)
		}
		first := f.assertServed(request(1))
		if titles := first.payload.titles("knitting"); !slices.Equal(titles, []string{heldFirst.title}) {
			t.Fatalf("the first read carries %q for knitting, want the one candidate in its window, %q", titles, heldFirst.title)
		}
		askedAfterFirst := len(f.source.requestsTo(imageHostName))
		if askedAfterFirst != 1+tokens {
			t.Fatalf("the first read sent %d photo requests, want the %d that leave the bucket empty", askedAfterFirst, 1+tokens)
		}

		refused := f.assertServed(request(2))
		askedAfterRefused := len(f.source.requestsTo(imageHostName))
		time.Sleep(time.Minute)
		later := f.assertServed(request(2))

		if titles := refused.payload.titles("knitting"); len(titles) != 0 {
			t.Errorf("the read the rate limit refused carries %q for knitting, want none: the refused candidate keeps its slot and a later held photo does not fill it", titles)
		}
		if askedAfterRefused != askedAfterFirst {
			t.Errorf("the refused read sent %d photo requests, want none", askedAfterRefused-askedAfterFirst)
		}
		if titles := later.payload.titles("knitting"); !slices.Equal(titles, []string{refusedFirst.title}) {
			t.Errorf("a read once the limit has room carries %q for knitting, want the refused candidate %q", titles, refusedFirst.title)
		}
	})
}

// TST098 and SRS076: the route's choice follows the backend's local day. A
// synctest bubble starts at midnight UTC, so in a zone west of UTC the local day
// turns six hours in. The test sets time.Local for its own duration, the one
// place outside TestMain that does; the package runs no test in parallel.
func TestTST098_ARoutesChoiceIsMadeAfreshWhenTheBackendDayChanges(t *testing.T) {
	zones := []struct {
		name string
		zone string
		// anHourBeforeMidnight is how far into the bubble local midnight is an hour
		// away.
		anHourBeforeMidnight time.Duration
	}{
		{"in UTC", "UTC", 23 * time.Hour},
		{"west of UTC", "America/Chicago", 5 * time.Hour},
	}
	for _, z := range zones {
		t.Run(z.name, func(t *testing.T) {
			pinned := time.Local
			time.Local = zone(t, z.zone)
			t.Cleanup(func() { time.Local = pinned })

			synctest.Test(t, func(t *testing.T) {
				f := newRouteFixture(t)
				const count, window = 3, 8
				f.stageProjects("knitting", window)
				request := f.onlyKnitting(count, window)
				time.Sleep(z.anHourBeforeMidnight)
				before := titlesOf(f.todaysOrder("knitting", window)[:count])

				first := f.assertServed(request)
				time.Sleep(2 * time.Hour)
				after := titlesOf(f.todaysOrder("knitting", window)[:count])
				if slices.Equal(before, after) {
					t.Fatalf("the two days' orders both choose %q, so the case would prove nothing; re-title the staged items", before)
				}
				second := f.assertServed(request)

				if got := first.payload.titles("knitting"); !slices.Equal(got, before) {
					t.Errorf("the read an hour before local midnight carries %q, want the local day's choice %q", got, before)
				}
				if got := second.payload.titles("knitting"); !slices.Equal(got, after) {
					t.Errorf("the read an hour after local midnight, on the same held feed, carries %q, want the new local day's choice %q", got, after)
				}
			})
		})
	}
}

// TST102 and SRS079: the payload's shape and the interleave by position.

// A project's entry carries its title and its photo and no message; a failure's
// carries its message and no title or photo. The route interleaves the crafts in
// knitting, sewing, quilting order.
func TestTST102_AnEntryCarriesAProjectOrAFailureWithWhy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageProjects("knitting", 2)
		f.failFeed("sewing", http.StatusInternalServerError)
		f.stageProjects("quilting", 2)
		knitting, quilting := f.todaysOrder("knitting", 2), f.todaysOrder("quilting", 2)
		want := []string{knitting[0].title, "failure: " + failureMessage["sewing"], quilting[0].title, knitting[1].title, quilting[1].title}

		got := f.assertServed(everyCraft(2, 2))

		if sequence := got.payload.sequence(); !slices.Equal(sequence, want) {
			t.Errorf("the payload's entries are\n  %q\nwant\n  %q", sequence, want)
		}
		for i, e := range got.payload.Entries {
			if e.Available {
				if e.Title == nil || *e.Title == "" {
					t.Errorf("entry %d is a project without a title: %+v", i, e)
				}
				if e.Photo == nil || !strings.HasPrefix(*e.Photo, "data:image/jpeg;base64,") {
					t.Errorf("entry %d is a project without a data: photo: %+v", i, e)
				}
				if e.Message != nil {
					t.Errorf("entry %d is a project carrying a message %q, want none", i, *e.Message)
				}
				continue
			}
			if e.Title != nil {
				t.Errorf("entry %d is a failure carrying a title %q, want none", i, *e.Title)
			}
			if e.Photo != nil {
				t.Errorf("entry %d is a failure carrying a photo, want none", i)
			}
		}
	})
}

func TestTST102_CraftsAreInterleavedByPositionWithAFailureTakingOneEntry(t *testing.T) {
	text := func(s string) *string { return &s }
	project := func(c candidate) boundary.CraftingEntry {
		return boundary.CraftingEntry{Available: true, Title: text(c.title), Photo: text("data:image/jpeg;base64,AA==")}
	}
	failure := func(s string) boundary.CraftingEntry {
		return boundary.CraftingEntry{Available: false, Message: text(s)}
	}
	knitting := []boundary.CraftingEntry{project(sharedFeeds["knitting"][0]), project(sharedFeeds["knitting"][1]), project(sharedFeeds["knitting"][2])}
	sewing := []boundary.CraftingEntry{failure(failureMessage["sewing"])}
	quilting := []boundary.CraftingEntry{project(sharedFeeds["quilting"][0]), project(sharedFeeds["quilting"][1])}
	want := []boundary.CraftingEntry{knitting[0], sewing[0], quilting[0], knitting[1], quilting[1], knitting[2]}

	got := interleave(knitting, sewing, quilting)

	if !reflect.DeepEqual(got, want) {
		t.Errorf("the interleave is\n%s\nwant\n%s", describeEntries(got), describeEntries(want))
	}
}

func describeEntries(es []boundary.CraftingEntry) string {
	var b strings.Builder
	for _, e := range es {
		switch {
		case e.Title != nil:
			b.WriteString("  " + *e.Title + "\n")
		case e.Message != nil:
			b.WriteString("  failure: " + *e.Message + "\n")
		default:
			b.WriteString("  <empty>\n")
		}
	}
	return b.String()
}

// TST103 and SRS080: the read's filling stops on time against a slow source.

// The first photo answers slowly, the second never answers: the read stops
// waiting when the filling time is spent, not at the photo's own timeout, starts
// no photo after that, and carries the photo it filled.
func TestTST103_TheFillingStopsWhenItsTimeIsSpentAndCarriesWhatItFilled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		staged := f.stageProjects("knitting", 3)
		request := f.onlyKnitting(3, 3)
		order := f.todaysOrder("knitting", 3)
		slow, stalled := order[0], order[1]
		f.source.answer(slow.photo, stagedAnswer{body: jpegNumbered("knitting", slices.Index(staged, slow)), after: 8 * time.Second})
		f.source.answer(stalled.photo, stagedAnswer{hang: true})
		// The stalled photo's flight outlives the read; the bubble ends only once it has timed out.
		t.Cleanup(func() { time.Sleep(Config().Timeout) })

		got := f.assertServed(request)

		if got.took != fillBudget {
			t.Errorf("the read answered after %s, want when its %s filling time was spent", got.took, fillBudget)
		}
		for _, r := range f.source.requestsTo(imageHostName) {
			if !r.at.Before(got.started.Add(fillBudget)) {
				t.Errorf("a photo request for %s started %s into the read, after its %s filling time was spent", r.url, r.at.Sub(got.started), fillBudget)
			}
		}
		if titles := got.payload.titles("knitting"); !slices.Equal(titles, []string{slow.title}) {
			t.Errorf("the read carries %q for knitting, want the photo it filled, %q", titles, slow.title)
		}
	})
}

// The first candidate's photo never answers, so its own timeout ends it inside
// the filling time. That read requests no further photo; a later read steps past
// the held timeout and requests the next candidate.
func TestTST103_TheFirstRealTimeoutEndsTheReadsFillingAndALaterReadTakesTheNextCandidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageProjects("knitting", 2)
		request := f.onlyKnitting(1, 2)
		order := f.todaysOrder("knitting", 2)
		timedOut, next := order[0], order[1]
		f.source.answer(timedOut.photo, stagedAnswer{hang: true})
		if Config().Timeout >= fillBudget {
			t.Fatalf("the source wait %s is not inside the filling time %s, so no real timeout can end a fill", Config().Timeout, fillBudget)
		}

		f.assertServed(request)
		askedInFirst := f.source.requestsFor(next.photo)
		time.Sleep(time.Minute)
		later := f.assertServed(request)

		if askedInFirst != 0 {
			t.Errorf("the read whose photo timed out requested the next candidate %d times, want none: the timeout ends that read's filling", askedInFirst)
		}
		if n := f.source.requestsFor(next.photo); n != 1 {
			t.Errorf("the next candidate was requested %d times across both reads, want once, by the later read", n)
		}
		if n := f.source.requestsFor(timedOut.photo); n != 1 {
			t.Errorf("the timed-out photo was requested %d times, want once: the later read finds its failure held", n)
		}
		if titles := later.payload.titles("knitting"); !slices.Equal(titles, []string{next.title}) {
			t.Errorf("the later read carries %q for knitting, want the next candidate %q", titles, next.title)
		}
	})
}

// TST105 and SRS081: one craft's feed failing leaves the others unchanged.
func TestTST105_OneCraftsFeedFailingByStatusOrByParseLeavesTheOtherCraftsUnchanged(t *testing.T) {
	failures := []struct {
		name  string
		stage func(f *routeFixture)
	}{
		{"by status", func(f *routeFixture) { f.failFeed("sewing", http.StatusInternalServerError) }},
		{"by parse", func(f *routeFixture) {
			f.source.answer(sewingFeedURL, stagedAnswer{body: []byte("this is not a feed")})
		}},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				request := everyCraft(3, 5)
				answering := newRouteFixture(t)
				answering.stageEveryCraft(5)
				baseline := answering.assertServed(request)
				for _, craft := range crafts {
					if n := len(baseline.payload.titles(craft)); n != 3 {
						t.Fatalf("the baseline read carries %d %s projects, want the count of 3", n, craft)
					}
				}
				f := newRouteFixture(t)
				f.stageEveryCraft(5)
				c.stage(f)

				got := f.assertServed(request)

				if failed := got.payload.failures(); !slices.Equal(failed, []string{failureMessage["sewing"]}) {
					t.Errorf("the sewing feed failing %s: the failure entries are %q, want only %q", c.name, failed, failureMessage["sewing"])
				}
				if titles := got.payload.titles("sewing"); len(titles) != 0 {
					t.Errorf("the failed sewing feed carries projects %q, want none", titles)
				}
				for _, craft := range []string{"knitting", "quilting"} {
					want, have := baseline.payload.titles(craft), got.payload.titles(craft)
					if !slices.Equal(have, want) {
						t.Errorf("%s carries %q beside the failed sewing feed, want %q as when every feed answers", craft, have, want)
					}
					for _, title := range want {
						if got.payload.photoOf(title) != baseline.payload.photoOf(title) {
							t.Errorf("%q carries a different photo beside the failed sewing feed", title)
						}
					}
				}
			})
		})
	}
}

// TST106 and SRS081: a feed over the size ceiling fails its craft alone. The row
// at the ceiling is the control that proves the padding keeps the feed a feed.
func TestTST106_AFeedOneByteOverTheSizeCeilingFailsThatCraftAlone(t *testing.T) {
	sizes := []struct {
		name           string
		size           int
		sewingProjects int
		failures       []string
	}{
		{"one byte over the ceiling", int(Config().MaxBytes) + 1, 0, []string{failureMessage["sewing"]}},
		{"at the ceiling", int(Config().MaxBytes), 2, nil},
	}
	for _, c := range sizes {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newRouteFixture(t)
				f.stageEveryCraft(3)
				f.source.answer(sewingFeedURL, stagedAnswer{body: padFeed(t, f.feeds["sewing"], c.size)})

				got := f.assertServed(everyCraft(2, 3))

				if failed := got.payload.failures(); !slices.Equal(failed, c.failures) {
					t.Errorf("a sewing feed %s: the failure entries are %q, want %q", c.name, failed, c.failures)
				}
				if titles := got.payload.titles("sewing"); len(titles) != c.sewingProjects {
					t.Errorf("a sewing feed %s carries %q, want %d projects", c.name, titles, c.sewingProjects)
				}
				for _, craft := range []string{"knitting", "quilting"} {
					if titles := got.payload.titles(craft); len(titles) != 2 {
						t.Errorf("%s carries %q beside a sewing feed %s, want its 2 projects", craft, titles, c.name)
					}
				}
			})
		})
	}
}

// padFeed lengthens feed to size bytes with whitespace before its closing tag, so
// it still parses as the same feed.
func padFeed(t *testing.T, feed []byte, size int) []byte {
	t.Helper()

	const closing = "</channel></rss>"
	body := bytes.TrimSuffix(feed, []byte(closing))
	padding := size - len(body) - len(closing)
	if padding < 0 {
		t.Fatalf("the staged feed is %d bytes, already longer than the %d it is to be padded to", len(feed), size)
	}
	return slices.Concat(body, bytes.Repeat([]byte(" "), padding), []byte(closing))
}

// TST116 and SRS079: a craft with no chosen project's photo held is that feed's
// failure.

func TestTST116_ACraftWhoseEveryCandidateIsPassedOverIsCarriedAsItsFeedsFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		staged := f.stageEveryCraft(3)
		for _, c := range staged["sewing"] {
			f.source.answer(c.photo, stagedAnswer{status: http.StatusNotFound})
		}

		got := f.assertServed(everyCraft(2, 3))

		if failed := got.payload.failures(); !slices.Equal(failed, []string{failureMessage["sewing"]}) {
			t.Errorf("a craft whose every photo failed: the failure entries are %q, want only %q", failed, failureMessage["sewing"])
		}
		if titles := got.payload.titles("knitting"); len(titles) != 2 {
			t.Errorf("knitting carries %q beside the failed sewing photos, want its 2 projects", titles)
		}
	})
}

// Knitting's photo is filled first; sewing's never answers and its own timeout
// ends the filling before any quilting photo is requested.
func TestTST116_ACraftTheColdReadsFillingNeverReachedIsCarriedAsItsFeedsFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		staged := f.stageEveryCraft(1)
		f.source.answer(staged["sewing"][0].photo, stagedAnswer{hang: true})

		got := f.assertServed(everyCraft(1, 1))

		if n := f.source.requestsFor(staged["quilting"][0].photo); n != 0 {
			t.Fatalf("the quilting photo was requested %d times, want none: the filling ended at sewing's timeout", n)
		}
		if failed := got.payload.failures(); !slices.Contains(failed, failureMessage["quilting"]) {
			t.Errorf("a craft the filling never reached: the failure entries are %q, want %q among them", failed, failureMessage["quilting"])
		}
		if titles := got.payload.titles("knitting"); len(titles) != 1 {
			t.Errorf("knitting carries %q, want the one project whose photo was filled", titles)
		}
	})
}

// Once a read's filling has ended, the read still carries every photo already
// held, including those of slots its walk never reached. The first read holds
// both quilting photos; the second stops at sewing's second slot, which comes
// before quilting's second in the walk, and still carries that quilting photo.
func TestTST116_AReadWhoseFillingEndedStillCarriesThePhotosAlreadyHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageProjects("knitting", 1)
		f.stageProjects("sewing", 2)
		quilting := f.stageProjects("quilting", 2)
		first := f.assertServed(craftingRequest{
			Knitting: feedRequest{PerDay: 1, FromNewest: 1},
			Sewing:   feedRequest{PerDay: 1, FromNewest: 2},
			Quilting: feedRequest{PerDay: 2, FromNewest: 2},
		})
		if held := first.payload.titles("quilting"); len(held) != 2 {
			t.Fatalf("the first read carries quilting %q, want both its photos held", held)
		}
		stalled := f.todaysOrder("sewing", 2)[1]
		f.source.answer(stalled.photo, stagedAnswer{hang: true})

		got := f.assertServed(craftingRequest{
			Knitting: feedRequest{PerDay: 1, FromNewest: 1},
			Sewing:   feedRequest{PerDay: 2, FromNewest: 2},
			Quilting: feedRequest{PerDay: 2, FromNewest: 2},
		})

		if n := f.source.requestsFor(stalled.photo); n != 1 {
			t.Fatalf("sewing's second photo was requested %d times, want once, its timeout ending the filling", n)
		}
		want := titlesOf(quilting)
		have := got.payload.titles("quilting")
		slices.Sort(want)
		slices.Sort(have)
		if !slices.Equal(have, want) {
			t.Errorf("the read whose filling ended carries quilting %q, want both held photos %q", have, want)
		}
	})
}
