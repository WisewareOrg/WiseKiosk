// Package moodboard is the stateful half the mood-board modules share: the held card of each place, the
// record of photos answered, and the answer's writer.
package moodboard

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// Hold is how long a held card is served and how long an answered photo is not asked for again for its
// box; the requirements that set it are named in docs/contracts/module-contract.md.
const Hold = 24 * time.Hour

// photoKey is a photo path with the box it was asked for.
type photoKey struct {
	path          string
	width, height int
}

// slot is a card kept in its place, with the box it was made for and the moment it was held.
type slot[Card any] struct {
	width, height int
	card          Card
	at            time.Time
}

// Board holds the cards of a fixed number of places and the record of photos answered. Build one with New.
type Board[Card any] struct {
	// lock serialises Serve and Amend and guards slots and answered. It is a one-slot channel, not a
	// sync.Mutex: testing/synctest counts a goroutine blocked on a channel as durably blocked,
	// and not one blocked on a mutex, so a test cannot wait for a second request to queue on one.
	lock  chan struct{}
	slots []slot[Card]
	// answered is the moment each photo, at each box, last answered.
	answered map[photoKey]time.Time
}

// New returns a Board of the given number of places, each empty.
func New[Card any](places int) *Board[Card] {
	return &Board[Card]{
		lock:     make(chan struct{}, 1),
		slots:    make([]slot[Card], places),
		answered: map[photoKey]time.Time{},
	}
}

// Fill is what one fill reads and writes: the record of photos answered, at the request's box. It is valid
// only inside the fill it is handed to.
type Fill struct {
	answered      map[photoKey]time.Time
	width, height int
}

// Done reports whether the photo at path answered for this box within Hold.
func (f Fill) Done(path string) bool {
	at, ok := f.answered[photoKey{path, f.width, f.height}]
	return ok && time.Since(at) < Hold
}

// Record notes the photo at path as answered when err is nil or a refusal (Malformed or Oversize:
// SRS085<!-- The crafting module asks for any one photo at most once in twenty-four hours for one box while it answers -->), and reports whether err was a refusal.
func (f Fill) Record(path string, err error) (refused bool) {
	var failure *upstream.Error
	refused = errors.As(err, &failure) && (failure.Outcome == upstream.Malformed || failure.Outcome == upstream.Oversize)
	if err == nil || refused {
		f.answered[photoKey{path, f.width, f.height}] = time.Now()
	}
	return refused
}

// Serve answers place from its held card when the box matches and Hold has not passed; otherwise it runs
// fill exclusively (no other Serve or Amend is in fill, or reads the board, until it returns) under a
// context detached from the request (a fill the page gives up on finishes), holds the card fill returns
// for the box, and returns a shallow copy: its slices are the held card's and must not be written.
// A nil card from fill means the place has none, and is not held.
// The caller validates place (0 <= place < the count given to New) and the box (each side at least 1);
// Serve does not.
func (b *Board[Card]) Serve(ctx context.Context, place, width, height int,
	fill func(ctx context.Context, f Fill) (*Card, error)) (*Card, error) {
	return b.Amend(ctx, place, width, height, func(ctx context.Context, f Fill, held *Card) (*Card, error) {
		if held != nil {
			return held, nil
		}
		return fill(ctx, f)
	})
}

// Amend is Serve where fill is also handed a copy of the card held for place at this box within Hold,
// or nil when none is. A card fill returns for a held card keeps the held moment; any other card is held
// from now. A nil card or an error leaves the place as it was. The copy is shallow: fill must not write
// through its slices.
func (b *Board[Card]) Amend(ctx context.Context, place, width, height int,
	fill func(ctx context.Context, f Fill, held *Card) (*Card, error)) (*Card, error) {
	b.lock <- struct{}{}
	defer func() { <-b.lock }()

	kept := &b.slots[place]
	var held *Card
	at := time.Now()
	if kept.width == width && kept.height == height && time.Since(kept.at) < Hold {
		card := kept.card
		held, at = &card, kept.at
	}

	maps.DeleteFunc(b.answered, func(_ photoKey, answeredAt time.Time) bool { return time.Since(answeredAt) >= Hold })
	card, err := fill(context.WithoutCancel(ctx), Fill{answered: b.answered, width: width, height: height}, held)
	if err != nil || card == nil {
		return nil, err
	}
	*kept = slot[Card]{width: width, height: height, card: *card, at: at}
	copied := *card
	return &copied, nil
}

// Write answers a Route's payload: 204 for nil, else JSON 200.
func Write[Card any](w http.ResponseWriter, card *Card) {
	if card == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(card)
}
