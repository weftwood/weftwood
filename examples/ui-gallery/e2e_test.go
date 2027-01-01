package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/animation"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

func TestE2EThemeResponse(t *testing.T) {
	handler := newHandler()
	for _, theme := range []string{"light", "dark", "system", "invalid"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(&http.Cookie{Name: "weft-theme", Value: theme})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		resp := rec.Result()
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := theme
		if want == "invalid" {
			want = "system"
		}
		if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), `<html lang="en" data-theme="`+want+`">`) {
			t.Fatalf("theme=%s: got %d, error %v", theme, resp.StatusCode, err)
		}
		if resp.Header.Get("Content-Security-Policy") != contentSecurityPolicy ||
			resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
			resp.Header.Get("Referrer-Policy") != "strict-origin-when-cross-origin" ||
			resp.Header.Get("Cross-Origin-Opener-Policy") != "same-origin" ||
			resp.Header.Get("X-Frame-Options") != "DENY" ||
			resp.Header.Get("Cache-Control") != "private, no-cache" ||
			resp.Header.Get("ETag") == "" ||
			strings.Contains(string(body), `<style`) || strings.Contains(string(body), ` style="`) ||
			strings.Count(string(body), `<script`) != strings.Count(string(body), `<script type="module" src="/assets/`) {
			t.Fatal("personalized HTML lacks its security headers or cache policy, or uses inline assets")
		}
	}
	req := httptest.NewRequest("POST", "/theme", strings.NewReader("theme=dark"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("cross-site theme POST = %d, cookie %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
}

func chromeContext(t *testing.T) context.Context {
	t.Helper()
	if testing.Short() {
		t.Skip("Chrome E2E is skipped in short mode")
	}
	var chrome string
	for _, candidate := range []string{
		os.Getenv("CHROME_PATH"), "google-chrome", "google-chrome-stable", "chromium",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	} {
		if path, err := exec.LookPath(candidate); err == nil {
			chrome = path
			break
		}
	}
	if chrome == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH to run the browser E2E")
	}
	t.Logf("browser: %s", chrome)
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(chrome), chromedp.WindowSize(1200, 1000))
	allocator, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	t.Cleanup(cancelAlloc)
	browser, cancelBrowser := chromedp.NewContext(allocator)
	t.Cleanup(cancelBrowser)
	ctx, cancel := context.WithTimeout(browser, 40*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestE2EChromeGallery(t *testing.T) {
	server := httptest.NewServer(newHandler())
	defer server.Close()
	ctx := chromeContext(t)
	run := func(label string, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
	}
	wait := func(expression string) chromedp.Action {
		return chromedp.Poll(expression, nil, chromedp.WithPollingTimeout(5*time.Second))
	}
	click := func(selector string) chromedp.Action { return chromedp.Click(selector, chromedp.ByQuery) }
	post := func(selector string) chromedp.Action {
		return chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := chromedp.RunResponse(ctx, click(selector))
			return err
		})
	}
	media := func(scheme string) chromedp.Action {
		return emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}})
	}
	theme := func(value string) chromedp.Action {
		return post(`form[aria-label="Color theme"] button[value="` + value + `"]`)
	}
	current := func(preference, scheme string) chromedp.Action {
		return wait(`document.documentElement.dataset.theme === "` + preference + `" &&
			getComputedStyle(document.documentElement).colorScheme === "` + scheme + `" &&
			document.querySelector('button[name="theme"][value="` + preference + `"]').getAttribute("aria-pressed") === "true"`)
	}

	var invalidResponses atomic.Int32
	chromedp.ListenTarget(ctx, func(event any) {
		if e, ok := event.(*network.EventResponseReceived); ok && e.Type == network.ResourceTypeDocument && e.Response.Status == 422 {
			invalidResponses.Add(1)
		}
	})
	run("follow the light system preference with page scripts disabled", network.Enable(),
		emulation.SetScriptExecutionDisabled(true), media("light"),
		chromedp.Navigate(server.URL), current("system", "light"))
	run("choose dark with a native POST while the OS prefers light",
		theme("dark"), current("dark", "dark"),
		wait(`document.getElementById("light-assignee:input").hasAttribute("list") &&
			getComputedStyle(document.querySelector(".gallery-preview[data-theme=light]")).colorScheme === "light" &&
			getComputedStyle(document.querySelector(".gallery-preview[data-theme=dark]")).colorScheme === "dark"`))
	run("persist the cookie across reloads with page scripts disabled",
		chromedp.Navigate(server.URL), current("dark", "dark"))
	run("prefer explicit light over a dark OS, then restore system",
		media("dark"), theme("light"), current("light", "light"),
		theme("system"), current("system", "dark"),
		theme("dark"), current("dark", "dark"))

	const trigger = `button[commandfor="dark-dialog"][command="show-modal"]`
	const closeButton = `#dark-dialog button[command="close"]`
	opened := wait(`document.querySelector("#dark-dialog").matches(":modal") &&
		document.activeElement.matches('#dark-dialog button[command="close"]')`)
	closed := wait(`!document.querySelector("#dark-dialog").open &&
		document.activeElement.matches('button[commandfor="dark-dialog"][command="show-modal"]')`)
	run("open and close a native dialog with scripts disabled and restore opener focus",
		click(trigger), opened, click(closeButton), closed,
		click(trigger), opened, chromedp.KeyEvent(kb.Escape), closed,
		click(trigger), opened, chromedp.MouseClickXY(4, 4), closed)

	// Browsers without command buttons ignore these attributes and open the
	// same dialog as a popover.
	const oldTrigger = `button[popovertarget="dark-dialog"][popovertargetaction="show"]`
	const oldClose = `#dark-dialog button[popovertargetaction="hide"]`
	oldOpened := wait(`document.querySelector("#dark-dialog").matches(":popover-open:not(:modal)") &&
		document.querySelector("#dark-dialog").getBoundingClientRect().width > 200 &&
		document.activeElement.matches('` + oldClose + `')`)
	oldClosed := wait(`!document.querySelector("#dark-dialog").checkVisibility() &&
		document.activeElement.matches('` + oldTrigger + `')`)
	run("open and close the dialog in a browser without command buttons",
		chromedp.Evaluate(`document.querySelectorAll("[commandfor]").forEach(b => { b.removeAttribute("command"); b.removeAttribute("commandfor"); })`, nil),
		click(oldTrigger), oldOpened, click(oldClose), oldClosed,
		click(oldTrigger), oldOpened, chromedp.KeyEvent(kb.Escape), oldClosed)

	tab := func(n string) string { return `.gallery-preview[data-theme="dark"] .ui-tab:nth-child(` + n + `)` }
	run("show one tab at a time, with the panel below all titles, with scripts disabled",
		click(tab("2")+` > summary`),
		wait(`(() => {
			const tabs = [...document.querySelectorAll('.gallery-preview[data-theme="dark"] .ui-tab')];
			const boxes = tabs.map(tab => tab.querySelector("summary").getBoundingClientRect());
			const panels = tabs.map(tab => tab.querySelector(".ui-tab-panel"));
			return tabs.map(tab => tab.open).join() === "false,true,false" &&
				panels.map(panel => panel.checkVisibility({ contentVisibilityAuto: true })).join() === "false,true,false" &&
				boxes.every(box => box.top === boxes[0].top) && panels[1].getBoundingClientRect().top >= boxes[2].bottom &&
				Math.abs(panels[1].getBoundingClientRect().left - boxes[0].left) < 1;
		})()`),
		chromedp.Focus(tab("3")+` > summary`, chromedp.ByQuery), chromedp.KeyEvent(kb.Enter),
		wait(`document.querySelector('`+tab("3")+`').open && !document.querySelector('`+tab("2")+`').open`))

	const help = `button[popovertarget="language-help"]`
	shown := wait(`(() => {
		const tip = document.getElementById("language-help"), box = tip.getBoundingClientRect();
		const button = document.querySelector('` + help + `').getBoundingClientRect();
		return tip.matches(":popover-open") && box.left >= 0 && (box.bottom <= button.top || box.top >= button.bottom) &&
			Math.min(Math.abs(button.top - box.bottom), Math.abs(box.top - button.bottom)) < 12;
	})()`)
	hidden := wait(`!document.getElementById("language-help").matches(":popover-open")`)
	run("explain with a tooltip next to its button, with scripts disabled",
		click(help), shown, chromedp.KeyEvent(kb.Escape), hidden,
		click(help), shown, click("h1"), hidden)

	const language = `.gallery-form select[name="language"]`
	const displayName = `.gallery-form input[name="display-name"]`
	const notes = `.gallery-form textarea[name="notes"]`
	const submit = `.gallery-form button[type="submit"]`
	text := func(selector, keys string) chromedp.Action {
		return chromedp.Tasks{chromedp.Focus(selector, chromedp.ByQuery), chromedp.KeyEvent(keys)}
	}
	run("submit checkbox and switch with a display name the server rejects",
		wait(`document.querySelector('`+displayName+`').required &&
			document.querySelector('`+displayName+`').minLength === 3 &&
			document.querySelector('`+displayName+`').maxLength === 40 &&
			document.querySelector('`+notes+`').maxLength === 160`),
		text(displayName, "reserved"), text(notes, "Keep this note"),
		chromedp.Focus(language, chromedp.ByQuery), chromedp.KeyEvent("日"),
		click("#digest"), click("#updates"), post(submit),
		wait(`(() => {
			const name = document.querySelector('`+displayName+`');
			const error = document.getElementById(name.getAttribute("aria-describedby"));
			return name.value === "reserved" && name.getAttribute("aria-invalid") === "true" &&
				error?.textContent === "That display name is reserved." &&
				document.querySelector('`+notes+`').value === "Keep this note" &&
				document.querySelector('`+language+`').value === "ja" &&
				document.querySelector("#digest").checked && document.querySelector("#updates").checked;
		})()`))
	if got := invalidResponses.Load(); got != 1 {
		t.Fatalf("422 document responses = %d, want 1", got)
	}
	run("submit checked controls, then verify unchecked controls are omitted",
		chromedp.Focus(displayName, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('`+displayName+`').select()`, nil),
		chromedp.KeyEvent("Ada"), post(submit),
		wait(`document.querySelector("#preferences-saved")?.textContent === "Weekly digest: on. Product updates: on."`),
		wait(`document.querySelector('`+language+`').value === "" && document.querySelector('`+language+`').matches(":invalid")`),
		chromedp.Focus(language, chromedp.ByQuery), chromedp.KeyEvent("E"),
		text(displayName, "Ada"), click("#digest"), click("#updates"), post(submit),
		wait(`document.querySelector("#preferences-saved")?.textContent === "Weekly digest: off. Product updates: off."`))

	run("observe the server-selected dark scheme at the first frame and first paint",
		emulation.SetScriptExecutionDisabled(false), media("light"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				window.themeMutations = [];
				window.violations = [];
				addEventListener("securitypolicyviolation", e => violations.push(e.blockedURI));
				new MutationObserver(records => themeMutations.push(...records.map(r => r.oldValue)))
					.observe(document, { subtree: true, attributes: true, attributeFilter: ["data-theme"], attributeOldValue: true });
				requestAnimationFrame(() => {
					window.firstTheme = [document.documentElement.dataset.theme, getComputedStyle(document.documentElement).colorScheme,
						getComputedStyle(document.body).backgroundColor];
				});
			`).Do(ctx)
			return err
		}),
		chromedp.Navigate(server.URL),
		wait(`performance.getEntriesByName("first-paint").length === 1 &&
			window.firstTheme?.[0] === "dark" && firstTheme[1] === "dark" && firstTheme[2].startsWith("oklch(0.16") &&
			themeMutations.length === 0 && violations.length === 0`))

	const combo = `[id="light-assignee:input"]`
	run("keep preedit text out of the suggestion list and announce the committed match",
		wait(`!document.querySelector('`+combo+`').hasAttribute("list")`),
		chromedp.Focus(combo, chromedp.ByQuery),
		input.ImeSetComposition("み", 1, 1),
		wait(`document.activeElement.value === "み" && document.activeElement.getAttribute("aria-expanded") === "false"`),
		input.InsertText("美"),
		wait(`document.activeElement.value === "美" && document.activeElement.getAttribute("aria-expanded") === "true" &&
			document.activeElement.closest("[data-ui-combobox]").querySelector("[data-ui-combobox-status]").textContent === "1 suggestion available."`),
		chromedp.KeyEvent(kb.ArrowDown),
		wait(`document.getElementById(document.activeElement.getAttribute("aria-activedescendant")).textContent === "美咲"`),
		chromedp.Click(`[id="light-assignee:content"] [data-value="美咲"]`, chromedp.ByQuery),
		wait(`document.activeElement.value === "美咲" &&
			document.activeElement.getAttribute("aria-expanded") === "false" &&
			document.activeElement.closest("[data-ui-combobox]").querySelector("[data-ui-combobox-status]").textContent === "美咲 selected." &&
			violations.length === 0`))
}

func TestE2EChromeOverlays(t *testing.T) {
	server := httptest.NewServer(newHandler())
	defer server.Close()
	ctx := chromeContext(t)
	run := func(label string, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
	}
	wait := func(expression string) chromedp.Action {
		return chromedp.ActionFunc(func(ctx context.Context) error {
			deadline := time.Now().Add(10 * time.Second)
			for {
				var ok bool
				if err := chromedp.Evaluate(expression, &ok).Do(ctx); err != nil {
					return err
				}
				if ok {
					return nil
				}
				if time.Now().After(deadline) {
					return context.DeadlineExceeded
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(50 * time.Millisecond):
				}
			}
		})
	}
	click := func(selector string) chromedp.Action { return chromedp.Click(selector, chromedp.ByQuery) }
	post := func(selector string) chromedp.Action {
		return chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := chromedp.RunResponse(ctx, click(selector))
			return err
		})
	}

	var postRequests atomic.Int32
	chromedp.ListenTarget(ctx, func(event any) {
		if e, ok := event.(*network.EventRequestWillBeSent); ok && e.Request.Method == "POST" {
			postRequests.Add(1)
		}
	})

	// Animations run four times faster, so a toast fades after 1.5 seconds.
	run("load gallery with scripts disabled at 1200x600",
		network.Enable(), animation.Enable(), animation.SetPlaybackRate(4),
		emulation.SetScriptExecutionDisabled(true),
		emulation.SetDeviceMetricsOverride(1200, 600, 1, false),
		chromedp.Navigate(server.URL),
		wait(`document.getElementById("overlay-menu") !== null`))

	// 1. Menu: keyboard open, Tab into item, Escape restores focus to trigger; mouse open & anchor below trigger.
	const menuBtn = `button[popovertarget="overlay-menu"]`
	menuOpen := wait(`(() => {
		const m = document.getElementById("overlay-menu");
		const mb = m.getBoundingClientRect();
		const bb = document.querySelector('` + menuBtn + `').getBoundingClientRect();
		return m.matches(":popover-open") && m.getAttribute("role") !== "menu" &&
			mb.top >= bb.bottom - 1 && Math.abs(mb.top - bb.bottom) < 16 &&
			Math.abs(mb.left - bb.left) < 4;
	})()`)
	menuClosed := wait(`!document.getElementById("overlay-menu").matches(":popover-open") &&
		document.activeElement.matches('` + menuBtn + `')`)

	run("open menu by keyboard, tab into item, and close with Escape returning focus to button",
		chromedp.Focus(menuBtn, chromedp.ByQuery),
		chromedp.KeyEvent(kb.Enter),
		menuOpen,
		chromedp.KeyEvent(kb.Tab),
		wait(`document.getElementById("overlay-menu").contains(document.activeElement)`),
		chromedp.KeyEvent(kb.Escape),
		menuClosed)

	run("open menu by mouse and close with Escape returning focus to button",
		click(menuBtn),
		menuOpen,
		chromedp.KeyEvent(kb.Escape),
		menuClosed)

	// 2. Sheet: modal open, locks page scroll, Escape & Close & backdrop return focus, start & bottom sides.
	const sheetBtn = `button[commandfor="overlay-sheet"][command="show-modal"]`
	const sheetClose = `#overlay-sheet button[command="close"]`
	sheetOpen := wait(`(() => {
		const s = document.getElementById("overlay-sheet");
		const b = s.getBoundingClientRect();
		return s.matches(":modal") &&
			document.activeElement.matches('` + sheetClose + `') &&
			getComputedStyle(document.documentElement).overflow === "hidden" &&
			Math.abs(b.right - window.innerWidth) < 2 &&
			Math.abs(b.height - window.innerHeight) < 2;
	})()`)
	sheetClosed := wait(`!document.getElementById("overlay-sheet").open &&
		!document.getElementById("overlay-sheet").checkVisibility() &&
		getComputedStyle(document.documentElement).overflow !== "hidden" &&
		document.activeElement.matches('` + sheetBtn + `')`)

	run("open sheet as modal, lock page scroll, and close via Close button, Escape and backdrop",
		click(sheetBtn), sheetOpen, click(sheetClose), sheetClosed,
		click(sheetBtn), sheetOpen, chromedp.KeyEvent(kb.Escape), sheetClosed,
		click(sheetBtn), sheetOpen, chromedp.MouseClickXY(10, 10), sheetClosed)

	run("open start and bottom sheets on their respective edges",
		click(`button[commandfor="overlay-sheet-start"][command="show-modal"]`),
		wait(`(() => {
			const s = document.getElementById("overlay-sheet-start");
			const b = s.getBoundingClientRect();
			return s.matches(":modal") && Math.abs(b.left) < 2 && Math.abs(b.height - window.innerHeight) < 2;
		})()`),
		chromedp.KeyEvent(kb.Escape),
		wait(`!document.getElementById("overlay-sheet-start").open &&
			document.activeElement.matches('button[commandfor="overlay-sheet-start"][command="show-modal"]')`),
		click(`button[commandfor="overlay-sheet-bottom"][command="show-modal"]`),
		wait(`(() => {
			const s = document.getElementById("overlay-sheet-bottom");
			const b = s.getBoundingClientRect();
			return s.matches(":modal") && Math.abs(b.bottom - window.innerHeight) < 2 && Math.abs(b.width - window.innerWidth) < 2;
		})()`),
		chromedp.KeyEvent(kb.Escape),
		wait(`!document.getElementById("overlay-sheet-bottom").open &&
			document.activeElement.matches('button[commandfor="overlay-sheet-bottom"][command="show-modal"]')`))

	// 3. Menu submit item really posts and flashes a Toast; Toast does not steal focus and closes without JS.
	beforePosts := postRequests.Load()
	run("submit Duplicate from menu, verify POST and flashed success toast without stealing focus",
		click(menuBtn),
		menuOpen,
		post(`#overlay-menu button[type="submit"]:not([data-variant="destructive"])`),
		wait(`(() => {
			const toast = document.querySelector("dialog.ui-toast[open]");
			const body = toast?.querySelector(".ui-toast-body");
			return toast && toast.dataset.kind === "success" &&
				body?.getAttribute("role") === "status" &&
				body?.textContent === "Entry duplicated." &&
				document.activeElement === document.body;
		})()`))
	if postRequests.Load() <= beforePosts {
		t.Fatalf("expected menu submit item to send a POST request")
	}

	run("close toast with its button with scripts disabled",
		click(`dialog.ui-toast .ui-toast-close`),
		wait(`!document.querySelector("dialog.ui-toast").open &&
			!document.querySelector("dialog.ui-toast").checkVisibility()`))

	// 4. Success toast pauses on focus, then fades out and does not block clicks or accept focus.
	var clickPoint [2]float64
	run("flash success toast, pause on focus, and position input behind it",
		click(menuBtn),
		menuOpen,
		post(`#overlay-menu button[type="submit"]:not([data-variant="destructive"])`),
		wait(`document.querySelector("dialog.ui-toast[open]") !== null`),
		// Focus pauses the fade animation.
		chromedp.Focus(`dialog.ui-toast .ui-toast-close`, chromedp.ByQuery),
		wait(`getComputedStyle(document.querySelector("dialog.ui-toast")).animationPlayState.includes("paused")`),
		// Move focus away so the countdown resumes, and scroll #dark-name right behind the toast.
		chromedp.Evaluate(`(() => {
			document.activeElement.blur();
			const toast = document.querySelector("dialog.ui-toast");
			const input = document.getElementById("dark-name");
			const tr = toast.getBoundingClientRect();
			const ir = input.getBoundingClientRect();
			window.scrollBy(0, (ir.top + ir.height / 2) - (tr.top + tr.height / 2));
			const tr2 = toast.getBoundingClientRect();
			const ir2 = input.getBoundingClientRect();
			const x = Math.max(tr2.left, ir2.left) + (Math.min(tr2.right, ir2.right) - Math.max(tr2.left, ir2.left)) / 2;
			const y = tr2.top + tr2.height / 2;
			return [x, y];
		})()`, &clickPoint))
	pt := formatPoint(clickPoint)
	run("verify toast covers input before fade, then faded toast is unfocusable and lets clicks through",
		// Before fading, the toast covers the point over #dark-name.
		wait(`document.elementFromPoint(`+pt+`)?.closest(".ui-toast") !== null`),
		// Wait for the fade to finish.
		wait(`getComputedStyle(document.querySelector("dialog.ui-toast")).visibility === "hidden"`),
		// Faded toast is not focusable and clicks pass through to #dark-name underneath.
		wait(`(() => {
			const btn = document.querySelector("dialog.ui-toast .ui-toast-close");
			btn.focus();
			return document.activeElement !== btn &&
				document.elementFromPoint(`+pt+`)?.id === "dark-name";
		})()`),
		chromedp.MouseClickXY(clickPoint[0], clickPoint[1]),
		wait(`document.activeElement?.id === "dark-name"`))

	// 5. Error toast has role="alert" and does NOT disappear by itself after > 6.5s.
	run("flash error toast and verify it stays visible past the auto-fade duration",
		chromedp.Evaluate(`window.scrollTo(0, 0)`, nil),
		click(menuBtn),
		menuOpen,
		post(`#overlay-menu button[data-variant="destructive"]`),
		wait(`(() => {
			const toast = document.querySelector("dialog.ui-toast[open]");
			const body = toast?.querySelector(".ui-toast-body");
			return toast && toast.dataset.kind === "error" &&
				body?.getAttribute("role") === "alert" &&
				body?.textContent === "Could not delete a protected item." &&
				document.activeElement === document.body;
		})()`),
		chromedp.Sleep(2*time.Second),
		wait(`(() => {
			const toast = document.querySelector("dialog.ui-toast[open]");
			const st = getComputedStyle(toast);
			return toast.open && toast.checkVisibility() && st.visibility === "visible" && st.opacity === "1";
		})()`),
		click(`dialog.ui-toast .ui-toast-close`),
		wait(`!document.querySelector("dialog.ui-toast").open`))

	// 6. Reduced motion: success toast disappears without movement.
	run("reduced motion hides success toast after delay without movement",
		emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "reduce"}}),
		click(menuBtn),
		menuOpen,
		post(`#overlay-menu button[type="submit"]:not([data-variant="destructive"])`),
		wait(`(() => {
			const toast = document.querySelector("dialog.ui-toast[open]");
			const st = toast && getComputedStyle(toast);
			return toast && st.animationName === "ui-toast-hide" && st.transform === "none" && st.translate === "none";
		})()`))
}

func formatPoint(p [2]float64) string {
	return strconv.FormatFloat(p[0], 'f', 1, 64) + "," + strconv.FormatFloat(p[1], 'f', 1, 64)
}

func TestE2EChromeData(t *testing.T) {
	server := httptest.NewServer(newHandler())
	defer server.Close()
	ctx := chromeContext(t)
	run := func(label string, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
	}
	wait := func(expression string) chromedp.Action {
		return chromedp.Poll(expression, nil, chromedp.WithPollingTimeout(5*time.Second))
	}
	click := func(selector string) chromedp.Action { return chromedp.Click(selector, chromedp.ByQuery) }
	shiftKey := func(key string) chromedp.Action {
		return chromedp.Tasks{
			input.DispatchKeyEvent(input.KeyDown).WithKey(key).WithCode(key).WithModifiers(input.ModifierShift),
			input.DispatchKeyEvent(input.KeyUp).WithKey(key).WithCode(key).WithModifiers(input.ModifierShift),
		}
	}
	navClick := func(selector string) chromedp.Action {
		return chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := chromedp.RunResponse(ctx, click(selector))
			return err
		})
	}

	// 1. Table sorting & paging + plain DatePicker input with JavaScript disabled.
	run("sort and page the table with scripts disabled while keeping filters",
		emulation.SetScriptExecutionDisabled(true),
		chromedp.Navigate(server.URL+"/?status=Paid"),
		wait(`document.querySelector('.ui-table-wrap[role="region"][aria-label="Invoices"][tabindex="0"]') !== null &&
			!document.querySelector('.ui-date-trigger').checkVisibility()`),
		navClick(`th a.ui-sort[href*="sort=amount"]`),
		wait(`(() => {
			const u = new URL(location.href);
			return u.searchParams.get("status") === "Paid" &&
				u.searchParams.get("sort") === "amount" &&
				!u.searchParams.has("dir") &&
				!u.searchParams.has("page") &&
				document.querySelector('th[aria-sort="ascending"] a[href*="sort=amount"]') !== null;
		})()`),
		navClick(`th[aria-sort="ascending"] a.ui-sort`),
		wait(`(() => {
			const u = new URL(location.href);
			return u.searchParams.get("status") === "Paid" &&
				u.searchParams.get("sort") === "amount" &&
				u.searchParams.get("dir") === "desc" &&
				document.querySelector('th[aria-sort="descending"] a[href*="sort=amount"]') !== null;
		})()`),
		navClick(`nav.ui-pagination a.ui-page[rel="next"]`),
		wait(`(() => {
			const u = new URL(location.href);
			return u.searchParams.get("status") === "Paid" &&
				u.searchParams.get("sort") === "amount" &&
				u.searchParams.get("dir") === "desc" &&
				u.searchParams.get("page") === "2" &&
				document.querySelector('nav.ui-pagination a[aria-current="page"]')?.textContent === "2";
		})()`),
		navClick(`th a.ui-sort[href*="sort=customer"]`),
		wait(`(() => {
			const u = new URL(location.href);
			return u.searchParams.get("status") === "Paid" &&
				u.searchParams.get("sort") === "customer" &&
				!u.searchParams.has("dir") &&
				!u.searchParams.has("page");
		})()`))

	run("submit the plain date input with JavaScript disabled",
		chromedp.Evaluate(`(() => {
			const el = document.querySelector('input[name="due"]');
			el.value = "2026-06-15";
		})()`, nil),
		navClick(`section[aria-labelledby="schedule-heading"] button[type="submit"]`),
		wait(`document.querySelector("#due-saved")?.textContent === "Scheduled for 2026-06-15." &&
			document.querySelector('input[name="due"]').value === "2026-06-15"`))

	run("sorting and pages stay at the table with enhanced navigation",
		emulation.SetScriptExecutionDisabled(false),
		chromedp.Navigate(server.URL),
		wait(`document.readyState === "complete"`),
		chromedp.Evaluate(`window.kept = 1; scrollBy(0, document.querySelector(".ui-table").getBoundingClientRect().top - 20); window.y = scrollY`, nil),
		click(`th a.ui-sort[href*="sort=amount"]`),
		wait(`document.querySelector('[aria-sort="ascending"]').textContent === "Amount"`),
		wait(`window.kept && location.search === "?sort=amount" && scrollY > 0 && scrollY === window.y && document.activeElement.textContent === "Amount"`),
		click(`.ui-pagination a[rel="next"]`),
		wait(`document.querySelector('[aria-current="page"]').textContent === "2"`),
		wait(`window.kept && location.search === "?page=2&sort=amount" && scrollY === window.y && document.activeElement.textContent === "Next" &&
			document.querySelectorAll("[data-ui-combobox-input]").length === 2 && !document.querySelector("[data-ui-combobox-input][list]")`))

	// 2. DatePicker enhanced calendar in real Chrome (keyboard, mouse, Escape focus, min/max, CSP).
	const trigger = `.ui-date-trigger`
	const popover = `.ui-date-popover`
	run("open lazy date picker on the very first click and navigate by keyboard",
		emulation.SetScriptExecutionDisabled(false),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				window.violations = [];
				addEventListener("securitypolicyviolation", e => violations.push(e.blockedURI));
			`).Do(ctx)
			return err
		}),
		chromedp.Navigate(server.URL+"/?due=2026-01-31"),
		wait(`document.querySelector('`+trigger+`').checkVisibility()`),
		click(trigger),
		wait(`(() => {
			const p = document.querySelector('`+popover+`');
			const inp = document.querySelector('input[name="due"]').getBoundingClientRect();
			const box = p.getBoundingClientRect();
			return p.matches(":popover-open") &&
				document.activeElement?.dataset?.date === "2026-01-31" &&
				Math.min(Math.abs(box.top - inp.bottom), Math.abs(inp.top - box.bottom)) < 24;
		})()`),
		// PageDown from 31 Jan 2026 -> 28 Feb 2026.
		chromedp.KeyEvent(kb.PageDown),
		wait(`document.activeElement?.dataset?.date === "2026-02-28"`),
		// ArrowRight -> 2026-03-01, Home -> Monday 2026-02-23, End -> Sunday 2026-03-01.
		chromedp.KeyEvent(kb.ArrowRight),
		wait(`document.activeElement?.dataset?.date === "2026-03-01"`),
		chromedp.KeyEvent(kb.Home),
		wait(`document.activeElement?.dataset?.date === "2026-02-23"`),
		chromedp.KeyEvent(kb.End),
		wait(`document.activeElement?.dataset?.date === "2026-03-01"`),
		// Escape closes popover and returns focus to trigger without changing input.
		chromedp.KeyEvent(kb.Escape),
		wait(`!document.querySelector('`+popover+`').matches(":popover-open") &&
			document.activeElement === document.querySelector('`+trigger+`') &&
			document.querySelector('input[name="due"]').value === "2026-01-31"`))

	run("reopen date picker and listen for input/change events",
		chromedp.Evaluate(`(() => {
			window.dateEvents = [];
			const el = document.querySelector('input[name="due"]');
			el.addEventListener("input", () => window.dateEvents.push("input"));
			el.addEventListener("change", () => window.dateEvents.push("change"));
		})()`, nil),
		click(trigger),
		wait(`document.activeElement?.dataset?.date === "2026-01-31"`))
	run("Shift+PageDown moves to out-of-range 2027-01-31 and Enter is ignored",
		shiftKey("PageDown"),
		wait(`document.activeElement?.dataset?.date === "2027-01-31" && document.activeElement.getAttribute("aria-disabled") === "true"`),
		chromedp.KeyEvent(kb.Enter),
		wait(`document.querySelector('`+popover+`').matches(":popover-open") && document.querySelector('input[name="due"]').value === "2026-01-31"`))
	run("Shift+PageUp returns to 2026-01-31",
		shiftKey("PageUp"),
		wait(`document.activeElement?.dataset?.date === "2026-01-31"`))
	run("PageDown moves to 2026-02-28",
		chromedp.KeyEvent(kb.PageDown),
		wait(`document.activeElement?.dataset?.date === "2026-02-28"`))
	run("Enter chooses 2026-02-28 and returns focus",
		chromedp.KeyEvent(kb.Enter),
		wait(`!document.querySelector('`+popover+`').matches(":popover-open") &&
			document.activeElement === document.querySelector('`+trigger+`') &&
			document.querySelector('input[name="due"]').value === "2026-02-28" &&
			window.dateEvents.join(",") === "input,change"`))
	run("the button also closes the calendar",
		click(trigger),
		wait(`document.querySelector('`+popover+`').matches(":popover-open")`),
		click(trigger),
		chromedp.Sleep(200*time.Millisecond),
		wait(`!document.querySelector('`+popover+`').matches(":popover-open")`))
	run("submit chosen date",
		click(`section[aria-labelledby="schedule-heading"] button[type="submit"]`),
		wait(`document.querySelector("#due-saved")?.textContent === "Scheduled for 2026-02-28."`))

	run("choose a date by mouse and ignore out-of-range clicks",
		chromedp.Navigate(server.URL+"/?due=2026-01-02"),
		click(trigger),
		wait(`document.querySelector('`+popover+`').matches(":popover-open")`),
		// 2025-12-31 is shown as an outside day in Jan 2026 and is before min 2026-01-01.
		click(`.ui-date-day[data-date="2025-12-31"]`),
		wait(`document.querySelector('`+popover+`').matches(":popover-open") && document.querySelector('input[name="due"]').value === "2026-01-02"`),
		click(`.ui-date-day[data-date="2026-01-15"]`),
		wait(`!document.querySelector('`+popover+`').matches(":popover-open") &&
			document.querySelector('input[name="due"]').value === "2026-01-15" &&
			document.activeElement === document.querySelector('`+trigger+`')`),
		click(`section[aria-labelledby="schedule-heading"] button[type="submit"]`),
		wait(`document.querySelector("#due-saved")?.textContent === "Scheduled for 2026-01-15." && window.violations.length === 0`))

	run("hide custom calendar button on coarse pointers (touch devices)",
		emulation.SetDeviceMetricsOverride(390, 844, 2, true),
		emulation.SetTouchEmulationEnabled(true),
		chromedp.Navigate(server.URL),
		wait(`!document.querySelector('`+trigger+`').checkVisibility()`))
}

// Radio buttons show what is chosen, wrong, unavailable and focused in both themes, and
// the browser draws them if people choose their own colors.
func TestE2EChromeRadio(t *testing.T) {
	server := httptest.NewServer(newHandler())
	defer server.Close()
	ctx := chromeContext(t)
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(1280, 1000), chromedp.Navigate(server.URL)); err != nil {
		t.Fatal(err)
	}
	type look struct{ Border, Back, Dot, Opacity string }
	backs := map[string]string{}
	for _, theme := range []string{"light", "dark"} {
		var got struct {
			Chosen, Other, Missing, Off look
			Primary, Wrong              string
			Labels                      []string
			Names, Described            int
			Invalid, IDs                int
		}
		err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
			const theme = "`+theme+`", section = document.querySelector(".gallery-preview[data-theme=" + theme + "]");
			const radio = (name, value) => section.querySelector('[name="' + theme + "-" + name + '"][value="' + value + '"]');
			const look = e => { const s = getComputedStyle(e), dot = getComputedStyle(e, "::before");
				return { Border: s.borderTopColor, Back: s.backgroundColor, Dot: dot.backgroundColor, Opacity: s.opacity + "/" + dot.opacity }; };
			const color = name => { const e = section.appendChild(document.createElement("i")); e.style.color = "var(--ui-" + name + ")";
				const c = getComputedStyle(e).color; e.remove(); return c; };
			const group = [...section.querySelectorAll('[name="' + theme + '-next-plan"]')];
			const error = document.getElementById(group[0].getAttribute("aria-describedby"));
			return { Chosen: look(radio("plan", "team")), Other: look(radio("plan", "solo")), Missing: look(radio("next-plan", "solo")),
				Off: look(radio("plan", "company")), Primary: color("primary"), Wrong: color("destructive"),
				Labels: group.map(e => e.labels[0].textContent.trim()), Names: new Set(group.map(e => e.closest("fieldset"))).size,
				Described: group.filter(e => e.getAttribute("aria-describedby") === error.id && error.textContent === "Choose a plan.").length,
				Invalid: group.filter(e => e.getAttribute("aria-invalid") === "true").length, IDs: group.filter(e => e.id).length };
		})()`, &got))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %+v", theme, got)
		if got.Chosen.Back != got.Primary || got.Chosen.Border != got.Primary || got.Chosen.Dot == got.Primary || got.Chosen.Opacity != "1/1" {
			t.Errorf("%s: chosen %+v, want %s", theme, got.Chosen, got.Primary)
		}
		if got.Other.Back == got.Primary || got.Other.Opacity != "1/0" || got.Other.Border == got.Wrong {
			t.Errorf("%s: not chosen %+v", theme, got.Other)
		}
		if got.Missing.Border != got.Wrong {
			t.Errorf("%s: wrong %+v, want the border %s", theme, got.Missing, got.Wrong)
		}
		if got.Off.Opacity == "1/0" {
			t.Errorf("%s: unavailable %+v looks like the others", theme, got.Off)
		}
		if fmt.Sprint(got.Labels) != "[Solo Team Company]" || got.Names != 1 || got.Described != 3 || got.Invalid != 3 || got.IDs != 0 {
			t.Errorf("%s: group %+v", theme, got)
		}
		backs[theme] = got.Other.Back
	}
	if backs["light"] == backs["dark"] {
		t.Errorf("both themes have the background %s", backs["light"])
	}

	var state []string
	where := `[document.activeElement.name + "=" + document.activeElement.value + " " + document.activeElement.checked,
		getComputedStyle(document.activeElement).outlineStyle, parseFloat(getComputedStyle(document.activeElement).outlineWidth) > 0 ? "wide" : "none"]`
	err := chromedp.Run(ctx, chromedp.Focus(`[name="light-plan"][value="team"]`, chromedp.ByQuery),
		chromedp.KeyEvent(kb.ArrowUp), chromedp.Evaluate(where, &state))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(state) != "[light-plan=solo true solid wide]" {
		t.Errorf("after the arrow key: %q", state)
	}
	err = chromedp.Run(ctx, chromedp.KeyEvent(kb.ArrowUp), chromedp.Evaluate(where, &state))
	if err != nil {
		t.Fatal(err)
	}
	if state[0] != "light-plan=team true" {
		t.Errorf("the arrow key went to one that is unavailable: %q", state)
	}

	var forced string
	err = chromedp.Run(ctx, emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "forced-colors", Value: "active"}}),
		chromedp.Evaluate(`[...document.querySelectorAll(".ui-radio")].map(e => getComputedStyle(e).appearance + " " + getComputedStyle(e, "::before").display).filter((v, i, all) => all.indexOf(v) === i).join()`, &forced))
	if err != nil {
		t.Fatal(err)
	}
	var checkbox string
	if err := chromedp.Run(ctx, chromedp.Evaluate(`getComputedStyle(document.querySelector(".ui-checkbox")).appearance + " " + getComputedStyle(document.querySelector(".ui-checkbox"), "::before").display`, &checkbox)); err != nil {
		t.Fatal(err)
	}
	if forced != checkbox || !strings.HasPrefix(forced, "auto") {
		t.Errorf("forced colors: %q, a checkbox has %q", forced, checkbox)
	}
}
