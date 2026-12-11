// Package crafting shapes the crafting module's source data: the projects a craft
// feed lists, the day's order of them, the judgement of a photo's address and
// bytes, and the backend's day. Every function here is pure.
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
)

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
