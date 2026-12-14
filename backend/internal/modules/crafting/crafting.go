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

// craft is one craft and the feed its projects come from.
type craft struct{ name, feedURL string }

// crafts are the crafts the module carries (SRS079<!-- The crafting module puts each craft's chosen
// projects, or that craft's failure, across the boundary -->).
var crafts = map[boundary.CraftingCraft]craft{
	boundary.Knitting: {"Knitting", "https://www.allfreeknitting.com/rss-feed"},
	boundary.Sewing:   {"Sewing", "https://www.allfreesewing.com/rss-feed"},
	boundary.Quilting: {"Quilting", "https://www.favequilts.com/rss-feed"},
}

// imageHost is the one host a photo is taken from (SRS073<!-- The crafting module takes its projects from one external craft-project source, and their photos only from its image host, for projects its feeds name -->).
const imageHost = "irepo.primecp.com"

// project is one post of a feed that can be shown: its title and the address of
// its photo as the feed wrote it.
type project struct{ title, photo string }

// excludedCategories are the categories that hold no project, across all feeds
// (SRS077<!-- The crafting module leaves out posts with no photo, filed under a category that holds
// no project, or titled as an eBook or lookbook -->).
var excludedCategories = []string{
	"Knitting Tutorials", "Tips for Knitting", "Knitting Companies", "Knitting for Charity", "Knitting Collections",
	"Sewing Tips and Tricks", "Basics and Tutorials", "Reference Information", "Sewing Charity List", "Sewing Company Profiles", "Sewing Designers",
	"Beginner Basics", "Techniques & Videos", "Quilt Companies", "Organizing", "Quilt for Charity", "Monthly Quilting Favorites", "Sew a Quilt",
}

// excluded reports whether category is one of excludedCategories, compared whole,
// trimmed and case-folded.
func excluded(category string) bool {
	return slices.ContainsFunc(excludedCategories, func(name string) bool {
		return strings.EqualFold(name, strings.TrimSpace(category))
	})
}

// excludedTitleWords are the words that mark a post as holding no project when a title
// carries one (SRS077<!-- The crafting module leaves out posts with no photo, filed under a category that holds
// no project, or titled as an eBook or lookbook -->).
var excludedTitleWords = []string{"ebook", "ebooks", "e-book", "e-books", "lookbook", "lookbooks"}

// excludedTitle reports whether title has a word in excludedTitleWords. A word is a
// whitespace-separated token with the punctuation around it trimmed, compared whole and
// case-folded.
func excludedTitle(title string) bool {
	for _, token := range strings.Fields(title) {
		word := strings.TrimFunc(token, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if slices.ContainsFunc(excludedTitleWords, func(listed string) bool { return strings.EqualFold(listed, word) }) {
			return true
		}
	}
	return false
}

// parseFeed reads a feed's posts, newest first as the feed gives them, leaving out
// those with no photo, filed under an excluded category or titled with an excluded word.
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
		photo := strings.TrimSpace(item.Enclosure.URL)
		if photo == "" || slices.ContainsFunc(item.Categories, excluded) || excludedTitle(item.Title) {
			continue
		}
		projects = append(projects, project{title: item.Title, photo: photo})
	}
	return projects, nil
}

// admitPhotoURL reports whether raw is an https address on the image host, with
// no userinfo and no explicit port.
func admitPhotoURL(raw string) bool {
	address, err := url.Parse(raw)
	return err == nil && admittedHost(address)
}

// admittedHost reports whether address is https on the image host, with no userinfo and no
// explicit port.
func admittedHost(address *url.URL) bool {
	return address.Scheme == "https" && address.User == nil && address.Port() == "" &&
		strings.EqualFold(address.Hostname(), imageHost)
}

// photoPath is the path, with any query, of a photo address on the image host; it reports false
// for an address admitPhotoURL refuses.
func photoPath(raw string) (string, bool) {
	address, err := url.Parse(raw)
	if err != nil || !admittedHost(address) {
		return "", false
	}
	return address.RequestURI(), true
}

// photoAddress is the address of the photo at path on the image host; it reports false for a path
// that does not make an address admitPhotoURL admits.
func photoAddress(path string) (string, bool) {
	if !strings.HasPrefix(path, "/") {
		return "", false
	}
	address := "https://" + imageHost + path
	return address, admitPhotoURL(address)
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

// intervalNumber numbers the interval at falls in: the feed's cache hold, counted from the epoch.
func intervalNumber(at time.Time) int64 {
	return at.Unix() / int64(Config().SuccessTTL/time.Second)
}

// sampleOrder is the order projects are tried in during the interval at falls in: the newest
// asked.FromNewest candidates, rotated to start at the interval's offset. The first asked.Count
// are the sample and the rest the next candidates.
func sampleOrder(candidates []project, asked boundary.CraftingFeedRequest, at time.Time) []project {
	window := candidates[:max(0, min(asked.FromNewest, len(candidates)))]
	if len(window) <= asked.Count {
		return slices.Clone(window)
	}
	start := int(intervalNumber(at) * int64(asked.Count) % int64(len(window)))
	return append(slices.Clone(window[start:]), window[:start]...)
}

// The bounds a request is judged against.
const (
	minCount      = 1
	maxCount      = 16
	maxFromNewest = 50
)

// validate refuses a request with a count or window outside the bounds. The text says what is
// accepted and never echoes what was sent.
func validate(request boundary.CraftingRequest) error {
	for _, craft := range craftOrder {
		asked := askedOf(request, craft)
		if asked.Count < minCount || asked.Count > maxCount || asked.Count > asked.FromNewest || asked.FromNewest > maxFromNewest {
			return fmt.Errorf("the count must be %d to %d and its window no smaller than the count and at most %d",
				minCount, maxCount, maxFromNewest)
		}
	}
	return nil
}

// projectEntry is the entry of a project shown with its photo's path on the image host.
func projectEntry(p project, path string) boundary.CraftingEntry {
	return boundary.CraftingEntry{Available: true, Title: &p.title, Photo: &path}
}

// failureEntry is the entry of a craft that has no project to show.
func failureEntry(c craft) boundary.CraftingEntry {
	message := c.name + " feed unavailable"
	return boundary.CraftingEntry{Available: false, Message: &message}
}

// Config is the policy this module's supplier runs under.
//
// SuccessTTL is how long a feed or a loaded photo is served from cache, and the length of the
// interval a sample holds for. NegativeTTL is the failing path's own bound.
// RequestsPerMinute, Burst and MaxBytes are this module's free choices, recorded in
// docs/contracts/module-contract.md § Writing the module's requirements.
func Config() upstream.Config {
	return upstream.Config{
		SuccessTTL:        24 * time.Hour,
		NegativeTTL:       5 * time.Minute,
		RequestsPerMinute: 10,
		Burst:             len(crafts) * (1 + 2*maxCount), // one feed, and each photo at the largest count with one replacement
		Timeout:           upstream.DefaultTimeout,
		MaxBytes:          1 << 20,
	}
}
