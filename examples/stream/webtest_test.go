package main

import (
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestLateSections(t *testing.T) {
	page := webtest.Open(t, newHandler(nil), "/")
	page.See("Quarterly archive reconciled")
	page.Click("Shell +1")
	page.Within("#shell-counter").See("1")
	page.Click("Late +1")
	page.Within("#late-counter").See("11")
	page.See("Could not load alerts.")
	page.Click("Read about streaming")
	page.At("/about")
	page.Back()
	page.At("/")
}
