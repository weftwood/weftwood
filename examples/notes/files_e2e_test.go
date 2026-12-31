package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
)

// TestE2EChromeFiles follows links to a route.weft file. The browser saves the
// file, the page stays as it is, and the handler does no work that is thrown away.
func TestE2EChromeFiles(t *testing.T) {
	srv, server, b, _ := startNav(t)
	b.Run(emulation.SetDeviceMetricsOverride(800, 600, 1, false))
	dir := t.TempDir()
	b.Run(browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorAllow).WithDownloadPath(dir))
	saved := filepath.Join(dir, "notes.csv")
	notes, file, about := app.Path.Notes(), app.Path.NotesExportCsv(), app.Path.About()

	click := func(path string) chromedp.Action {
		return chromedp.Click(`nav a[href="`+path+`"]`, chromedp.ByQuery)
	}

	for _, tc := range []struct {
		name  string
		setup string // changes the link
		hover bool
	}{
		{"download attribute", ``, true},
		{"plain link", `a.removeAttribute("download")`, false},
		{"without enhanced navigation", `a.removeAttribute("download"); a.dataset.weftNav = "off"`, false},
		{"plain link after resting on it", `a.removeAttribute("download")`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(saved)
			rest(b)
			b.Load(server.URL + about)
			b.Do(click(notes))
			b.Mark()
			// The link is in a menu in a dialog. The page stays, and so does the dialog, but the menu closes.
			b.Eval(`{ const a = document.querySelector('a[href="`+file+`"]'); `+tc.setup+`;
				const box = document.createElement("dialog"), m = document.createElement("div"); m.popover = "auto";
				a.replaceWith(box); box.append(m); m.append(a); box.showModal(); m.showPopover(); true }`, nil)
			loads := srv.Count("load", file)
			if tc.hover {
				hover(b, `a[href="`+file+`"]`)
				time.Sleep(200 * time.Millisecond)
			}
			b.Eval(`document.querySelector('a[href="`+file+`"]').click(); true`, nil)
			var data []byte
			for end := time.Now().Add(5 * time.Second); len(data) == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				data, _ = os.ReadFile(saved)
			}
			if want := "id,title,text\n"; len(data) < len(want) || string(data[:len(want)]) != want {
				t.Fatalf("saved %q", data)
			}
			if n := srv.Count("load", file) - loads; n != 1 {
				t.Errorf("the browser asked for the file %d times", n)
			}
			var open string
			b.Eval(`{ const box = document.querySelector("dialog:modal"), menus = document.querySelectorAll(":popover-open").length;
				box?.close(); (box ? "dialog" : "no dialog") + ", menus: " + menus }`, &open)
			if open != "dialog, menus: 0" {
				t.Errorf("still open: %s", open)
			}
			if !b.Marked() || b.Location() != server.URL+notes {
				t.Errorf("at %s, marked %v", b.Location(), b.Marked())
			}
			// Enhanced navigation still works, and Back returns to the notes.
			b.Do(click(about))
			if !b.Marked() || b.Location() != server.URL+about {
				t.Errorf("the next link: at %s, marked %v", b.Location(), b.Marked())
			}
			b.Eval(`history.back(); true`, nil)
			b.WaitURL(server.URL + notes)
			if !b.Marked() {
				t.Error("Back loaded the page again")
			}
			noProblems(t, b, tc.name)
		})
	}
}
