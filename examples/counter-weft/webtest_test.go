package main

import (
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestCounter(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/?start=8")
	counter := page.Within("section", "Counter")
	counter.See("At or below 9")
	page.Click("Increment")
	page.Click("Increment")
	counter.See("10")
	counter.See("Above 9: 10")
	page.Click("Decrement")
	page.Fill("Count input", "-4")
	counter.See("-4")
	counter.DontSee("4")
}

// The counter's script loads on the first click, which still counts.
func TestLazyCounter(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/?start=3&lazy=1")
	page.Click("Increment")
	page.Within("section", "Counter").See("4")
}

func TestTasks(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	page.Fill("Title", "ab")
	page.Click("Add")
	page.See("Enter a title between 3 and 80 characters.")
	page.Fill("Title", "Buy milk")
	page.Press("Enter")
	page.DontSee("Enter a title between 3 and 80 characters.")
	page.Within("li", "Buy milk").Click("Remove")
	page.DontSee("Buy milk")
	page.See("Try a native form")
}

func BenchmarkCounter(b *testing.B) {
	for b.Loop() {
		page := webtest.Open(b, newHandler(), "/?start=3")
		page.Click("Increment")
		page.Within("section", "Counter").See("4")
	}
}
