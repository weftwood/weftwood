package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/assets"
)

// TestE2EChromeDeploy opens a page, deploys a new build with different file
// names, and then uses an island whose code was not loaded yet. It works only
// if the new build retained the old one.
func TestE2EChromeDeploy(t *testing.T) {
	if testing.Short() {
		t.Skip("Chrome E2E is skipped in short mode")
	}
	path := chromePath()
	if path == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH to run the browser E2E")
	}
	for name, retained := range map[string]bool{"retained": true, "not retained": false} {
		t.Run(name, func(t *testing.T) {
			next := nextBuild(t, retained)
			handler := newHandler()
			var deployed atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if deployed.Load() && strings.HasPrefix(r.URL.Path, assets.Prefix) {
					next.ServeHTTP(w, r)
					return
				}
				handler.ServeHTTP(w, r)
			}))
			defer server.Close()
			ctx := chromeContext(t, path)
			// Only the loaded code opens the option list.
			want := `islandErrors === 0 && document.querySelector(".assignee input").getAttribute("aria-expanded") === "true"`
			if !retained {
				want = `islandErrors > 0`
			}
			poll := func(expression string) chromedp.Action {
				return chromedp.Poll(expression, nil, chromedp.WithPollingTimeout(5*time.Second))
			}
			if err := chromedp.Run(ctx,
				chromedp.ActionFunc(func(ctx context.Context) error {
					_, err := page.AddScriptToEvaluateOnNewDocument(`
						window.islandErrors = 0;
						addEventListener("weftwood:island-error", () => islandErrors++);
					`).Do(ctx)
					return err
				}),
				chromedp.Navigate(server.URL),
				chromedp.ActionFunc(func(ctx context.Context) error { return page.BringToFront().Do(ctx) }),
				poll(`!document.querySelector('[data-island="Sort"] button').hidden`),
				chromedp.ActionFunc(func(context.Context) error { deployed.Store(true); return nil }),
				chromedp.Focus(".assignee input", chromedp.ByQuery),
				typeKeys(".assignee input", "Ma"),
				poll(want),
			); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// nextBuild returns a build whose only entry is new, like a deploy in which
// every file changed.
func nextBuild(t *testing.T, retained bool) *assets.Build {
	t.Helper()
	manifest, err := json.Marshal(assets.Manifest{Entries: map[string]string{"workbench": "/assets/workbench-NEXT.js"}})
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"manifest.json":         {Data: manifest},
		"raw/workbench-NEXT.js": {Data: []byte("// next build")},
	}
	if retained {
		for _, dir := range []string{"raw", "gzip"} {
			old := os.DirFS("webassets/" + dir)
			err := fs.WalkDir(old, ".", func(name string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				data, err := fs.ReadFile(old, name)
				files["retained/"+dir+"/"+name] = &fstest.MapFile{Data: data}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	return assets.FromFS(files)
}
