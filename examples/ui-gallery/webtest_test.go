package main

import (
	"strings"
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestGallery(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	light := page.Within("section", "Light")

	light.Click("Preview dialog")
	page.Within("dialog").See("Close")
	page.Press("Escape")
	page.DontSee("Close")

	light.Fill("Assignee", "a")
	page.Press("ArrowDown")
	page.Press("Enter")
	if got := light.Value("Assignee"); got != "Ava" {
		t.Errorf("assignee = %q", got)
	}
	light.Check("Weekly digest")
	if got := light.Value("Weekly digest"); got != "true" {
		t.Errorf("weekly digest = %q", got)
	}
	page.Within("body > header").Click("Dark")
	if !strings.Contains(page.HTML(), `data-theme="dark"`) {
		t.Error("the page is not dark")
	}
}
