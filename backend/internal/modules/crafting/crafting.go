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

// craft is one craft: its name on the boundary, its feed, its failure's wording, and what a
// request asks of it.
type craft struct {
	key     boundary.CraftingCraft
	feedURL string
	failure boundary.CraftingFailureMessage
	asked   func(boundary.CraftingRequest) boundary.CraftingFeedRequest
}

// crafts are the crafts the module carries, in the order they are shown (SRS079<!-- The crafting
// module puts each craft's chosen projects, or that craft's failure, across the boundary -->).
var crafts = []craft{
	{boundary.Knitting, "https://www.allfreeknitting.com/rss-feed", boundary.KnittingFeedUnavailable, func(r boundary.CraftingRequest) boundary.CraftingFeedRequest { return r.Knitting }},
	{boundary.Sewing, "https://www.allfreesewing.com/rss-feed", boundary.SewingFeedUnavailable, func(r boundary.CraftingRequest) boundary.CraftingFeedRequest { return r.Sewing }},
	{boundary.Quilting, "https://www.favequilts.com/rss-feed", boundary.QuiltingFeedUnavailable, func(r boundary.CraftingRequest) boundary.CraftingFeedRequest { return r.Quilting }},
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

// validate refuses a request with a count or window outside the bounds. The text says what is
// accepted and never echoes what was sent.
func validate(request boundary.CraftingRequest) error {
	for _, c := range crafts {
		asked := c.asked(request)
		if asked.Count < 1 || asked.Count > maxCount || asked.Count > asked.FromNewest || asked.FromNewest > maxFromNewest {
			return fmt.Errorf("the count must be 1 to %d and its window no smaller than the count and at most %d",
				maxCount, maxFromNewest)
		}
	}
	return nil
}

// Config is the policy this module's feed supplier runs under.
//
// SuccessTTL is how long a feed or a photo is served from cache, which meets
// SRS083<!-- The crafting module asks an answering source at most once in twenty-four hours for a craft's feed -->
// for a feed and SRS085<!-- The crafting module asks for a photo only among the newest posts its craft samples from, at most once in twenty-four hours while it answers -->
// for a photo; NegativeTTL is a failing feed's own bound
// (SRS084<!-- The crafting module asks a failing source no more often than once every five minutes for a craft's feed -->).
// RequestsPerMinute, Burst and MaxBytes are this module's free choices, recorded in
// docs/contracts/module-contract.md § Writing the module's requirements.
func Config() upstream.Config {
	return upstream.Config{
		SuccessTTL:        24 * time.Hour,
		NegativeTTL:       5 * time.Minute,
		RequestsPerMinute: 10,
		Burst:             len(crafts) * (1 + maxCount),
		Timeout:           upstream.DefaultTimeout,
		MaxBytes:          1 << 20,
	}
}

// photoConfig is the policy the photo supplier runs under: Config with no failure held, so a photo
// that fails is asked for again.
func photoConfig() upstream.Config {
	policy := Config()
	policy.NegativeTTL = 0
	return policy
}

// cardHold is how long a card is held from the time it is stored.
const cardHold = 24 * time.Hour

// validatePlace refuses a card request outside its bounds and returns the craft's index. The text
// says what is accepted and never echoes what was sent.
func validatePlace(request boundary.CraftingCardRequest) (int, error) {
	at := slices.IndexFunc(crafts, func(c craft) bool { return c.key == request.Craft })
	if at < 0 || request.Position < 1 || request.Position > maxCount ||
		request.FromNewest < 1 || request.FromNewest > maxFromNewest || request.Position > request.FromNewest ||
		request.Size < 1 {
		return 0, fmt.Errorf("the craft must be one the module carries, the position 1 to %d, the window no smaller than the position and at most %d, and the size at least 1",
			maxCount, maxFromNewest)
	}
	return at, nil
}

// candidates is the newest fromNewest of projects, less those whose photo path is in carded.
func candidates(projects []project, fromNewest int, carded []string) []project {
	var out []project
	for _, p := range projects[:min(fromNewest, len(projects))] {
		if !slices.Contains(carded, p.photo) {
			out = append(out, p)
		}
	}
	return out
}
