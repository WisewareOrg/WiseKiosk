// Package crafting is the crafting module's shaping library and the policy its
// route runs under. Every function here is pure: no I/O, no clock, no secret
// (docs/contracts/module-contract.md § The six parts, part 4).
package crafting

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// Module names this module in a failure body (the boundary path's final segment).
const Module = "crafting"

// craft is one craft: its name on the boundary and its feed.
type craft struct {
	key     boundary.CraftingCraft
	feedURL string
}

// crafts are the crafts the module carries; the order they are shown in is the page's
// (SRS079<!-- The crafting module carries each place's project across the boundary, and shows a craft with none as that craft's failure -->).
var crafts = []craft{
	{boundary.Knitting, "https://www.allfreeknitting.com/rss-feed"},
	{boundary.Sewing, "https://www.allfreesewing.com/rss-feed"},
	{boundary.Quilting, "https://www.favequilts.com/rss-feed"},
}

// imageHost is the one host a photo is taken from (SRS073<!-- The crafting module takes its projects from one external craft-project source, and their photos only from its image host, for projects its feeds name -->).
const imageHost = "irepo.primecp.com"

// project is one post of a feed that can be shown: its title and its photo's path on the image host.
type project struct{ title, photo string }

// excludedCategories are the categories that hold no project, across all feeds, and
// excludedTitleWords the words that mark a title as holding none
// (SRS077<!-- The crafting module leaves out posts with no photo, filed under a category that holds
// no project, or titled as an eBook or lookbook -->).
var (
	excludedCategories = []string{
		"Knitting Tutorials", "Tips for Knitting", "Knitting Companies", "Knitting for Charity", "Knitting Collections",
		"Sewing Tips and Tricks", "Basics and Tutorials", "Reference Information", "Sewing Charity List", "Sewing Company Profiles", "Sewing Designers",
		"Beginner Basics", "Techniques & Videos", "Quilt Companies", "Organizing", "Quilt for Charity", "Monthly Quilting Favorites", "Sew a Quilt",
	}
	excludedTitleWords = []string{"ebook", "ebooks", "e-book", "e-books", "lookbook", "lookbooks"}
)

// listed reports whether word is one of names, compared whole and case-folded.
func listed(names []string, word string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, word) })
}

// excludedTitle reports whether title has a word in excludedTitleWords. A word is a run of
// letters and digits, joined by a hyphen-minus only where a letter or digit stands on each side;
// any other character ends it.
func excludedTitle(title string) bool {
	runes := []rune(title)
	forming := func(i int) bool {
		return i >= 0 && i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]))
	}
	var word strings.Builder
	for i, r := range runes {
		if forming(i) || r == '-' && forming(i-1) && forming(i+1) {
			word.WriteRune(r)
			continue
		}
		if listed(excludedTitleWords, word.String()) {
			return true
		}
		word.Reset()
	}
	return listed(excludedTitleWords, word.String())
}

// parseFeed reads a feed's posts, newest first as the feed gives them, leaving out those with no
// photo on the image host, filed under an excluded category or titled with an excluded word.
func parseFeed(body []byte) ([]project, error) {
	var feed struct {
		Items []struct {
			Title      string   `xml:"title"`
			Categories []string `xml:"category"`
			Enclosure  struct {
				URL string `xml:"url,attr"`
			} `xml:"enclosure"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, err
	}

	var projects []project
	for _, item := range feed.Items {
		photo, admitted := photoPath(item.Enclosure.URL)
		if !admitted || excludedTitle(item.Title) ||
			slices.ContainsFunc(item.Categories, func(c string) bool { return listed(excludedCategories, strings.TrimSpace(c)) }) {
			continue
		}
		projects = append(projects, project{title: item.Title, photo: photo})
	}
	return projects, nil
}

// photoPath is the path, with any query, of an https address on the image host with no userinfo
// and no explicit port; it reports false for any other address.
func photoPath(raw string) (string, bool) {
	address, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || address.Scheme != "https" || address.User != nil || address.Port() != "" ||
		!strings.EqualFold(address.Hostname(), imageHost) {
		return "", false
	}
	return address.RequestURI(), true
}

// photoType is the media type of a photo, typed by its bytes alone: a JPEG or a PNG, and nothing
// else (SRS078<!-- The crafting module admits a photo only when its bytes are a JPEG or a PNG image -->).
func photoType(body []byte) (boundary.CraftingMediaType, error) {
	switch {
	case bytes.HasPrefix(body, []byte("\xFF\xD8\xFF")):
		return boundary.Imagejpeg, nil
	case bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")):
		return boundary.Imagepng, nil
	}
	return "", fmt.Errorf("the photo is neither a JPEG nor a PNG")
}

// The bounds a request is judged against.
const (
	maxCount      = 16
	maxFromNewest = 50
)

// Config is the policy this module's feed supplier runs under.
//
// SuccessTTL is 0: the module holds each place's card itself (cardHold), so a feed is asked only to
// fill a place no held card fills
// (SRS083<!-- The crafting module asks its source for a craft's feed only to fill a place no held project fills, one request at a time -->).
// NegativeTTL is a failing feed's own bound
// (SRS084<!-- The crafting module asks a failing source no more often than once every five minutes for a craft's feed -->).
// RequestsPerMinute, Burst and MaxBytes are this module's free choices, recorded in
// docs/contracts/module-contract.md § Writing the module's requirements.
func Config() upstream.Config {
	return upstream.Config{
		SuccessTTL:        0,
		NegativeTTL:       5 * time.Minute,
		RequestsPerMinute: 10,
		Burst:             len(crafts) * maxCount,
		Timeout:           upstream.DefaultTimeout,
		MaxBytes:          1 << 20,
	}
}

// photoConfig is the policy the photo supplier runs under: Config with no failure held, so a photo
// that fails is asked for again, and the photo ceiling for MaxBytes.
func photoConfig() upstream.Config {
	policy := Config()
	policy.NegativeTTL = 0
	policy.MaxBytes = photoCeiling
	return policy
}

// photoCeiling is the most bytes a photo's download may carry, a free choice recorded in
// docs/contracts/module-contract.md § Writing the module's requirements.
const photoCeiling = 2304 << 10

// cardHold is how long a card is held from just before the feed read it was chosen from began
// (SRS082<!-- Each project the crafting module shows was chosen from its source no more than twenty-four hours and five minutes before -->, SRS076<!-- The crafting module keeps a held project in its place until its hold ends, and fills an empty place from the newest in its craft's window -->;
// the read deadline is reasoned in docs/ARCHITECTURE.md § Frontend). A card last answered before
// chosenAt+cardHold is replaced by the next read, which begins within 5 minutes of the read that
// answered it began and ends within the 35 second read deadline, so a shown card is under
// 24 h - 1 min + 5 min + 35 s old, below 24 h 5 min. 24 h - 1 min after chosenAt is also before
// 24 h after the photo loaded.
const cardHold = 24*time.Hour - time.Minute

// photoHold is how long a photo that answered is not asked for again
// (SRS085<!-- The crafting module asks for a photo only among the newest posts its craft samples from, at most once in twenty-four hours while it answers -->).
const photoHold = 24 * time.Hour

// validatePlace refuses a card request outside its bounds and returns the craft's index. The text
// says what is accepted and never echoes what was sent.
func validatePlace(request boundary.CraftingRequest) (int, error) {
	at := slices.IndexFunc(crafts, func(c craft) bool { return c.key == request.Craft })
	if at < 0 || request.Position < 1 || request.Position > maxCount ||
		request.FromNewest < 1 || request.FromNewest > maxFromNewest || request.Position > request.FromNewest ||
		request.Size < 1 {
		return 0, fmt.Errorf("the craft must be one the module carries, the position 1 to %d, the window no smaller than the position and at most %d, and the size at least 1",
			maxCount, maxFromNewest)
	}
	return at, nil
}

// candidates is the newest fromNewest of projects, less those whose photo path is in excluded.
func candidates(projects []project, fromNewest int, excluded []string) []project {
	var out []project
	for _, p := range projects[:min(fromNewest, len(projects))] {
		if !slices.Contains(excluded, p.photo) {
			out = append(out, p)
		}
	}
	return out
}
