package jobstest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/examples/ui-gallery/app"
	"github.com/weftwood/weftwood/route"
)

func chromePath() string {
	for _, candidate := range []string{
		os.Getenv("CHROME_PATH"), "google-chrome", "google-chrome-stable", "chromium",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	} {
		if candidate != "" {
			if path, err := exec.LookPath(candidate); err == nil {
				return path
			}
		}
	}
	return ""
}

// galleryServer is one server of the UI gallery with this build. Its page has a
// stylesheet, a script that starts the combobox, and a date picker whose code
// loads at the first click.
func galleryServer(b *assets.Build) http.Handler {
	return b.Mount(app.Routes(route.Options{
		Assets: b, Styles: []string{"style"}, Scripts: []string{"gallery"}, Navigation: true,
	}))
}

// TestE2EChromeRollout has two servers with different builds behind a proxy
// that sends a page and its files to different servers.
func TestE2EChromeRollout(t *testing.T) {
	path := chromePath()
	if path == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH to run the browser E2E")
	}
	const (
		styled   = `getComputedStyle(document.querySelector(".ui-date-input")).borderTopStyle === "solid"`
		combobox = `document.querySelector("[data-ui-combobox] [aria-expanded=true]") !== null`
		picker   = `document.querySelector(".ui-date-popover").matches(":popover-open") && document.querySelectorAll(".ui-date-day").length > 27`
	)
	// use tries the combobox, which is there from the start, and then the date
	// picker. It does so as a script, so that it also works on a broken page.
	const openCombobox = `(() => {
		const input = document.querySelector("[data-ui-combobox] input:not([type=hidden])");
		input.focus(); input.click();
		input.dispatchEvent(new KeyboardEvent("keydown", {key: "ArrowDown", bubbles: true, cancelable: true}));
		return ` + combobox + `;
	})()`
	const openPicker = `(() => {
		if (!(` + picker + `)) document.querySelector(".ui-date-trigger").click();
		return ` + picker + `;
	})()`
	each(t, func(t *testing.T, d database) {
		for _, tt := range []struct {
			name          string
			share, before bool // before: the page was opened before the deploy
		}{
			{"new page, old server", true, false},
			{"new page, old server, not shared", false, false},
			{"old page, new server", true, true},
			{"old page, new server, not shared", false, true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				files := os.DirFS("../../examples/ui-gallery/webassets")
				oldBuild, newBuild := assets.FromFS(files), deployed(t, files)
				if oldBuild.URL("style") == newBuild.URL("style") {
					t.Fatal("the builds have the same files")
				}
				if tt.share {
					d.exec(d.open(), `DROP TABLE IF EXISTS weft_rollout_files`)
					d.exec(d.open(), `DROP TABLE IF EXISTS weft_rollout_builds`)
					for _, b := range []*assets.Build{oldBuild, newBuild} {
						if err := d.share(d.open(), b); err != nil {
							t.Fatal(err)
						}
					}
				}
				oldServer, newServer := galleryServer(oldBuild), galleryServer(newBuild)
				pages, scripts := newServer, oldServer
				if tt.before {
					pages, scripts = oldServer, newServer
				}
				var mixed atomic.Bool
				mixed.Store(!tt.before)
				proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if mixed.Load() && strings.HasPrefix(r.URL.Path, assets.Prefix) {
						scripts.ServeHTTP(w, r)
						return
					}
					pages.ServeHTTP(w, r)
				}))
				defer proxy.Close()

				opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
				alloc, cancel := chromedp.NewExecAllocator(t.Context(), append(opts, chromedp.ExecPath(path), chromedp.WindowSize(1200, 900))...)
				defer cancel()
				browser, cancel := chromedp.NewContext(alloc)
				defer cancel()
				ctx, cancel := context.WithTimeout(browser, 60*time.Second)
				defer cancel()
				// works reports whether the expression becomes true.
				works := func(expression string) bool {
					limit := 10 * time.Second
					if !tt.share {
						limit = 500 * time.Millisecond
					}
					for end := time.Now().Add(limit); ; time.Sleep(50 * time.Millisecond) {
						var ok bool
						if err := chromedp.Run(ctx, chromedp.Evaluate(expression, &ok)); err != nil {
							t.Fatal(err)
						}
						if ok || time.Now().After(end) {
							return ok
						}
					}
				}
				if err := chromedp.Run(ctx, chromedp.Navigate(proxy.URL)); err != nil {
					t.Fatal(err)
				}
				loaded := tt.share || tt.before
				for what, expression := range map[string]string{"the styles": styled, "the combobox": openCombobox} {
					if got := works(expression); got != loaded {
						t.Errorf("%s: works = %v, want %v", what, got, loaded)
					}
				}
				mixed.Store(true)
				if got := works(openPicker); got != tt.share {
					t.Errorf("the date picker: works = %v, want %v", got, tt.share)
				}
			})
		}
	})
}
