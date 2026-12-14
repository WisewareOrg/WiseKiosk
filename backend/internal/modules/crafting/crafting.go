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
func photoType(body []byte) (string, error) {
	switch {
	case bytes.HasPrefix(body, []byte("\xFF\xD8\xFF")):
		return "image/jpeg", nil
	case bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", nil
	}
	return "", fmt.Errorf("the photo is neither a JPEG nor a PNG")
}

// sample is a craft's projects for the interval at falls in: the count asked for of the newest
// asked.FromNewest, taken in turn from an offset the interval sets. An interval is one feed hold,
// counted from the epoch.
func sample(projects []project, asked boundary.CraftingFeedRequest, at time.Time) []project {
	window := projects[:min(asked.FromNewest, len(projects))]
	chosen := make([]project, min(asked.Count, len(window)))
	if len(chosen) == 0 {
		return chosen
	}
	interval := at.Unix() / int64(Config().SuccessTTL/time.Second)
	start := int(interval * int64(asked.Count) % int64(len(window)))
	for i := range chosen {
		chosen[i] = window[(start+i)%len(window)]
	}
	return chosen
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

// Config is the policy this module's supplier runs under.
//
// SuccessTTL is how long a feed or a photo is served from cache, and the length of the interval a
// sample holds for. NegativeTTL is the failing path's own bound. RequestsPerMinute, Burst and
// MaxBytes are this module's free choices, recorded in docs/contracts/module-contract.md § Writing
// the module's requirements.
func Config() upstream.Config {
	return upstream.Config{
		SuccessTTL:        24 * time.Hour,
		NegativeTTL:       5 * time.Minute,
		RequestsPerMinute: 10,
		Burst:             len(crafts) * (1 + maxCount), // one cold reading: each craft's feed, and the photo of each of its projects at the largest count
		Timeout:           upstream.DefaultTimeout,
		MaxBytes:          1 << 20,
	}
}
