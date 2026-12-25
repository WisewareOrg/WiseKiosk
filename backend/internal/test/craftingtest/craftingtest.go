// Package craftingtest writes the crafting source's feeds in the publisher's own shape, for the module's
// tests and the process tier's footprint run. It is test plumbing (docs/TESTING.md, a non-test package
// named <thing>test).
package craftingtest

import (
	"bytes"
	"encoding/xml"
	"fmt"
)

// TB is the part of [testing.TB] the helpers use; a *testing.T and a *testing.F satisfy it. It is declared
// here because a file not named *_test.go does not import the testing package.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

// ImageHost is the host the publisher names its photos on.
const ImageHost = "irepo.primecp.com"

// NoPhoto marks an item written without an enclosure.
const NoPhoto = "\x00no photo"

// Item is one post of a written feed. Its photo defaults to PhotoURL(Title), and NoPhoto writes no
// enclosure.
type Item struct {
	Title      string
	Categories []string
	Photo      string
}

// PhotoURL is the address a feed names for the photo of the post titled title.
func PhotoURL(title string) string { return "https://" + ImageHost + "/" + title + ".jpg" }

// PlainItems is n posts titled prefix1..prefixN, newest first.
func PlainItems(prefix string, n int) []Item {
	items := make([]Item, n)
	for i := range items {
		items[i] = Item{Title: fmt.Sprintf("%s%d", prefix, i+1)}
	}
	return items
}

func escaped(t TB, text string) string {
	t.Helper()
	var out bytes.Buffer
	if err := xml.EscapeText(&out, []byte(text)); err != nil {
		t.Fatalf("escaping %q: %v", text, err)
	}
	return out.String()
}

// Feed is an RSS feed of the items, newest first: channel > item with title, category and
// enclosure@url.
func Feed(t TB, items ...Item) []byte {
	t.Helper()
	var out bytes.Buffer
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel>`)
	for _, item := range items {
		out.WriteString("<item><title>" + escaped(t, item.Title) + "</title>")
		for _, category := range item.Categories {
			out.WriteString("<category>" + escaped(t, category) + "</category>")
		}
		if item.Photo == "" {
			item.Photo = PhotoURL(item.Title)
		}
		if item.Photo != NoPhoto {
			out.WriteString(`<enclosure url="` + escaped(t, item.Photo) + `"/>`)
		}
		out.WriteString("</item>")
	}
	out.WriteString("</channel></rss>")
	return out.Bytes()
}
