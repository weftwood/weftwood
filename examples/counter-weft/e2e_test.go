package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/bundle"
)

func TestE2ENativeForms(t *testing.T) {
	handler := newHandler()
	request := func(method, path, title string, status int) string {
		t.Helper()
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader(url.Values{"title": {title}}.Encode())
		}
		req := httptest.NewRequest(method, path, body)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		if result.Code != status || result.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatalf("%s %s returned %d, headers %v", method, path, result.Code, result.Header())
		}
		if status == 303 && result.Header().Get("Location") != "/" {
			t.Fatalf("POST redirect = %q", result.Header().Get("Location"))
		}
		return result.Body.String()
	}
	if body := request("POST", "/tasks", "<x", 422); !strings.Contains(body, "Enter a title") ||
		!strings.Contains(body, `value="&lt;x"`) {
		t.Fatal("validation response lost the error or form data")
	}
	request("POST", "/tasks", `<img src=x onerror="window.xss=1">`, 303)
	body := request("GET", "/", "", 200)
	if !strings.Contains(body, "&lt;img src=x onerror=") || strings.Contains(body, "<img") {
		t.Fatal("server failed to escape the submitted title")
	}
	request("POST", "/tasks/reverse", "", 303)
	body = request("GET", "/", "", 200)
	if strings.Index(body, `data-k="3"`) > strings.Index(body, `data-k="1"`) {
		t.Fatal("native reverse did not reorder rows")
	}
	request("POST", "/tasks/3/remove", "", 303)
	if strings.Contains(request("GET", "/", "", 200), `data-k="3"`) {
		t.Fatal("native remove did not remove the row")
	}

	req := httptest.NewRequest("POST", "/tasks", strings.NewReader("title=unauthorized"))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, req)
	if result.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST returned %d", result.Code)
	}
}

func browser(t *testing.T) context.Context {
	t.Helper()
	if testing.Short() {
		t.Skip("Chrome E2E is skipped in short mode")
	}
	var path string
	for _, candidate := range []string{os.Getenv("CHROME_PATH"), "google-chrome", "google-chrome-stable", "chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if candidate == "" {
			continue
		}
		if found, err := exec.LookPath(candidate); err == nil {
			path = found
			break
		}
	}
	if path == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH")
	}
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(path), chromedp.WindowSize(1200, 900))
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func runChrome(t *testing.T, ctx context.Context, label string, actions ...chromedp.Action) {
	t.Helper()
	if err := chromedp.Run(ctx, actions...); err != nil {
		var diagnostic string
		_ = chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector("main")?.outerHTML`, &diagnostic))
		t.Fatalf("%s: %v\n%s", label, err, diagnostic)
	}
}

func waitFor(predicate string) chromedp.Action {
	return chromedp.Poll(predicate, nil, chromedp.WithPollingTimeout(5*time.Second))
}

func TestE2EChrome(t *testing.T) {
	ctx := browser(t)
	handler := newHandler()
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/entry-") {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer release()

	var mu sync.Mutex
	var exceptions []string
	chromedp.ListenTarget(ctx, func(event any) {
		if event, ok := event.(*cdpruntime.EventExceptionThrown); ok {
			mu.Lock()
			exceptions = append(exceptions, event.ExceptionDetails.Error())
			mu.Unlock()
		}
	})
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		if len(exceptions) != 0 {
			t.Errorf("uncaught browser errors: %v", exceptions)
		}
	}()

	eval := func(expression string) chromedp.Action { return chromedp.Evaluate(expression, nil) }
	runChrome(t, ctx, "observe SSR before setup",
		cdpruntime.Enable(),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				window.problems = [];
				addEventListener("securitypolicyviolation", e => problems.push(e.violatedDirective + ": " + e.blockedURI));
				addEventListener("weftwood:island-error", e => problems.push(e.detail?.message));
				window.moved = [];
				if (Element.prototype.moveBefore) {
					const moveBefore = Element.prototype.moveBefore;
					Element.prototype.moveBefore = function(node, reference) {
						moved.push(node.dataset.k);
						return moveBefore.call(this, node, reference);
					};
				}
				window.row = id => document.querySelector('#task-list > [data-k="' + id + '"]');
				window.keys = () => [...document.querySelectorAll("#task-list > li")].map(n => n.dataset.k).join();
				window.snapshot = node => node.nodeType === 1
					? [node.localName, [...node.attributes].map(a => [a.name, a.value]).sort(),
						[...node.childNodes].map(snapshot)]
					: [node.nodeType, node.data];
			`).Do(ctx)
			return err
		}),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, _, _, _, err := page.Navigate(server.URL).Do(ctx)
			return err
		}),
		waitFor(`keys() === "1,2" && document.querySelector("#count")?.textContent === "9"`),
		eval(`window.initialRow = row(1);
			window.initialCount = document.querySelector("#count");
			window.initialInput = document.querySelector("#count-input");
			initialInput.value = "Editing before setup";
			window.changes = [];
			new MutationObserver(records => changes.push(...records)).observe(
				document.querySelector("main"), { subtree: true, childList: true, attributes: true, characterData: true }
			);`),
	)
	release()
	runChrome(t, ctx, "adopt and update counter",
		waitFor(`document.readyState === "complete"`),
		waitFor(`changes.length === 0 && row(1) === initialRow && document.querySelector("#count") === initialCount
			&& initialInput.value === "Editing before setup"`),
		chromedp.Click("#increment", chromedp.ByQuery),
		waitFor(`initialCount.textContent === "10" && initialCount.dataset.count === "10" &&
			initialInput.value === "10" && initialInput.disabled && changes.length > 0`),
		chromedp.Evaluate(`(async () => {
			const other = new DOMParser().parseFromString(await (await fetch("/?start=10")).text(), "text/html");
			if (JSON.stringify(snapshot(other.querySelector("#threshold"))) !== JSON.stringify(snapshot(document.querySelector("#threshold")))) {
				throw new Error("client and SSR threshold branches differ");
			}
		})()`, nil, awaitPromise),
		chromedp.Click("#decrement", chromedp.ByQuery),
		waitFor(`initialCount.textContent === "9" && !initialInput.disabled &&
			document.querySelector("#threshold").textContent === "At or below 9"`),
		eval(`initialInput.value = "4"; initialInput.dispatchEvent(new Event("input", { bubbles: true }));`),
		waitFor(`initialCount.textContent === "4"`),
	)

	runChrome(t, ctx, "add a row and compare with SSR, then move it with focus",
		eval(`document.querySelector("#add-task input").value = '<img src=x onerror="window.xss=1">';`),
		chromedp.Click("#add-task button", chromedp.ByQuery),
		waitFor(`keys() === "1,2,3"`),
		chromedp.Evaluate(`(async () => {
			const other = new DOMParser().parseFromString(await (await fetch("/")).text(), "text/html");
			const added = row(3);
			const server = other.querySelector('[data-k="3"]');
			if (JSON.stringify(snapshot(server)) !== JSON.stringify(snapshot(added))) throw new Error("client and SSR rows differ");
			if (added.querySelector("img") || window.xss || added.querySelector("strong").textContent !== '<img src=x onerror="window.xss=1">') {
				throw new Error("title was not inserted as text");
			}
		})()`, nil, awaitPromise),
		eval(`window.added = row(3); window.editor = added.querySelector(".row-title");
			editor.value = "Unchanged draft";
			editor.focus(); editor.setSelectionRange(1, 4);`),
		chromedp.Click("#reverse-tasks button", chromedp.ByQuery),
		waitFor(`keys() === "3,2,1" && row(3) === added && row(1) === initialRow &&
			(!Element.prototype.moveBefore || (moved.includes("3") && document.activeElement === editor &&
			editor.value === "Unchanged draft" && editor.selectionStart === 1 && editor.selectionEnd === 4))`),
		chromedp.Click(`[data-k="3"] button`, chromedp.ByQuery),
		waitFor(`keys() === "2,1" && !added.isConnected && problems.length === 0`),
	)

	runChrome(t, ctx, "load the counter module on the first interaction",
		chromedp.Navigate(server.URL+"/?lazy=1"),
		waitFor(`document.readyState === "complete" && document.querySelector('[data-module]').dataset.on === "interaction"`),
		eval(`window.counterModule = new URL(document.querySelector("[data-module]").dataset.module, location.href).href;
			if (performance.getEntriesByName(counterModule).length) throw new Error("deferred counter fetched eagerly");`),
		chromedp.Click("#increment", chromedp.ByQuery),
		waitFor(`document.querySelector("#count").textContent === "10" && performance.getEntriesByName(counterModule).length > 0 &&
			problems.length === 0`),
	)
}

func awaitPromise(params *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams {
	return params.WithAwaitPromise(true)
}

func TestE2EChromeNativeForm(t *testing.T) {
	ctx := browser(t)
	server := httptest.NewServer(newHandler())
	defer server.Close()
	runChrome(t, ctx, "native Chromium submission with the script assets blocked",
		network.Enable(),
		network.SetBlockedURLs().WithURLPatterns([]*network.BlockPattern{{URLPattern: server.URL + "/assets/*", Block: true}}),
		chromedp.Navigate(server.URL),
		chromedp.SendKeys("#add-task input", "Created without a script", chromedp.ByQuery),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := chromedp.RunResponse(ctx, chromedp.Click("#add-task button", chromedp.ByQuery))
			return err
		}),
		waitFor(`document.querySelector('[data-k="3"] strong')?.textContent === "Created without a script"`),
	)
}

func TestE2EChromeCompiledTables(t *testing.T) {
	ctx := browser(t)
	fixtureDir := filepath.Join("..", "..", "compiler", "testdata", "islands")
	cmd := exec.CommandContext(ctx, "go", "run", ".")
	cmd.Dir = fixtureDir
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("render fixture: %v", err)
	}
	var cases []struct {
		HTML  string
		Props json.RawMessage
	}
	if err := json.Unmarshal(output, &cases); err != nil || len(cases) != 3 {
		t.Fatalf("bad rendered fixtures: %v", err)
	}
	assets, err := bundle.BuildApp(map[string]string{
		"fixture": filepath.Join(fixtureDir, "fixture_weft.client.ts"),
		"entry":   "entry.js",
	}, bundle.Options{Minify: true})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /assets/", assets)
	mux.HandleFunc("GET /{sample}", func(w http.ResponseWriter, r *http.Request) {
		i, err := strconv.Atoi(r.PathValue("sample"))
		if err != nil || i < 0 || i >= len(cases) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><script type="module" src="%s"></script><script type="module" src="%s"></script>%s`,
			assets.Manifest["fixture"], assets.Manifest["entry"], cases[i].HTML)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	runChrome(t, ctx, "load the compiled table fixture", chromedp.Navigate(server.URL+"/0"))
	for index := 1; index < len(cases); index++ {
		runChrome(t, ctx, fmt.Sprintf("compare client-created table, option and nested branch with SSR case %d", index),
			chromedp.Evaluate(fmt.Sprintf(`(async () => {
				const root = document.querySelector("section");
				root.dispatchEvent(new CustomEvent("weft-update", { detail: %s }));
				await new Promise(resolve => setTimeout(resolve, 0));
				const ssr = new DOMParser().parseFromString(await (await fetch("/%d")).text(), "text/html");
				const tree = node => node.nodeType === 1
					? [node.localName, [...node.attributes].map(a => [a.name, a.value]).sort(),
						[...node.childNodes].map(tree)]
					: [node.nodeType, node.data];
				const icon = root.querySelector("#fixture-icon");
				if (icon && (icon.namespaceURI !== "http://www.w3.org/2000/svg" ||
					icon.querySelector("path").namespaceURI !== icon.namespaceURI ||
					icon.getAttribute("viewBox") !== "0 0 12 12" ||
					icon.getAttribute("aria-label") !== ssr.querySelector("#fixture-icon").getAttribute("aria-label"))) {
					throw new Error("client-created SVG lost its namespace or attribute values");
				}
				for (const selector of ["#expr", "#url", "#control", "#check", "#fixed-branch", "table:first-of-type", "#options", "#rows"]) {
					const actual = root.querySelector(selector), expected = ssr.querySelector(selector);
					if (JSON.stringify(tree(actual)) !== JSON.stringify(tree(expected))) {
						throw new Error(selector + " differs from SSR");
					}
					for (const property of ["value", "checked"]) {
						if (actual[property] !== expected[property]) throw new Error(selector + "." + property + " differs");
					}
				}
			})()`, cases[index].Props, index), nil, awaitPromise),
		)
	}
}
