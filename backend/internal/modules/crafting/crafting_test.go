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
// zone cases build their own zones.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

// Hand-written feeds, one per craft, with synthetic titles and photo addresses.
// knitting.xml's pubDates disagree with document order, so an order taken from
// dates is told apart from one taken from the document.
const (
	knittingFeed = "testdata/knitting.xml"
	sewingFeed   = "testdata/sewing.xml"
	quiltingFeed = "testdata/quilting.xml"
)

// The titles each hand-written feed leaves as candidates, in document order: items
// with a photo and no excluded category.
var (
	knittingCandidates = []string{
		"Hourglass Cable Stitch", "Early Morning Hat", "Snowman Christmas Beanie",
		"Lacy Spring Shawl", "Casting On Step by Step", "Cozy Cabled Mittens",
		"Seed Stitch Washcloth", "Garter Stitch Scarf", "Fair Isle Headband",
		"Textured Baby Blanket", "Slouchy Beanie", "Ribbed Socks & Boot Cuffs",
	}
	sewingCandidates = []string{
		"Wrap Skirt in One Hour", "Tote Bag with Pockets", "Pillowcase Dress",
		"Pressing Seams Video", "Zipper Pouch", "Apron With Ruffles",
		"Quilted Table Runner", "Reusable Snack Bags", "Fleece Neck Warmer",
	}
	quiltingCandidates = []string{
		"Winter Star Block", "Nine Patch Baby Quilt", "Table Topper in Reds",
		"Scrappy Log Cabin", "Flying Geese Runner", "Hexagon Pillow",
		"Rail Fence Throw", "Postage Stamp Mini", "Churn Dash Table Mat",
	}
)

// The excluded categories, literally, from the module's requirement for them
// (PR #662's list): a deliberate pin, so a category dropped from the module's own
// list fails here.
var excludedCategories = []string{
	"Knitting Tutorials", "Tips for Knitting", "Knitting Companies", "Knitting for Charity", "Knitting Collections",
	"Sewing Tips and Tricks", "Basics and Tutorials", "Reference Information", "Sewing Charity List", "Sewing Company Profiles", "Sewing Designers",
	"Beginner Basics", "Techniques & Videos", "Quilt Companies", "Organizing", "Quilt for Charity", "Monthly Quilting Favorites",
}

func readTestdata(t *testing.T, path string) []byte {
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

func candidatesOf(t *testing.T, path string) []candidate {
	t.Helper()

	cs, err := candidates(readTestdata(t, path))
	if err != nil {
		t.Fatalf("candidates(%s) returned an error: %v", path, err)
	}
	return cs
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

func day(d int) time.Time { return time.Date(2026, time.December, d, 0, 0, 0, 0, time.UTC) }

// TST100 and SRS077.

func TestTST100_TheHandWrittenFeedsLeaveTheProjectsWithAPhotoOutsideTheExcludedCategories(t *testing.T) {
	feeds := []struct {
		craft string
		path  string
		want  []string
	}{
		{"knitting", knittingFeed, knittingCandidates},
		{"sewing", sewingFeed, sewingCandidates},
		{"quilting", quiltingFeed, quiltingCandidates},
	}
	for _, f := range feeds {
		t.Run(f.craft, func(t *testing.T) {
			got := candidatesOf(t, f.path)

			if !slices.Equal(titlesOf(got), f.want) {
				t.Errorf("the %s candidates, in document order, are\n  %q\nwant\n  %q", f.craft, titlesOf(got), f.want)
			}
		})
	}
}

func TestTST100_TheCandidateCarriesTheTitleAndThePhotoAddressTheFeedNames(t *testing.T) {
	got := candidatesOf(t, knittingFeed)

	first := got[0]
	if first.title != "Hourglass Cable Stitch" {
		t.Errorf("the first candidate's title is %q, want %q", first.title, "Hourglass Cable Stitch")
	}
	if want := "https://irepo.primecp.com/synthetic/knitting/001.jpg?v=1"; first.photo != want {
		t.Errorf("the first candidate's photo is %q, want the first enclosure's url %q", first.photo, want)
	}
}

func TestTST100_AnItemWithNoUsablePhotoIsDropped(t *testing.T) {
	cases := []struct {
		name  string
		photo *string
	}{
		{"no enclosure", nil},
		{"an empty url", photoAt("")},
		{"a blank url", photoAt("   ")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			feed := rss(
				feedItem{title: "Kept", category: "Knit Hats", photo: photoAt(aPhoto)},
				feedItem{title: "Dropped", category: "Knit Hats", photo: c.photo},
			)

			got, err := candidates(feed)

			if err != nil {
				t.Fatalf("candidates returned an error: %v", err)
			}
			if want := []string{"Kept"}; !slices.Equal(titlesOf(got), want) {
				t.Errorf("candidates are %q, want %q", titlesOf(got), want)
			}
		})
	}
}

func TestTST100_AnItemInAnExcludedCategoryIsDropped(t *testing.T) {
	for _, category := range excludedCategories {
		t.Run(category, func(t *testing.T) {
			feed := rss(
				feedItem{title: "Kept", category: "Knit Hats", photo: photoAt(aPhoto)},
				feedItem{title: "Dropped", category: category, photo: photoAt(aPhoto)},
			)

			got, err := candidates(feed)

			if err != nil {
				t.Fatalf("candidates returned an error: %v", err)
			}
			if want := []string{"Kept"}; !slices.Equal(titlesOf(got), want) {
				t.Errorf("a post filed under %q left candidates %q, want %q", category, titlesOf(got), want)
			}
		})
	}
}

func TestTST100_APostFiledUnderAKeptAndAnExcludedCategoryIsDroppedWhicheverComesFirst(t *testing.T) {
	const kept = "Knit Hats"
	const excluded = "Knitting Tutorials"
	orders := []struct {
		name  string
		first string
		also  string
	}{
		{"the excluded category last", kept, excluded},
		{"the excluded category first", excluded, kept},
	}
	for _, o := range orders {
		t.Run(o.name, func(t *testing.T) {
			feed := rss(
				feedItem{title: "Kept", category: kept, photo: photoAt(aPhoto)},
				feedItem{title: "Dropped", category: o.first, alsoIn: []string{o.also}, photo: photoAt(aPhoto)},
			)

			got, err := candidates(feed)

			if err != nil {
				t.Fatalf("candidates returned an error: %v", err)
			}
			if want := []string{"Kept"}; !slices.Equal(titlesOf(got), want) {
				t.Errorf("a post filed under %q and %q left candidates %q, want %q", kept, excluded, titlesOf(got), want)
			}
		})
	}
}

func TestTST100_TheMatchIsCaseFoldedAndTrimmed(t *testing.T) {
	spellings := []string{"KNITTING TUTORIALS", "knitting tutorials", "  Knitting Tutorials  ", "TECHNIQUES & VIDEOS"}
	for _, category := range spellings {
		t.Run(category, func(t *testing.T) {
			feed := rss(feedItem{title: "Dropped", category: category, photo: photoAt(aPhoto)})

			got, err := candidates(feed)

			if err != nil {
				t.Fatalf("candidates returned an error: %v", err)
			}
			if len(got) != 0 {
				t.Errorf("a post filed under the spelling %q left candidates %q, want none", category, titlesOf(got))
			}
		})
	}
}

func TestTST100_ASimilarCategoryTheModuleDoesNotNameIsKept(t *testing.T) {
	similar := []string{
		"Knitting Video Tutorials",
		"Sewing Video Tutorials",
		"Knitting Tutorials Extra",
		"Advanced Knitting Tutorials",
		"Tutorials",
		"Knitting",
	}
	for _, category := range similar {
		t.Run(category, func(t *testing.T) {
			feed := rss(feedItem{title: "Kept", category: category, photo: photoAt(aPhoto)})

			got, err := candidates(feed)

			if err != nil {
				t.Fatalf("candidates returned an error: %v", err)
			}
			if want := []string{"Kept"}; !slices.Equal(titlesOf(got), want) {
				t.Errorf("a post filed under %q left candidates %q, want %q", category, titlesOf(got), want)
			}
		})
	}
}

func TestTST100_ADecodedTitleIsTheTextTheFeedSpells(t *testing.T) {
	got := candidatesOf(t, knittingFeed)

	titles := titlesOf(got)
	if !slices.Contains(titles, "Ribbed Socks & Boot Cuffs") {
		t.Errorf("the title written with an XML entity decoded to none of %q, want %q among them", titles, "Ribbed Socks & Boot Cuffs")
	}
}

func TestTST100_AFeedThatDoesNotDecodeAsXMLIsAnError(t *testing.T) {
	good := readTestdata(t, knittingFeed)
	bodies := map[string][]byte{
		"empty":     {},
		"text":      []byte("this is not a feed"),
		"truncated": good[:len(good)/2],
		"unclosed":  []byte(`<rss version="2.0"><channel><item><title>x</title>`),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			got, err := candidates(body)

			if err == nil {
				t.Errorf("candidates returned %q and no error for a body that is not the feed's XML", titlesOf(got))
			}
		})
	}
}

func TestTST100_AFeedWithNoItemsHasNoCandidatesAndIsNotAnError(t *testing.T) {
	got, err := candidates(rss())

	if err != nil {
		t.Fatalf("candidates returned an error for a feed that decodes: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("candidates are %q, want none", titlesOf(got))
	}
}

// TST098 and SRS076: the choice for a date.

func TestTST098_NewestMeansDocumentOrderNotDate(t *testing.T) {
	got := candidatesOf(t, knittingFeed)

	titles := titlesOf(got)
	if titles[3] != "Lacy Spring Shawl" {
		t.Errorf("the undated post inside the window is candidate %q at position 4, want it kept there, in document order", titles[3])
	}
	if titles[6] != "Seed Stitch Washcloth" {
		t.Errorf("the post carrying the newest date is candidate %q at position 7, want it left at its document position", titles[6])
	}
}

func TestTST098_AnItemWhoseDateIsNotADateIsStillACandidate(t *testing.T) {
	got := candidatesOf(t, knittingFeed)

	if !slices.Contains(titlesOf(got), "Fair Isle Headband") {
		t.Errorf("candidates %q lack the post whose pubDate reads %q, want it kept: dates are never read", titlesOf(got), "not a date")
	}
}

func TestTST098_TheSameFeedWindowAndDateGiveTheSameOrder(t *testing.T) {
	feed := candidatesOf(t, knittingFeed)

	first := dayOrder(feed, 5, day(10))
	second := dayOrder(slices.Clone(feed), 5, day(10))

	if !slices.Equal(titlesOf(first), titlesOf(second)) {
		t.Errorf("the same feed, window and date gave %q and then %q", titlesOf(first), titlesOf(second))
	}
}

func TestTST098_DifferentDatesGiveDifferentChoicesWhereTheWindowIsLargerThanTheCount(t *testing.T) {
	const count, window = 2, 5
	feed := candidatesOf(t, knittingFeed)

	choices := map[string]bool{}
	for d := 1; d <= 31; d++ {
		choices[strings.Join(titlesOf(dayOrder(feed, window, day(d))[:count]), "|")] = true
	}

	if len(choices) < 2 {
		t.Errorf("31 consecutive dates gave %d distinct choice of %d from a window of %d, want more than one", len(choices), count, window)
	}
}

func TestTST098_TheOrderIsTheWindowsNewestInSomeOrderAndNothingElse(t *testing.T) {
	const window = 5
	feed := candidatesOf(t, knittingFeed)
	newest := slices.Clone(knittingCandidates[:window])
	slices.Sort(newest)

	for d := 1; d <= 31; d++ {
		got := titlesOf(dayOrder(feed, window, day(d)))

		slices.Sort(got)
		if !slices.Equal(got, newest) {
			t.Errorf("on December %d the order holds %q, want exactly the window's first %d candidates %q, each once", d, got, window, newest)
		}
	}
}

func TestTST098_PostsBeyondTheWindowDoNotChangeTheOrder(t *testing.T) {
	const window = 5
	feed := candidatesOf(t, knittingFeed)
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

func TestTST098_AWindowLargerThanTheFeedOrdersTheWholeFeed(t *testing.T) {
	feed := candidatesOf(t, knittingFeed)[:3]
	want := titlesOf(feed)
	slices.Sort(want)

	got := titlesOf(dayOrder(feed, 50, day(10)))

	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("a window of 50 over three candidates ordered %q, want those three, each once", got)
	}
}

func TestTST098_OrderingLeavesTheCandidatesItWasGivenAlone(t *testing.T) {
	feed := candidatesOf(t, knittingFeed)
	before := slices.Clone(feed)

	_ = dayOrder(feed, 5, day(10))

	if !reflect.DeepEqual(feed, before) {
		t.Errorf("dayOrder changed the slice it was given: now %q, was %q", titlesOf(feed), titlesOf(before))
	}
}

// TST097 and SRS075: the shared payload fixture. The page's staged route answers
// from the same file, so the page draws what the real shaping selects.

const sharedPayload = "testdata/shared-payload.json"

type payloadRow struct {
	PerDay     int    `json:"perDay"`
	FromNewest int    `json:"fromNewest"`
	Date       string `json:"date"`
	Titles     struct {
		Knitting []string `json:"knitting"`
		Sewing   []string `json:"sewing"`
		Quilting []string `json:"quilting"`
	} `json:"titles"`
}

func sharedPayloadRows(t *testing.T) []payloadRow {
	t.Helper()

	var file struct {
		Rows []payloadRow `json:"rows"`
	}
	if err := json.Unmarshal(readTestdata(t, sharedPayload), &file); err != nil {
		t.Fatalf("decoding %s: %v", sharedPayload, err)
	}
	return file.Rows
}

func TestTST097_TheSharedPayloadHoldsTheRowsTheRenderTestAsksFor(t *testing.T) {
	type key struct {
		perDay, fromNewest int
		date               string
	}
	want := []key{
		{2, 6, "2026-12-10"},
		{3, 8, "2026-12-10"},
		{1, 1, "2026-12-10"},
	}

	var got []key
	for _, row := range sharedPayloadRows(t) {
		got = append(got, key{row.PerDay, row.FromNewest, row.Date})
	}

	if !slices.Equal(got, want) {
		t.Errorf("the shared payload's rows are %v, want %v in that order", got, want)
	}
}

func TestTST097_TheRealShapingSelectsTheTitlesTheSharedPayloadHolds(t *testing.T) {
	feeds := []struct {
		craft  string
		path   string
		titles func(payloadRow) []string
	}{
		{"knitting", knittingFeed, func(r payloadRow) []string { return r.Titles.Knitting }},
		{"sewing", sewingFeed, func(r payloadRow) []string { return r.Titles.Sewing }},
		{"quilting", quiltingFeed, func(r payloadRow) []string { return r.Titles.Quilting }},
	}

	for _, row := range sharedPayloadRows(t) {
		date, err := time.Parse("2006-01-02", row.Date)
		if err != nil {
			t.Fatalf("a row's date %q is not a date: %v", row.Date, err)
		}
		for _, f := range feeds {
			t.Run(fmt.Sprintf("%s/%d of %d on %s", f.craft, row.PerDay, row.FromNewest, row.Date), func(t *testing.T) {
				held := f.titles(row)
				if len(held) != row.PerDay {
					t.Fatalf("the shared payload holds %d titles for %s, want the row's count of %d", len(held), f.craft, row.PerDay)
				}

				got := titlesOf(dayOrder(candidatesOf(t, f.path), row.FromNewest, date)[:row.PerDay])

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
		{"as the feed writes it", "https://irepo.primecp.com/2026/12/615172/1796823452_149084_ExtraLarge1000_ID-6049766.jpg?v=6049766"},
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
			if got.Path != named.Path || got.RawQuery != named.RawQuery {
				t.Errorf("the address to request %q has path and query %q?%q, want the feed's %q?%q", target, got.Path, got.RawQuery, named.Path, named.RawQuery)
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

func TestTST101_ABodyIsJudgedOnItsBytesWhateverTheFeedDeclared(t *testing.T) {
	// The feed declares every enclosure image/jpeg; photoData is given the bytes alone.
	declaredJPEG := map[string][]byte{"PNG bytes": pngBytes, "WebP bytes": []byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00")}

	gotPNG, errPNG := photoData(declaredJPEG["PNG bytes"])
	_, errWebP := photoData(declaredJPEG["WebP bytes"])

	if errPNG != nil || !strings.HasPrefix(gotPNG, "data:image/png;base64,") {
		t.Errorf("PNG bytes declared as a JPEG gave %q, %v, want a data: URI carrying image/png", gotPNG, errPNG)
	}
	if errWebP == nil {
		t.Error("WebP bytes declared as a JPEG were admitted, want them refused")
	}
}

// The backend's day: one function, the start of the day in the time's own zone.

func zone(t *testing.T, name string) *time.Location {
	t.Helper()

	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("loading zone %s: %v", name, err)
	}
	return loc
}

func TestTheBackendDayStartsAtMidnightInTheTimesOwnZone(t *testing.T) {
	newYork := zone(t, "America/New_York")
	cases := []struct {
		name string
		at   time.Time
		want time.Time
	}{
		{"mid-afternoon in UTC", time.Date(2026, time.December, 10, 15, 4, 5, 123, time.UTC), time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC)},
		{"midnight itself", time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC)},
		{"the last instant of a day", time.Date(2026, time.December, 10, 23, 59, 59, 999999999, time.UTC), time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC)},
		{"an instant that is still the previous evening west of UTC", time.Date(2026, time.December, 10, 3, 0, 0, 0, time.UTC).In(newYork), time.Date(2026, time.December, 9, 0, 0, 0, 0, newYork)},
		{"the day the clocks go forward", time.Date(2026, time.March, 8, 12, 0, 0, 0, newYork), time.Date(2026, time.March, 8, 0, 0, 0, 0, newYork)},
		{"the day the clocks go back", time.Date(2026, time.November, 1, 12, 0, 0, 0, newYork), time.Date(2026, time.November, 1, 0, 0, 0, 0, newYork)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := backendDay(c.at)

			if !got.Equal(c.want) {
				t.Errorf("backendDay(%s) = %s, want %s", c.at, got, c.want)
			}
			if got.Location().String() != c.at.Location().String() {
				t.Errorf("backendDay(%s) is in zone %s, want the time's own zone %s", c.at, got.Location(), c.at.Location())
			}
		})
	}
}

func TestTheBackendDayEndsWhereTheNextDayStartsInTheTimesOwnZone(t *testing.T) {
	newYork := zone(t, "America/New_York")
	cases := []struct {
		name string
		at   time.Time
		want time.Time
	}{
		{"mid-afternoon in UTC", time.Date(2026, time.December, 10, 15, 0, 0, 0, time.UTC), time.Date(2026, time.December, 11, 0, 0, 0, 0, time.UTC)},
		{"midnight itself ends a day later, not at once", time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, time.December, 11, 0, 0, 0, 0, time.UTC)},
		{"the last instant of a day", time.Date(2026, time.December, 10, 23, 59, 59, 999999999, time.UTC), time.Date(2026, time.December, 11, 0, 0, 0, 0, time.UTC)},
		{"the last day of a year", time.Date(2026, time.December, 31, 12, 0, 0, 0, time.UTC), time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)},
		{"the last day of February in a leap year", time.Date(2028, time.February, 28, 12, 0, 0, 0, time.UTC), time.Date(2028, time.February, 29, 0, 0, 0, 0, time.UTC)},
		{"an ordinary day west of UTC", time.Date(2026, time.December, 10, 15, 0, 0, 0, newYork), time.Date(2026, time.December, 11, 0, 0, 0, 0, newYork)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := dayEnd(c.at)

			if !got.Equal(c.want) {
				t.Errorf("dayEnd(%s) = %s, want %s", c.at, got, c.want)
			}
		})
	}
}

func TestTheBackendDayIsAsLongAsTheClockMakesIt(t *testing.T) {
	newYork := zone(t, "America/New_York")
	cases := []struct {
		name string
		at   time.Time
		want time.Duration
	}{
		{"an ordinary day", time.Date(2026, time.December, 10, 12, 0, 0, 0, newYork), 24 * time.Hour},
		{"the day the clocks go forward", time.Date(2026, time.March, 8, 12, 0, 0, 0, newYork), 23 * time.Hour},
		{"the day the clocks go back", time.Date(2026, time.November, 1, 12, 0, 0, 0, newYork), 25 * time.Hour},
		{"a UTC day", time.Date(2026, time.March, 8, 12, 0, 0, 0, time.UTC), 24 * time.Hour},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := dayEnd(c.at).Sub(backendDay(c.at))

			if got != c.want {
				t.Errorf("the day holding %s lasts %s, want %s", c.at, got, c.want)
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
// § Backend fuzz), seeded from the hand-written feeds, and asserts two calls on
// the same bytes agree and every candidate has a photo address.
func FuzzCandidates(f *testing.F) {
	for _, path := range []string{knittingFeed, sewingFeed, quiltingFeed} {
		body, err := os.ReadFile(filepath.FromSlash(path))
		if err != nil {
			f.Fatalf("reading %s: %v", path, err)
		}
		f.Add(body)
	}

	f.Fuzz(func(t *testing.T, body []byte) {
		runWithin(t, fuzzHangBudget, "FuzzCandidates", func() error {
			first, firstErr := candidates(body)
			second, secondErr := candidates(body)
			if (firstErr == nil) != (secondErr == nil) {
				return fmt.Errorf("candidates is not deterministic: first = %v, second = %v", firstErr, secondErr)
			}
			if firstErr != nil {
				return nil
			}
			if !reflect.DeepEqual(first, second) {
				return fmt.Errorf("candidates is not deterministic: %q vs %q", titlesOf(first), titlesOf(second))
			}
			for _, c := range first {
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

// admittedRequests and rejectedRequests are the bounds table, each case applied
// to one craft while the other two ask for an admitted count and window.
var (
	admittedFeeds = []struct {
		name string
		feed feedRequest
	}{
		{"a count of 1", feedRequest{PerDay: 1, FromNewest: 1}},
		{"a count of 16", feedRequest{PerDay: 16, FromNewest: 16}},
		{"a window of 50", feedRequest{PerDay: 4, FromNewest: 50}},
		{"a window equal to the count", feedRequest{PerDay: 7, FromNewest: 7}},
	}
	rejectedFeeds = []struct {
		name string
		feed feedRequest
	}{
		{"a count of 0", feedRequest{PerDay: 0, FromNewest: 30}},
		{"a count of 17", feedRequest{PerDay: 17, FromNewest: 50}},
		{"a negative count", feedRequest{PerDay: -1, FromNewest: 30}},
		{"a window of 51", feedRequest{PerDay: 4, FromNewest: 51}},
		{"a negative window", feedRequest{PerDay: 4, FromNewest: -1}},
		{"a window below the count", feedRequest{PerDay: 5, FromNewest: 4}},
	}
	anAdmittedFeed = feedRequest{PerDay: 4, FromNewest: 30}
)

// withFeed is a request asking craft for feed and every other craft for an
// admitted count and window.
func withFeed(craft string, feed feedRequest) craftingRequest {
	request := craftingRequest{Knitting: anAdmittedFeed, Sewing: anAdmittedFeed, Quilting: anAdmittedFeed}
	switch craft {
	case "knitting":
		request.Knitting = feed
	case "sewing":
		request.Sewing = feed
	case "quilting":
		request.Quilting = feed
	}
	return request
}

// failEveryFeed answers every feed with a failure, so an admitted read answers
// at once with three failure entries.
func (f *routeFixture) failEveryFeed() {
	for _, craft := range crafts {
		f.failFeed(craft, http.StatusInternalServerError)
	}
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

func TestTST094_TheBackendAdmitsACraftsCountAndWindowAtTheirBounds(t *testing.T) {
	for _, craft := range crafts {
		for _, c := range admittedFeeds {
			t.Run(craft+"/"+c.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newRouteFixture(t)
					f.failEveryFeed()

					got := f.read(withFeed(craft, c.feed))

					if got.status != http.StatusOK {
						t.Errorf("%s for %s: status = %d, want %d (%s)", c.name, craft, got.status, http.StatusOK, got.body)
					}
				})
			})
		}
	}
}

func TestTST094_TheBackendRejectsACraftsCountAndWindowJustPastTheirBoundsWithNothingSentUpstream(t *testing.T) {
	for _, craft := range crafts {
		for _, c := range rejectedFeeds {
			t.Run(craft+"/"+c.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newRouteFixture(t)
					f.failEveryFeed()

					got := f.read(withFeed(craft, c.feed))

					if got.status != http.StatusBadRequest {
						t.Fatalf("%s for %s: status = %d, want %d (%s)", c.name, craft, got.status, http.StatusBadRequest, got.body)
					}
					if cause := rejectionCause(t, got.body); cause != "invalid-parameters" {
						t.Errorf("%s for %s: cause = %q, want %q", c.name, craft, cause, "invalid-parameters")
					}
					if sent := f.source.requestCount(); sent != 0 {
						t.Errorf("%s for %s: %d requests reached the source, want none", c.name, craft, sent)
					}
				})
			})
		}
	}
}

// A craft the body leaves out decodes to a count and window of 0, which the
// bounds refuse.
func TestTST094_ARequestLeavingACraftOutIsRejectedWithNothingSentUpstream(t *testing.T) {
	bodies := map[string]string{
		"knitting": `{"sewing":{"perDay":4,"fromNewest":30},"quilting":{"perDay":4,"fromNewest":30}}`,
		"sewing":   `{"knitting":{"perDay":4,"fromNewest":30},"quilting":{"perDay":4,"fromNewest":30}}`,
		"quilting": `{"knitting":{"perDay":4,"fromNewest":30},"sewing":{"perDay":4,"fromNewest":30}}`,
	}
	for craft, body := range bodies {
		t.Run(craft, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newRouteFixture(t)
				f.failEveryFeed()

				got := f.readBody(body)

				if got.status != http.StatusBadRequest {
					t.Fatalf("a request leaving out %s: status = %d, want %d (%s)", craft, got.status, http.StatusBadRequest, got.body)
				}
				if sent := f.source.requestCount(); sent != 0 {
					t.Errorf("a request leaving out %s: %d requests reached the source, want none", craft, sent)
				}
			})
		})
	}
}

// TST095 and SRS074: the configuration's figures and the backend's are one set.
// The four numbers are read from the configuration schema and judged by the
// backend, so a change to either side alone fails here.

const configSchema = "../../../../frontend/src/config/schema.json"

// configuredBounds is the count's and the window's range as the configuration
// schema states them.
type configuredBounds struct {
	perDayMin, perDayMax         int
	fromNewestMin, fromNewestMax int
}

func readConfiguredBounds(t *testing.T) configuredBounds {
	t.Helper()

	body, err := os.ReadFile(filepath.FromSlash(configSchema))
	if err != nil {
		t.Fatalf("reading the configuration schema: %v", err)
	}
	var schema struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Minimum *int `json:"minimum"`
				Maximum *int `json:"maximum"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(body, &schema); err != nil {
		t.Fatalf("the configuration schema does not decode: %v", err)
	}
	feed, ok := schema.Defs["craftingFeedOptions"]
	if !ok {
		t.Fatal("the configuration schema has no /$defs/craftingFeedOptions")
	}
	figure := func(property, keyword string, at *int) int {
		if at == nil {
			t.Fatalf("the configuration schema has no /$defs/craftingFeedOptions/properties/%s/%s", property, keyword)
		}
		return *at
	}
	return configuredBounds{
		perDayMin:     figure("per_day", "minimum", feed.Properties["per_day"].Minimum),
		perDayMax:     figure("per_day", "maximum", feed.Properties["per_day"].Maximum),
		fromNewestMin: figure("from_newest", "minimum", feed.Properties["from_newest"].Minimum),
		fromNewestMax: figure("from_newest", "maximum", feed.Properties["from_newest"].Maximum),
	}
}

func TestTST095_TheBackendJudgesACraftByTheFiguresTheConfigurationAdmits(t *testing.T) {
	bounds := readConfiguredBounds(t)
	cases := []struct {
		name     string
		feed     feedRequest
		admitted bool
	}{
		{"the configuration's least count", feedRequest{PerDay: bounds.perDayMin, FromNewest: bounds.perDayMin}, true},
		{"one below the configuration's least count", feedRequest{PerDay: bounds.perDayMin - 1, FromNewest: bounds.fromNewestMax}, false},
		{"the configuration's greatest count", feedRequest{PerDay: bounds.perDayMax, FromNewest: bounds.fromNewestMax}, true},
		{"one above the configuration's greatest count", feedRequest{PerDay: bounds.perDayMax + 1, FromNewest: bounds.fromNewestMax}, false},
		{"the configuration's least window", feedRequest{PerDay: bounds.perDayMin, FromNewest: bounds.fromNewestMin}, true},
		{"one below the configuration's least window", feedRequest{PerDay: bounds.perDayMin, FromNewest: bounds.fromNewestMin - 1}, false},
		{"the configuration's greatest window", feedRequest{PerDay: bounds.perDayMin, FromNewest: bounds.fromNewestMax}, true},
		{"one above the configuration's greatest window", feedRequest{PerDay: bounds.perDayMin, FromNewest: bounds.fromNewestMax + 1}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newRouteFixture(t)
				f.failEveryFeed()
				want := http.StatusBadRequest
				if c.admitted {
					want = http.StatusOK
				}

				got := f.read(everyCraft(c.feed.PerDay, c.feed.FromNewest))

				if got.status != want {
					t.Errorf("%s (count %d, window %d): status = %d, want %d (%s)", c.name, c.feed.PerDay, c.feed.FromNewest, got.status, want, got.body)
				}
			})
		})
	}
}

// FuzzValidate drives the module's request judgement with the counts and windows
// a decoded request carries (`check-fuzz`, docs/CI.md § Backend fuzz), seeded from
// the bounds table above.
func FuzzValidate(f *testing.F) {
	for _, c := range admittedFeeds {
		f.Add(c.feed.PerDay, c.feed.FromNewest, anAdmittedFeed.PerDay, anAdmittedFeed.FromNewest, anAdmittedFeed.PerDay, anAdmittedFeed.FromNewest)
	}
	for _, c := range rejectedFeeds {
		f.Add(anAdmittedFeed.PerDay, anAdmittedFeed.FromNewest, c.feed.PerDay, c.feed.FromNewest, anAdmittedFeed.PerDay, anAdmittedFeed.FromNewest)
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
				if asked.PerDay < 1 || asked.PerDay > maxPerDay || asked.FromNewest < asked.PerDay || asked.FromNewest > maxFromNewest {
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
// keeps the success and failure holds.
func TestTheConfigHoldsAPhotoUntilTheDayEndsAndLeavesAFeedOnItsHolds(t *testing.T) {
	hold := Config().HoldUntil
	if hold == nil {
		t.Fatal("the route's Config sets no HoldUntil, want photos held until the day ends")
	}
	// Stored late on the 10th in a zone west of UTC, already the 11th in UTC: the day
	// it ends is the one in the stored instant's own zone.
	zone := time.FixedZone("west of UTC", -5*60*60)
	stored := time.Date(2026, time.December, 10, 22, 4, 5, 0, zone)
	dayEnds := time.Date(2026, time.December, 11, 0, 0, 0, 0, zone)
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

// TST107 and SRS082: the feed hold's half. The read cadence is the render half's.
func TestTST107_TheFeedsSuccessHoldIsNoLongerThanADay(t *testing.T) {
	const day = 24 * time.Hour

	if hold := Config().SuccessTTL; hold > day {
		t.Errorf("the feed's success hold is %s, longer than %s", hold, day)
	}
}

// TST108 and SRS083: an answering feed is asked once within its hold.
func TestTST108_AnAnsweringFeedIsAskedOnceAcrossRepeatedReadsWithinItsHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		for _, craft := range crafts {
			f.stageProjects(craft, 3)
		}

		for _, after := range []time.Duration{0, time.Minute, time.Hour, 22 * time.Hour} {
			time.Sleep(after)
			if got := f.read(everyCraft(1, 3)); got.status != http.StatusOK {
				t.Fatalf("a read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
			}
		}

		for _, craft := range crafts {
			if n := f.source.requestsFor(feedURL[craft]); n != 1 {
				t.Errorf("the %s feed was asked %d times across reads within a day, want once", craft, n)
			}
		}
	})
}

func TestTST108_SimultaneousReadsHaveNoMoreThanOneRequestPerFeedInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		for _, craft := range crafts {
			f.stageProjects(craft, 3)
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
		for _, craft := range crafts {
			u, err := url.Parse(feedURL[craft])
			if err != nil {
				t.Fatalf("the staged %s feed address %q does not parse: %v", craft, feedURL[craft], err)
			}
			host := u.Hostname()
			if most := f.source.mostInFlightAt(host); most > 1 {
				t.Errorf("%s had %d requests in flight at once, want no more than one", host, most)
			}
		}
	})
}

func TestTST108_TheFeedsSuccessHoldIsNoShorterThanADay(t *testing.T) {
	const day = 24 * time.Hour

	if hold := Config().SuccessTTL; hold < day {
		t.Errorf("the feed's success hold is %s, shorter than %s", hold, day)
	}
}

// TST109 and SRS084: a failing feed is asked once within its failure window.
func TestTST109_AFailingFeedIsAskedOnceWithinItsFailureWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.failEveryFeed()
		const reads = 50

		for range reads {
			if got := f.read(everyCraft(1, 3)); got.status != http.StatusOK {
				t.Fatalf("a read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
			}
			time.Sleep(5 * time.Second)
		}

		for _, craft := range crafts {
			if n := f.source.requestsFor(feedURL[craft]); n != 1 {
				t.Errorf("the failing %s feed was asked %d times over %d reads within its failure window, want once", craft, n, reads)
			}
		}
	})
}

func TestTST109_TheFeedsFailureWindowIsNoShorterThanFiveMinutes(t *testing.T) {
	const window = 5 * time.Minute

	if hold := Config().NegativeTTL; hold < window {
		t.Errorf("the feed's failure window is %s, shorter than %s", hold, window)
	}
}

// TST110 and SRS085: a photo is asked once a day, one at a time within a read.
func TestTST110_APhotoThatAnsweredIsRequestedOnceWithinADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		photos := map[string][]candidate{}
		for _, craft := range crafts {
			photos[craft] = f.stageProjects(craft, 3)
		}

		for _, after := range []time.Duration{0, time.Hour, 11 * time.Hour, 12*time.Hour - time.Second} {
			time.Sleep(after)
			if got := f.read(everyCraft(3, 3)); got.status != http.StatusOK {
				t.Fatalf("a read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
			}
		}

		for _, craft := range crafts {
			for _, c := range photos[craft] {
				if n := f.source.requestsFor(c.photo); n != 1 {
					t.Errorf("the photo of %q was requested %d times within a day, want once", c.title, n)
				}
			}
		}
	})
}

func TestTST110_PhotoRequestsWithinOneReadAreNeverConcurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		for _, craft := range crafts {
			for i, c := range f.stageProjects(craft, 3) {
				f.source.answer(c.photo, stagedAnswer{body: jpegNumbered(craft, i), after: time.Second})
			}
		}

		got := f.read(everyCraft(3, 3))

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
		if asked := len(f.source.requestsTo(imageHostName)); asked < 2 {
			t.Fatalf("the read requested %d photos, want several, so that an overlap could show", asked)
		}
		if most := f.source.mostInFlightAt(imageHostName); most != 1 {
			t.Errorf("the image host had %d photo requests in flight at once within one read, want one at a time", most)
		}
	})
}

// TST093 and SRS073: the walk requests the judged address and never a refused
// host. The refused host is staged to answer, so a request to it would carry its
// photo rather than fail unseen.
func TestTST093_TheWalkNeverContactsARefusedPhotoHostAndRequestsTheJudgedAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		refused := "https://" + elsewhereHost + "/synthetic/knitting/refused.jpg"
		named := "https://IREPO.PRIMECP.COM/synthetic/knitting/admitted.jpg?v=2"
		judged, ok := photoTarget(named)
		if !ok {
			t.Fatalf("the judge refused the case's own admitted address %q", named)
		}
		f.stageFeed("knitting", rss(
			feedItem{title: "Knitting project on another host", photo: photoAt(refused)},
			feedItem{title: "Knitting project on the image host", photo: photoAt(named)},
		))
		f.source.answer(refused, stagedAnswer{body: jpegNumbered("refused", 0)})
		f.source.answer(judged, stagedAnswer{body: jpegNumbered("knitting", 0)})
		f.failFeed("sewing", http.StatusNotFound)
		f.failFeed("quilting", http.StatusNotFound)

		got := f.read(craftingRequest{
			Knitting: feedRequest{PerDay: 2, FromNewest: 2},
			Sewing:   feedRequest{PerDay: 1, FromNewest: 1},
			Quilting: feedRequest{PerDay: 1, FromNewest: 1},
		})

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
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
				cs := f.stageProjects("knitting", 2)
				f.failFeed("sewing", http.StatusNotFound)
				f.failFeed("quilting", http.StatusNotFound)
				order := f.todaysOrder("knitting", 2)
				first, next := order[0], order[1]
				c.fail(f, first)

				got := f.read(craftingRequest{
					Knitting: feedRequest{PerDay: 1, FromNewest: 2},
					Sewing:   feedRequest{PerDay: 1, FromNewest: 1},
					Quilting: feedRequest{PerDay: 1, FromNewest: 1},
				})

				if got.status != http.StatusOK {
					t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
				}
				if titles := got.payload.titles("knitting"); !slices.Equal(titles, []string{next.title}) {
					t.Fatalf("a photo failing %s: knitting carries %q, want the next candidate %q", c.name, titles, next.title)
				}
				wantPhoto := dataURIOf(jpegNumbered("knitting", slices.Index(cs, next)))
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

func TestTST099_APhotoOnARefusedHostIsPassedOverForTheNextCandidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		refused := feedItem{title: "Knitting project on another host", photo: photoAt("https://" + elsewhereHost + "/synthetic/refused.jpg")}
		admitted := feedItem{title: "Knitting project from the image host", photo: photoAt("https://" + imageHostName + "/synthetic/admitted.jpg")}
		f.stageFeed("knitting", rss(refused, admitted))
		f.source.answer(*refused.photo, stagedAnswer{body: jpegNumbered("refused", 0)})
		f.source.answer(*admitted.photo, stagedAnswer{body: jpegNumbered("knitting", 0)})
		f.failFeed("sewing", http.StatusNotFound)
		f.failFeed("quilting", http.StatusNotFound)
		if order := f.todaysOrder("knitting", 2); order[0].title != refused.title {
			t.Fatalf("the day's order puts %q first, so the case would pass nothing over; re-title the staged items", order[0].title)
		}

		got := f.read(craftingRequest{
			Knitting: feedRequest{PerDay: 1, FromNewest: 2},
			Sewing:   feedRequest{PerDay: 1, FromNewest: 1},
			Quilting: feedRequest{PerDay: 1, FromNewest: 1},
		})

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
		if titles := got.payload.titles("knitting"); !slices.Equal(titles, []string{admitted.title}) {
			t.Errorf("a photo on a refused host: knitting carries %q, want the next candidate %q", titles, admitted.title)
		}
	})
}

func TestTST099_TwoReadsInOneDayAgainstTheSameHeldFeedCarryTheSameSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		for _, craft := range crafts {
			f.stageProjects(craft, 8)
		}
		request := everyCraft(3, 8)

		first := f.read(request)
		time.Sleep(9 * time.Hour)
		second := f.read(request)

		if first.status != http.StatusOK || second.status != http.StatusOK {
			t.Fatalf("the reads: statuses %d and %d, want %d", first.status, second.status, http.StatusOK)
		}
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

func TestTST098_ARoutesChoiceIsMadeAfreshWhenTheBackendDayChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		const count, window = 3, 8
		f.stageProjects("knitting", window)
		f.failFeed("sewing", http.StatusNotFound)
		f.failFeed("quilting", http.StatusNotFound)
		request := craftingRequest{
			Knitting: feedRequest{PerDay: count, FromNewest: window},
			Sewing:   feedRequest{PerDay: 1, FromNewest: 1},
			Quilting: feedRequest{PerDay: 1, FromNewest: 1},
		}

		time.Sleep(23 * time.Hour)
		before := f.todaysOrder("knitting", window)[:count]
		first := f.read(request)
		time.Sleep(2 * time.Hour)
		after := f.todaysOrder("knitting", window)[:count]
		if slices.Equal(titlesOf(before), titlesOf(after)) {
			t.Fatalf("the two days' orders both choose %q, so the case would prove nothing; re-title the staged items", titlesOf(before))
		}
		second := f.read(request)

		if first.status != http.StatusOK || second.status != http.StatusOK {
			t.Fatalf("the reads: statuses %d and %d, want %d", first.status, second.status, http.StatusOK)
		}
		if got := first.payload.titles("knitting"); !slices.Equal(got, titlesOf(before)) {
			t.Errorf("the read before midnight carries %q, want the day's choice %q", got, titlesOf(before))
		}
		if got := second.payload.titles("knitting"); !slices.Equal(got, titlesOf(after)) {
			t.Errorf("the read after midnight, on the same held feed, carries %q, want the new day's choice %q", got, titlesOf(after))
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
		held := feedItem{title: "Knitting project first", photo: photoAt("https://" + imageHostName + "/synthetic/knitting/first.jpg")}
		refusedItem := feedItem{title: "Knitting project second", photo: photoAt("https://" + imageHostName + "/synthetic/knitting/second.jpg")}
		f.stageFeed("knitting", rss(held, refusedItem))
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
		tokens := Config().Burst - len(crafts) - 1
		if 2*window <= tokens {
			t.Fatalf("the staged feeds name %d failing photos, no more than the %d tokens left after the feeds and the first photo, so the limit would never refuse one", 2*window, tokens)
		}
		request := func(knittingWindow int) craftingRequest {
			return craftingRequest{
				Knitting: feedRequest{PerDay: 1, FromNewest: knittingWindow},
				Sewing:   feedRequest{PerDay: 1, FromNewest: window},
				Quilting: feedRequest{PerDay: 1, FromNewest: window},
			}
		}

		first := f.read(request(1))
		askedAfterFirst := len(f.source.requestsTo(imageHostName))
		refused := f.read(request(2))
		askedAfterRefused := len(f.source.requestsTo(imageHostName))
		time.Sleep(time.Minute)
		later := f.read(request(2))

		for name, got := range map[string]readResult{"first": first, "refused": refused, "later": later} {
			if got.status != http.StatusOK {
				t.Fatalf("the %s read: status = %d, want %d (%s)", name, got.status, http.StatusOK, got.body)
			}
		}
		if titles := first.payload.titles("knitting"); !slices.Equal(titles, []string{heldFirst.title}) {
			t.Fatalf("the first read carries %q for knitting, want the one candidate in its window, %q", titles, heldFirst.title)
		}
		if askedAfterFirst != 1+tokens {
			t.Fatalf("the first read sent %d photo requests, want the %d that leave the bucket empty", askedAfterFirst, 1+tokens)
		}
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

// TST102 and SRS079: the payload's shape and the interleave by position.

// A project's entry carries its title and its photo and no message; a failure's
// carries its message and no title or photo.
func TestTST102_AnEntryCarriesAProjectOrAFailureWithWhy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageProjects("knitting", 2)
		f.failFeed("sewing", http.StatusInternalServerError)
		f.stageProjects("quilting", 2)

		got := f.read(everyCraft(2, 2))

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
		if len(got.payload.Entries) != 5 {
			t.Fatalf("the payload carries %d entries, want 5: two knitting, the sewing failure, two quilting", len(got.payload.Entries))
		}
		for i, e := range got.payload.Entries {
			if e.Available {
				if e.Title == nil || *e.Title == "" || e.Photo == nil || !strings.HasPrefix(*e.Photo, "data:image/jpeg;base64,") {
					t.Errorf("entry %d is a project without a title and a data: photo: %+v", i, e)
				}
				if e.Message != nil {
					t.Errorf("entry %d is a project carrying a message %q, want none", i, *e.Message)
				}
				continue
			}
			if e.Message == nil || *e.Message != failureMessage["sewing"] {
				t.Errorf("entry %d is a failure whose message is %v, want %q", i, e.Message, failureMessage["sewing"])
			}
			if e.Title != nil || e.Photo != nil {
				t.Errorf("entry %d is a failure carrying a title or a photo, want neither: %+v", i, e)
			}
		}
	})
}

func TestTST102_CraftsAreInterleavedByPositionWithAFailureTakingOneEntry(t *testing.T) {
	title := func(s string) *string { return &s }
	project := func(s string) boundary.CraftingEntry {
		return boundary.CraftingEntry{Available: true, Title: title(s), Photo: title("data:image/jpeg;base64,AA==")}
	}
	failure := func(s string) boundary.CraftingEntry {
		return boundary.CraftingEntry{Available: false, Message: title(s)}
	}
	knitting := []boundary.CraftingEntry{project(knittingCandidates[0]), project(knittingCandidates[1]), project(knittingCandidates[2])}
	sewing := []boundary.CraftingEntry{failure(failureMessage["sewing"])}
	quilting := []boundary.CraftingEntry{project(quiltingCandidates[0]), project(quiltingCandidates[1])}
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
		cs := f.stageProjects("knitting", 3)
		f.failFeed("sewing", http.StatusNotFound)
		f.failFeed("quilting", http.StatusNotFound)
		order := f.todaysOrder("knitting", 3)
		slow, stalled := order[0], order[1]
		f.source.answer(slow.photo, stagedAnswer{body: jpegNumbered("knitting", slices.Index(cs, slow)), after: 8 * time.Second})
		f.source.answer(stalled.photo, stagedAnswer{hang: true})

		got := f.read(everyCraft(3, 3))

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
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
		// The stalled photo's flight outlives the read; the bubble ends only once it has timed out.
		time.Sleep(Config().Timeout)
	})
}

// The first candidate's photo never answers, so its own timeout ends it inside
// the filling time. That read requests no further photo; a later read steps past
// the held timeout and requests the next candidate.
func TestTST103_TheFirstRealTimeoutEndsTheReadsFillingAndALaterReadTakesTheNextCandidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		f.stageProjects("knitting", 2)
		f.failFeed("sewing", http.StatusNotFound)
		f.failFeed("quilting", http.StatusNotFound)
		order := f.todaysOrder("knitting", 2)
		timedOut, next := order[0], order[1]
		f.source.answer(timedOut.photo, stagedAnswer{hang: true})
		request := craftingRequest{
			Knitting: feedRequest{PerDay: 1, FromNewest: 2},
			Sewing:   feedRequest{PerDay: 1, FromNewest: 1},
			Quilting: feedRequest{PerDay: 1, FromNewest: 1},
		}
		if Config().Timeout >= fillBudget {
			t.Fatalf("the source wait %s is not inside the filling time %s, so no real timeout can end a fill", Config().Timeout, fillBudget)
		}

		first := f.read(request)
		askedInFirst := f.source.requestsFor(next.photo)
		time.Sleep(time.Minute)
		later := f.read(request)

		if first.status != http.StatusOK || later.status != http.StatusOK {
			t.Fatalf("the reads: statuses %d and %d, want %d", first.status, later.status, http.StatusOK)
		}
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
				for _, craft := range crafts {
					answering.stageProjects(craft, 5)
				}
				baseline := answering.read(request)
				for _, craft := range crafts {
					if n := len(baseline.payload.titles(craft)); n != 3 {
						t.Fatalf("the baseline read carries %d %s projects, want the count of 3", n, craft)
					}
				}
				f := newRouteFixture(t)
				for _, craft := range crafts {
					f.stageProjects(craft, 5)
				}
				c.stage(f)

				got := f.read(request)

				if got.status != http.StatusOK {
					t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
				}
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

// TST106 and SRS081: a feed over the size ceiling fails its craft alone.
func TestTST106_AFeedOneByteOverTheSizeCeilingFailsThatCraftAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		for _, craft := range crafts {
			f.stageProjects(craft, 3)
		}
		over := padFeed(t, f.feeds["sewing"], int(Config().MaxBytes)+1)
		f.source.answer(sewingFeedURL, stagedAnswer{body: over})

		got := f.read(everyCraft(2, 3))

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
		if failed := got.payload.failures(); !slices.Equal(failed, []string{failureMessage["sewing"]}) {
			t.Errorf("a sewing feed one byte over the ceiling: the failure entries are %q, want only %q", failed, failureMessage["sewing"])
		}
		for _, craft := range []string{"knitting", "quilting"} {
			if titles := got.payload.titles(craft); len(titles) != 2 {
				t.Errorf("%s carries %q beside the oversize sewing feed, want its 2 projects", craft, titles)
			}
		}
	})
}

func TestAFeedAtTheSizeCeilingIsServed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRouteFixture(t)
		for _, craft := range crafts {
			f.stageProjects(craft, 3)
		}
		at := padFeed(t, f.feeds["sewing"], int(Config().MaxBytes))
		f.source.answer(sewingFeedURL, stagedAnswer{body: at})

		got := f.read(everyCraft(2, 3))

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
		if titles := got.payload.titles("sewing"); len(titles) != 2 {
			t.Errorf("a sewing feed exactly at the ceiling carries %q, want its 2 projects", titles)
		}
	})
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
		f.stageProjects("knitting", 3)
		for _, c := range f.stageProjects("sewing", 3) {
			f.source.answer(c.photo, stagedAnswer{status: http.StatusNotFound})
		}
		f.stageProjects("quilting", 3)

		got := f.read(everyCraft(2, 3))

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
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
		f.stageProjects("knitting", 1)
		for _, c := range f.stageProjects("sewing", 1) {
			f.source.answer(c.photo, stagedAnswer{hang: true})
		}
		quilting := f.stageProjects("quilting", 1)

		got := f.read(everyCraft(1, 1))

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
		if n := f.source.requestsFor(quilting[0].photo); n != 0 {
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
		first := f.read(craftingRequest{
			Knitting: feedRequest{PerDay: 1, FromNewest: 1},
			Sewing:   feedRequest{PerDay: 1, FromNewest: 2},
			Quilting: feedRequest{PerDay: 2, FromNewest: 2},
		})
		if held := first.payload.titles("quilting"); len(held) != 2 {
			t.Fatalf("the first read carries quilting %q, want both its photos held", held)
		}
		stalled := f.todaysOrder("sewing", 2)[1]
		f.source.answer(stalled.photo, stagedAnswer{hang: true})

		got := f.read(craftingRequest{
			Knitting: feedRequest{PerDay: 1, FromNewest: 1},
			Sewing:   feedRequest{PerDay: 2, FromNewest: 2},
			Quilting: feedRequest{PerDay: 2, FromNewest: 2},
		})

		if got.status != http.StatusOK {
			t.Fatalf("the read: status = %d, want %d (%s)", got.status, http.StatusOK, got.body)
		}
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
