package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/weftwood/weftwood/route"
)

// Auction is something for sale.
type Auction struct {
	ID, Title string
	Bids      []Bid // newest first
}

// Highest returns the highest bid, or 0.
func (a Auction) Highest() int {
	if len(a.Bids) == 0 {
		return 0
	}
	return a.Bids[0].Amount
}

type Bid struct {
	N, Amount int
	Name      string
}

// store stands in for a database.
var store = struct {
	sync.Mutex
	auctions map[string]Auction
}{auctions: map[string]Auction{
	"clock": {ID: "clock", Title: "Station clock", Bids: []Bid{{N: 1, Amount: 120, Name: "Ada"}}},
	"lamp":  {ID: "lamp", Title: "Desk lamp", Bids: []Bid{{N: 1, Amount: 40, Name: "Alan"}}},
	"radio": {ID: "radio", Title: "Valve radio"},
}}

// liveAuction and liveAuctions load what the live blocks show.
var (
	liveAuction = route.NewLive("auction", func(_ context.Context, id string) (Auction, error) {
		store.Lock()
		defer store.Unlock()
		a, ok := store.auctions[id]
		if !ok {
			return Auction{}, route.NotFound()
		}
		return a, nil
	})
	liveAuctions = route.NewLive("auctions", func(context.Context, struct{}) ([]Auction, error) {
		store.Lock()
		defer store.Unlock()
		var all []Auction
		for _, a := range store.auctions {
			all = append(all, a)
		}
		slices.SortFunc(all, func(a, b Auction) int {
			return cmp.Or(b.Highest()-a.Highest(), cmp.Compare(a.ID, b.ID))
		})
		return all, nil
	})
)

var errTooLow = errors.New("bid is too low")

// PlaceBid saves a bid and updates the pages that show the auction.
func PlaceBid(id, name string, amount int) error {
	err := func() error {
		store.Lock()
		defer store.Unlock()
		a, ok := store.auctions[id]
		if !ok {
			return route.NotFound()
		}
		if amount <= a.Highest() {
			return errTooLow
		}
		// A new slice, since pages may still be reading the old one.
		a.Bids = append([]Bid{{N: len(a.Bids) + 1, Amount: amount, Name: name}}, a.Bids...)
		store.auctions[id] = a
		return nil
	}()
	if err == nil {
		liveAuction.Changed(id)
		liveAuctions.Changed(struct{}{})
	}
	return err
}

// Sell starts an auction.
func Sell(id, title string) {
	store.Lock()
	store.auctions[id] = Auction{ID: id, Title: title}
	store.Unlock()
	liveAuctions.Changed(struct{}{})
}

// Close ends an auction, whose page is then gone.
func Close(id string) {
	store.Lock()
	delete(store.auctions, id)
	store.Unlock()
	liveAuction.Changed(id)
	liveAuctions.Changed(struct{}{})
}
