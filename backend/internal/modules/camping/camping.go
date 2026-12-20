// Package camping is the camping module's shaping library and the policy its
// route runs under. Every function here is pure: no I/O, no clock, no secret
// (docs/contracts/module-contract.md § The six parts, part 4).
package camping

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/moodboard"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/photo"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// Module names this module in a failure body (the boundary path's final segment).
const Module = "camping"

const (
	// listURL is the source's campground list, asked once for every park.
	listURL = "https://developer.nps.gov/api/v1/campgrounds?limit=1000"
	// recordsHost serves the list and the parks; the key goes to it alone.
	recordsHost = "developer.nps.gov"
	// imageHost is the one host a photo is taken from.
	imageHost = "www.nps.gov"
	// keyHeader carries the key on a request to the records host.
	keyHeader = "X-Api-Key"
	// photoWidth is the width a photo is asked of the image host at, in pixels.
	photoWidth = 1000
)

// parkURL is the address of the park whose code is code; the code is escaped, never concatenated.
func parkURL(code string) string {
	return "https://" + recordsHost + "/api/v1/parks?" + url.Values{"parkCode": {code}}.Encode()
}

// photoTarget is the address of the photo at path on the image host, asked at width pixels.
func photoTarget(path string, width int) string {
	return "https://" + imageHost + path + "?maxwidth=" + fmt.Sprint(width)
}

// The bounds a request is judged against.
const (
	maxCount  = 24
	maxPhotos = 14
)

// campground is one eligible campground of the list: its photos are bare paths on the image host, in list order.
type campground struct {
	id, name, parkCode, state, description string
	photos                                 []string
}

// parseCampgrounds decodes the list and keeps the campgrounds a trailer or an RV can use that have a
// description and at least one photo on the image host, each with its first maxPhotos such photos.
func parseCampgrounds(body []byte) ([]campground, error) {
	var list struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			ParkCode      string `json:"parkCode"`
			Description   string `json:"description"`
			Accessibility struct {
				RVAllowed      string `json:"rvAllowed"`
				TrailerAllowed string `json:"trailerAllowed"`
			} `json:"accessibility"`
			Addresses []struct {
				Type      string `json:"type"`
				StateCode string `json:"stateCode"`
			} `json:"addresses"`
			Images []struct {
				URL string `json:"url"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}

	var out []campground
	for _, record := range list.Data {
		if record.Accessibility.RVAllowed != "1" && record.Accessibility.TrailerAllowed != "1" || strings.TrimSpace(record.Description) == "" {
			continue
		}
		var photos []string
		for _, image := range record.Images {
			if len(photos) == maxPhotos {
				break
			}
			if path, admitted := photo.HostPath(image.URL, imageHost); admitted {
				path, _, _ = strings.Cut(path, "?")
				photos = append(photos, path)
			}
		}
		if len(photos) == 0 {
			continue
		}
		state := ""
		for _, address := range record.Addresses {
			if address.Type == "Physical" && address.StateCode != "" {
				state = address.StateCode
				break
			}
		}
		out = append(out, campground{
			id: record.ID, name: record.Name, parkCode: record.ParkCode, state: state,
			description: record.Description, photos: photos,
		})
	}
	return out, nil
}

var (
	finalParenthetical = regexp.MustCompile(`\s*\([^()]*\)$`)
	dashTail           = regexp.MustCompile(`\s[-–—]+\s.*$`)
	milepostTail       = regexp.MustCompile(`(?i),\s*milepost.*$`)
)

// trimName is name without its surrounding whitespace and, repeatedly, a final parenthetical, a tail after a
// dash set off by whitespace on each side, and a ", Milepost…" tail. A name the removals would empty stands as published.
func trimName(name string) string {
	trimmed := strings.TrimSpace(name)
	for {
		next := trimmed
		for _, tail := range []*regexp.Regexp{finalParenthetical, dashTail, milepostTail} {
			next = strings.TrimSpace(tail.ReplaceAllString(next, ""))
		}
		if next == trimmed {
			break
		}
		trimmed = next
	}
	if trimmed == "" {
		return name
	}
	return trimmed
}

// park is the park a campground is in: its full name, its description, and its state where it has one.
type park struct{ name, description, state string }

// parsePark decodes the answer to a parks request: the first record, its state the sole code of its states.
func parsePark(body []byte) (park, error) {
	var answer struct {
		Data []struct {
			FullName    string `json:"fullName"`
			Description string `json:"description"`
			States      string `json:"states"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return park{}, err
	}
	if len(answer.Data) == 0 {
		return park{}, fmt.Errorf("the answer holds no park")
	}
	record := answer.Data[0]
	state := ""
	if codes := strings.Split(record.States, ","); len(codes) == 1 {
		state = strings.TrimSpace(codes[0])
	}
	return park{name: record.FullName, description: record.Description, state: state}, nil
}

// stateOf is the campground's own state, else its park's, else none; a mailing address is never read.
func stateOf(c campground, p park) string {
	if c.state != "" {
		return c.state
	}
	return p.state
}

// validatePlace refuses a card request outside its bounds. The text says what is accepted and never
// echoes what was sent.
func validatePlace(request boundary.CampingRequest) error {
	if request.Position < 1 || request.Position > maxCount || request.Photos < 1 || request.Photos > maxPhotos ||
		request.Width < 1 || request.Height < 1 {
		return fmt.Errorf("the position must be 1 to %d, the photos 1 to %d, and the box's width and height each at least 1", maxCount, maxPhotos)
	}
	return nil
}

// candidates is the eligible campgrounds none of whose first photos excluded reports.
func candidates(eligible []campground, photos int, excluded func(path string) bool) []campground {
	var out []campground
	for _, c := range eligible {
		answered := false
		for _, path := range c.photos[:min(photos, len(c.photos))] {
			if excluded(path) {
				answered = true
				break
			}
		}
		if !answered {
			out = append(out, c)
		}
	}
	return out
}

// listHold is how long the eligible campgrounds of one list answer are kept (SRS103<!-- While its source answers, the camping module asks it for nothing a campground it draws to show does not need, and for the list or a photo for one box at most once a day -->), the span a held card is served.
const listHold = moodboard.Hold

// photoCeiling is the most bytes a photo's download may carry.
const photoCeiling = 1 << 20

// photoTimeout is the longest one photo download is given: the image host resizes a photo on its first
// request and answers that first byte in up to 40.2 s, so the framework default abandons photos it
// would have delivered.
const photoTimeout = 60 * time.Second

// Config is the policy the supplier of the list and the parks runs under. SuccessTTL is 0: the module
// holds the list and each place's card itself. The key is placed in a header and goes to this host alone.
func Config() upstream.Config {
	return upstream.Config{
		SuccessTTL:        0,
		NegativeTTL:       5 * time.Minute,
		RequestsPerMinute: 10,
		Burst:             1 + maxCount,
		Timeout:           upstream.DefaultTimeout,
		MaxBytes:          8 << 20,
		Secret:            "NPS_API_KEY",
		Inject:            func(request *http.Request, value string) { request.Header.Set(keyHeader, value) },
	}
}

// photoConfig is the policy the photo supplier runs under, written out in full: deriving it from Config
// would carry the key to the image host.
func photoConfig() upstream.Config {
	return upstream.Config{
		SuccessTTL:        0,
		NegativeTTL:       0,
		RequestsPerMinute: 10,
		Burst:             maxCount * maxPhotos,
		Timeout:           photoTimeout,
		MaxBytes:          photoCeiling,
	}
}
