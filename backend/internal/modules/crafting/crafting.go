// Package crafting serves the day's craft projects, each a title over its photo.
// This file holds the route's policy, the judgement of a request, and the
// shaping of the source data: the projects a craft feed lists, the day's order of
// them, the judgement of a photo's address and bytes, the backend's day, and the
// interleave of the crafts. Every function in it is pure. route.go reads the
// feeds and walks the day's photos.
package crafting

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// Module names this module in a failure body. It is the same word the boundary
// schema's path ends in.
const Module = "crafting"

// fillBudget is how long a read gives itself to fill its photos, measured from
// the read's start so it contains the feed fetches. It is a free choice,
// recorded in docs/ARCHITECTURE.md § Backend
// (SRS080<!-- The crafting module answers each read within the page's time for one read, however slowly its source answers -->).
const fillBudget = 20 * time.Second

// Config is the policy this module's supplier runs under, one for the feeds and
// the photos alike.
//
// SuccessTTL and NegativeTTL are a feed's holds
// (SRS083<!-- The crafting module asks an answering source at most once in twenty-four hours for a craft's feed -->,
// SRS084<!-- The crafting module asks a failing source no more often than once every five minutes for a craft's feed -->),
// and HoldUntil holds a photo's answer, success or failure, until the backend's
// day ends
// (SRS085<!-- The crafting module asks for any one photo at most once a day, and for one photo at a time within a read -->).
// RequestsPerMinute, Burst and MaxBytes are this module's free choices, recorded
// in docs/contracts/module-contract.md § Writing the module's requirements: the
// burst holds a cold day's fetches at the largest counts, and the one size
// ceiling serves a feed and a photo.
func Config() upstream.Config {
	return upstream.Config{
		SuccessTTL:        24 * time.Hour,
		NegativeTTL:       5 * time.Minute,
		RequestsPerMinute: 10,
		Burst:             64,
		Timeout:           upstream.DefaultTimeout,
		MaxBytes:          1 << 20,
		HoldUntil:         holdUntilDayEnd,
	}
}

// holdUntilDayEnd ends the hold on a photo at the end of the day it was stored
// in. It governs exactly the addresses photoTarget admits, so a feed keeps the
// TTLs.
func holdUntilDayEnd(target string, stored time.Time) (time.Time, bool) {
	if _, ok := photoTarget(target); !ok {
		return time.Time{}, false
	}
	return dayEnd(stored), true
}

// craft is one craft the module shows: the name its request is judged under,
// the name its failure is carried under, the feed its projects are listed in,
// and what a request asks of it.
type craft struct {
	name    string
	display string
	url     string
	asked   func(boundary.CraftingRequest) boundary.CraftingFeedRequest
}

// craftFeeds is every craft, in the order a round of the interleave takes them.
var craftFeeds = [...]craft{
	{
		name:    "knitting",
		display: "Knitting",
		url:     "https://www.allfreeknitting.com/rss-feed",
		asked:   func(r boundary.CraftingRequest) boundary.CraftingFeedRequest { return r.Knitting },
	},
	{
		name:    "sewing",
		display: "Sewing",
		url:     "https://www.allfreesewing.com/rss-feed",
		asked:   func(r boundary.CraftingRequest) boundary.CraftingFeedRequest { return r.Sewing },
	},
	{
		name:    "quilting",
		display: "Quilting",
		url:     "https://www.favequilts.com/rss-feed",
		asked:   func(r boundary.CraftingRequest) boundary.CraftingFeedRequest { return r.Quilting },
	},
}

// unavailable is the one wording a craft's failure carries, whatever made it
// fail.
func (c craft) unavailable() string {
	return c.display + " feed unavailable"
}

// The bounds a craft's count and window are judged against
// (SRS074<!-- The crafting module admits per craft a daily count of 1 to 16 and a recent window of 1 to 50 no smaller than the count -->).
const (
	maxPerDay     = 16
	maxFromNewest = 50
)

// validate judges each craft's count and window against the bounds above, the
// window no smaller than the count. A craft the body left out decodes to a count
// of 0, which the bounds refuse. The returned error's text is what the rejection
// renders, so it says what is accepted and never echoes what was sent.
func validate(request boundary.CraftingRequest) error {
	for _, c := range craftFeeds {
		asked := c.asked(request)
		if asked.PerDay < 1 || asked.PerDay > maxPerDay || asked.FromNewest < asked.PerDay || asked.FromNewest > maxFromNewest {
			return fmt.Errorf("the %s perDay must be from 1 to %d, and its fromNewest from perDay to %d", c.name, maxPerDay, maxFromNewest)
		}
	}
	return nil
}

// interleave takes each craft's entries by position: every craft's first, then
// every craft's second, a craft that has run out dropping out of later rounds
// (SRS079<!-- The crafting module puts each craft's chosen projects, or that craft's failure, across the boundary -->).
func interleave(perCraft ...[]boundary.CraftingEntry) []boundary.CraftingEntry {
	total := 0
	for _, entries := range perCraft {
		total += len(entries)
	}
	out := make([]boundary.CraftingEntry, 0, total)
	for i := 0; len(out) < total; i++ {
		for _, entries := range perCraft {
			if i < len(entries) {
				out = append(out, entries[i])
			}
		}
	}
	return out
}

// imageHost is the one host a photo is fetched from.
const imageHost = "irepo.primecp.com"

// nonProjectCategories holds the categories that file no project, lower case. A
// post's category is compared whole, trimmed and case-folded; the video-tutorial
// and miscellaneous categories are deliberately absent.
var nonProjectCategories = map[string]bool{
	"knitting tutorials":         true,
	"tips for knitting":          true,
	"knitting companies":         true,
	"knitting for charity":       true,
	"knitting collections":       true,
	"sewing tips and tricks":     true,
	"basics and tutorials":       true,
	"reference information":      true,
	"sewing charity list":        true,
	"sewing company profiles":    true,
	"sewing designers":           true,
	"beginner basics":            true,
	"techniques & videos":        true,
	"quilt companies":            true,
	"organizing":                 true,
	"quilt for charity":          true,
	"monthly quilting favorites": true,
}

// candidate is one feed item that can be shown: its title as the feed spells it
// and its photo address as the feed names it, not yet judged.
type candidate struct {
	title string
	photo string
}

type feed struct {
	Items []struct {
		Title      string   `xml:"title"`
		Categories []string `xml:"category"`
		Enclosures []struct {
			URL string `xml:"url,attr"`
		} `xml:"enclosure"`
	} `xml:"channel>item"`
}

// candidates parses a feed body and drops items with no photo or in an excluded
// category, keeping document order. The photo is the item's first enclosure's
// url. It errs only where the body does not decode as XML.
func candidates(body []byte) ([]candidate, error) {
	var f feed
	if err := xml.Unmarshal(body, &f); err != nil {
		return nil, fmt.Errorf("decoding feed: %w", err)
	}

	var out []candidate
	for _, item := range f.Items {
		if len(item.Enclosures) == 0 || strings.TrimSpace(item.Enclosures[0].URL) == "" {
			continue
		}
		if slices.ContainsFunc(item.Categories, func(c string) bool {
			return nonProjectCategories[strings.ToLower(strings.TrimSpace(c))]
		}) {
			continue
		}
		out = append(out, candidate{title: item.Title, photo: item.Enclosures[0].URL})
	}
	return out, nil
}

// dayOrder returns the first fromNewest of from, permuted as a pure function of
// those items and day's date. The permutation sorts by a SHA-256 of the date and
// the item, so it holds on every toolchain. It returns a new slice.
func dayOrder(from []candidate, fromNewest int, day time.Time) []candidate {
	window := slices.Clone(from[:max(0, min(fromNewest, len(from)))])
	date := day.Format(time.DateOnly)

	key := func(c candidate) [sha256.Size]byte {
		return sha256.Sum256([]byte(date + "\x00" + c.title + "\x00" + c.photo))
	}
	slices.SortStableFunc(window, func(a, b candidate) int {
		ka, kb := key(a), key(b)
		return bytes.Compare(ka[:], kb[:])
	})
	return window
}

// photoTarget judges an address a feed names. ok is true only for https on the
// image host at its default port, and target is then the address to request.
func photoTarget(named string) (target string, ok bool) {
	u, err := url.Parse(named)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return "", false
	}
	if !strings.EqualFold(u.Hostname(), imageHost) {
		return "", false
	}
	u.Host = imageHost
	return u.String(), true
}

var errPhotoType = errors.New("photo is neither a JPEG nor a PNG")

// photoData admits a JPEG or PNG body, judged on its bytes, as one data: URI
// carrying the sniffed type. It errs on any other body.
func photoData(body []byte) (string, error) {
	mimeType := http.DetectContentType(body)
	if mimeType != "image/jpeg" && mimeType != "image/png" {
		return "", errPhotoType
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(body), nil
}

// backendDay is the start of t's day in t's own location.
func backendDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// dayEnd is the start of the day after t's.
func dayEnd(t time.Time) time.Time {
	y, m, d := backendDay(t).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
}
