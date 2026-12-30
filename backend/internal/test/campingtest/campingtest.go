// Package campingtest writes the camping source's answers in the source's own shape, for the module's
// tests and the process tier's footprint run. It is test plumbing (docs/TESTING.md, a non-test package
// named <thing>test).
package campingtest

import (
	"encoding/json"
	"fmt"
)

// TB is the part of [testing.TB] the helpers use; a *testing.T and a *testing.F satisfy it. It is declared
// here because a file not named *_test.go does not import the testing package.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

// ImageHost is the host the source names its photos on.
const ImageHost = "www.nps.gov"

// Address is one entry of a campground record's addresses.
type Address struct{ Kind, State string }

// Physical is a record's physical address, in state.
func Physical(state string) Address { return Address{"Physical", state} }

// Mailing is a record's mailing address, in state.
func Mailing(state string) Address { return Address{"Mailing", state} }

// Record is one campground of a written list. RecordOf gives its defaults: a recreational vehicle
// allowed, a description, a physical address in UT and one photo on the image host.
type Record struct {
	ID, Name, ParkCode, Description string
	RV, Trailer                     string
	Addresses                       []Address
	Images                          []string
}

// PhotoAddress is the address a list names for a photo at path on the image host.
func PhotoAddress(path string) string { return "https://" + ImageHost + path }

// RecordOf is a campground eligible by default, named name, in park parkCode.
func RecordOf(name, parkCode string) Record {
	return Record{
		ID: "id-" + name, Name: name, ParkCode: parkCode, Description: "A place to camp called " + name + ".",
		RV: "1", Trailer: "0", Addresses: []Address{Physical("UT"), Mailing("UT")},
		Images: []string{PhotoAddress("/" + name + "/p1.jpg")},
	}
}

// CampgroundN is c<n>, in park p<(n+1)/2>, with photos /c<n>/p1.jpg to /c<n>/p14.jpg.
func CampgroundN(n int) Record {
	r := RecordOf(fmt.Sprintf("c%d", n), fmt.Sprintf("p%d", (n+1)/2))
	r.Images = nil
	for p := 1; p <= 14; p++ {
		r.Images = append(r.Images, PhotoAddress(fmt.Sprintf("/c%d/p%d.jpg", n, p)))
	}
	return r
}

func (r Record) json() map[string]any {
	addresses := []map[string]any{}
	for _, a := range r.Addresses {
		addresses = append(addresses, map[string]any{"type": a.Kind, "stateCode": a.State, "city": "SENTINEL-CITY", "line1": "SENTINEL-STREET"})
	}
	images := []map[string]any{}
	for _, i := range r.Images {
		images = append(images, map[string]any{"url": i, "credit": "SENTINEL-CREDIT", "title": "SENTINEL-TITLE", "altText": "SENTINEL-ALT", "caption": "SENTINEL-CAPTION"})
	}
	return map[string]any{
		"id": r.ID, "name": r.Name, "parkCode": r.ParkCode, "description": r.Description,
		"accessibility": map[string]any{"rvAllowed": r.RV, "trailerAllowed": r.Trailer},
		"addresses":     addresses, "images": images,
		"url":            "https://www.nps.gov/SENTINEL-PAGE.htm",
		"contacts":       map[string]any{"emailAddresses": []map[string]any{{"emailAddress": "SENTINEL-National-Park-Service@nps.gov"}}},
		"reservationUrl": "https://SENTINEL.example/reserve", "fees": []map[string]any{{"cost": "SENTINEL-FEE"}}, "operator": "SENTINEL-OPERATOR",
	}
}

// List is the source's answer to the campgrounds request for records.
func List(t TB, records ...Record) []byte {
	t.Helper()
	data := []map[string]any{}
	for _, r := range records {
		data = append(data, r.json())
	}
	return marshal(t, map[string]any{"total": fmt.Sprint(len(data)), "limit": "1000", "start": "0", "data": data})
}

// Park is the source's answer to the parks request for one park.
func Park(t TB, code, fullName, description, states string) []byte {
	t.Helper()
	return marshal(t, map[string]any{"total": "1", "limit": "1", "start": "0", "data": []map[string]any{
		{"id": "park-" + code, "parkCode": code, "fullName": fullName, "description": description, "states": states,
			"entranceFees": []map[string]any{{"cost": "SENTINEL-FEE"}}, "designation": "SENTINEL-DESIGNATION"},
	}})
}

func marshal(t TB, body map[string]any) []byte {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("writing the source's answer: %v", err)
	}
	return encoded
}
