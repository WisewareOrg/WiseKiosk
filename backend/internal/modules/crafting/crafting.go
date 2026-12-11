// Package crafting is the crafting module's shaping library and the policy its
// route runs under. Every function here is pure: no I/O, no clock, no secret
// (docs/contracts/module-contract.md § The six parts, part 4).
package crafting

import (
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
)

// Module names this module in a failure body (the boundary path's final segment).
const Module = "crafting"

// craft is one craft and the feed its projects come from.
type craft struct{ name, feedURL string }

// crafts are the module's crafts in interleave order (SRS079<!-- The crafting module puts each
// craft's chosen projects, or that craft's failure, across the boundary -->).
var crafts = [3]craft{
	{"Knitting", "https://www.allfreeknitting.com/rss-feed"},
	{"Sewing", "https://www.allfreesewing.com/rss-feed"},
	{"Quilting", "https://www.favequilts.com/rss-feed"},
}

// imageHost is the one host a photo is taken from (SRS073<!-- The crafting module takes its
// projects from one external craft-project source, and their photos only from that source's image
// host -->).
const imageHost = "irepo.primecp.com"

// feedsAsked returns the request's three feeds in crafts order.
func feedsAsked(request boundary.CraftingRequest) [3]boundary.CraftingFeed {
	return [3]boundary.CraftingFeed{request.Knitting, request.Sewing, request.Quilting}
}

// project is one post of a feed that can be shown: its title and the address of
// its photo as the feed wrote it.
type project struct{ title, photo string }

// excludedCategories are the categories that hold no project, across all feeds
// (SRS077<!-- The crafting module leaves out posts with no photo or filed under a category that
// holds no project -->).
var excludedCategories = []string{
	"Knitting Tutorials", "Tips for Knitting", "Knitting Companies", "Knitting for Charity", "Knitting Collections",
	"Sewing Tips and Tricks", "Basics and Tutorials", "Reference Information", "Sewing Charity List", "Sewing Company Profiles", "Sewing Designers",
	"Beginner Basics", "Techniques & Videos", "Quilt Companies", "Organizing", "Quilt for Charity", "Monthly Quilting Favorites",
}

// excluded reports whether category is one of excludedCategories, compared whole,
// trimmed and case-folded.
func excluded(category string) bool {
	return slices.ContainsFunc(excludedCategories, func(name string) bool {
		return strings.EqualFold(name, strings.TrimSpace(category))
	})
}

// parseFeed reads a feed's posts, newest first as the feed gives them, leaving out
// those with no photo or filed under an excluded category.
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
		if photo == "" || slices.ContainsFunc(item.Categories, excluded) {
			continue
		}
		projects = append(projects, project{title: item.Title, photo: photo})
	}
	return projects, nil
}

// admitPhotoURL reports whether raw is an https address on the image host, with
// no userinfo and no explicit port (SRS073).
func admitPhotoURL(raw string) bool {
	address, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return address.Scheme == "https" && address.User == nil && address.Port() == "" &&
		strings.EqualFold(address.Hostname(), imageHost)
}

// photoURI makes the data URI of a photo, typed by its bytes alone: a JPEG or a
// PNG, and nothing else (SRS078<!-- The crafting module admits a photo only when its bytes are a
// JPEG or a PNG image -->).
func photoURI(body []byte) (string, error) {
	var mime string
	switch {
	case strings.HasPrefix(string(body), "\xFF\xD8\xFF"):
		mime = "image/jpeg"
	case strings.HasPrefix(string(body), "\x89PNG\r\n\x1a\n"):
		mime = "image/png"
	default:
		return "", fmt.Errorf("the photo is neither a JPEG nor a PNG")
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(body), nil
}

// dayNumber numbers the date of at, read in at's own location.
func dayNumber(at time.Time) int64 {
	y, m, d := at.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// todaysOrder is the order projects are tried in on the date of at: the newest
// asked.FromNewest candidates, rotated to start at the day's offset. The first
// asked.PerDay are the day's choice and the rest the next candidates
// (SRS076<!-- The crafting module chooses each craft's projects afresh each day from the newest
// in its window -->).
func todaysOrder(candidates []project, asked boundary.CraftingFeed, at time.Time) []project {
	window := candidates[:max(0, min(asked.FromNewest, len(candidates)))]
	if len(window) <= asked.PerDay {
		return slices.Clone(window)
	}
	start := int(dayNumber(at) * int64(asked.PerDay) % int64(len(window)))
	return append(slices.Clone(window[start:]), window[:start]...)
}

// The bounds a request is judged against (SRS074<!-- The crafting module admits per craft a daily
// count of 1 to 16 and a recent window of 1 to 50 no smaller than the count -->).
const (
	minPerDay     = 1
	maxPerDay     = 16
	maxFromNewest = 50
)

// validate refuses a request whose count or window falls outside the bounds. The
// text says what is accepted and never echoes what was sent.
func validate(request boundary.CraftingRequest) error {
	for i, asked := range feedsAsked(request) {
		if asked.PerDay < minPerDay || asked.PerDay > maxPerDay || asked.PerDay > asked.FromNewest || asked.FromNewest > maxFromNewest {
			return fmt.Errorf("the %s count must be %d to %d and its window no smaller than the count and at most %d",
				strings.ToLower(crafts[i].name), minPerDay, maxPerDay, maxFromNewest)
		}
	}
	return nil
}

// projectEntry is the entry of a project shown with its photo's data URI.
func projectEntry(p project, photo string) boundary.CraftingEntry {
	return boundary.CraftingEntry{Available: true, Title: &p.title, Photo: &photo}
}

// failureEntry is the entry of a craft that has no project to show.
func failureEntry(c craft) boundary.CraftingEntry {
	message := c.name + " feed unavailable"
	return boundary.CraftingEntry{Available: false, Message: &message}
}

// payloadOf interleaves each craft's carried entries by position, a craft that
// carries none standing as its failure entry (SRS079).
func payloadOf(carried [3][]boundary.CraftingEntry) boundary.CraftingPayload {
	longest := 0
	for i := range carried {
		if len(carried[i]) == 0 {
			carried[i] = []boundary.CraftingEntry{failureEntry(crafts[i])}
		}
		longest = max(longest, len(carried[i]))
	}

	entries := make([]boundary.CraftingEntry, 0, len(carried[0])+len(carried[1])+len(carried[2]))
	for round := range longest {
		for _, entry := range carried {
			if round < len(entry) {
				entries = append(entries, entry[round])
			}
		}
	}
	return boundary.CraftingPayload{Entries: entries}
}
