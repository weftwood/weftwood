package dev

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

func TestE2EChromeDev(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the dev Chrome E2E")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	for _, name := range []string{"assets", "render", "serve", "internal/negotiate", "examples/counter-weft"} {
		if err := os.CopyFS(filepath.Join(work, name), os.DirFS(filepath.Join(root, name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := filepath.Join(work, "examples/counter-weft")
	binary := buildCLI(t, root, work)
	checkOutput := func(stage string) {
		t.Helper()
		check := exec.CommandContext(t.Context(), binary, "build", "-check", app)
		check.Dir = work
		if output, err := check.CombinedOutput(); err != nil {
			t.Fatalf("weft build -check after %s: %v\n%s", stage, err, output)
		}
	}
	address, firstLog, stop := startDevCLI(t, binary, "127.0.0.1:0", app)

	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome), chromedp.WindowSize(1200, 900))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	defer cancelAlloc()
	ctx, cancelBrowser := chromedp.NewContext(alloc)
	defer cancelBrowser()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var violationsMu sync.Mutex
	var violations []string
	chromedp.ListenTarget(ctx, func(event any) {
		if call, ok := event.(*runtime.EventBindingCalled); ok && call.Name == "weftTestCSP" {
			violationsMu.Lock()
			defer violationsMu.Unlock()
			violations = append(violations, call.Payload)
		}
	})
	defer func() {
		violationsMu.Lock()
		defer violationsMu.Unlock()
		if len(violations) != 0 {
			t.Errorf("CSP violations: %v", violations)
		}
	}()
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	run(runtime.Enable(), runtime.AddBinding("weftTestCSP"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				addEventListener("securitypolicyviolation", e => weftTestCSP(e.violatedDirective + ": " + e.blockedURI));
				window.weftNavigation = Number(sessionStorage.getItem("weft-navigation") || 0) + 1;
				sessionStorage.setItem("weft-navigation", weftNavigation);
			`).Do(ctx)
			return err
		}), chromedp.Navigate("http://"+address))

	waitFor := func(label, expression string) {
		t.Helper()
		poll, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var evalErr error
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			var ok bool
			evalErr = chromedp.Run(poll, chromedp.Evaluate(expression, &ok))
			if evalErr == nil && ok {
				return
			}
			select {
			case <-poll.Done():
				var state string
				_ = chromedp.Run(ctx, chromedp.Evaluate(`JSON.stringify({
					title: document.title, nav: window.weftNavigation, js: window.weftJSEdit,
					error: document.querySelector("weft-dev-overlay")?.shadowRoot?.textContent,
					css: document.querySelector('link[rel="stylesheet"]')?.href,
				})`, &state))
				t.Fatalf("%s: %s (%v) browser state %s", label, expression, evalErr, state)
			case <-tick.C:
			}
		}
	}
	waitFor("initial development page", `document.querySelector("#counter-heading")?.textContent === "Counter" && !!document.querySelector('script[src="/__weft/dev.js"]')`)
	run(chromedp.Evaluate(`window.weftMarker = "same page"`, nil))

	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(app, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(name, data string) time.Time {
		t.Helper()
		start := time.Now()
		if err := os.WriteFile(filepath.Join(app, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		return start
	}
	measure := func(label string, test func(int) time.Duration) {
		t.Helper()
		const samples = 5
		times := make([]time.Duration, 0, samples)
		for i := range samples {
			times = append(times, test(i))
		}
		slices.Sort(times)
		t.Logf("%s edit → Chrome: median %.1f ms, samples %v", label, float64(times[samples/2])/float64(time.Millisecond), times)
	}
	goBuilds := func() int { return strings.Count(firstLog.String(), "weft dev: go build #") }
	first := goBuilds()
	style := read("app.css")
	var cssNavigation int
	run(chromedp.Evaluate(`window.weftNavigation`, &cssNavigation))
	measure("Tailwind CSS", func(i int) time.Duration {
		r := 14 + i
		start := write("app.css", style+fmt.Sprintf("\nbody { background-color: rgb(%d, 44, 95); }\n", r))
		waitFor("CSS hot swap", fmt.Sprintf(
			`getComputedStyle(document.body).backgroundColor === "rgb(%d, 44, 95)" && window.weftMarker === "same page"`, r))
		return time.Since(start)
	})
	waitFor("CSS did not navigate", fmt.Sprintf(`window.weftNavigation === %d`, cssNavigation))
	if got := goBuilds(); got != first {
		t.Fatalf("CSS-only edits triggered Go builds: %d → %d", first, got)
	}
	checkOutput("CSS hot swaps")
	goodStyle := read("app.css")
	write("app.css", goodStyle+"\nbody { @apply no-such-weft-test-utility; }\n")
	waitFor("Tailwind error overlay", `document.querySelector("weft-dev-overlay")?.shadowRoot?.textContent.includes("no-such-weft-test-utility") === true`)
	write("app.css", goodStyle)
	waitFor("ok clears the overlay on the same document", `!document.querySelector("weft-dev-overlay") && window.weftMarker === "same page"`)

	view := read("counter.weft")
	beforeWeft := goBuilds()
	measure(".weft", func(i int) time.Duration {
		text := fmt.Sprintf("Edited counter %d", i)
		start := write("counter.weft", strings.Replace(view, ">Counter</h2>", ">"+text+"</h2>", 1))
		waitFor("template reload", fmt.Sprintf(`document.querySelector("#counter-heading")?.textContent === %q && window.weftMarker === undefined`, text))
		return time.Since(start)
	})
	if got := goBuilds(); got != beforeWeft {
		t.Fatalf("text-only .weft edits triggered Go builds: %d → %d", beforeWeft, got)
	}

	write("counter.weft", strings.Replace(view, "</h2>", "</bad>", 1))
	waitFor("template error overlay", `(() => {
		const root = document.querySelector("weft-dev-overlay")?.shadowRoot;
		return !!root && root.textContent.includes("WEFT0003") && /counter\.weft:\d+:\d+/.test(root.textContent)
			&& root.adoptedStyleSheets.length === 1 && !root.querySelector("style,script,img");
	})()`)
	write("counter.weft", view)
	waitFor("fixed template reload", `document.querySelector("#counter-heading")?.textContent === "Counter" && !document.querySelector("weft-dev-overlay")`)

	beforeDynamic := goBuilds()
	write("counter.weft", strings.Replace(view, `id="counter-heading">Counter</h2>`, `id="counter-heading" data-weft-dyn={"yes"}>Dynamic counter</h2>`, 1))
	waitFor("new expression triggers rebuild", `document.querySelector("#counter-heading")?.textContent === "Dynamic counter" && document.querySelector("#counter-heading")?.dataset.weftDyn === "yes"`)
	if got := goBuilds(); got != beforeDynamic+1 {
		t.Fatalf("new expression Go build count: %d → %d", beforeDynamic, got)
	}
	write("counter.weft", view)
	waitFor("restored template rebuilds", `document.querySelector("#counter-heading")?.textContent === "Counter" && !document.querySelector("#counter-heading")?.dataset.weftDyn`)

	main := read("main.go")
	write("main.go", main+"\nvar _ = undefinedDevBuildSymbol\n")
	waitFor("Go compile error", `(() => {
		const root = document.querySelector("weft-dev-overlay")?.shadowRoot;
		return !!root && /main\.go:\d+:\d+/.test(root.textContent) && root.textContent.includes("undefinedDevBuildSymbol");
	})()`)
	run(chromedp.Evaluate(`(async () => {
		const res = await fetch("/");
		if (!res.ok || !(await res.text()).includes("Counter and tasks")) {
			throw new Error("the previous child stopped serving after a build error");
		}
	})()`, nil, func(params *runtime.EvaluateParams) *runtime.EvaluateParams {
		return params.WithAwaitPromise(true)
	}))
	measure("Go", func(i int) time.Duration {
		text := fmt.Sprintf("Go edited %d", i)
		start := write("main.go", strings.ReplaceAll(main, "Counter and tasks", text))
		waitFor("Go reload clears overlay", fmt.Sprintf(`document.title === %q && !document.querySelector("weft-dev-overlay")`, text))
		return time.Since(start)
	})

	first = goBuilds()
	entry := read("entry.js")
	write("entry.js", entry+"\n"+`import "./<img src=x onerror=window.weftInjected=1>";`+"\n")
	waitFor("diagnostic markup renders as text", `(() => {
		const root = document.querySelector("weft-dev-overlay")?.shadowRoot;
		return !!root && root.textContent.includes("<img src=x onerror=") && !root.querySelector("img") && !window.weftInjected;
	})()`)
	measure("JavaScript", func(i int) time.Duration {
		run(chromedp.Evaluate(`window.weftMarker = "JS before reload"`, nil))
		start := write("entry.js", entry+fmt.Sprintf("\nwindow.weftJSEdit = %d;\n", i))
		waitFor("JavaScript reload", fmt.Sprintf(`window.weftJSEdit === %d && window.weftMarker === undefined`, i))
		return time.Since(start)
	})
	if got := goBuilds(); got != first {
		t.Fatalf("JS-only edits triggered Go builds: %d → %d", first, got)
	}
	checkOutput("JavaScript reloads")
	run(chromedp.Evaluate(`window.weftMarker = "before config restart"`, nil))
	write("weft.json", strings.Replace(read("weft.json"), `"output":`, `"dev":{"args":["-addr={addr}"]}, "output":`, 1))
	waitFor("config change reloads", `window.weftJSEdit === 4 && !document.querySelector("weft-dev-overlay") && window.weftMarker === undefined`)
	if got := goBuilds(); got != first+1 {
		t.Fatalf("config change Go build count: %d → %d", first, got)
	}

	// Save again while a build is in flight. Both the later Go save and the
	// template save must reach the browser even if an intermediate child swaps.
	first = goBuilds()
	write("main.go", strings.ReplaceAll(main, "Counter and tasks", "Intermediate Go edit"))
	for deadline := time.Now().Add(5 * time.Second); goBuilds() == first; {
		if time.Now().After(deadline) {
			t.Fatal("Go build did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	write("main.go", strings.ReplaceAll(main, "Counter and tasks", "Latest Go edit"))
	write("counter.weft", strings.Replace(view, ">Counter</h2>", ">Latest template edit</h2>", 1))
	waitFor("queued edits reach the browser", `document.title === "Latest Go edit" &&
		document.querySelector("#counter-heading")?.textContent === "Latest template edit" &&
		!document.querySelector("weft-dev-overlay")`)

	var beforeRestart int
	run(chromedp.Evaluate(`window.weftNavigation`, &beforeRestart))
	stop()
	_, restartLog, stopRestart := startDevCLI(t, binary, address, app)
	waitFor("browser reconnects after dev server restart", fmt.Sprintf(`window.weftNavigation === %d && window.weftJSEdit === 4`, beforeRestart+1))

	styleHas := func(declaration string) string {
		return fmt.Sprintf(`Array.from(document.querySelector('link[rel="stylesheet"]')?.sheet?.cssRules || [])
			.some(rule => rule.cssText.replace(/\s/g, "").includes(%q))`, declaration)
	}
	beforeClass := strings.Count(restartLog.String(), "weft dev: go build #")
	write("counter.weft", strings.Replace(view, `class="text-xl font-semibold" id="counter-heading"`,
		`class="text-xl font-semibold [--weft-dev-template:1789]" id="counter-heading"`, 1))
	waitFor("new .weft utility is applied without a Go rebuild", `getComputedStyle(document.querySelector("#counter-heading"))
		.getPropertyValue("--weft-dev-template").trim() === "1789"`)
	if got := strings.Count(restartLog.String(), "weft dev: go build #"); got != beforeClass {
		t.Fatalf("class-only .weft edit triggered Go builds: %d → %d", beforeClass, got)
	}
	write("main.go", main+"\n// [--weft-dev-go:1827]\n")
	waitFor("new Go utility is in the stylesheet", styleHas("--weft-dev-go:1827"))
	waitFor("updated Go child is serving", `document.title === "Counter and tasks"`)
	write("main.go", main)
	waitFor("removed Go utility leaves the stylesheet once edits settle", "!("+styleHas("--weft-dev-go:1827")+")")

	beforeTS := strings.Count(restartLog.String(), "weft dev: go build #")
	write("app.css", goodStyle+"\n@source \"./dev-source.ts\";\n")
	write("dev-source.ts", `export const utility: string = ;`)
	write("entry.js", entry+"\nimport { utility } from './dev-source.ts';\ndocument.body.dataset.devUtility = utility;\n")
	waitFor("TypeScript error overlay", `document.querySelector("weft-dev-overlay")?.shadowRoot?.textContent.includes("dev-source.ts:1:") === true`)
	write("dev-source.ts", `export const utility: string = "[--weft-dev-ts:2719]";`)
	waitFor("fixed TypeScript reload and new utility in the stylesheet", `
		document.body.dataset.devUtility === "[--weft-dev-ts:2719]" && !document.querySelector("weft-dev-overlay") && (`+
		styleHas("--weft-dev-ts:2719")+`)`)
	if got := strings.Count(restartLog.String(), "weft dev: go build #"); got != beforeTS {
		t.Fatalf("TypeScript and CSS edits triggered Go builds: %d → %d", beforeTS, got)
	}
	stopRestart()
	checkOutput("the dev session")
}

type devLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *devLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *devLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

var listening = regexp.MustCompile(`(?m)^weft dev: http://(127\.0\.0\.1:[0-9]+)$`)

// buildCLI builds weft in dir. The go command adds .exe to the name on Windows,
// and os/exec finds the file without it.
func buildCLI(t *testing.T, root, dir string) string {
	t.Helper()
	build := exec.CommandContext(t.Context(), "go", "build", "-o", dir+string(filepath.Separator), "./cmd/weft")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build weft: %v\n%s", err, output)
	}
	return filepath.Join(dir, "weft")
}

// removeAll tries again for a while: on Windows, a file that weft dev reads at
// that moment cannot be removed.
func removeAll(t *testing.T, dir string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := os.RemoveAll(dir)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

func startDevCLI(t *testing.T, binary, address, app string) (string, *devLog, func()) {
	t.Helper()
	log := new(devLog)
	cmd := exec.Command(binary, "dev", "-addr", address, app)
	cmd.Stdout, cmd.Stderr = log, log
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(exited)
	}()
	stop := sync.OnceFunc(func() {
		stopErr := askToStop(cmd.Process)
		select {
		case <-exited:
			if exitErr != nil {
				t.Errorf("weft dev exited: %v", exitErr)
			}
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
			t.Errorf("weft dev did not shut down when asked to (%v)", stopErr)
		}
	})
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if match := listening.FindStringSubmatch(log.String()); match != nil {
			return match[1], log, stop
		}
		select {
		case <-exited:
			t.Fatalf("weft dev stopped before listening: %v", exitErr)
		case <-timeout.C:
			t.Fatal("weft dev did not listen")
		case <-tick.C:
		}
	}
}

func TestE2EDevRoutes(t *testing.T) {
	if testing.Short() {
		t.Skip("the dev routes E2E builds and runs the CLI")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	for _, name := range []string{"assets", "render", "route", "serve", "internal/address", "internal/negotiate", "internal/timing", "examples/notes"} {
		if err := os.CopyFS(filepath.Join(work, name), os.DirFS(filepath.Join(root, name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	binary := buildCLI(t, root, work)
	appDir := filepath.Join(work, "examples/notes")
	if err := os.RemoveAll(filepath.Join(appDir, "webassets")); err != nil {
		t.Fatal(err)
	}
	address, log, _ := startDevCLI(t, binary, "127.0.0.1:0", appDir)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 5 * time.Second}
	waitFor := func(path, marker string, status int) string {
		t.Helper()
		tick := time.NewTicker(40 * time.Millisecond)
		defer tick.Stop()
		for {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if res, err := client.Do(req); err == nil {
				body, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err == nil && res.StatusCode == status && strings.Contains(string(body), marker) {
					return string(body)
				}
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("%s did not show %q with status %d: %v\n%s", path, marker, status, ctx.Err(), log.String())
			}
		}
	}
	writePage := func(dir, src string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "page.weft"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	waitFor("/", "<h1>Notebook</h1>", 200)
	waitFor("/fresh/one", "<h1>Page not found</h1>", 404)
	old := filepath.Join(appDir, "app", "fresh", "[id]")
	writePage(old, `package app

component Page(params Params) { <h1>New note {params.ID}</h1><FreshCounter Start={0}/> }

type FreshCounterProps struct{ Start int }
island component FreshCounter(props FreshCounterProps) {
	state count = props.Start
	<button type="button" on:click={() => count.update(n => n + 1)}>{count}</button>
}
`)
	body := waitFor("/fresh/one", "<h1>New note one</h1>", 200)
	if !strings.Contains(body, "weft-route-") {
		t.Fatal("new route island did not get its asset entry")
	}
	next := filepath.Join(appDir, "app", "new-name", "[slug]")
	writePage(next, `package app
component Page(params Params) { <h1>Renamed note {params.Slug}</h1> }
`)
	removeAll(t, filepath.Dir(old))
	waitFor("/new-name/two", "<h1>Renamed note two</h1>", 200)
	waitFor("/fresh/one", "<h1>Page not found</h1>", 404)
	removeAll(t, filepath.Dir(next))
	waitFor("/new-name/two", "<h1>Page not found</h1>", 404)

	// An island in another package reaches the page's entry as soon as a
	// component that the page uses calls it.
	write := func(name, data string) {
		t.Helper()
		file := filepath.Join(appDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("widgets/box.weft", "package widgets\ncomponent Box() { <p>Box one</p> }\n")
	writePage(filepath.Join(appDir, "app", "shared"), `package app
import "github.com/weftwood/weftwood/examples/notes/widgets"
component Page() { <widgets.Box/> }
`)
	base := strings.Count(waitFor("/shared", "<p>Box one</p>", 200), "/assets/weft-route-")
	write("widgets/tick.weft", `package widgets
type TickProps struct{ Start int }
island component Tick(props TickProps) {
	state count = props.Start
	<button type="button" on:click={() => count.update(n => n + 1)}>{count}</button>
}
`)
	write("widgets/box.weft", "package widgets\ncomponent Box() { <p>Box two</p><Tick Start={3}/> }\n")
	if body := waitFor("/shared", "<p>Box two</p>", 200); strings.Count(body, "/assets/weft-route-") <= base {
		t.Fatalf("the shared island has no browser entry:\n%s", body)
	}

	// The terminal shows what the app prints, its errors, and why a page is slow.
	writePage(filepath.Join(appDir, "app", "slow"), `package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/weftwood/weftwood/route"
)

type Data struct{ Rows route.Later[string] }

func load(r *http.Request, _ Params) (Data, error) {
	fmt.Println("printed by the loader")
	if r.URL.RawQuery != "" {
		return Data{}, errors.New("the database is gone")
	}
	defer route.Time(r.Context(), "archive")()
	rows := route.Go(r, func(context.Context) (string, error) { return "rows", nil })
	time.Sleep(210 * time.Millisecond)
	return Data{rows}, nil
}

component Page(data Data) {
	<h1>Slow page</h1>
	await rows := data.Rows {
		<p>{rows}</p>
	} pending {
		<p>Wait</p>
	}
}
`)
	waitFor("/slow", "<h1>Slow page</h1>", 200)
	waitFor("/slow?broken", "", 500)
	res, err := client.Get("http://" + address + "/slow")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if h := res.Header.Get("Server-Timing"); !strings.Contains(h, "late slow/page.weft:") || !strings.Contains(h, "archive;dur=2") {
		t.Errorf("Server-Timing is %q", h)
	}
	for _, want := range []string{"printed by the loader\n", `error="the database is gone"`, "slow: GET /slow took 2"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the terminal does not show %q:\n%s", want, log.String())
		}
	}
	if strings.Contains(log.String(), "server listening") {
		t.Errorf("the terminal shows the app's own address:\n%s", log.String())
	}

	write("public/note.txt", "first")
	waitFor("/note.txt", "first", 200)
	write("public/note.txt", strings.Repeat("second ", 50))
	waitFor("/note.txt", "second", 200)
	write("public/note.txt", "third")
	waitFor("/note.txt", "third", 200)
	removeAll(t, filepath.Join(appDir, "public"))
	waitFor("/note.txt", "<h1>Page not found</h1>", 404)

	check := exec.CommandContext(ctx, binary, "build", "-check", appDir)
	check.Dir = work
	if output, err := check.CombinedOutput(); err != nil {
		t.Fatalf("build check after route changes: %v\n%s", err, output)
	}
}
