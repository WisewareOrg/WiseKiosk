package crafting

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

// The module's day is the backend's local day. TestMain pins the process zone to
// UTC so that no test's outcome depends on the host's zone; the day functions'
// zone cases build their own zones.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

// The hand-written feeds, one per craft, modelled on the live feeds' shape: the
// photo is the item's <enclosure> url, items carry a <category>, some items have
// no enclosure, and the tail is undated. They hold no text or address taken from
// the source. The titles and photo addresses are synthetic.
//
// knitting.xml is the one the day-order tests draw on: its pubDates disagree with
// document order (Seed Stitch Washcloth carries the newest date and sits seventh
// among the candidates; Lacy Spring Shawl, fourth, carries none), so an order
// taken from dates is told apart from one taken from the document.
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
// (PR #662's list).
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
		{2, 6, "2026-12-11"},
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
