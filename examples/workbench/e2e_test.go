package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

const xssTitle = `<img src=x onerror=alert(1)> & "notes"`

func TestE2ENoJS(t *testing.T) {
	server := httptest.NewServer(newHandler())
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	request := func(method, path string, form url.Values, crossOrigin bool, want int) string {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		if method == "POST" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if crossOrigin {
			req.Header.Set("Origin", "https://different.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s %s returned %d, want %d\n%s", method, path, res.StatusCode, want, body)
		}
		if want == 303 && res.Header.Get("Location") != "/" {
			t.Fatalf("redirect location = %q", res.Header.Get("Location"))
		}
		if strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") &&
			res.Header.Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatal("HTML was served without the expected CSP")
		}
		return string(body)
	}

	compilerMarkers := regexp.MustCompile(` data-w-b="[0-9]+"|<!--/?w:[bot][0-9]+(:[01])?-->`)
	contains := func(body string, want ...string) {
		t.Helper()
		body = compilerMarkers.ReplaceAllString(body, "")
		for _, s := range want {
			if !strings.Contains(body, s) {
				t.Errorf("HTML missing %q", s)
			}
		}
	}
	valid := url.Values{"title": {"  " + xssTitle + "  "}, "priority": {"high"}, "assignee": {"Maya"}}
	invalid := url.Values{"title": {"  x  "}, "priority": {"urgent"}, "assignee": {"<unknown>"}}
	body := request("POST", "/tasks", invalid, false, 422)
	contains(body, `value="  x  " aria-invalid="true"`, `value="urgent" selected`,
		`value="&lt;unknown&gt;" aria-invalid="true"`, "Enter a title between 3 and 80 characters.",
		"Choose low, medium, or high priority.", "Choose Ava, Mateo, Maya, or leave this blank.")
	request("POST", "/tasks", url.Values{"title": {strings.Repeat("x", maxPostBytes)}}, false, 413)
	request("POST", "/tasks", valid, true, 403)
	request("POST", "/tasks", valid, false, 303)
	body = request("GET", "/", nil, false, 200)
	contains(body, `data-title="">&lt;img src=x onerror=alert(1)&gt; &amp; &#34;notes&#34;</strong>`,
		`<span data-assignee="">Maya</span>`, `action="/tasks/4/toggle"`, `action="/tasks/4/rename"`,
		`action="/tasks/4/delete"`, `list="assignee-suggestions"`, `"id":"4"`)
	if strings.Contains(body, xssTitle) || strings.Contains(body, "internal-team") || strings.Contains(body, `data-k="5"`) {
		t.Fatal("HTML contains executable markup, private state, or an extra task")
	}

	request("POST", "/tasks/4/toggle", url.Values{"done": {"true"}}, false, 303)
	body = request("GET", "/", nil, false, 200)
	contains(body, `action="/tasks/4/toggle"><label class="ui-choice"><input class="ui-checkbox" type="checkbox" name="done" value="true" checked`)
	request("POST", "/tasks/4/toggle", url.Values{}, false, 303)
	body = request("GET", "/", nil, false, 200)
	contains(body, `action="/tasks/4/toggle"><label class="ui-choice"><input class="ui-checkbox" type="checkbox" name="done" value="true">`)
	body = request("POST", "/tasks/4/rename", url.Values{"title": {"  y  "}}, false, 422)
	contains(body, `aria-describedby="rename-error-4" value="  y  " aria-invalid="true"`)
	request("POST", "/tasks/4/rename", url.Values{"title": {"Updated title"}}, false, 303)
	body = request("GET", "/", nil, false, 200)
	contains(body, `data-title="">Updated title</strong>`)
	request("POST", "/tasks/4/delete", url.Values{}, false, 303)
	body = request("GET", "/", nil, false, 200)
	if strings.Contains(body, `data-k="4"`) {
		t.Fatal("deleted task still appears in SSR")
	}
}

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

func chromeContext(t *testing.T, path string) context.Context {
	t.Helper()
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(path), chromedp.WindowSize(1200, 900))
	alloc, cancel := chromedp.NewExecAllocator(context.Background(), opts...)
	t.Cleanup(cancel)
	browser, cancelBrowser := chromedp.NewContext(alloc)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browser, 60*time.Second)
	t.Cleanup(cancelTimeout)

	return ctx
}

// chromedp.SendKeys reads cached node attributes before holding its lock.
// These inputs only need focus and keyboard events, including under -race.
func typeKeys(selector, keys string) chromedp.Action {
	return chromedp.Tasks{
		chromedp.Focus(selector, chromedp.ByQuery, chromedp.NodeVisible),
		chromedp.KeyEvent(keys),
	}
}

func isComboboxAsset(path string) bool {
	return strings.HasPrefix(path, "/assets/combobox-")
}

func TestE2EChrome(t *testing.T) {
	if testing.Short() {
		t.Skip("Chrome E2E is skipped in short mode")
	}
	path := chromePath()
	if path == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH to run the browser E2E")
	}
	t.Logf("browser: %s", path)

	handler := newHandler()
	bundleGate := make(chan struct{})
	comboGate := make(chan struct{})
	postGate := make(chan struct{})
	rowGate := make(chan struct{})
	var releaseBundle, releaseCombo, releasePost, releaseRow sync.Once
	var holdCreate atomic.Bool
	var creates, comboRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/workbench-") {
			<-bundleGate
		}
		if isComboboxAsset(r.URL.Path) {
			comboRequests.Add(1)
			select {
			case <-comboGate:
			case <-r.Context().Done():
				return
			}
		}
		if r.Method == "POST" && r.URL.Path == "/tasks" {
			creates.Add(1)
			if holdCreate.Load() {
				<-postGate
			}
		}
		if r.Method == "POST" && r.URL.Path == "/tasks/1/toggle" {
			select {
			case <-rowGate:
			case <-r.Context().Done():
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer releaseRow.Do(func() { close(rowGate) })
	defer releaseBundle.Do(func() { close(bundleGate) })
	defer releaseCombo.Do(func() { close(comboGate) })
	defer releasePost.Do(func() { close(postGate) })

	ctx := chromeContext(t, path)

	var problemMu sync.Mutex
	var problems []string
	chromedp.ListenTarget(ctx, func(event any) {
		var problem string
		switch event := event.(type) {
		case *runtime.EventExceptionThrown:
			problem = event.ExceptionDetails.Error()
		case *runtime.EventConsoleAPICalled:
			if event.Type == runtime.APITypeError {
				for _, arg := range event.Args {
					problem += arg.Description + string(arg.Value) + " "
				}
			}
		case *log.EventEntryAdded:
			// Chrome reports intentional validation responses in its network log.
			if event.Entry.Level == log.LevelError &&
				!(event.Entry.Source == log.SourceNetwork && strings.HasPrefix(event.Entry.URL, server.URL+"/tasks") &&
					strings.Contains(event.Entry.Text, "status of 422")) {
				problem = event.Entry.Text
			}
		}
		if problem != "" {
			problemMu.Lock()
			problems = append(problems, problem)
			problemMu.Unlock()
		}
	})
	defer func() {
		problemMu.Lock()
		defer problemMu.Unlock()
		if len(problems) > 0 {
			t.Errorf("Chrome errors: %v", problems)
		}
	}()

	run := func(label string, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			var diagnostic string
			chromedp.Run(ctx, chromedp.Evaluate(`JSON.stringify({
				combo: window.combo?.outerHTML, focus: document.activeElement?.outerHTML,
				keys: window.keyOrder?.()
			})`, &diagnostic))
			t.Fatalf("%s: %v\n%s", label, err, diagnostic)
		}
	}
	wait := func(predicate string) chromedp.Action {
		return chromedp.Poll(predicate, nil, chromedp.WithPollingTimeout(5*time.Second))
	}
	eval := func(expression string) chromedp.Action {
		return chromedp.Evaluate(expression, nil)
	}

	run("capture SSR before activation",
		runtime.Enable(), log.Enable(),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				window.violations = [];
				addEventListener("securitypolicyviolation", e =>
					violations.push(e.violatedDirective + ": " + e.blockedURI));
				window.inlineNodes = [];
				const inline = '[style], style, script:not([src])';
				const inspect = el => {
					if (el.nodeType === Node.ELEMENT_NODE && (el.matches(inline) || el.querySelector(inline))) {
						inlineNodes.push(el.localName);
					}
				};
				new MutationObserver(records => {
					for (const r of records) {
						if (r.type === "attributes") inlineNodes.push(r.target.localName);
						for (const child of r.addedNodes) inspect(child);
					}
				}).observe(document, {subtree: true, childList: true, attributes: true, attributeFilter: ["style"]});
				window.clicks = [];
				document.addEventListener("click", e => {
					if (e.target.closest('[data-island="Sort"]')) clicks.push(e.isTrusted);
				});
				window.moves = [];
				if (Element.prototype.moveBefore) {
					const moveBefore = Element.prototype.moveBefore;
					Element.prototype.moveBefore = function(node, reference) {
						moves.push(node.dataset.k);
						return moveBefore.call(this, node, reference);
					};
				}
			`).Do(ctx)
			return err
		}),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, _, _, _, err := page.Navigate(server.URL).Do(ctx)
			return err
		}),
		wait(`document.querySelectorAll("#tasks > li").length === 3 && document.styleSheets.length === 1`),
		eval(`
			window.row = id => document.querySelector('#tasks > [data-k="' + id + '"]');
			window.keyOrder = () => [...document.querySelectorAll("#tasks > li")].map(n => n.dataset.k).join();
			window.combo = document.querySelector(".assignee");
			window.comboInput = combo.querySelector("input");
			window.sort = document.querySelector('[data-island="Sort"] button');
			window.rename = row(1).querySelector('[name="title"]');
			window.originalRow = row(1);
			window.marker = "same document";
			window.attributes = (root) => [root, ...root.querySelectorAll("*")].map(el =>
				[el.localName, [...el.attributes].map(a => [a.name, a.value]).sort()]);
			window.initialWidget = JSON.stringify(attributes(combo));
			window.initialInput = comboInput.value;
		`),
		wait(`sort.hidden`))
	releaseBundle.Do(func() { close(bundleGate) })
	run("attach without changing the combobox",
		wait(`document.readyState === "complete" && !sort.hidden`))
	var widgetUnchanged bool
	run("compare widget attributes and value",
		chromedp.Evaluate(`JSON.stringify(attributes(combo)) === initialWidget && comboInput.value === initialInput`, &widgetUnchanged))
	if comboRequests.Load() != 0 {
		t.Fatalf("initial document requested the combobox %d times", comboRequests.Load())
	}
	if !widgetUnchanged {
		t.Fatal("activation changed the combobox's attributes or value")
	}

	const sortButton = `[data-island="Sort"] button`
	run("replay the first trusted sort click",
		chromedp.Click(sortButton, chromedp.ByQuery),
		wait(`sort.getAttribute("aria-pressed") === "true" && keyOrder() === "1,3,2" && clicks.join() === "false"`),
		chromedp.Click(sortButton, chromedp.ByQuery),
		wait(`keyOrder() === "3,2,1" && clicks.join() === "false,true"`))

	run("move the focused row and preserve its draft and selection",
		eval(`
			rename.focus();
			rename.value = "unfinished draft";
			rename.setSelectionRange(2, 8);
			moves.length = 0;
		`),
		chromedp.Click(sortButton, chromedp.ByQuery),
		wait(`keyOrder() === "1,3,2"`))
	var preserved bool
	run("check moveBefore and focus",
		chromedp.Evaluate(`moves.includes("1") && row(1) === originalRow &&
			document.activeElement === rename && rename.value === "unfinished draft" &&
			rename.selectionStart === 2 && rename.selectionEnd === 8`, &preserved))
	if !preserved {
		t.Fatal("Chrome did not preserve focus, draft and selection on the moved row")
	}

	const createButton = "#create-task button"
	run("report server validation inline",
		typeKeys("#title", "x"),
		chromedp.Click(createButton, chromedp.ByQuery),
		wait(`document.querySelector("#title-error").textContent.includes("between 3 and 80") &&
			document.querySelector("#title").value === "x" && window.marker === "same document"`))

	const assigneeInput = ".assignee input"
	run("request the combobox on first focus and type while its response is held",
		chromedp.ActionFunc(func(ctx context.Context) error { return page.BringToFront().Do(ctx) }),
		eval(`comboInput.focus()`))
	deadline := time.After(5 * time.Second)
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for comboRequests.Load() == 0 {
		select {
		case <-poll.C:
		case <-deadline:
			t.Fatal("focusing the assignee field did not request the combobox")
		}
	}
	run("type while the combobox response is held",
		typeKeys(assigneeInput, "Ma"),
		wait(`document.activeElement === comboInput && comboInput.value === "Ma" &&
			comboInput.list.id === "assignee-suggestions" && comboInput.getAttribute("aria-expanded") === "false"`))
	releaseCombo.Do(func() { close(comboGate) })
	run("adopt the typed value and focus and filter assignees",
		wait(`document.activeElement === comboInput && comboInput.value === "Ma" &&
			!comboInput.hasAttribute("list") && comboInput.getAttribute("aria-expanded") === "true" &&
			[...combo.querySelectorAll('[role="option"]:not([hidden])')].map(n => n.textContent).join() === "Mateo,Maya"`))

	run("move from no highlight to Mateo",
		typeKeys(assigneeInput, kb.ArrowDown),
		wait(`comboInput.getAttribute("aria-activedescendant") === "combobox:assignee:option:Mateo"`))
	run("move from Mateo to Maya",
		typeKeys(assigneeInput, kb.ArrowDown),
		wait(`comboInput.getAttribute("aria-activedescendant") === "combobox:assignee:option:Maya"`))
	run("move from Maya back to Mateo",
		typeKeys(assigneeInput, kb.ArrowUp),
		wait(`comboInput.getAttribute("aria-activedescendant") === "combobox:assignee:option:Mateo"`))
	run("select Mateo with Enter",
		// Dispatch the character with keyDown so preventDefault can cancel it.
		// chromedp.KeyEvent sends an independent char event for Enter.
		input.DispatchKeyEvent(input.KeyDown).WithKey("Enter").WithCode("Enter").WithWindowsVirtualKeyCode(13).WithText("\r"),
		input.DispatchKeyEvent(input.KeyUp).WithKey("Enter").WithCode("Enter").WithWindowsVirtualKeyCode(13),
		wait(`comboInput.value === "Mateo" && comboInput.getAttribute("aria-expanded") === "false" &&
			combo.querySelector('[data-value="Mateo"]').getAttribute("aria-selected") === "true"`))
	run("reopen with ArrowDown and close with Escape",
		typeKeys(assigneeInput, kb.ArrowDown),
		wait(`comboInput.getAttribute("aria-expanded") === "true"`),
		typeKeys(assigneeInput, kb.Escape),
		wait(`comboInput.value === "Mateo" && comboInput.getAttribute("aria-expanded") === "false"`))

	if creates.Load() != 1 {
		t.Fatalf("combobox keyboard interaction unexpectedly submitted the form, create POSTs = %d", creates.Load())
	}
	holdCreate.Store(true)
	titleJSON, _ := json.Marshal(xssTitle)
	run("create safely and block repeated submit while pending",
		eval(`document.querySelector("#title").value = `+string(titleJSON)+`;
			document.querySelector("#priority").value = "high";`),
		chromedp.Click(createButton, chromedp.ByQuery),
		wait(`document.querySelector("#create-task button").disabled`),
		eval(`document.querySelector("#create-task").requestSubmit()`))
	releasePost.Do(func() { close(postGate) })
	run("check the inserted row and reset form",
		wait(`row(4) && row(4).querySelector("[data-title]").textContent === `+string(titleJSON)+` &&
			!row(4).querySelector("img") && row(4).querySelector("[data-assignee]").textContent === "Mateo" &&
			row(4).querySelector("[data-priority]").textContent === "high" &&
			!comboInput.value && !document.querySelector("#title").value &&
			document.querySelector("#priority").value === "low" && !document.querySelector("#title-error").textContent`))
	if creates.Load() != 2 {
		t.Fatalf("create POST count = %d, want one invalid and one valid request", creates.Load())
	}

	run("toggle the new row in place",
		eval(`window.inserted = row(4)`),
		chromedp.Click(`[data-k="4"] input[type="checkbox"]`, chromedp.ByQuery),
		wait(`row(4) === inserted && row(4).querySelector('[name="done"]').hasAttribute("checked")`))
	var parity string
	run("compare compiler-generated client and SSR row DOM for identical task data",
		chromedp.Evaluate(`(async () => {
			const html = await (await fetch("/")).text();
			const ssr = new DOMParser().parseFromString(html, "text/html").querySelector('[data-k="4"]');
			const normalize = row => {
				const clone = row.cloneNode(true);
				for (const el of [clone, ...clone.querySelectorAll("*")]) {
					const attrs = [...el.attributes].map(a => [a.name, a.value]).sort();
					for (const [name] of attrs) el.removeAttribute(name);
					for (const [name, value] of attrs) el.setAttribute(name, value);
				}
				return clone.outerHTML;
			};
			const fromGo = normalize(ssr);
			const fromJS = normalize(row(4));
			return fromGo === fromJS ? "" : JSON.stringify({fromGo, fromJS});
		})()`, &parity, func(params *runtime.EvaluateParams) *runtime.EvaluateParams { return params.WithAwaitPromise(true) }))
	if parity != "" {
		t.Fatalf("row DOM mismatch: %s", parity)
	}

	run("receive a server update while editing a retained row",
		eval(`
			rename.focus();
			row(1).querySelector('[data-action="toggle"]').requestSubmit();
		`),
		wait(`row(1).querySelector('[data-action="toggle"] button').disabled`),
		eval(`rename.setSelectionRange(0, rename.value.length)`),
		typeKeys(`[data-k="1"] [name="title"]`, "Draft entered during the request"),
		eval(`rename.setSelectionRange(6, 13)`),
		chromedp.Evaluate(`fetch("/tasks/1/rename", {
			method: "POST", headers: {"Content-Type": "application/json", Accept: "application/json"},
			body: JSON.stringify({title: "Updated on the server"}),
		}).then(response => { if (!response.ok) throw Error(response.status); })`, nil,
			func(params *runtime.EvaluateParams) *runtime.EvaluateParams { return params.WithAwaitPromise(true) }))
	releaseRow.Do(func() { close(rowGate) })
	run("preserve the draft, selection and focus when the server title changes",
		wait(`row(1) === originalRow && row(1).querySelector("[data-title]").textContent === "Updated on the server" &&
			document.activeElement === rename && rename.value === "Draft entered during the request" &&
			rename.selectionStart === 6 && rename.selectionEnd === 13`))

	const renameButton = `[data-k="1"] [data-action="rename"] button`
	run("report each row's validation error in its own field",
		eval(`rename.value = "z"`),
		chromedp.Click(renameButton, chromedp.ByQuery),
		wait(`document.querySelector("#rename-error-1").textContent.includes("between 3 and 80") && rename.value === "z" &&
			!document.querySelector("#rename-error-2").textContent`),
		eval(`row(2).querySelector('[name="title"]').value = "q"`),
		chromedp.Click(`[data-k="2"] [data-action="rename"] button`, chromedp.ByQuery),
		wait(`document.querySelector("#rename-error-2").textContent.includes("between 3 and 80") &&
			document.querySelector("#rename-error-1").textContent.includes("between 3 and 80")`))
	run("rename and delete without replacing the server-rendered row",
		eval(`rename.value = "Renamed in place"`),
		chromedp.Click(renameButton, chromedp.ByQuery),
		wait(`row(1) === originalRow && row(1).querySelector("[data-title]").textContent === "Renamed in place" &&
			!document.querySelector("#rename-error-1").textContent &&
			document.querySelector("#rename-error-2").textContent.includes("between 3 and 80")`),
		chromedp.Click(`[data-k="4"] [data-action="delete"] button`, chromedp.ByQuery),
		wait(`!row(4) && row(1) === originalRow && window.marker === "same document"`))

	run("keep the same active combobox after board updates",
		wait(`document.querySelector(".assignee") === combo && combo.querySelector("input") === comboInput &&
			!comboInput.hasAttribute("list")`),
		typeKeys(assigneeInput, kb.ArrowDown),
		wait(`comboInput.getAttribute("aria-expanded") === "true"`),
		typeKeys(assigneeInput, kb.Escape),
		wait(`comboInput.getAttribute("aria-expanded") === "false"`))

	var violations []string
	var inlineNodes []string
	run("check browser security",
		chromedp.Evaluate(`window.violations`, &violations),
		chromedp.Evaluate(`window.inlineNodes`, &inlineNodes))
	if got := comboRequests.Load(); got != 1 {
		t.Errorf("combobox requests = %d, want exactly one", got)
	}
	if len(violations) > 0 || len(inlineNodes) > 0 {
		t.Fatalf("CSP violations: %v, inline script/style nodes: %v", violations, inlineNodes)
	}
}

func TestE2EChromeComboboxFallback(t *testing.T) {
	if testing.Short() {
		t.Skip("Chrome E2E is skipped in short mode")
	}
	handler := newHandler()
	path := chromePath()
	if path == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH to run the browser E2E")
	}

	var requests, posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isComboboxAsset(r.URL.Path) {
			requests.Add(1)
			http.Error(w, "combobox unavailable", http.StatusInternalServerError)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/tasks" {
			posts.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()

	ctx := chromeContext(t, path)
	var exceptionMu sync.Mutex
	var exceptions []string
	chromedp.ListenTarget(ctx, func(event any) {
		if event, ok := event.(*runtime.EventExceptionThrown); ok {
			exceptionMu.Lock()
			exceptions = append(exceptions, event.ExceptionDetails.Error())
			exceptionMu.Unlock()
		}
	})
	defer func() {
		exceptionMu.Lock()
		defer exceptionMu.Unlock()
		if len(exceptions) > 0 {
			t.Errorf("uncaught browser exceptions: %v", exceptions)
		}
	}()
	poll := func(expression string) chromedp.Action {
		return chromedp.Poll(expression, nil, chromedp.WithPollingTimeout(5*time.Second))
	}
	if err := chromedp.Run(ctx,
		runtime.Enable(),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				window.islandErrors = [];
				window.focusEvents = [];
				addEventListener("focusin", e => focusEvents.push(e.target.id));
				window.violations = [];
				addEventListener("weftwood:island-error", e => islandErrors.push(e.target.dataset.island));
				addEventListener("securitypolicyviolation", e => violations.push(e.blockedURI));
			`).Do(ctx)
			return err
		}),
		chromedp.Navigate(server.URL),
		chromedp.ActionFunc(func(ctx context.Context) error { return page.BringToFront().Do(ctx) }),
		poll(`!document.querySelector('[data-island="Sort"] button').hidden`),
		chromedp.Evaluate(`window.nativeInput = document.querySelector(".assignee input"); nativeInput.focus()`, nil),
		poll(`islandErrors.join() === "Assignee"`),
		typeKeys(".assignee input", "Maya"),
		poll(`nativeInput === document.querySelector(".assignee input") &&
			document.activeElement === nativeInput && nativeInput.value === "Maya" &&
			nativeInput.list.id === "assignee-suggestions" &&
			[...nativeInput.list.options].some(option => option.value === nativeInput.value)`),
		typeKeys("#title", "Created with fallback"),
		chromedp.Click("#create-task button", chromedp.ByQuery),
		poll(`[...document.querySelectorAll("#tasks li")].some(row =>
			row.querySelector("[data-title]").textContent === "Created with fallback" &&
			row.querySelector("[data-assignee]").textContent === "Maya") && violations.length === 0`),
	); err != nil {
		var state string
		chromedp.Run(ctx, chromedp.Evaluate(`JSON.stringify({
			errors: window.islandErrors, violations: window.violations,
			focusEvents: window.focusEvents, hasFocus: document.hasFocus(),
			value: window.nativeInput?.value, focused: document.activeElement?.id,
			title: document.querySelector("#title")?.value,
			row: document.querySelector("#tasks > li")?.textContent,
			message: document.querySelector("#assignee-error")?.textContent,
		})`, &state))
		t.Fatalf("%v\n%s\ncombobox requests = %d, POSTs = %d", err, state, requests.Load(), posts.Load())
	}
	if requests.Load() < 2 || posts.Load() != 1 {
		t.Fatalf("combobox requests = %d (expected a retry), create POSTs = %d (expected one)", requests.Load(), posts.Load())
	}
}

func TestE2EAssetCache(t *testing.T) {
	server := httptest.NewServer(newHandler())
	defer server.Close()
	get := func(path string, status int, contentType, cache string) string {
		t.Helper()
		res, err := server.Client().Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status || res.Header.Get("Cache-Control") != cache ||
			!strings.HasPrefix(res.Header.Get("Content-Type"), contentType) {
			t.Fatalf("GET %s: status %d, content type %q, cache %q", path, res.StatusCode,
				res.Header.Get("Content-Type"), res.Header.Get("Cache-Control"))
		}
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	html := get("/", 200, "text/html", "no-store")
	entries := regexp.MustCompile(`(?:src|data-module)="(/assets/[\w-]+\.js)"`).FindAllStringSubmatch(html, -1)
	if len(entries) != 3 {
		t.Fatalf("expected two eager entries and one module marker: %v", entries)
	}
	chunks := regexp.MustCompile(`"/assets/(chunks/[\w-]+\.js)"`)
	const immutable = "public, max-age=31536000, immutable"
	seen := make(map[string]bool)
	for _, match := range entries {
		js := get(match[1], 200, "text/javascript", immutable)
		for _, dependency := range chunks.FindAllStringSubmatch(js, -1) {
			seen[dependency[1]] = true
		}
	}
	if len(seen) != 1 {
		t.Fatalf("expected one shared chunk: %v", seen)
	}
	for file := range seen {
		get("/assets/"+file, 200, "text/javascript", immutable)
	}
	get("/assets/missing-ABCDEFGH.js", 404, "text/plain", "no-store")

	preloadRE := regexp.MustCompile(`<link rel="modulepreload" href="(/assets/[^"]+)"`)
	preloads := preloadRE.FindAllStringSubmatch(html, -1)
	if len(preloads) != 1 || !seen[strings.TrimPrefix(preloads[0][1], "/assets/")] {
		t.Fatalf("expected only the shared chunk preload: %v", preloads)
	}
	stylesheet := regexp.MustCompile(`<link rel="stylesheet" href="(/assets/[^"]+)"`).FindStringSubmatch(html)
	if len(stylesheet) != 2 {
		t.Fatalf("missing hashed stylesheet: %v", stylesheet)
	}
	get(stylesheet[1], 200, "text/css", immutable)

	scripts := regexp.MustCompile(`<script type="module" src="(/assets/[^"]+)"`).FindAllStringSubmatch(html, -1)
	var eagerBytes int64
	for _, match := range append(scripts, preloads...) {
		req, err := http.NewRequest(http.MethodGet, server.URL+match[1], nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		n, readErr := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if readErr != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Encoding") != "gzip" || resp.ContentLength != n {
			t.Fatalf("gzip %s: status=%d, headers=%v, bytes=%d, error=%v", match[1], resp.StatusCode, resp.Header, n, readErr)
		}
		eagerBytes += n
	}
	t.Logf("workbench eager JavaScript: %d bytes transferred with gzip", eagerBytes)
	if eagerBytes > 6000 {
		t.Fatalf("eager JavaScript exceeds the 6000 B gzip budget: %d B", eagerBytes)
	}
}

// TestE2EChromeSelect opens the priority list, which has the kit's style.
func TestE2EChromeSelect(t *testing.T) {
	path := chromePath()
	if testing.Short() || path == "" {
		t.Skip("needs Chrome")
	}
	server := httptest.NewServer(newHandler())
	defer server.Close()
	ctx := chromeContext(t, path)
	var known bool
	var style, value string
	if err := chromedp.Run(ctx, chromedp.Navigate(server.URL),
		chromedp.Evaluate(`CSS.supports("appearance: base-select")`, &known)); err != nil {
		t.Fatal(err)
	}
	if !known {
		t.Skip("this Chrome has no customizable selects")
	}
	if err := chromedp.Run(ctx, chromedp.Click("#priority", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("#priority").matches(":open")`, nil, chromedp.WithPollingTimeout(5*time.Second)),
		chromedp.Evaluate(`(o => getComputedStyle(document.querySelector("#priority"), "::picker(select)").borderRadius + " " + o.offsetHeight + " " + getComputedStyle(o).outlineStyle)(document.querySelector("#priority option"))`, &style),
		chromedp.KeyEvent(kb.ArrowDown),
		// KeyEvent(kb.Enter) would also type into the closed select, which opens it again.
		input.DispatchKeyEvent(input.KeyDown).WithKey("Enter").WithCode("Enter").WithWindowsVirtualKeyCode(13).WithText("\r"),
		input.DispatchKeyEvent(input.KeyUp).WithKey("Enter").WithCode("Enter").WithWindowsVirtualKeyCode(13),
		chromedp.Poll(`!document.querySelector("#priority").matches(":open")`, nil, chromedp.WithPollingTimeout(5*time.Second)),
		chromedp.Evaluate(`document.querySelector("#priority").value`, &value)); err != nil {
		t.Fatal(err)
	}
	if style != "8px 32 none" || value != "medium" {
		t.Errorf("the open list is %q, and the arrow key chose %q", style, value)
	}
}
