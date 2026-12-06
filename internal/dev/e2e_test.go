package dev

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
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
	for _, name := range []string{"assets", "render", "examples/counter-weft"} {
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
	binary := filepath.Join(work, "weft")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "./cmd/weft")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build weft: %v\n%s", err, output)
	}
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
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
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
		poll, cancel := context.WithTimeout(ctx, 10*time.Second)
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
	measure("Tailwind CSS", func(i int) time.Duration {
		r := 14 + i
		start := write("app.css", style+fmt.Sprintf("\nbody { background-color: rgb(%d, 44, 95); }\n", r))
		waitFor("CSS hot swap", fmt.Sprintf(
			`getComputedStyle(document.body).backgroundColor === "rgb(%d, 44, 95)" && window.weftMarker === "same page"`, r))
		return time.Since(start)
	})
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
	measure(".weft", func(i int) time.Duration {
		text := fmt.Sprintf("Edited counter %d", i)
		start := write("counter.weft", strings.Replace(view, ">Counter</h2>", ">"+text+"</h2>", 1))
		waitFor("template reload", fmt.Sprintf(`document.querySelector("#counter-heading")?.textContent === %q && window.weftMarker === undefined`, text))
		return time.Since(start)
	})

	write("counter.weft", strings.Replace(view, "</h2>", "</bad>", 1))
	waitFor("template error overlay", `(() => {
		const root = document.querySelector("weft-dev-overlay")?.shadowRoot;
		return !!root && root.textContent.includes("WEFT0003") && /counter\.weft:\d+:\d+/.test(root.textContent)
			&& root.adoptedStyleSheets.length === 1 && !root.querySelector("style,script,img");
	})()`)
	write("counter.weft", view)
	waitFor("fixed template reload", `document.querySelector("#counter-heading")?.textContent === "Counter" && !document.querySelector("weft-dev-overlay")`)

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

	var beforeRestart int
	run(chromedp.Evaluate(`window.weftNavigation`, &beforeRestart))
	stop()
	_, _, stopRestart := startDevCLI(t, binary, address, app)
	waitFor("browser reconnects after dev server restart", fmt.Sprintf(`window.weftNavigation === %d && window.weftJSEdit === 4`, beforeRestart+1))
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

func startDevCLI(t *testing.T, binary, address, app string) (string, *devLog, func()) {
	t.Helper()
	log := new(devLog)
	cmd := exec.Command(binary, "dev", "-addr", address, app)
	cmd.Stdout, cmd.Stderr = log, log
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
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
			if exitErr != nil {
				t.Errorf("weft dev exited: %v", exitErr)
			}
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
			t.Error("weft dev did not shut down on SIGTERM")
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
