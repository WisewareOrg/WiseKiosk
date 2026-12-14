package crafting

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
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

// newRequest is a request carrying the same pair for every craft.
func newRequest(count, window int) boundary.CraftingRequest {
	pair := boundary.CraftingFeedRequest{Count: count, FromNewest: window}
	return boundary.CraftingRequest{Knitting: pair, Sewing: pair, Quilting: pair}
}

// withCraft is request with craft asked for the pair instead.
func withCraft(request boundary.CraftingRequest, craft boundary.CraftingCraft, count, window int) boundary.CraftingRequest {
	pair := boundary.CraftingFeedRequest{Count: count, FromNewest: window}
	switch craft {
	case boundary.Knitting:
		request.Knitting = pair
	case boundary.Sewing:
		request.Sewing = pair
	case boundary.Quilting:
		request.Quilting = pair
	}
	return request
}

// validateRow is one request, and whether the module's bounds admit it.
type validateRow struct {
	name     string
	request  boundary.CraftingRequest
	admitted bool
}

// validateRows are the bounds as request rows: a count of 1 to 16, a window of 1 to 50 and a window
// no smaller than the count, each at its edge and just past it, on each of the three crafts.
var validateRows = func() []validateRow {
	edges := []struct {
		name          string
		count, window int
		admitted      bool
	}{
		{"the smallest count", 1, 3, true},
		{"the largest count", 16, 20, true},
		{"the smallest window", 1, 1, true},
		{"the largest window", 4, 50, true},
		{"a window equal to the count", 7, 7, true},
		{"a count of zero", 0, 5, false},
		{"a count past the largest", 17, 30, false},
		{"a negative count", -1, 5, false},
		{"a window past the largest", 4, 51, false},
		{"a window of zero", 1, 0, false},
		{"a negative window", 1, -1, false},
		{"a window under the count", 5, 4, false},
	}
	var rows []validateRow
	for _, craft := range craftOrder {
		for _, edge := range edges {
			rows = append(rows, validateRow{
				name:     string(craft) + ": " + edge.name,
				request:  withCraft(newRequest(2, 3), craft, edge.count, edge.window),
				admitted: edge.admitted,
			})
		}
	}
	return rows
}()

// TST094<!-- The backend admits a request's count and window at their bounds and rejects them just past -->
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
		pair := `{"count":1,"fromNewest":1}`
		rows := []struct{ name, body string }{
			{"a count of zero", `{"knitting":{"count":0,"fromNewest":5},"sewing":` + pair + `,"quilting":` + pair + `}`},
			{"a craft left out", `{"knitting":` + pair + `,"sewing":` + pair + `}`},
			{"a key that is no craft", `{"knitting":` + pair + `,"sewing":` + pair + `,"quilting":` + pair + `,"crochet":` + pair + `}`},
			{"no body", `{}`},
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
					if asked := w.stage.requests(""); asked != 0 {
						t.Errorf("%d requests reached the stage, want nothing sent upstream", asked)
					}
				})
			})
		}
	})
}

// FuzzValidate drives validate with a count and a window for each craft (`check-fuzz`,
// docs/CI.md § Backend fuzz), seeded from validateRows, and asserts it returns without panicking
// or hanging.
func FuzzValidate(f *testing.F) {
	for _, row := range validateRows {
		r := row.request
		f.Add(r.Knitting.Count, r.Knitting.FromNewest, r.Sewing.Count, r.Sewing.FromNewest, r.Quilting.Count, r.Quilting.FromNewest)
	}

	f.Fuzz(func(t *testing.T, kc, kw, sc, sw, qc, qw int) {
		fuzztest.RunWithin(t, "FuzzValidate", func() error {
			_ = validate(boundary.CraftingRequest{
				Knitting: boundary.CraftingFeedRequest{Count: kc, FromNewest: kw},
				Sewing:   boundary.CraftingFeedRequest{Count: sc, FromNewest: sw},
				Quilting: boundary.CraftingFeedRequest{Count: qc, FromNewest: qw},
			})
			return nil
		})
	})
}

// TST093<!-- A photo off the source's image host, not over https, or named by no post in the feeds is refused -->
func TestTST093_APhotoAddressIsAdmittedOnlyOnTheImageHostOverHTTPS(t *testing.T) {
	rows := []struct {
		name    string
		address string
		want    bool
	}{
		{"an http scheme", "http://irepo.primecp.com/a.jpg", false},
		{"a loopback address", "https://127.0.0.1/a.jpg", false},
		{"an internal address", "https://10.0.0.5/a.jpg", false},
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

	t.Run("the photo route refuses a path that would name another host, port or scheme", func(t *testing.T) {
		paths := []string{
			"",
			"a.jpg",
			"@evil.example/a.jpg",
			":8443/a.jpg",
			".evil.example/a.jpg",
			"\\evil.example\\a.jpg",
			"/a\x00.jpg",
		}
		for _, path := range paths {
			t.Run(fmt.Sprintf("%q", path), func(t *testing.T) {
				inWorld(t, func(t *testing.T, w *world) {
					got := w.photo(path)

					if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), `"cause":"invalid-parameters"`) {
						t.Errorf("status = %d body = %q, want the 400 invalid-parameters rejection", got.Code, got.Body)
					}
					if asked := w.stage.requests(""); asked != 0 {
						t.Errorf("%d requests reached the stage, want nothing fetched", asked)
					}
				})
			})
		}
	})

	t.Run("the photo route refuses a path no feed's newest posts name", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			w.stage.answer(photoURL("stranger"), response{body: jpegOf("stranger")})

			got := w.photo("/stranger.jpg")

			if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), `"cause":"invalid-parameters"`) {
				t.Errorf("status = %d body = %q, want the 400 invalid-parameters rejection", got.Code, got.Body)
			}
			if asked := w.stage.requests(photoURL("stranger")); asked != 0 {
				t.Errorf("the photo was requested %d times, want it not fetched", asked)
			}
		})
	})

	t.Run("the photo route serves the photo of a post a feed names, and not one past the feed's newest", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			items := plainItems("k", maxFromNewest+1)
			w.stage.answer(crafts[boundary.Knitting].feedURL, response{body: feed(items...)})
			for _, item := range items {
				w.stage.answer(photoURL(item.title), response{body: jpegOf(item.title)})
			}

			newest := w.photo("/k50.jpg")
			past := w.photo("/k51.jpg")

			if newest.Code != http.StatusOK {
				t.Errorf("the 50th newest: status = %d, want 200", newest.Code)
			}
			if past.Code != http.StatusBadRequest {
				t.Errorf("the 51st newest: status = %d, want 400", past.Code)
			}
		})
	})

	t.Run("the photo route refuses a request naming no path", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			recorder := httptest.NewRecorder()
			w.route.PostApiCraftingPhoto(recorder, httptest.NewRequest(http.MethodPost, "/api/crafting/photo", strings.NewReader(`{}`)))

			if recorder.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", recorder.Code)
			}
			if asked := w.stage.requests(""); asked != 0 {
				t.Errorf("%d requests reached the stage, want nothing fetched", asked)
			}
		})
	})
}

// atInterval is an instant n intervals from the epoch, plus offset.
func atInterval(n int64, offset time.Duration) time.Time {
	return time.Unix(n*int64(Config().SuccessTTL/time.Second), 0).Add(offset)
}

// TST098<!-- A craft's sample is fixed within an interval, differs across intervals, and is drawn from the window -->
func TestTST098_TheSampleIsFixedByTheIntervalAndDrawnFromTheNewestWindow(t *testing.T) {
	const (
		count  = 4
		window = 10
	)
	asked := boundary.CraftingFeedRequest{Count: count, FromNewest: window}
	candidates := parsed(t, plainItems("k", 12)...)
	choiceAt := func(at time.Time) []string {
		order := sampleOrder(candidates, asked, at)
		if len(order) < count {
			t.Fatalf("at %s the order has %d projects, want at least the count %d", at, len(order), count)
		}
		chosen := titlesOf(order[:count])
		slices.Sort(chosen)
		return chosen
	}

	t.Run("one interval gives the same choice", func(t *testing.T) {
		first := choiceAt(atInterval(20000, 0))
		last := choiceAt(atInterval(20000, Config().SuccessTTL-time.Second))

		if !slices.Equal(first, last) {
			t.Errorf("the choice at an interval's start = %v and at its last second = %v, want the same", first, last)
		}
	})

	t.Run("consecutive intervals give different choices", func(t *testing.T) {
		for n := int64(20000); n < 20006; n++ {
			this := choiceAt(atInterval(n, time.Hour))
			next := choiceAt(atInterval(n+1, time.Hour))

			if slices.Equal(this, next) {
				t.Errorf("intervals %d and %d both chose %v, want different choices", n, n+1, this)
			}
		}
	})

	t.Run("a feed shorter than the window gives every post, once", func(t *testing.T) {
		rows := []struct{ posts, count int }{
			{3, 4},
			{3, 2},
			{0, 1},
		}
		for _, row := range rows {
			t.Run(fmt.Sprintf("%d posts, count %d", row.posts, row.count), func(t *testing.T) {
				short := parsed(t, plainItems("k", row.posts)...)
				want := slices.Sorted(slices.Values(titlesOf(short)))

				for n := int64(20000); n < 20007; n++ {
					order := sampleOrder(short, boundary.CraftingFeedRequest{Count: row.count, FromNewest: window}, atInterval(n, 0))

					got := slices.Sorted(slices.Values(titlesOf(order)))
					if !slices.Equal(got, want) {
						t.Errorf("in interval %d the order = %v, want every post once: %v", n, got, want)
					}
				}
			})
		}
	})

	t.Run("the choice is the count asked for, drawn only from the newest the window asks for", func(t *testing.T) {
		pairs := []struct{ count, window int }{{1, 1}, {2, 3}, {4, 10}, {3, 12}}
		for _, pair := range pairs {
			ask := boundary.CraftingFeedRequest{Count: pair.count, FromNewest: pair.window}
			newest := titlesOf(candidates[:pair.window])
			for n := int64(20000); n < 20007; n++ {
				order := sampleOrder(candidates, ask, atInterval(n, 0))
				if len(order) < pair.count {
					t.Fatalf("count %d window %d in interval %d: the order has %d projects", pair.count, pair.window, n, len(order))
				}
				chosen := slices.Sorted(slices.Values(titlesOf(order[:pair.count])))

				if len(slices.Compact(slices.Clone(chosen))) != pair.count {
					t.Errorf("count %d window %d in interval %d: the choice = %v, want %d distinct projects", pair.count, pair.window, n, chosen, pair.count)
				}
				for _, title := range chosen {
					if !slices.Contains(newest, title) {
						t.Errorf("count %d window %d in interval %d: the choice %v holds %q, outside the window's newest %v", pair.count, pair.window, n, chosen, title, newest)
					}
				}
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
		{"before a colon", "Free e-Book: Cosy Socks", nil, false},
		{"a hyphen before the word", "Knit -eBook Collection", nil, false},
		{"a hyphen after the word", "Quilt eBook- Patterns", nil, false},
		{"a word inside a word", "Notebook Cover Pattern", nil, true},
		{"a listed word as a suffix", "Scrapbooking Tote", nil, true},
		{"a listed word's part", "Book Reader Pillow", nil, true},
		{"a plural of a part", "Books And Tea Block", nil, true},
		{"a hyphen joins the word", "Lookbook-Inspired Throw Pillow", nil, true},
		{"a digit joins the word", "ebook2 Mitten Pack", nil, true},
		{"an apostrophe joins the word", "The eBook's Best Hats", nil, true},
		{"an en dash joins the word", "Lookbook–Autumn", nil, true},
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

// refusedBodies are bodies that are neither a JPEG nor a PNG.
var refusedBodies = []struct {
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

// TST101<!-- JPEG and PNG photos are served by their bytes, and every other type is refused -->
func TestTST101_APhotoIsTypedByItsBytesAndOnlyJPEGAndPNGAreAdmitted(t *testing.T) {
	t.Run("a JPEG or a PNG is served with the type its bytes give", func(t *testing.T) {
		rows := []struct {
			name string
			body []byte
			// declared is the type the source declares, which the module does not believe.
			declared string
			mime     string
		}{
			{"a JPEG", jpegOf("a"), "", "image/jpeg"},
			{"a PNG", pngOf("a"), "", "image/png"},
			{"a PNG declared as a JPEG", pngOf("a"), "image/jpeg", "image/png"},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				inWorld(t, func(t *testing.T, w *world) {
					w.stage.answer(photoURL("k1"), response{body: row.body, contentType: row.declared})

					got := w.photo("/k1.jpg")

					if got.Code != http.StatusOK {
						t.Fatalf("status = %d, want 200 (%s)", got.Code, got.Body)
					}
					if got.Header().Get("Content-Type") != row.mime {
						t.Errorf("Content-Type = %q, want %q", got.Header().Get("Content-Type"), row.mime)
					}
					if !bytes.Equal(got.Body.Bytes(), row.body) {
						t.Errorf("the photo's bytes differ from the source's")
					}
				})
			})
		}
	})

	t.Run("anything else is refused", func(t *testing.T) {
		// Each body is declared a JPEG, which the module does not believe.
		for _, row := range refusedBodies {
			t.Run(row.name, func(t *testing.T) {
				inWorld(t, func(t *testing.T, w *world) {
					w.stage.answer(photoURL("k1"), response{body: row.body, contentType: "image/jpeg"})

					got := w.photo("/k1.jpg")

					if got.Code != http.StatusBadGateway || strings.HasPrefix(got.Header().Get("Content-Type"), "image/") {
						t.Errorf("status = %d type = %q for %s, want the 502 failure and no image", got.Code, got.Header().Get("Content-Type"), row.name)
					}
				})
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

// photoURL is where the standard world serves a title's photo.
func photoURL(title string) string { return "https://" + imageHost + "/" + title + ".jpg" }

// response is what the stage answers one URL with. The zero status is 200.
type response struct {
	status int
	body   []byte
	// contentType is the Content-Type the answer declares, none where "".
	contentType string
	// delay holds the answer back, and ends early where the request's context ends.
	delay time.Duration
}

// stage is every host the module may call, as one transport: each URL's answer, and 404 for any
// other. It counts the requests each URL receives.
type stage struct {
	mu      sync.Mutex
	answers map[string]response
	asked   map[string]int
}

// newStage is the standard world: each craft's feed of six plain posts, newest first, and each
// post's photo.
func newStage() *stage {
	s := &stage{answers: map[string]response{}, asked: map[string]int{}}
	for craft, c := range crafts {
		items := plainItems(titlePrefix[craft], 6)
		s.answers[c.feedURL] = response{body: feed(items...)}
		for _, item := range items {
			s.answers[photoURL(item.title)] = response{body: jpegOf(item.title)}
		}
	}
	return s
}

// answer replaces what the stage answers one URL with.
func (s *stage) answer(address string, replacement response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[address] = replacement
}

func (s *stage) RoundTrip(r *http.Request) (*http.Response, error) {
	address := r.URL.String()
	s.mu.Lock()
	s.asked[address]++
	answered, staged := s.answers[address]
	s.mu.Unlock()

	if !staged {
		answered.status = http.StatusNotFound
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
	status := cmp.Or(answered.status, http.StatusOK)
	header := http.Header{}
	if answered.contentType != "" {
		header.Set("Content-Type", answered.contentType)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(answered.body))}, nil
}

// requests is how many requests reached address, or every address where it is "".
func (s *stage) requests(address string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if address != "" {
		return s.asked[address]
	}
	total := 0
	for _, n := range s.asked {
		total += n
	}
	return total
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

// post is one raw exchange with the list route, the body written as the page would send it.
func (w *world) post(ctx context.Context, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/crafting", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	w.route.PostApiCrafting(recorder, request)
	return recorder
}

// photo is one exchange with the photo route, asking for the photo at path as the page does.
func (w *world) photo(path string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(boundary.CraftingPhotoRequest{Path: path})
	recorder := httptest.NewRecorder()
	w.route.PostApiCraftingPhoto(recorder, httptest.NewRequest(http.MethodPost, "/api/crafting/photo", strings.NewReader(string(body))))
	return recorder
}

// reply is what one list exchange measured.
type reply struct {
	status  int
	entries []boundary.CraftingEntry
	body    string
}

// shown is how the page would show an entry: the project's title where the photo its path names
// is that title's own bytes, the title with what is wrong with its photo otherwise, and a failure
// entry as "failure: " and its message.
func (w *world) shown(entry boundary.CraftingEntry) string {
	if !entry.Available {
		return "failure: " + *entry.Message
	}
	got := w.photo(*entry.Photo)
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(got.Body.Bytes(), jpegOf(*entry.Title)) {
		return *entry.Title + " (photo not its own)"
	}
	return *entry.Title
}

// shownAll is shown for each entry of the reply.
func (w *world) shownAll(r reply) []string {
	shown := make([]string, len(r.entries))
	for i, entry := range r.entries {
		shown[i] = w.shown(entry)
	}
	return shown
}

// mustList posts the request as the page sends it and returns what came back. It fails the test on
// a 200 whose body does not decode as the list.
func (w *world) mustList(ask boundary.CraftingRequest) reply {
	w.t.Helper()

	body, _ := json.Marshal(ask)
	recorder := w.post(context.Background(), string(body))
	got := reply{status: recorder.Code, body: recorder.Body.String()}
	if recorder.Code == http.StatusOK {
		var list boundary.CraftingEntries
		if err := json.Unmarshal(recorder.Body.Bytes(), &list); err != nil {
			w.t.Fatalf("a 200 whose body does not decode as the list: %s: %v", recorder.Body, err)
		}
		got.entries = list.Entries
	}
	return got
}

// sampleOf is the craft's sample for ask, as the route reads it: the staged feed and the same
// instant, in the interval's order.
func (w *world) sampleOf(ask boundary.CraftingRequest, craft boundary.CraftingCraft) []project {
	w.t.Helper()

	w.stage.mu.Lock()
	body := w.stage.answers[crafts[craft].feedURL].body
	w.stage.mu.Unlock()
	candidates, err := parseFeed(body)
	if err != nil {
		w.t.Fatalf("the staged feed does not parse: %v", err)
	}
	return sampleOrder(candidates, askedOf(ask, craft), time.Now())
}

// spendTokens takes n tokens of the route's own supplier, by n reads of distinct addresses the
// stage does not hold.
func (w *world) spendTokens(n int) {
	for i := range n {
		_, _ = upstream.Get(context.Background(), w.supplier, fmt.Sprintf("https://%s/spent-%d.jpg", imageHost, i),
			func(body []byte) ([]byte, error) { return body, nil })
	}
}

// interleaved is lists taken by position, one from each in turn.
func interleaved(lists ...[]string) []string {
	var out []string
	for position := 0; ; position++ {
		taken := false
		for _, list := range lists {
			if position < len(list) {
				out = append(out, list[position])
				taken = true
			}
		}
		if !taken {
			return out
		}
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

// threeEach is a request asking each craft for three of its newest six.
var threeEach = newRequest(3, 6)

// knittingFailure is what a list showing knitting's failure entry shows.
const knittingFailure = "failure: Knitting feed unavailable"

// keysOf is the keys of the list's body and of each of its entries, sorted.
func keysOf(t *testing.T, body string) (list []string, entries [][]string) {
	t.Helper()
	var fields map[string][]map[string]any
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatalf("reading the body %s: %v", body, err)
	}
	for _, entry := range fields["entries"] {
		entries = append(entries, slices.Sorted(maps.Keys(entry)))
	}
	return slices.Sorted(maps.Keys(fields)), entries
}

// TST102<!-- Each project crosses as its title and its own photo, and the crafts are interleaved by position -->
func TestTST102_TheListCarriesEachProjectAsTitleAndPhotoAndInterleavesTheCrafts(t *testing.T) {
	t.Run("a project carries its title and the address of its own photo", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			got := w.mustList(threeEach)

			list, entries := keysOf(t, got.body)
			if !slices.Equal(list, []string{"entries"}) {
				t.Errorf("the body's keys = %v, want entries alone", list)
			}
			for i, keys := range entries {
				if !slices.Equal(keys, []string{"available", "photo", "title"}) {
					t.Errorf("entry %d's keys = %v, want available, photo and title", i, keys)
				}
			}
			if want := w.sampleOf(threeEach, boundary.Knitting)[0].title; got.entries[0].Title == nil || *got.entries[0].Title != want {
				t.Errorf("the first entry is %v, want knitting's %q", got.entries[0].Title, want)
			}
			for i, shown := range w.shownAll(got) {
				if want := *got.entries[i].Title; shown != want {
					t.Errorf("entry %d shows %q, want its photo to be %q's own", i, shown, want)
				}
			}
		})
	})

	t.Run("the crafts are interleaved by position across unequal counts and one failed feed", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := boundary.CraftingRequest{
				Knitting: boundary.CraftingFeedRequest{Count: 3, FromNewest: 6},
				Sewing:   boundary.CraftingFeedRequest{Count: 1, FromNewest: 6},
				Quilting: boundary.CraftingFeedRequest{Count: 4, FromNewest: 6},
			}
			w.stage.answer(crafts[boundary.Sewing].feedURL, response{status: http.StatusInternalServerError})
			titles := func(craft boundary.CraftingCraft, count int) []string {
				return titlesOf(w.sampleOf(ask, craft)[:count])
			}

			got := w.shownAll(w.mustList(ask))

			want := interleaved(titles(boundary.Knitting, 3), []string{"failure: Sewing feed unavailable"}, titles(boundary.Quilting, 4))
			if !slices.Equal(got, want) {
				t.Errorf("the list shows %q, want %q", got, want)
			}
		})
	})
}

// TST116<!-- A craft left with no project whose photo loads is carried as that feed's failure -->
func TestTST116_ACraftWithNothingToShowIsCarriedAsItsFeedsFailure(t *testing.T) {
	rows := []struct {
		name  string
		stage func(w *world)
	}{
		{"its feed fails", func(w *world) {
			w.stage.answer(crafts[boundary.Knitting].feedURL, response{status: http.StatusInternalServerError})
		}},
		{"its feed is read empty", func(w *world) {
			w.stage.answer(crafts[boundary.Knitting].feedURL, response{body: feed()})
		}},
		{"every candidate's photo fails", func(w *world) {
			for _, candidate := range w.sampleOf(threeEach, boundary.Knitting) {
				w.stage.answer(candidate.photo, response{status: http.StatusNotFound})
			}
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				row.stage(w)

				got := w.mustList(threeEach)

				shown := w.shownAll(got)
				if len(shown) == 0 || shown[0] != knittingFailure {
					t.Fatalf("the list shows %q, want it to begin with %q", shown, knittingFailure)
				}
				if count := strings.Count(strings.Join(shown, "\n"), "Knitting feed unavailable"); count != 1 {
					t.Errorf("knitting's failure appears %d times in %q, want once", count, shown)
				}
				_, entries := keysOf(t, got.body)
				if !slices.Equal(entries[0], []string{"available", "message"}) {
					t.Errorf("the failure entry's keys = %v, want available and message", entries[0])
				}
			})
		})
	}
}

// TST099<!-- A project whose photo fails, is not an admitted type or has its address refused is replaced by the next -->
func TestTST099_ACandidateThatCannotBeShownIsReplacedByTheNext(t *testing.T) {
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
			w.stage.answer(crafts[boundary.Knitting].feedURL, response{body: feed(items...)})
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
		{"the photo's bytes are a GIF under a declared JPEG type", func(w *world, candidate project) {
			w.stage.answer(candidate.photo, response{body: []byte("GIF89a\x01\x00\x01\x00"), contentType: "image/jpeg"})
		}, 1},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			inWorld(t, func(t *testing.T, w *world) {
				ask := threeEach
				sample := w.sampleOf(ask, boundary.Knitting)
				row.stage(w, sample[0])

				got := w.mustList(ask)

				knitting := w.shownAll(got)
				if want := titlesOf(sample[1:4]); !slices.Equal(knitting[0:1], want[0:1]) || len(knitting) < 7 {
					t.Fatalf("the list shows %q, want knitting's first to be %q", knitting, want[0])
				}
				if got, want := []string{knitting[0], knitting[3], knitting[6]}, titlesOf(sample[1:4]); !slices.Equal(got, want) {
					t.Errorf("knitting's entries = %q, want %q, the second to fourth in the interval's order", got, want)
				}
				if asked := w.stage.requests(sample[0].photo); asked != row.asked {
					t.Errorf("the defective photo %s was requested %d times, want %d", sample[0].photo, asked, row.asked)
				}
				if asked := w.stage.requests(elsewhere(sample[0].title)); asked != 0 {
					t.Errorf("the address off the image host was requested %d times, want 0", asked)
				}
			})
		})
	}

	t.Run("a craft with fewer photos that load than its count lists only those, with no failure entry", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := newRequest(4, 6)
			sample := w.sampleOf(ask, boundary.Knitting)
			for _, candidate := range sample[:5] {
				w.stage.answer(candidate.photo, response{status: http.StatusNotFound})
			}

			got := w.shownAll(w.mustList(ask))

			var knitting []string
			for _, shown := range got {
				if strings.HasPrefix(shown, "k") {
					knitting = append(knitting, shown)
				}
			}
			if want := titlesOf(sample[5:]); !slices.Equal(knitting, want) {
				t.Errorf("knitting shows %q, want only %q", knitting, want)
			}
			if strings.Contains(strings.Join(got, "\n"), "failure") {
				t.Errorf("the list shows %q, want no failure entry", got)
			}
		})
	})

	t.Run("a cold list at the largest count with every first photo failing is not rate limited", func(t *testing.T) {
		inWorld(t, func(t *testing.T, w *world) {
			ask := newRequest(maxCount, maxFromNewest)
			for craft, c := range crafts {
				items := plainItems(titlePrefix[craft], maxFromNewest)
				w.stage.answer(c.feedURL, response{body: feed(items...)})
				for _, item := range items {
					w.stage.answer(photoURL(item.title), response{body: jpegOf(item.title)})
				}
				for _, candidate := range w.sampleOf(ask, craft)[:maxCount] {
					w.stage.answer(candidate.photo, response{status: http.StatusNotFound})
				}
			}

			got := w.mustList(ask)

			if got.status != http.StatusOK || len(got.entries) != len(crafts)*maxCount {
				t.Errorf("status = %d with %d entries, want 200 with %d", got.status, len(got.entries), len(crafts)*maxCount)
			}
			for _, shown := range w.shownAll(got) {
				if strings.Contains(shown, "failure") || strings.Contains(shown, "photo not") {
					t.Errorf("an entry shows %q, want a project with its own photo", shown)
				}
			}
		})
	})
}

// TST105<!-- One craft's feed failing by parse leaves the other crafts unchanged -->
func TestTST105_AFeedThatFailsToParseCostsOnlyItsCraft(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.stage.answer(crafts[boundary.Sewing].feedURL, response{body: []byte("this is not a feed")})
		ask := newRequest(1, 2)

		got := w.shownAll(w.mustList(ask))

		want := []string{
			w.sampleOf(ask, boundary.Knitting)[0].title,
			"failure: Sewing feed unavailable",
			w.sampleOf(ask, boundary.Quilting)[0].title,
		}
		if !slices.Equal(got, want) {
			t.Errorf("the list shows %q, want %q", got, want)
		}
	})
}

// TST110<!-- A photo is fetched only to fill a craft's sample, within its holds, and unread when declared oversize -->
func TestTST110_AListFetchesNoPhotoPastItsCountsAndNothingItHolds(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		ask := newRequest(4, 6)
		sample := w.sampleOf(ask, boundary.Knitting)
		w.stage.answer(sample[0].photo, response{status: http.StatusNotFound})
		requested := func() []int {
			var counts []int
			for _, candidate := range sample {
				counts = append(counts, w.stage.requests(candidate.photo))
			}
			return counts
		}

		w.mustList(ask)
		if got, want := requested(), []int{1, 1, 1, 1, 1, 0}; !slices.Equal(got, want) {
			t.Errorf("after one list, requests per candidate = %v, want %v: the failed one and the four that fill the count, nothing past", got, want)
		}

		before := w.stage.requests("")
		w.mustList(ask)
		if after := w.stage.requests(""); after != before {
			t.Errorf("a second list within the holds made %d requests, want none", after-before)
		}
	})
}

// TST110<!-- A photo is fetched only to fill a craft's sample, within its holds, and unread when declared oversize -->
func TestTST110_ThePhotoRouteReadsThroughTheSupplierSoAServedPhotoIsNotFetchedAgain(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.photo("/k1.jpg")
		w.photo("/k1.jpg")

		if asked := w.stage.requests(photoURL("k1")); asked != 1 {
			t.Errorf("the photo was requested %d times by two reads, want once", asked)
		}

		time.Sleep(Config().SuccessTTL)
		w.photo("/k1.jpg")

		if asked := w.stage.requests(photoURL("k1")); asked != 2 {
			t.Errorf("the photo was requested %d times after its hold ran out, want asked again (2)", asked)
		}
	})
}

// Where no feed that answered names the photo, the photo route answers with a failing feed's
// failure, and otherwise with its refusal.
func TestThePhotoRouteAnswersAFailingFeedsFailureWhereNoAnsweringFeedNamesThePhoto(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.stage.answer(crafts[boundary.Sewing].feedURL, response{status: http.StatusInternalServerError})

		named := w.photo("/q1.jpg")
		unnamed := w.photo("/stranger.jpg")

		if named.Code != http.StatusOK {
			t.Errorf("a photo a feed that answered names: status = %d, want 200", named.Code)
		}
		if unnamed.Code != http.StatusBadGateway || !strings.Contains(unnamed.Body.String(), `"module":"crafting"`) {
			t.Errorf("an unnamed photo with a feed failing: status = %d body = %q, want the 502 failure", unnamed.Code, unnamed.Body)
		}
	})
}

// A photo the supplier refuses to call for is the framework's own rejection.
func TestThePhotoRouteAnswersTheFrameworksRateLimitRefusal(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		w.photo("/k1.jpg")
		w.spendTokens(Config().Burst)

		got := w.photo("/k2.jpg")

		if got.Code != http.StatusTooManyRequests || !strings.Contains(got.Body.String(), `"cause":"rate-limited"`) {
			t.Errorf("status = %d body = %q, want the 429 rate-limited rejection", got.Code, got.Body)
		}
		if asked := w.stage.requests(photoURL("k2")); asked != 0 {
			t.Errorf("the refused photo was requested %d times, want 0", asked)
		}
	})
}

// A read the page abandons leaves the calls running and takes no further round of candidates.
func TestAnAbandonedListAsksForNoPhotoPastItsFirstRound(t *testing.T) {
	inWorld(t, func(t *testing.T, w *world) {
		ask := newRequest(2, 8)
		for craft, c := range crafts {
			items := plainItems(titlePrefix[craft], 8)
			w.stage.answer(c.feedURL, response{body: feed(items...)})
			for _, item := range items {
				w.stage.answer(photoURL(item.title), response{body: jpegOf(item.title), delay: Config().Timeout - time.Second})
			}
		}
		body, _ := json.Marshal(ask)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(time.Second)
			cancel()
		}()

		w.post(ctx, string(body))
		time.Sleep(Config().Timeout)
		synctest.Wait()

		photos := 0
		for craft := range crafts {
			for _, p := range w.sampleOf(ask, craft) {
				photos += w.stage.requests(p.photo)
			}
		}
		if want := len(crafts) * ask.Knitting.Count; photos != want {
			t.Errorf("an abandoned list asked for %d photos, want only the first round's %d", photos, want)
		}
	})
}

// A craft the request names no pair for is refused loudly rather than given another craft's.
func TestAskedOfPanicsForACraftItDoesNotName(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("askedOf returned for an unnamed craft, want a panic")
		}
	}()

	askedOf(newRequest(1, 1), boundary.CraftingCraft("weaving"))
}
