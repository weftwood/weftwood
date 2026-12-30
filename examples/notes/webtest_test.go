package main

import (
	"strings"
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestNotes(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/notes")
	page.Click("Tally")
	page.Within(".tally").See("1")
	page.Fill("Title", "Groceries")
	page.Fill("Text", "Milk & <eggs>")
	page.Click("Create note")
	page.See("Milk & <eggs>")
	page.Click("Like")
	page.Within("article").See("1")
	page.Fill("Title", "x")
	page.SkipBrowserChecks()
	page.Click("Save note")
	page.Status(422)
	page.Fill("Title", "Shopping")
	page.Click("Save note")
	page.See("Your changes are saved.")
	page.Click("Notebook index")
	page.Click("Shopping")
	page.Within("article").See("Milk")
	page.DontSee("Your changes are saved.")
	page.Click("Delete note")
	page.At("/notes")
	page.DontSee("Shopping")

	// Another visitor.
	webtest.Open(t, newHandler(), "/nowhere").Status(404)
}

func TestAttachment(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/attachments")
	png := []byte("\x89PNG\r\n\x1a\n0123456789")
	page.Fill("Caption", "A cat")
	page.Attach("Image (PNG or JPEG, up to 2 MB)", "cat.png", png)
	page.Click("Attach image")
	page.See("A cat — cat.png (image/png, 18 bytes)")
}

func TestDownload(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/notes")
	page.Click("Download all notes")
	if got := string(page.Body()); !strings.HasPrefix(got, "id,title,text\nrouting,Routing,") {
		t.Errorf("the file is %q", got)
	}
	if got := page.Header("Content-Disposition"); got != `attachment; filename="notes.csv"` {
		t.Errorf("Content-Disposition: %s", got)
	}
}
