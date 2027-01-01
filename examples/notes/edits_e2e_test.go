package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/weftwood/weftwood/internal/navtest"
)

const editsIsland = `package parts

type %[1]sProps struct {
	Word string #json:"word"#
	N    int    #json:"n"#
	On   bool   #json:"on"#
}

island component %[1]s(props %[1]sProps) {
	state word = props.Word
	state n = props.N
	state on = props.On
	state size = "s"
	state color = "red"
	state note = "old"
	<script lang="ts">
		const log = (e: Event) => ((globalThis as any).log ??= []).push("%[1]s " + e.type + " " + (e.target as HTMLInputElement).name + "=" + ((e.target as HTMLInputElement).type === "checkbox" ? (e.target as HTMLInputElement).checked : (e.target as HTMLInputElement).value));
	</script>
	<div class="%[1]s">
		<input name="word" aria-label="Word" value={word} on:input={(e) => { log(e); word.set(e.currentTarget.value); }} on:change={log}>
		<input name="n" aria-label="N" type="number" value={n} on:input={log} on:change={(e) => { log(e); n.set(e.currentTarget.valueAsNumber); }}>
		<input name="on" aria-label="On" type="checkbox" checked={on} on:input={log} on:change={(e) => { log(e); on.set(e.currentTarget.checked); }}>
		<input name="size" aria-label="S" type="radio" value="s" checked={size == "s"} on:input={log} on:change={(e) => { log(e); size.set("s"); }}>
		<input name="size" aria-label="M" type="radio" value="m" checked={size == "m"} on:input={log} on:change={(e) => { log(e); size.set("m"); }}>
		<input name="size" aria-label="L" type="radio" value="l" checked={size == "l"} on:input={log} on:change={(e) => { log(e); size.set("l"); }}>
		<select name="color" aria-label="Color" value={color} on:input={log} on:change={(e) => { log(e); color.set(e.currentTarget.value); }}>
			<option value="red">red</option>
			<option value="blue">blue</option>
		</select>
		<textarea name="note" aria-label="Note" on:input={(e) => { log(e); note.set(e.currentTarget.value); }} on:change={log}>{note}</textarea>
		<button type="button" on:click={() => ((globalThis as any).log ??= []).push("%[1]s click " + n())}>Press</button>
		<output>{word} {n} {on} {size} {color} {note}</output>
	</div>
}
`

var editsApp = map[string]string{
	"parts/later.weft": fmt.Sprintf(editsIsland, "Later"),
	"parts/now.weft":   fmt.Sprintf(editsIsland, "Now"),
	"parts/outer.weft": `package parts

type OuterProps struct{ Count int #json:"count"# }

island component Outer(props OuterProps) {
	state count = props.Count
	<section>
		<input name="outer" aria-label="Outer" on:input={() => ((globalThis as any).log ??= []).push("Outer input")}>
		<output>{count}</output>
		<server:Later Word="a" N={5} weft:load="interaction" />
	</section>
}
`,
	"app/page.weft": "package app\n\nimport \"fixture/parts\"\n\ncomponent Page() {\n\t<input name=\"free\" aria-label=\"Free\">\n\t<parts.Later Word=\"a\" N={5} weft:load=\"interaction\" />\n\t<button type=\"button\" id=\"next\">Next</button>\n}\n",
	// Far down, so that the island does not start by itself.
	"app/visible/page.weft": "package app\n\nimport \"fixture/parts\"\n\ncomponent Page() {\n\t<parts.Later Word=\"a\" N={5} weft:load=\"visible\" />\n}\n",
	"app/idle/page.weft":    "package app\n\nimport \"fixture/parts\"\n\ncomponent Page() {\n\t<parts.Later Word=\"a\" N={5} weft:load=\"idle\" />\n}\n",
	"app/now/page.weft":     "package app\n\nimport \"fixture/parts\"\n\ncomponent Page() {\n\t<parts.Now Word=\"a\" N={5} />\n}\n",
	"app/two/page.weft":     "package app\n\nimport \"fixture/parts\"\n\ncomponent Page() {\n\t<parts.Later Word=\"a\" N={5} weft:load=\"interaction\" />\n\t<parts.Later Word=\"b\" N={6} weft:load=\"interaction\" />\n}\n",
	"app/nested/page.weft":  "package app\n\nimport \"fixture/parts\"\n\ncomponent Page() {\n\t<parts.Outer Count={1} weft:load=\"interaction\" />\n}\n",
}

func init() {
	for _, name := range []string{"weft.json", "app.css", "main.go", "app/layout.weft"} {
		editsApp[name] = rowsApp[name]
	}
}

// scripts holds back or refuses the code of an island.
type scripts struct {
	mu   sync.Mutex
	gate chan struct{}
	fail bool
}

func (s *scripts) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, ".js") {
			// Chrome then makes the page again after Back, and fills in its fields.
			next.ServeHTTP(noStore{w}, r)
			return
		}
		r.Header.Del("Accept-Encoding")
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		s.mu.Lock()
		gate, fail := s.gate, s.fail
		s.mu.Unlock()
		if strings.Contains(rec.Body.String(), "Later click") || strings.Contains(rec.Body.String(), "Now click") {
			if fail {
				http.Error(w, "no", http.StatusServiceUnavailable)
				return
			}
			if gate != nil {
				<-gate
			}
		}
		maps.Copy(w.Header(), rec.Header())
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	})
}

type noStore struct{ http.ResponseWriter }

func (w noStore) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(status)
}

// hold holds back the scripts until release.
func (s *scripts) hold() (release func()) {
	gate := make(chan struct{})
	s.mu.Lock()
	s.gate = gate
	s.mu.Unlock()
	return sync.OnceFunc(func() {
		s.mu.Lock()
		s.gate = nil
		s.mu.Unlock()
		close(gate)
	})
}

func (s *scripts) refuse(on bool) {
	s.mu.Lock()
	s.fail = on
	s.mu.Unlock()
}

// editsPage is the app in Chrome.
type editsPage struct {
	*navtest.Browser
	js   *scripts
	home string
}

func startEdits(t *testing.T) editsPage {
	js := new(scripts)
	_, home, b := startFixture(t, editsApp, js.wrap)
	b.Run(network.SetCacheDisabled(true), chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`globalThis.trusted = [];
			for (const t of ["input", "change"]) addEventListener(t, (e) => trusted.push(t + " " + e.target.name + " " + e.isTrusted), true)`).Do(ctx)
		return err
	}))
	return editsPage{b, js, home}
}

// open loads a page and holds back the code that comes later.
func (e editsPage) open(path string) (release func()) {
	e.js.refuse(false)
	e.Load(strings.TrimSuffix(e.home, "/") + path)
	time.Sleep(50 * time.Millisecond)
	e.Problems()
	return e.js.hold()
}

// active waits until the handlers saw something.
func (e editsPage) active() {
	e.WaitJS(`globalThis.log?.length > 0`)
	time.Sleep(50 * time.Millisecond)
}

func (e editsPage) want(t *testing.T, log, state string) {
	t.Helper()
	var got struct{ Log, State string }
	e.Eval(`({Log: (globalThis.log || []).join(", "), State: document.querySelector(".Later output, .Now output")?.textContent || ""})`, &got)
	if got.Log != log {
		t.Errorf("the handlers saw\n%s, want\n%s", got.Log, log)
	}
	if state != "" && got.State != state {
		t.Errorf("the state is %q, want %q", got.State, state)
	}
}

func pressOn(s string) chromedp.Action { return chromedp.Click(s, chromedp.ByQuery) }

func laterField(name string) string { return ".Later [name=" + name + "]" }

// editsUntouched is the state of an island that nobody changed.
const editsUntouched = "a 5 false s red old"

// TestE2EChromeEditsBeforeIsland changes fields with real keys and clicks while the code
// of their island is on its way.
func TestE2EChromeEditsBeforeIsland(t *testing.T) {
	b := startEdits(t)
	js, home, open, active, want, click, field, was := b.js, b.home, b.open, b.active, b.want, pressOn, laterField, editsUntouched
	end := chromedp.KeyEvent(kb.End)

	t.Run("each kind of field", func(t *testing.T) {
		release := open("/")
		b.Run(click(field("n")), end, chromedp.KeyEvent("7"+kb.Tab), click(field("word")), end, chromedp.KeyEvent("bc"+kb.Tab),
			click(field("on")), click(field("size")+"[value=m]"), click(field("color")), chromedp.KeyEvent("b"+kb.Enter), chromedp.KeyEvent(kb.Tab),
			click(field("note")), end, chromedp.KeyEvent("er"+kb.Tab), click(".Later button"), click("#next"))
		want(t, "", was)
		release()
		active()
		want(t, "Later input n=57, Later change n=57, Later input word=abc, Later change word=abc, Later input on=true, Later change on=true, "+
			"Later input size=m, Later change size=m, Later input color=blue, Later change color=blue, Later input note=older, Later change note=older, "+
			"Later click 57", "abc 57 true m blue older")
		b.Run(click(field("on"))) // as usual from now on
		time.Sleep(50 * time.Millisecond)
		var last string
		b.Eval(`log.slice(13).join()`, &last)
		if last != "Later input on=false,Later change on=false" {
			t.Errorf("afterwards: %s", last)
		}
	})

	t.Run("changed twice", func(t *testing.T) {
		release := open("/")
		b.Run(click(field("n")), end, chromedp.KeyEvent("7"+kb.Tab), click(field("n")), end, chromedp.KeyEvent("8"+kb.Tab),
			click(field("size")+"[value=m]"), click(field("size")+"[value=l]"), click(field("size")+"[value=m]"), click(field("on")), click(field("on")))
		release()
		active()
		want(t, "Later input n=578, Later change n=578, Later input size=m, Later change size=m, Later input on=false, Later change on=false", "a 578 false m red old")
	})

	t.Run("still typing", func(t *testing.T) {
		release := open("/")
		b.Run(click(field("word")), chromedp.KeyEvent(kb.End+"cd"+kb.ArrowLeft))
		release()
		active()
		want(t, "Later input word=acd", "acd 5 false s red old")
		b.Run(chromedp.KeyEvent("x"))
		want(t, "Later input word=acd, Later input word=acxd", "acxd 5 false s red old") // the cursor stayed
		b.Run(chromedp.KeyEvent(kb.Tab))
		want(t, "Later input word=acd, Later input word=acxd, Later change word=acxd", "")
	})

	t.Run("typing again after a change", func(t *testing.T) {
		release := open("/")
		b.Run(click(field("n")), end, chromedp.KeyEvent("7"+kb.Tab), click(field("n")), end, chromedp.KeyEvent("8"))
		release()
		active()
		want(t, "Later input n=578", "")
		b.Run(chromedp.KeyEvent("9" + kb.Tab))
		want(t, "Later input n=578, Later input n=5789, Later change n=5789", "a 5789 false s red old")
	})

	t.Run("composition", func(t *testing.T) {
		release := open("/")
		b.Run(click(field("word")), end, input.ImeSetComposition("に", 1, 1))
		release()
		active()
		want(t, "Later input word=aに", "")
		b.Run(input.ImeSetComposition("にほ", 2, 2), input.InsertText("日本"), chromedp.KeyEvent(kb.Tab))
		var value string
		b.Run(chromedp.Value(field("word"), &value, chromedp.ByQuery))
		if value != "a日本" {
			t.Errorf("the field has %q", value)
		}
		want(t, "Later input word=aに, Later input word=aにほ, Later input word=a日本, Later change word=a日本", "a日本 5 false s red old")
	})

	t.Run("removed", func(t *testing.T) {
		release := open("/")
		b.Run(click(field("n")), end, chromedp.KeyEvent("7"+kb.Tab))
		b.Eval(`document.querySelector("[data-island]").remove(); true`, nil)
		release()
		time.Sleep(200 * time.Millisecond)
		want(t, "", "")
		noProblems(t, b.Browser, "removed")
	})

	t.Run("failed and tried again", func(t *testing.T) {
		open("/")()
		js.refuse(true)
		b.Run(click(field("n")), end, chromedp.KeyEvent("7"+kb.Tab))
		time.Sleep(300 * time.Millisecond)
		want(t, "", was)
		js.refuse(false)
		b.Problems()
		b.Run(click(field("on")))
		active()
		want(t, "Later input n=57, Later change n=57, Later input on=true, Later change on=true", "a 57 true s red old")
	})

	t.Run("nested and outside", func(t *testing.T) {
		release := open("/nested")
		b.Run(click("[name=outer]"), chromedp.KeyEvent("x"+kb.Tab), click(field("n")), end, chromedp.KeyEvent("7"+kb.Tab))
		release()
		b.WaitJS(`globalThis.log?.length === 3`)
		var log string
		b.Eval(`log.sort().join()`, &log)
		if log != "Later change n=57,Later input n=57,Outer input" {
			t.Error(log)
		}
		release = open("/")
		b.Eval(`globalThis.seen = []; for (const t of ["input", "change"]) document.addEventListener(t, (e) => seen.push(e.target.name + " " + e.type)); true`, nil)
		b.Run(click("[name=free]"), chromedp.KeyEvent("x"+kb.Tab), click(".Later button"))
		release()
		active()
		b.Eval(`seen.join()`, &log)
		if log != "free input,free change" {
			t.Errorf("outside: %s", log)
		}
	})

	// These start by themselves, and their code is late.
	for _, path := range []string{"/visible", "/idle"} {
		t.Run(path[1:], func(t *testing.T) {
			release := js.hold()
			defer release()
			b.Load(home + path[1:])
			b.Run(click(field("n")), end, chromedp.KeyEvent("7"+kb.Tab))
			want(t, "", was)
			release()
			active()
			want(t, "Later input n=57, Later change n=57", "a 57 false s red old")
		})
	}

	t.Run("code is there", func(t *testing.T) {
		open("/now")()
		b.Run(click(".Now [name=n]"), end, chromedp.KeyEvent("7"+kb.Tab), click(".Now [name=on]"))
		want(t, "Now input n=57, Now change n=57, Now input on=true, Now change on=true", "a 57 true s red old")
		// The second island has its code from the first one.
		open("/two")()
		b.Run(click(field("on")))
		active()
		b.Run(click("[data-island]:nth-of-type(2) [name=on]"))
		time.Sleep(100 * time.Millisecond)
		want(t, "Later input on=true, Later change on=true, Later input on=true, Later change on=true", "")
		// With a module marker, the island starts while the event is still on its way to the field.
		open("/two")()
		b.Run(click(field("on")))
		active()
		b.Eval(`document.querySelector("[data-island]:nth-of-type(2)").dataset.module = "/assets/later.js"; true`, nil)
		// Focus without a click, which would start the island before.
		b.Eval(`{ const f = document.querySelectorAll(".Later [name=word]")[1]; window.addEventListener("focusin", (e) => e.stopImmediatePropagation(), true); window.addEventListener("keydown", (e) => e.stopImmediatePropagation(), true); f.focus(); } true`, nil)
		b.Run(chromedp.KeyEvent("x"))
		time.Sleep(100 * time.Millisecond)
		var words int
		b.Eval(`log.filter((l) => l.startsWith("Later input word")).length`, &words)
		if words != 1 {
			t.Errorf("the handler saw the key %d times, want 1", words)
		}
	})

}

// Back puts into the fields what they had. No person changes them then.
func TestE2EChromeFieldsFilledByBrowser(t *testing.T) {
	b := startEdits(t)
	home, open, active, want, click, field := b.home, b.open, b.active, b.want, pressOn, laterField
	end := chromedp.KeyEvent(kb.End)
	// The code never comes to the first page. An island would write the values into
	// the HTML, and then the browser has nothing to keep.
	release := open("/")
	defer release()
	b.Run(click("[name=free]"), chromedp.KeyEvent("x"), click(field("word")), end, chromedp.KeyEvent("bc"+kb.Tab),
		click(field("color")), chromedp.KeyEvent("b"+kb.Enter), click(field("on")), click(field("size")+"[value=m]"))
	b.Eval(`globalThis.old = 1; navigator.locks.request("x", () => new Promise(() => {})); true`, nil) // no page with a lock is kept for Back
	b.Run(chromedp.Navigate(home + "assets/none.js"))
	b.Eval(`history.back(); true`, nil)
	time.Sleep(time.Second) // chromedp loses the page if it asks during this
	b.WaitJS(`!globalThis.old && location.pathname === "/" && document.readyState === "complete"`)
	time.Sleep(200 * time.Millisecond)
	var got struct {
		Values string
		Events []string
	}
	b.Eval(`({Values: ["free", "word", "color"].map((n) => document.querySelector("[name=" + n + "]").value).join(), Events: globalThis.trusted})`, &got)
	if got.Values != "x,abc,blue" || len(got.Events) != 0 {
		t.Errorf("the browser filled in the page with %+v", got)
	}
	release()
	b.Run(click(".Later button"))
	active()
	want(t, "Later click 5", "")
	// Nor does a script.
	release = open("/")
	b.Eval(`{ const f = document.querySelector(".Later [name=n]"); f.value = "9"; f.dispatchEvent(new Event("input", { bubbles: true })); f.dispatchEvent(new Event("change", { bubbles: true })); } true`, nil)
	b.Run(click(".Later button"))
	release()
	active()
	want(t, "Later click 5", "")
}
