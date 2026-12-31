package dev

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/appbuild"
)

func TestLiteralFastPathAndFallback(t *testing.T) {
	if testing.Short() {
		t.Skip("literal fast path test compiles and runs a child binary")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(work, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeFile("go.mod", "module example.com/litfast\n\ngo 1.26.0\n"+
		"require github.com/weftwood/weftwood v0.0.0\n"+
		"replace github.com/weftwood/weftwood => "+strconv.Quote(root)+"\n")
	writeFile("demo/weft.json", `{"output":"webassets","css":{"style":{"path":"app.css"}}}`)
	writeFile("demo/app.css", "body { color: black; }\n")
	writeFile("demo/main.go", `package main

import (
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"example.com/litfast/demo/webassets"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		b.WriteString("<!doctype html><html><head></head><body>")
		if err := Page(&b, PageProps{Name: "World"}, nil); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		b.WriteString("</body></html>")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-App-PID", strconv.Itoa(os.Getpid()))
		_, _ = io.WriteString(w, b.String())
	})
	log.Fatal(http.ListenAndServe(*addr, webassets.Build.Mount(mux)))
}
`)
	pageSrc := `package main

component Page(Name string) {
	<h1 class="title">Hello</h1>
	<a href="/docs">Docs</a>
	<p>{Name}</p>
}
`
	writeFile("demo/page.weft", pageSrc)

	appDir := filepath.Join(work, "demo")
	temp := t.TempDir()
	assetDir := filepath.Join(temp, "assets")
	if err := os.Mkdir(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)
	events := newEvents()
	pool := newBackends(events, logger)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { pool.close(ctx) })

	p := &pipeline{
		dir:      appDir,
		temp:     temp,
		assetDir: assetDir,
		pool:     pool,
		log:      logger,
		assets:   appbuild.NewDevAssets(temp),
	}
	t.Cleanup(p.assets.Close)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		devHandler{backends: pool, events: events}.serveApp(w, r)
	}))
	defer server.Close()

	fetch := func() (body string, pid int) {
		t.Helper()
		resp, err := server.Client().Get(server.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d: %s", resp.StatusCode, data)
		}
		gotPID, err := strconv.Atoi(resp.Header.Get("X-App-PID"))
		if err != nil {
			t.Fatalf("X-App-PID %q: %v", resp.Header.Get("X-App-PID"), err)
		}
		return string(data), gotPID
	}

	// 1. Initial full build.
	if !p.apply(ctx, &changes{full: true}) {
		t.Fatalf("initial build failed:\n%s", logBuf.String())
	}
	if p.builds != 1 {
		t.Fatalf("builds = %d, want 1", p.builds)
	}
	body, pid1 := fetch()
	if !strings.Contains(body, `<h1 class="title">Hello</h1><a href="/docs">Docs</a><p>World</p>`) {
		t.Fatalf("initial body = %q", body)
	}
	if got := pool.current().cmd.Process.Pid; got != pid1 {
		t.Fatalf("child pid mismatch: %d != %d", got, pid1)
	}

	// 2. Text-only + class-value + escaped-URL edit must skip go build and keep same PID.
	edited := strings.Replace(pageSrc, `<h1 class="title">Hello</h1>`, `<h1 class="title text-lg">Fast Path</h1>`, 1)
	edited = strings.Replace(edited, `<a href="/docs">Docs</a>`, `<a href="javascript:alert(1)">A &amp; B</a>`, 1)
	writeFile("demo/page.weft", edited)
	revBefore := events.revision()
	if !p.apply(ctx, &changes{weft: true, packages: map[string]bool{".": true}}) {
		t.Fatalf("fast-path apply failed:\n%s", logBuf.String())
	}
	if p.builds != 1 {
		t.Fatalf("text/class edit ran go build: builds = %d, want 1\n%s", p.builds, logBuf.String())
	}
	if got := strings.Count(logBuf.String(), "weft dev: go build #"); got != 1 {
		t.Fatalf("go build log count = %d, want 1\n%s", got, logBuf.String())
	}
	if events.revision() == revBefore {
		t.Fatal("fast-path edit did not advance SSE revision")
	}
	body, pid2 := fetch()
	if pid2 != pid1 {
		t.Fatalf("child restarted on text-only edit: pid %d → %d", pid1, pid2)
	}
	if !strings.Contains(body, `<h1 class="title text-lg">Fast Path</h1><a href="#ZgotmplZ">A &amp; B</a><p>World</p>`) {
		t.Fatalf("fast-path body = %q", body)
	}
	// So must an edit of the structure around the same Go code.
	structured := strings.Replace(edited, "<p>{Name}</p>", `<section id="who"><h2>Name</h2><b title="x">{Name}</b></section>`, 1)
	writeFile("demo/page.weft", structured)
	if !p.apply(ctx, &changes{weft: true, packages: map[string]bool{".": true}}) {
		t.Fatalf("structure apply failed:\n%s", logBuf.String())
	}
	body, pid := fetch()
	if p.builds != 1 || pid != pid1 || !strings.Contains(body, `<section id="who"><h2>Name</h2><b title="x">World</b></section>`) {
		t.Fatalf("structure edit: builds = %d, pid %d → %d, body = %q", p.builds, pid1, pid, body)
	}
	// Generated Go on disk must stay clean for weft gen -check.
	var genErr bytes.Buffer
	if status := compiler.RunGen([]string{"-check", appDir}, &genErr); status != 0 {
		t.Fatalf("weft gen -check failed after fast-path edit: %s", genErr.String())
	}

	// 3. Failed literal snapshot publish must fall back to a Go rebuild, never stale output.
	failedOnce := false
	p.publishLiteralsFn = func(path string, data []byte) error {
		if !failedOnce {
			failedOnce = true
			return errors.New("simulated publish failure")
		}
		return publishFile(path, data)
	}
	writeFile("demo/page.weft", strings.Replace(edited, "Fast Path", "Fallback Build", 1))
	if !p.apply(ctx, &changes{weft: true, packages: map[string]bool{".": true}}) {
		t.Fatalf("fallback apply failed:\n%s", logBuf.String())
	}
	p.publishLiteralsFn = nil
	if p.builds != 2 {
		t.Fatalf("publish failure did not fall back to go build: builds = %d, want 2", p.builds)
	}
	body, pid3 := fetch()
	if pid3 == pid1 {
		t.Fatalf("expected new child PID after publish-failure fallback, still %d", pid3)
	}
	if !strings.Contains(body, "Fallback Build") {
		t.Fatalf("stale body after publish-failure fallback: %q", body)
	}

	// 4. Dynamic expression edit must fall back to a Go rebuild.
	writeFile("demo/page.weft", strings.Replace(pageSrc, "{Name}", `{Name + "!"}`, 1))
	if !p.apply(ctx, &changes{weft: true, packages: map[string]bool{".": true}}) {
		t.Fatalf("dynamic edit apply failed:\n%s", logBuf.String())
	}
	if p.builds != 3 {
		t.Fatalf("dynamic edit did not trigger go build: builds = %d, want 3", p.builds)
	}
	body, pid4 := fetch()
	if pid4 == pid3 {
		t.Fatalf("expected new child PID after dynamic edit, still %d", pid4)
	}
	if !strings.Contains(body, "<p>World!</p>") {
		t.Fatalf("dynamic edit body = %q", body)
	}
}

// Text in the rows of a form is also in the blank row that a page has for the browser,
// so an edit shows in both, without a build.
func TestLiteralsInFormRows(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles and runs a child binary")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/rows\n\ngo 1.26.0\n"+
		"require github.com/weftwood/weftwood v0.0.0\n"+
		"replace github.com/weftwood/weftwood => "+strconv.Quote(root)+"\n")
	write("weft.json", `{"output":"webassets","routes":"app","css":{"style":{"path":"app.css"}}}`)
	write("app.css", "body { color: black; }\n")
	write("main.go", `package main

import (
	"flag"
	"log"
	"net/http"

	"example.com/rows/app"
	"example.com/rows/webassets"
	"github.com/weftwood/weftwood/route"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()
	log.Fatal(http.ListenAndServe(*addr, webassets.Build.Mount(app.Routes(route.Options{Assets: webassets.Build}))))
}
`)
	page := `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct{ Name string }

type Form struct {
	Lines []Line ` + "`minrows:\"1\"`" + `
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	<form method="post" action={form.URL}>
		for i, row := range form.Fields.Lines.Rows {
			<p class="old">Part {i + 1}<input weft:field={row.Name} aria-label="Name"><button weft:remove={row}>Remove</button></p>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
	</form>
}
`
	write("app/page.weft", page)

	temp := t.TempDir()
	assetDir := filepath.Join(temp, "assets")
	if err := os.Mkdir(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	events := newEvents()
	pool := newBackends(events, logger)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { pool.close(ctx) })
	p := &pipeline{dir: dir, temp: temp, assetDir: assetDir, pool: pool, log: logger, assets: appbuild.NewDevAssets(temp)}
	t.Cleanup(p.assets.Close)
	check := func(row, blank string) {
		t.Helper()
		w := httptest.NewRecorder()
		devHandler{backends: pool, events: events}.serveApp(w, httptest.NewRequest("GET", "/", nil))
		if body := w.Body.String(); w.Code != 200 || strings.Count(body, row) != 1 || strings.Count(body, blank) != 1 {
			t.Fatalf("status %d, want %s and %s in:\n%s", w.Code, row, blank, body)
		}
	}
	if !p.apply(ctx, &changes{full: true}) {
		t.Fatalf("the first build failed:\n%s", &logs)
	}
	builds := p.builds
	check(`<p class="old">Part 1<input`, `<p class="old">Part 2000000011<input`)

	write("app/page.weft", strings.Replace(page, `<p class="old">Part {i`, `<p class="new">Line {i`, 1))
	if !p.apply(ctx, &changes{weft: true, packages: map[string]bool{"app": true}}) {
		t.Fatalf("the edit failed:\n%s", &logs)
	}
	check(`<p class="new">Line 1<input`, `<p class="new">Line 2000000011<input`)
	if p.builds != builds {
		t.Errorf("an edit of text ran go build:\n%s", &logs)
	}
}

// After an edit of a shared function, the server and the browser have the new one.
func TestCalcAfterEdit(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles and runs a child binary")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/calc\n\ngo 1.26.0\n"+
		"require github.com/weftwood/weftwood v0.0.0\n"+
		"replace github.com/weftwood/weftwood => "+strconv.Quote(root)+"\n")
	write("weft.json", `{"output":"webassets","routes":"app","css":{"style":{"path":"app.css"}}}`)
	write("app.css", "body { color: black; }\n")
	write("main.go", `package main

import (
	"flag"
	"log"
	"net/http"

	"example.com/calc/app"
	"example.com/calc/webassets"
	"github.com/weftwood/weftwood/route"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()
	log.Fatal(http.ListenAndServe(*addr, webassets.Build.Mount(app.Routes(route.Options{Assets: webassets.Build}))))
}
`)
	page := `package app

import (
	"net/http"

	"example.com/calc/pricing"
	"github.com/weftwood/weftwood/route"
)

type Form struct{ N int }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

//weft:shared
func Own(n int) int { return n + 11 }

component Page(form FormState) {
	<form method="post" action={form.URL}>
		<output weft:calc={pricing.Total(Own(form.Values.N))}></output>
	</form>
}
`
	const pricing = "package pricing\n\n//weft:shared\nfunc Total(n int) int { return n * 13 }\n"
	write("app/page.weft", page)
	write("pricing/pricing.go", pricing)

	temp := t.TempDir()
	assetDir := filepath.Join(temp, "assets")
	if err := os.Mkdir(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	events := newEvents()
	pool := newBackends(events, logger)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { pool.close(ctx) })
	p := &pipeline{dir: dir, temp: temp, assetDir: assetDir, pool: pool, log: logger, assets: appbuild.NewDevAssets(temp)}
	t.Cleanup(p.assets.Close)
	// The page has the text of the server, and loads code with the parts of the functions.
	check := func(text string, parts ...string) {
		t.Helper()
		get := func(path string) string {
			w := httptest.NewRecorder()
			devHandler{backends: pool, events: events}.serveApp(w, httptest.NewRequest("GET", "http://127.0.0.1"+path, nil))
			if w.Code != 200 {
				t.Fatalf("%s: status %d", path, w.Code)
			}
			return w.Body.String()
		}
		body := get("/")
		src := regexp.MustCompile(`<script type="module" src="([^"]*weft-route-calc[^"]*)"`).FindStringSubmatch(body)
		if !strings.Contains(body, ">"+text+"</output>") || src == nil {
			t.Fatalf("want %s and the module in:\n%s", text, body)
		}
		code := get(src[1])
		for _, part := range parts {
			if !strings.Contains(code, part) {
				t.Fatalf("no %s in:\n%s", part, code)
			}
		}
	}
	if !p.apply(ctx, &changes{full: true}) {
		t.Fatalf("the first build failed:\n%s", &logs)
	}
	check("143", "13", "11")
	edit := func(path, content string) {
		t.Helper()
		write(path, content)
		var c changes
		c.add(edits{path: {kind: classify(path)}})
		if !p.apply(ctx, &c) {
			t.Fatalf("the edit of %s failed:\n%s", path, &logs)
		}
	}
	edit("pricing/pricing.go", strings.Replace(pricing, "13", "17", 1))
	check("187", "17", "11")
	edit("app/page.weft", strings.Replace(page, "11", "19", 1))
	check("323", "17", "19")
}

func TestPublishLiteralsQuiescesInFlightRequests(t *testing.T) {
	events := newEvents()
	pool := newBackends(events, log.New(io.Discard, "", 0))
	c := &child{exited: make(chan struct{}), done: make(chan struct{}), drained: make(chan struct{})}
	pool.active = c

	// Acquire one in-flight request before starting publishLiterals.
	got, _, _, err := pool.acquire(t.Context())
	if err != nil || got != c {
		t.Fatalf("acquire: %v, %v", got, err)
	}

	wrote := make(chan struct{})
	published := make(chan error, 1)
	go func() {
		published <- pool.publishLiterals(t.Context(), c, func() error {
			close(wrote)
			return nil
		}, nil, true)
	}()

	// Wait until publishLiterals enters publishing state and verify a new acquire blocks.
	deadline := time.Now().Add(time.Second)
	for {
		pool.mu.Lock()
		pub := pool.publishing
		pool.mu.Unlock()
		if pub {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("publishLiterals did not enter publishing state")
		}
		time.Sleep(time.Millisecond)
	}

	secondAcquired := make(chan struct{})
	go func() {
		p2, _, _, err := pool.acquire(t.Context())
		if err == nil {
			pool.release(p2)
			close(secondAcquired)
		}
	}()

	select {
	case <-wrote:
		t.Fatal("write ran while an in-flight request was still active")
	case <-secondAcquired:
		t.Fatal("second request acquired while literal publish was pending")
	case <-time.After(20 * time.Millisecond):
	}

	// Releasing the in-flight request unblocks write, then unblocks the second request.
	pool.release(c)
	if err := <-published; err != nil {
		t.Fatalf("publishLiterals: %v", err)
	}
	select {
	case <-wrote:
	default:
		t.Fatal("write did not run")
	}
	select {
	case <-secondAcquired:
	case <-time.After(time.Second):
		t.Fatal("second request did not resume after publishLiterals")
	}
}
