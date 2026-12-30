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

	light.See("go install")
	light.DontSee("docker pull")
	light.Click("Docker")
	light.See("docker pull")
	light.DontSee("go install")

	preferences := page.Within("section", "Preferences")
	preferences.Click("About the language")
	page.See("The digest is written in this language.")
	page.Press("Escape")
	page.DontSee("The digest is written in this language.")
	preferences.Fill("Display name", "Ada")
	preferences.Choose("Language", "日本語")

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
