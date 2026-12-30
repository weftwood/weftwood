package main

import (
	"testing"

	"github.com/weftwood/weftwood/examples/live/app"
	"github.com/weftwood/weftwood/webtest"
)

func TestLiveBids(t *testing.T) {
	app.Sell("globe", "Globe")
	h := newHandler(nil)
	ada, alan := webtest.Open(t, h, "/auctions/globe"), webtest.Open(t, h, "/")
	ada.Click("Watch Globe")
	alan.Click("Globe")
	alan.Fill("Name", "Alan")
	alan.Fill("Bid in dollars", "20")
	alan.Click("Place bid")
	alan.See("Highest bid: $20")
	ada.See("Highest bid: $20")

	ada.Click("Pause updates")
	bid(t, "globe", "Grace", 30)
	alan.See("Highest bid: $30")
	ada.DontSee("$30")
	ada.Click("Pause updates")
	ada.See("Highest bid: $30")
}
