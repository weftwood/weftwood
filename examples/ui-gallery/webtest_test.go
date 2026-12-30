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

func TestOverlays(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	overlays := page.Within("section", "Menus, side panels and toasts")

	// Menu opens, closes with Escape, and submits a native POST action that flashes a toast.
	overlays.DontSee("Edit preferences")
	overlays.Click("Row actions")
	overlays.See("Edit preferences")
	overlays.See("Duplicate")
	page.Press("Escape")
	overlays.DontSee("Edit preferences")

	overlays.Click("Row actions")
	overlays.Click("Duplicate")
	page.See("Entry duplicated.")
	page.Within("dialog[open]").Click("Dismiss")
	page.DontSee("Entry duplicated.")

	// Destructive menu action posts and flashes an error toast.
	overlays = page.Within("section", "Menus, side panels and toasts")
	overlays.Click("Row actions")
	overlays.Click("Delete")
	page.See("Could not delete a protected item.")
	page.Within("dialog[open]").Click("Dismiss")
	page.DontSee("Could not delete a protected item.")

	// Sheet opens as a dialog and closes with Escape and its Close button.
	overlays = page.Within("section", "Menus, side panels and toasts")
	overlays.DontSee("Include archived")
	overlays.Click("Open sheet")
	page.Within("dialog").See("Include archived")
	page.Press("Escape")
	page.DontSee("Include archived")

	overlays.Click("Open sheet")
	page.Within("dialog").Click("Close")
	page.DontSee("Include archived")
}
