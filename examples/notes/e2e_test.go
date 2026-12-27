package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
)

var (
	layoutMarker = regexp.MustCompile(`<!--/?w:l:[^>]*-->`)
	islandScript = regexp.MustCompile(`<script type="module" src="/assets/weft-route-[0-9a-f]{16}-`)
)

// withoutLayoutMarkers drops the enhanced-navigation layout boundary comments
// so assertions can match the HTML a component wrote.
func withoutLayoutMarkers(html string) string { return layoutMarker.ReplaceAllString(html, "") }

// hasIslandScript reports whether a page loads a route island module (every
// page loads the navigation module).
func hasIslandScript(html string) bool { return islandScript.MatchString(html) }

func TestE2ENotesHTTP(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		path string
		code int
		body string
		js   bool
	}{
		{app.Path.Root(), 200, "<h1>Notebook</h1>", false},
		{app.Path.Notes(), 200, "Notebook index", true},
		{app.Path.NotesByID("welcome"), 200, "<title>Welcome</title>", true},
		{app.Path.NotesByID("absent"), 404, "<h1>Note not found</h1>", true},
		{app.Path.About(), 200, "<h1>About</h1>", false},
		{app.Path.DocsBySlugParts("a/b", "c"), 200, "<li>a/b</li><li>c</li>", false},
		{"/absent", 404, "<h1>Page not found</h1>", false},
	} {
		res, err := server.Client().Get(server.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		value := withoutLayoutMarkers(string(body))
		if res.StatusCode != tc.code || !strings.Contains(value, tc.body) || !strings.Contains(value, "rel=\"stylesheet\"") ||
			hasIslandScript(value) != tc.js || !strings.Contains(value, "/assets/weft-route-nav-") {
			t.Errorf("%s: %s %s", tc.path, res.Status, value)
		}
		if res.Header.Get("Content-Security-Policy") != contentSecurityPolicy ||
			res.Header.Get("X-Content-Type-Options") != "nosniff" ||
			res.Header.Get("Referrer-Policy") != "strict-origin-when-cross-origin" ||
			res.Header.Get("Cross-Origin-Opener-Policy") != "same-origin" ||
			res.Header.Get("X-Frame-Options") != "DENY" {
			t.Errorf("missing security headers on %s: %v", tc.path, res.Header)
		}
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+app.Action.Notes().Default(),
		strings.NewReader("title=Cross-origin&text=This+must+be+rejected"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://other.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin POST: %s", res.Status)
	}

	client := *server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	post := func(path string, fields url.Values, code int, location string, snippets ...string) {
		t.Helper()
		res, err := client.PostForm(server.URL+path, fields)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != code || res.Header.Get("Location") != location {
			t.Fatalf("POST %s: %s, headers %v, body %s", path, res.Status, res.Header, body)
		}
		for _, snippet := range snippets {
			if !strings.Contains(string(body), snippet) {
				t.Errorf("POST %s missing %q: %s", path, snippet, body)
			}
		}
	}
	create := app.Action.Notes().Default()
	post(create, url.Values{"title": {"Welcome"}, "text": {"<draft>"}}, 422, "",
		"A note already has this title.", `value="Welcome"`, "&lt;draft&gt;", `minlength="3"`, `maxlength="2000"`, " required",
		`aria-invalid="true"`, `aria-describedby="weft-`)
	post(create, url.Values{"title": {"   "}, "text": {"Draft"}}, 422, "",
		`role="alert">Enter a note title.</span>`, `value="   "`, `aria-invalid="true"`)
	path := app.Path.NotesByID("note-1")
	post(create, url.Values{"title": {"Created"}, "text": {"My note"}}, 303, path)
	edit := app.Action.NotesByID("note-1").Edit()
	post(edit, url.Values{"title": {"Welcome"}, "text": {"Updated draft"}}, 422, "",
		`role="alert">A note already has this title.</span>`, `value="Welcome"`, "Updated draft</textarea>", `aria-invalid="true"`)
	post(edit, url.Values{"title": {"Edited"}, "text": {"Updated note"}}, 303, path)
	res, err = client.Get(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || !strings.Contains(string(body), "<h1>Edited</h1>") ||
		!strings.Contains(string(body), `value="Edited"`) || !strings.Contains(string(body), "Updated note</textarea>") {
		t.Fatalf("edited note: %s %s (%v)", res.Status, body, err)
	}

	post(app.Action.NotesByID("note-1").Delete(), nil, 303, app.Path.Notes())
	res, err = client.Get(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Errorf("deleted note: %s", res.Status)
	}
}

func TestE2EChromeNotes(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the notes Chrome E2E")
	}
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome), chromedp.Flag("force-prefers-reduced-motion", true))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	t.Cleanup(cancel)

	var mu sync.Mutex
	requests := make(map[string][]string)
	statuses := make(map[string]int64)
	var csp []string
	chromedp.ListenTarget(ctx, func(event any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := event.(type) {
		case *network.EventRequestWillBeSent:
			if strings.HasPrefix(e.Request.URL, server.URL+"/assets/") && strings.HasSuffix(e.Request.URL, ".js") {
				requests[e.DocumentURL] = append(requests[e.DocumentURL], strings.TrimPrefix(e.Request.URL, server.URL))
			}
		case *network.EventResponseReceived:
			if e.Type == network.ResourceTypeDocument {
				statuses[e.Response.URL] = e.Response.Status
			}
		case *runtime.EventBindingCalled:
			if e.Name == "reportCSP" {
				csp = append(csp, e.Payload)
			}
		}
	})
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	run(runtime.Enable(), network.Enable(), network.SetCacheDisabled(true), runtime.AddBinding("reportCSP"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			// This test covers plain navigation: hide the Navigation API so
			// enhanced navigation stays off (as in browsers without it).
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				Object.defineProperty(globalThis, "navigation", { value: undefined });
				document.addEventListener("securitypolicyviolation", event => reportCSP(event.violatedDirective + ": " + event.blockedURI))
			`).Do(ctx)
			return err
		}))

	check := func(path, heading string, status int64, scripts bool) {
		t.Helper()
		var location, got string
		var declared []string
		run(chromedp.WaitVisible("main h1", chromedp.ByQuery),
			chromedp.Poll("document.readyState === 'complete' && document.querySelector('main h1')?.textContent === "+strconv.Quote(heading), nil),
			chromedp.Location(&location), chromedp.Text("main h1", &got, chromedp.ByQuery),
			chromedp.Evaluate(`[...document.querySelectorAll("script[type=module][src],link[rel=modulepreload]")].map(e => new URL(e.src || e.href).pathname)`, &declared))
		want := server.URL + path
		mu.Lock()
		defer mu.Unlock()
		if location != want || got != heading || statuses[want] != status {
			t.Errorf("navigation to %s: %s %d %q", want, location, statuses[want], got)
		}
		// Every page loads the navigation module; island pages also load
		// their route modules. A page requests exactly what its head declares.
		slices.Sort(declared)
		requested := slices.Sorted(slices.Values(requests[want]))
		if !slices.Equal(slices.Compact(requested), declared) {
			t.Errorf("JavaScript on %s: requested %v, declared %v", want, requested, declared)
		}
		island := slices.ContainsFunc(declared, func(url string) bool {
			return strings.HasPrefix(url, "/assets/weft-route-") && !strings.HasPrefix(url, "/assets/weft-route-nav-")
		})
		if island != scripts {
			t.Errorf("island scripts on %s: got %v, want %v (%v)", want, island, scripts, declared)
		}
	}

	run(chromedp.Navigate(server.URL + app.Path.Root()))
	check(app.Path.Root(), "Notebook", 200, false)
	run(chromedp.Click(`nav a[href="/notes"]`, chromedp.ByQuery))
	check(app.Path.Notes(), "Notes", 200, true)
	run(chromedp.Click(`main li a[href="/notes/welcome"]`, chromedp.ByQuery))
	check(app.Path.NotesByID("welcome"), "Welcome", 200, true)
	var layouts int
	run(chromedp.Evaluate(`document.querySelectorAll("nav + main > section > article[data-note]").length`, &layouts))
	if layouts != 1 {
		t.Errorf("nested layouts missing: found %d articles", layouts)
	}
	run(chromedp.Click("article button", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("article output").textContent === "1"`, nil))

	run(chromedp.Navigate(server.URL + app.Path.NotesByID("absent")))
	check(app.Path.NotesByID("absent"), "Note not found", 404, true)
	run(chromedp.Click(`nav a[href="/docs/getting-started/links"]`, chromedp.ByQuery))
	check(app.Path.DocsBySlugParts("getting-started", "links"), "Docs", 200, false)
	var links string
	run(chromedp.Text("main ol li:nth-child(2)", &links, chromedp.ByQuery))
	if links != "links" {
		t.Errorf("wrong catch-all content %q", links)
	}
	run(chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery))
	check(app.Path.About(), "About", 200, false)
	mu.Lock()
	defer mu.Unlock()
	if len(csp) != 0 {
		t.Errorf("CSP violations: %v", csp)
	}
}

func TestE2EChromeNotesForms(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the notes Chrome E2E")
	}
	var mu sync.Mutex
	var posts int
	handler := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mu.Lock()
			posts++
			mu.Unlock()
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome), chromedp.Flag("force-prefers-reduced-motion", true))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	t.Cleanup(cancel)

	var invalid, redirected bool
	chromedp.ListenTarget(ctx, func(event any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := event.(type) {
		case *network.EventResponseReceived:
			if e.Type == network.ResourceTypeDocument && e.Response.URL == server.URL+app.Path.Notes() && e.Response.Status == 422 {
				invalid = true
			}
		case *network.EventRequestWillBeSent:
			if e.Type == network.ResourceTypeDocument && e.RedirectResponse != nil && e.RedirectResponse.Status == 303 &&
				e.RedirectResponse.URL == server.URL+app.Path.Notes() && e.Request.Method == http.MethodGet {
				redirected = true
			}
		}
	})
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	const (
		title  = "#new-note input[name=title]"
		text   = "#new-note textarea[name=text]"
		submit = "#new-note button[type=submit]"
	)
	run(network.Enable(), emulation.SetScriptExecutionDisabled(true),
		chromedp.Navigate(server.URL+app.Path.Notes()),
		chromedp.WaitVisible(title+"[required][minlength='3'][maxlength='80']", chromedp.ByQuery),
		chromedp.WaitVisible(text+"[required][maxlength='2000']", chromedp.ByQuery),
		chromedp.Click(submit, chromedp.ByQuery),
		chromedp.WaitVisible(title+":invalid:focus", chromedp.ByQuery))
	mu.Lock()
	n := posts
	mu.Unlock()
	if n != 0 {
		t.Fatalf("required input allowed %d POST requests", n)
	}

	var draft string
	run(chromedp.SendKeys(title, "Welcome", chromedp.ByQuery),
		chromedp.SendKeys(text, "Browser draft", chromedp.ByQuery),
		chromedp.Click(submit, chromedp.ByQuery),
		chromedp.WaitVisible(title+`[aria-invalid="true"][aria-describedby]`, chromedp.ByQuery),
		chromedp.Text("#new-note [role=alert]", &draft, chromedp.ByQuery))
	mu.Lock()
	saw422 := invalid
	mu.Unlock()
	if !saw422 || draft != "A note already has this title." {
		t.Fatalf("validation response: saw 422 %t, error %q", saw422, draft)
	}
	run(chromedp.Value(text, &draft, chromedp.ByQuery))
	if draft != "Browser draft" {
		t.Fatalf("422 lost submitted text: %q", draft)
	}

	var heading, location string
	run(chromedp.Clear(title, chromedp.ByQuery),
		chromedp.SendKeys(title, "From Chrome", chromedp.ByQuery),
		chromedp.Click(submit, chromedp.ByQuery),
		chromedp.WaitVisible("article[data-note='note-1'] h1", chromedp.ByQuery),
		chromedp.Text("article h1", &heading, chromedp.ByQuery),
		chromedp.Location(&location))
	mu.Lock()
	saw303, n := redirected, posts
	mu.Unlock()
	if !saw303 || n != 2 || heading != "From Chrome" || location != server.URL+app.Path.NotesByID("note-1") {
		t.Fatalf("successful submit: saw 303 %t, POSTs %d, heading %q, location %s", saw303, n, heading, location)
	}
	run(chromedp.NavigateBack(), chromedp.WaitVisible(title, chromedp.ByQuery))
	mu.Lock()
	n = posts
	mu.Unlock()
	if n != 2 {
		t.Fatalf("Back repeated the submission: %d POSTs", n)
	}
}

var samplePNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

var sampleJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xff, 0xd9}

func TestE2ENotesUploadsHTTP(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	client := *server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	res, err := client.Get(server.URL + app.Path.Attachments())
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	pageHTML := withoutLayoutMarkers(string(body))
	for _, want := range []string{
		"<h1>Attachments</h1>",
		`enctype="multipart/form-data"`,
		`type="file"`,
		`accept="image/png,image/jpeg"`,
		" required",
	} {
		if res.StatusCode != 200 || !strings.Contains(pageHTML, want) || hasIslandScript(pageHTML) {
			t.Fatalf("GET /attachments missing %q: %s %s", want, res.Status, pageHTML)
		}
	}

	postMultipart := func(caption, filename, contentType string, data []byte) (*http.Response, string) {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if err := mw.WriteField("caption", caption); err != nil {
			t.Fatal(err)
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="image"; filename=%q`, filename))
		h.Set("Content-Type", contentType)
		pw, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, server.URL+app.Action.Attachments().Default(), &buf)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, string(b)
	}

	// Urlencoded POST without a file returns 422 and preserves caption.
	res, err = client.PostForm(server.URL+app.Action.Attachments().Default(), url.Values{"caption": {"Missing image"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 422 || !strings.Contains(string(b), "This field is required.") || !strings.Contains(string(b), `value="Missing image"`) {
		t.Fatalf("urlencoded upload: %s %s", res.Status, b)
	}

	// Spoofed Content-Type is rejected based on sniffed bytes.
	res, text := postMultipart("Spoofed", "fake.png", "image/png", []byte("NOT_A_PNG_PAYLOAD"))
	if res.StatusCode != 422 || !strings.Contains(text, "Choose a file of an accepted type.") ||
		!strings.Contains(text, `value="Spoofed"`) || strings.Contains(text, "NOT_A_PNG_PAYLOAD") {
		t.Fatalf("spoof upload: %s %s", res.Status, text)
	}

	// Oversized file (> 2 MB) returns 422 and preserves caption.
	oversized := make([]byte, 2_100_000)
	copy(oversized, samplePNG)
	res, text = postMultipart("Too big", "large.png", "image/png", oversized)
	if res.StatusCode != 422 || !strings.Contains(text, "Choose a smaller file.") || !strings.Contains(text, `value="Too big"`) {
		t.Fatalf("oversize upload: %s %s", res.Status, text)
	}

	// Valid PNG with traversal filename is sanitized and stored.
	res, text = postMultipart("Diagram", "../../etc/diagram.png", "image/png", samplePNG)
	if res.StatusCode != 303 || res.Header.Get("Location") != app.Path.Attachments() {
		t.Fatalf("valid PNG upload: %s %v %s", res.Status, res.Header, text)
	}

	// Valid JPEG is also accepted and sniffed.
	res, text = postMultipart("Photo", "snap.jpg", "image/jpeg", sampleJPEG)
	if res.StatusCode != 303 || res.Header.Get("Location") != app.Path.Attachments() {
		t.Fatalf("valid JPEG upload: %s %v %s", res.Status, res.Header, text)
	}

	res, err = client.Get(server.URL + app.Path.Attachments())
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(res.Body)
	res.Body.Close()
	got := string(b)
	for _, want := range []string{
		"<strong>Diagram</strong>",
		`<span class="attachment-name">diagram.png</span>`,
		`<span class="attachment-type">image/png</span>`,
		fmt.Sprintf(`<span class="attachment-size">%d bytes</span>`, len(samplePNG)),
		"<strong>Photo</strong>",
		`<span class="attachment-name">snap.jpg</span>`,
		`<span class="attachment-type">image/jpeg</span>`,
		fmt.Sprintf(`<span class="attachment-size">%d bytes</span>`, len(sampleJPEG)),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("GET /attachments missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "../") {
		t.Errorf("GET /attachments leaked path traversal: %s", got)
	}
}

func TestE2EChromeNotesUploads(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the notes upload Chrome E2E")
	}

	tmpDir := t.TempDir()
	fakePath := filepath.Join(tmpDir, "fake.png")
	if err := os.WriteFile(fakePath, []byte("plain text pretending to be png"), 0o600); err != nil {
		t.Fatal(err)
	}
	pngPath := filepath.Join(tmpDir, "sample.png")
	if err := os.WriteFile(pngPath, samplePNG, 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var posts int
	handler := newHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mu.Lock()
			posts++
			mu.Unlock()
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome), chromedp.Flag("force-prefers-reduced-motion", true))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	t.Cleanup(cancel)

	var saw422, saw303 bool
	chromedp.ListenTarget(ctx, func(event any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := event.(type) {
		case *network.EventResponseReceived:
			if e.Type == network.ResourceTypeDocument && e.Response.URL == server.URL+app.Path.Attachments() && e.Response.Status == 422 {
				saw422 = true
			}
		case *network.EventRequestWillBeSent:
			if e.Type == network.ResourceTypeDocument && e.RedirectResponse != nil && e.RedirectResponse.Status == 303 &&
				e.RedirectResponse.URL == server.URL+app.Path.Attachments() && e.Request.Method == http.MethodGet {
				saw303 = true
			}
		}
	})
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}

	const (
		caption = "#attach-image input[name=caption]"
		fileIn  = "#attach-image input[name=image]"
		submit  = "#attach-image button[type=submit]"
	)

	// Zero-JS browser test: native HTML constraints + real file upload via SetUploadFiles.
	run(network.Enable(), emulation.SetScriptExecutionDisabled(true),
		chromedp.Navigate(server.URL+app.Path.Attachments()),
		chromedp.WaitVisible(`#attach-image[enctype="multipart/form-data"]`, chromedp.ByQuery),
		chromedp.WaitVisible(fileIn+`[type="file"][accept="image/png,image/jpeg"][required]`, chromedp.ByQuery),
		chromedp.Click(submit, chromedp.ByQuery),
		chromedp.WaitVisible(caption+":invalid:focus", chromedp.ByQuery))
	mu.Lock()
	n := posts
	mu.Unlock()
	if n != 0 {
		t.Fatalf("required validation allowed %d POSTs", n)
	}

	// Upload spoofed fake.png -> server sniffs text/plain and returns 422, keeping caption.
	var errMsg, keptCaption string
	run(chromedp.SendKeys(caption, "Chrome Screenshot", chromedp.ByQuery),
		chromedp.SetUploadFiles(fileIn, []string{fakePath}, chromedp.ByQuery),
		chromedp.Click(submit, chromedp.ByQuery),
		chromedp.WaitVisible(fileIn+`[aria-invalid="true"][aria-describedby]`, chromedp.ByQuery),
		chromedp.Text("#attach-image [role=alert]", &errMsg, chromedp.ByQuery),
		chromedp.Value(caption, &keptCaption, chromedp.ByQuery))
	mu.Lock()
	got422 := saw422
	mu.Unlock()
	if !got422 || errMsg != "Choose a file of an accepted type." || keptCaption != "Chrome Screenshot" {
		t.Fatalf("spoofed upload in Chrome: saw422=%t err=%q caption=%q", got422, errMsg, keptCaption)
	}

	// Upload real PNG -> 303 redirect and rendered attachment metadata.
	var nameText, typeText, sizeText string
	run(chromedp.SetUploadFiles(fileIn, []string{pngPath}, chromedp.ByQuery),
		chromedp.Click(submit, chromedp.ByQuery),
		chromedp.WaitVisible("#attachments li[data-attachment='attachment-1']", chromedp.ByQuery),
		chromedp.Text("#attachments .attachment-name", &nameText, chromedp.ByQuery),
		chromedp.Text("#attachments .attachment-type", &typeText, chromedp.ByQuery),
		chromedp.Text("#attachments .attachment-size", &sizeText, chromedp.ByQuery))
	mu.Lock()
	got303, totalPosts := saw303, posts
	mu.Unlock()
	wantSize := fmt.Sprintf("%d bytes", len(samplePNG))
	if !got303 || totalPosts != 2 || nameText != "sample.png" || typeText != "image/png" || sizeText != wantSize {
		t.Fatalf("real PNG upload in Chrome: saw303=%t posts=%d name=%q type=%q size=%q", got303, totalPosts, nameText, typeText, sizeText)
	}
}
