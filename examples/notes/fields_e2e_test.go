package main

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/route"
)

var mainPart = regexp.MustCompile(`(?s)(<main><!--[^>]*-->).*(<!--[^>]*--></main>)`)

// fakeSite serves pages of the test below /t/, in the layout of the app. That layout
// stays during enhanced navigation, and has a field of its own. page returns the status
// and the content, or 0 if it has answered itself.
type fakeSite struct {
	*navtest.Browser
	srv  *navtest.Server
	url  string
	mu   sync.Mutex
	refs []string // the requests for pages, with their Referer
}

func newFakeSite(t *testing.T, page func(http.ResponseWriter, *http.Request) (int, string)) *fakeSite {
	t.Helper()
	s := &fakeSite{Browser: navtest.New(t, 90*time.Second)}
	next := newHandler()
	s.srv = navtest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/t/") {
			next.ServeHTTP(w, r)
			return
		}
		s.mu.Lock()
		s.refs = append(s.refs, r.Method+" "+r.URL.RequestURI()+" from "+strings.TrimPrefix(r.Referer(), s.url))
		s.mu.Unlock()
		status, body := page(w, r)
		if status == 0 {
			return
		}
		about := httptest.NewRequest("GET", app.Path.About(), nil)
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, about)
		html := mainPart.ReplaceAllString(rec.Body.String(), "${1}"+strings.ReplaceAll(body, "$", "$$")+"${2}")
		html = strings.Replace(html, "<main>", `<form id="search"><input name="word"></form><main>`, 1)
		maps.Copy(w.Header(), rec.Header())
		w.Header().Del("Content-Length")
		w.Header().Del("ETag")
		w.WriteHeader(status)
		io.WriteString(w, html)
	}))
	server := httptest.NewServer(s.srv)
	t.Cleanup(server.Close)
	s.url = server.URL
	setMotion(s.Browser, "reduce")
	return s
}

// open loads a page and waits for the module that keeps its fields.
func (s *fakeSite) open(path string) {
	s.T.Helper()
	s.Load(s.url + path)
	s.Mark()
	s.Eval(`globalThis.$ = (q) => document.querySelector(q)`, nil)
	s.ready()
}

func (s *fakeSite) ready() {
	s.T.Helper()
	s.WaitJS(`performance.getEntriesByType("resource").some((e) => e.name.includes("/chunks/fields-") && e.responseEnd)`)
	time.Sleep(50 * time.Millisecond)
}

func (s *fakeSite) js(code string) {
	s.T.Helper()
	s.Eval(`{ `+code+` } true`, nil)
}

// click clicks an element that leads to another page, and waits for that page.
func (s *fakeSite) click(sel string) {
	s.T.Helper()
	s.Do(chromedp.Evaluate(fmt.Sprintf(`$(%q).click()`, sel), nil))
}

func (s *fakeSite) move(steps int) {
	s.T.Helper()
	s.Do(chromedp.Evaluate(fmt.Sprintf(`history.go(%d)`, steps), nil))
}

func (s *fakeSite) want(what, expr, want string) {
	s.T.Helper()
	var got string
	s.Eval(`String(`+expr+`)`, &got)
	if got != want {
		s.T.Errorf("%s: got %q, want %q", what, got, want)
	}
	if !s.Marked() {
		s.T.Fatalf("%s: the browser loaded the page again", what)
	}
}

func (s *fakeSite) wantRequest(what, want string) {
	s.T.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.refs, want) {
		s.T.Errorf("%s: no request %q in %q", what, want, s.refs)
	}
	s.refs = nil
}

func TestE2EChromeNavReferer(t *testing.T) {
	theme := route.ThemeHandler("/t/start")
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/t/do":
			http.Redirect(w, r, r.Referer(), http.StatusSeeOther)
			return 0, ""
		case "/t/theme":
			theme.ServeHTTP(w, r)
			return 0, ""
		}
		return 200, `<h1 id="here">` + r.URL.RequestURI() + `</h1><a id="b" href="/t/b">b</a><a id="c" href="/t/c">c</a>
			<form id="do" method="post" action="/t/do"><button>Do</button></form>
			<form id="find" action="/t/find"><input name="q" value="x"><button>Find</button></form>
			<form id="theme" method="post" action="/t/theme"><button name="theme" value="dark">Dark</button></form>`
	})
	const a = "/t/a?x=1&y=2"
	s.open(a + "#here")
	s.click("#do button")
	s.wantRequest("POST", "POST /t/do from "+a)
	s.want("a POST that leads back", `location.pathname + location.search + " " + $("h1").textContent`, a+" "+a)
	s.click("#theme button")
	s.want("the theme button", `$("h1").textContent`, a)
	s.refs = nil
	s.click("#b")
	s.wantRequest("link", "GET /t/b from "+a)
	s.move(-1)
	s.wantRequest("Back", "GET "+a+" from /t/b")
	s.click("#find button")
	s.wantRequest("GET form", "GET /t/find?q=x from "+a)

	// The address is put back after a POST that failed.
	s.open(a)
	s.srv.Drop("POST /t/do", 100)
	s.click("#do button")
	s.srv.Drop("POST /t/do", 0)
	s.Problems()
	s.refs = nil
	s.click("#do button")
	s.wantRequest("the POST after one that failed", "POST /t/do from "+a)

	// The page is still the old one while another is on its way.
	s.open(a)
	release := s.srv.Hold("GET /t/b")
	defer release()
	s.js(`$("#b").click()`)
	s.WaitJS(`location.pathname === "/t/b"`)
	s.click("#c")
	s.wantRequest("the second of two links", "GET /t/c from "+a)
	noProblems(t, s.Browser, "referer")
}

const notSent = "Something went wrong, and this may not be saved. Please try again."

func TestE2EChromeNavFormFails(t *testing.T) {
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		io.Copy(io.Discard, r.Body)
		if r.Method == "POST" {
			switch r.URL.Path {
			case "/t/413":
				http.Error(w, "Too large", http.StatusRequestEntityTooLarge)
				return 0, ""
			case "/t/json":
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, "{}")
				return 0, ""
			case "/t/500":
				return 500, `<h1>Our fault</h1>`
			case "/t/ok":
				http.Redirect(w, r, "/t/done", http.StatusSeeOther)
				return 0, ""
			}
		}
		return 200, `<h1>Form</h1>
			<form id="f" method="post" action="/t/cut" enctype="multipart/form-data"><input name="a"><input type="file" name="file"><p><button id="save">Save</button></p><i></i></form>
			<button id="out" form="f">Outside</button><form id="g" method="post" action="/t/json"><input name="a"></form><a id="other" href="/t/other">Other</a>`
	})
	s.srv.Drop("POST /t/cut", 1000)
	const state = `[...document.querySelectorAll("[data-weft-failed]")].map((p) => p.textContent + "|" + p.nextElementSibling?.id + "|" + p.parentElement.localName + "|" + p.attributes.length).join()`
	s.open("/t/form")
	s.js(`$("[name=a]").value = "Ada"; $("#save").focus()`)
	s.click("#save")
	s.want("cut", state, notSent+"|save|p|1")
	s.want("the form works as before", `[$("[name=a]").value, $("#f").hasAttribute("data-weft-pending"), $("#save").matches(":enabled"), document.activeElement.id, location.pathname]`, "Ada,false,true,save,/t/form")
	s.WaitJS(`$("[data-weft-announcer]").textContent === "` + notSent + `"`)
	s.click("#save")
	s.want("pressed twice", state, notSent+"|save|p|1")
	s.click("#out")
	s.want("a button outside", state, notSent+"|out|main|1")
	// The text goes as soon as the form is sent again.
	release := s.srv.Hold("POST /t/413")
	s.js(`$("#f").action = "/t/413"; $("#save").click()`)
	s.WaitJS(`$("#f").hasAttribute("data-weft-pending")`)
	s.want("while sending", state, "")
	release()
	s.Settle()
	s.want("413", state, notSent+"|save|p|1")
	// A form without a button, sent with Enter.
	s.Do(chromedp.Focus("#g input", chromedp.ByQuery), chromedp.KeyEvent("\r"))
	s.want("no HTML", state, notSent+"|undefined|form|1")
	s.want("at the end of the form", `$("#g").lastElementChild.hasAttribute("data-weft-failed")`, "true")
	// A new page.
	s.click("#other")
	s.want("new page", state, "")

	// A chosen file.
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Run(chromedp.SetUploadFiles("[name=file]", []string{file}, chromedp.ByQuery))
	s.click("#save")
	s.want("with a file", state, notSent+" A smaller file may help.|save|p|1")
	s.want("the file is still chosen", `$("[name=file]").files[0].name`, "a.txt")

	// Another text, which is never HTML.
	s.js(`document.documentElement.setAttribute("data-weft-failed-text", "<b>Nein</b>")`)
	s.click("#save")
	s.want("text of the page", state, "<b>Nein</b>|save|p|1")
	s.js(`$("#f").setAttribute("data-weft-failed-text", "Form")`)
	s.click("#save")
	s.want("text of the form", state, "Form|save|p|1")

	s.js(`document.addEventListener("weft:error", (e) => e.preventDefault(), { once: true })`)
	s.click("#save")
	s.want("preventDefault", state, "")
	s.js(`$("#f").action = "/t/500"`)
	s.click("#save")
	s.want("an error page", `$("h1").textContent + document.querySelectorAll("[data-weft-failed]").length`, "Our fault0")

	// What was typed is there again after Back, and after the form was sent in the end.
	s.open("/t/form")
	s.js(`$("[name=a]").value = "Ada"`)
	s.click("#save")
	s.click("#other")
	s.move(-1)
	s.want("Back after a failure", `$("h1").textContent + $("[name=a]").value`, "FormAda")
	s.move(-1)
	s.want("Back to before the failure", `$("h1").textContent + $("[name=a]").value`, "FormAda")

	// The form can be in a layout that stays, and so would its text.
	s.js(`const f = $("#search"); f.method = "post"; f.action = "/t/cut"; f.requestSubmit()`)
	s.WaitJS(`!!$("#search [data-weft-failed]")`)
	s.Settle()
	s.click("#other")
	s.want("new page in the same layout", state, "")
}

const backForm = `<h1>Form</h1><a id="other" href="/t/other">Other</a><a id="again" href="/t/form">Again</a><a id="jump" href="#end">End</a>
	<form id="all" method="post" action="/t/save">
	<input name="text"><input name="kept" value="server %d"><textarea name="area">old</textarea><input type="date" name="day">
	<select name="one"><option>a<option selected>b<option>c</select>
	<select name="many" multiple><option selected>a<option>b<option>c</select>
	<input type="checkbox" name="box" value="1" checked><input type="checkbox" name="box" value="2">
	<input type="radio" name="dot" value="1" checked><input type="radio" name="dot" value="2">
	<input type="password" name="pass"><input type="hidden" name="secret" value="s"><input name="code" autocomplete="off">
	<input name="shown" type="password" autocomplete="current-password">
	<div data-island="None"><input name="island"></div><button id="send">Save</button></form>
	<form id="quiet" autocomplete="off"><input name="text"></form>
	<form method="post" action="/t/twin"><input name="text"></form><form method="post" action="/t/twin"><input name="text"></form>
	<form id="locked"><input name="ro"><input name="dis"><input name="kind"><input name="gone"></form><p id="end">End</p>`

const backFill = `const f = $("#all").elements;
	f.text.value = "Ada"; f.area.value = "one\ntwo\n"; f.day.value = "2027-01-31"; f.one.value = "c";
	f.many.options[0].selected = false; f.many.options[1].selected = f.many.options[2].selected = true;
	f.box[0].checked = false; f.box[1].checked = true; f.dot[1].checked = true;
	f.pass.value = f.secret.value = f.code.value = f.island.value = "private"; f.shown.type = "text"; f.shown.value = "private";
	$("#quiet input").value = "private";
	document.querySelectorAll("[action='/t/twin'] input")[1].value = "second";
	for (const e of document.querySelectorAll("#locked input")) e.value = "typed";`

const backRead = `(() => { const f = $("#all").elements; return JSON.stringify([f.text.value, f.area.value, f.day.value, f.one.value,
	[...f.many.selectedOptions].map((o) => o.value).join(""), f.box[0].checked, f.box[1].checked, f.dot.value,
	f.pass.value + f.code.value + f.island.value + f.shown.value + $("#quiet input").value, f.secret.value,
	[...document.querySelectorAll("[action='/t/twin'] input")].map((e) => e.value).join(), [...document.querySelectorAll("#locked input")].map((e) => e.value).join()]); })()`

const (
	backFilled = `["Ada","one\ntwo\n","2027-01-31","c","bc",false,true,"2","","s",",second",",,,"]`
	backEmpty  = `["","old","","b","a",true,false,"1","","s",",",",,,"]`
)

func TestE2EChromeNavBackKeepsFields(t *testing.T) {
	for _, motion := range []string{"no-preference", "reduce"} {
		t.Run(motion, func(t *testing.T) { t.Parallel(); backKeepsFields(t, motion) })
	}
}

func backKeepsFields(t *testing.T, motion string) {
	var views int
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/t/save":
			http.Redirect(w, r, "/t/done", http.StatusSeeOther)
			return 0, ""
		case "/t/form":
			views++
			html := fmt.Sprintf(backForm, views)
			if views > 1 { // these fields cannot take their text again
				html = strings.NewReplacer(`name="ro"`, `name="ro" readonly`, `name="dis"`, `name="dis" disabled`,
					`name="kind"`, `name="kind" type="email"`, `<input name="gone">`, `<input name="new">`).Replace(html)
			}
			return 200, html + strings.Repeat("<br>", 200)
		}
		return 200, `<h1>` + r.URL.Path + `</h1><a id="again" href="/t/form">Form</a><a id="other" href="/t/third">Third</a><form id="all"><input name="text"></form>`
	})
	setMotion(s.Browser, motion)
	s.open("/t/form")
	s.js(`globalThis.events = 0; for (const t of ["input", "change"]) document.addEventListener(t, () => events++, true); scrollTo(0, 300); ` + backFill)
	s.click("#other")
	s.want("another page with such a field", `$("#all [name=text]").value`, "")
	s.move(-1)
	s.want("Back", backRead, backFilled)
	s.want("no events, and the focus and position of Back", `[events, document.activeElement.localName, scrollY]`, "0,h1,300")
	s.want("what the server changed", `$("[name=kept]").value`, "server 2")

	// Text and choices that were taken back, then Forward and Back.
	s.js(`$("#all").reset(); $("#all [name=text]").value = "Grace"`)
	s.move(1)
	s.js(`$("#all [name=text]").value = "there"`)
	s.move(-1)
	s.want("Back, change, Forward, Back", backRead, strings.NewReplacer(`["",`, `["Grace",`, `","`+`,"`, `",",second"`).Replace(backEmpty))
	s.move(1)
	s.want("Forward", `$("#all [name=text]").value`, "there")
	s.move(-1)

	// The same page is twice in the history, with other texts. A link shows it empty.
	s.click("#other")
	s.click("#again")
	s.want("a link to the page", backRead, backEmpty)
	s.js(`$("#all [name=text]").value = "Edsger"`)
	s.move(-2)
	s.want("the first time", `$("#all [name=text]").value`, "Grace")
	s.move(2)
	s.want("the second time", `$("#all [name=text]").value`, "Edsger")
	s.click("#again")
	s.want("a link to the page itself", backRead, backEmpty)

	// The form that was sent is empty, the other ones are not.
	s.js(`$("#all [name=text]").value = "sent"; $("[action='/t/twin'] input").value = "other form"`)
	s.click("#send")
	s.want("sent", `$("h1").textContent`, "/t/done")
	s.move(-1)
	s.want("Back after sending", backRead, strings.Replace(backEmpty, `","`, `","`, 1)[:len(backEmpty)-len(`",",",,,"]`)]+`"other form,",",,,"]`)

	// An entry that the browser makes itself, for a fragment.
	s.Run(chromedp.Evaluate(`$("#jump").click()`, nil))
	s.js(`$("#all [name=text]").value = "after a jump"`)
	s.click("#other")
	s.move(-1)
	s.want("Back to a fragment", `location.hash + $("#all [name=text]").value`, "#endafter a jump")
	noProblems(t, s.Browser, motion)
}

// A newer navigation stops an older one, and two quick steps back.
func TestE2EChromeNavBackInterrupted(t *testing.T) {
	for _, motion := range []string{"no-preference", "reduce"} {
		t.Run(motion, func(t *testing.T) {
			t.Parallel()
			s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
				return 200, `<h1>` + r.URL.Path + `</h1><form id="f"><input name="text"></form><a id="b" href="/t/b">b</a><a id="c" href="/t/c">c</a>`
			})
			setMotion(s.Browser, motion)
			const state = `$("h1").textContent + " " + $("#f input").value`
			s.open("/t/a")
			s.js(`$("#f input").value = "A"`)
			release := s.srv.Hold("GET /t/b")
			s.js(`$("#b").click()`)
			s.WaitJS(`location.pathname === "/t/b"`)
			s.js(`$("#f input").value += "!"`) // people go on typing
			s.click("#c")
			release()
			s.js(`$("#f input").value = "C"`)
			s.move(-1)
			s.want("the page that never came", state, "/t/b ")
			s.js(`$("#f input").value = "B"`)
			s.move(-1)
			s.want("the first page", state, "/t/a A!")
			s.move(2)
			s.want("the last page", state, "/t/c C")

			s.js(`$("#f input").value = "C2"`)
			s.js(`history.back(); setTimeout(() => history.back(), 5)`)
			s.WaitJS(`location.pathname === "/t/a" && $("h1").textContent === "/t/a"`)
			s.Settle()
			s.want("two quick steps back", state, "/t/a A!")
			s.move(1)
			s.want("the one between", state, "/t/b B")
			s.move(1)
			s.want("and the last", state, "/t/c C2")
			s.js(`for (let i = 0; i < 6; i++) setTimeout(() => history.go(i % 2 ? 1 : -1), i * 7)`)
			time.Sleep(time.Second)
			s.Settle()
			s.want("many steps", `({ "/t/a": "A!", "/t/b": "B", "/t/c": "C2" })[location.pathname] === $("#f input").value && $("h1").textContent === location.pathname`, "true")
			noProblems(t, s.Browser, motion)
		})
	}
}

// A layout that stays keeps its fields as they are, whatever they were before.
func TestE2EChromeNavBackLayout(t *testing.T) {
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		return 200, `<h1>` + r.URL.Path + `</h1><a id="b" href="/t/b">b</a>`
	})
	s.open("/t/a")
	s.js(`globalThis.field = $("#search input"); field.value = "one"`)
	s.click("#b")
	s.js(`field.value = "two"`)
	s.move(-1)
	s.want("changed", `$("#search input") === field && field.value`, "two")
	s.js(`field.value = ""`)
	s.move(1)
	s.want("emptied", `field.value`, "")
}

// A form that came back with errors, or with one more row, is still half-filled. Once it
// was sent, its text is in no entry, as people could send it twice.
func TestE2EChromeNavBackAfterErrors(t *testing.T) {
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		status, text, box, rows := 200, "server", "", `<input name="l.0.n" value="a"><input name="l.1.n" value="b">`
		if r.Method == "POST" {
			text = r.FormValue("text")
			if text == "right" {
				http.Redirect(w, r, "/t/done", http.StatusSeeOther)
				return 0, ""
			}
			if r.FormValue("box") != "" {
				box = " checked"
			}
			if text != "add" {
				status = 422
			}
			rows = `<input name="l.0.n" value="` + r.FormValue("l.0.n") + `"><input name="l.1.n" value="` + r.FormValue("l.1.n") + `">`
		}
		return status, `<h1>` + r.Method + `</h1><a id="b" href="/t/b">b</a><form id="f" method="post" action="/t/form?do=save">
			<input name="text" value="` + text + `"><input type="checkbox" name="box"` + box + `>` + rows + `<button>Save</button></form><form id="g"><input name="other"></form>`
	})
	const state = `$("h1").textContent + " " + [...document.querySelectorAll("main input")].map((e) => e.type === "checkbox" ? e.checked : e.value)`
	for _, text := range []string{"wrong", "add"} {
		s.open("/t/form")
		s.js(`$("[name=text]").value = "` + text + `"; $("[name=box]").checked = true; $("[name='l.1.n']").value = "typed"; $("[name=other]").value = "other"`)
		s.click("#f button")
		s.want(text, state, "POST "+text+",true,a,typed,")
		s.click("#f button") // twice, so the values from before are not those of the last answer
		s.click("#b")
		s.move(-1)
		s.want(text+", a link and Back", state, "GET "+text+",true,a,typed,")
		s.move(-1)
		s.want(text+", Back to the first answer", state, "GET "+text+",true,a,typed,")
		s.move(-1)
		s.want(text+", Back to before the form was sent", state, "GET "+text+",true,a,typed,other")
		s.move(1)
		s.want(text+", Forward", state, "GET "+text+",true,a,typed,")

		// A field that people set back to its first value is not kept.
		s.open("/t/form")
		s.js(`$("[name=text]").value = "` + text + `"; $("[name=box]").checked = true; $("[name=other]").value = "other"`)
		s.click("#f button")
		s.js(`$("[name=box]").checked = false`)
		s.click("#b")
		s.move(-1)
		s.want(text+", set back", state, "GET "+text+",false,a,b,")
		s.click("#b")
		s.move(-1)

		s.open("/t/form")
		s.js(`$("[name=text]").value = "` + text + `"; $("[name=other]").value = "other"`)
		s.click("#f button")
		s.js(`$("[name=text]").value = "right"`)
		s.click("#f button")
		s.want("sent", `location.pathname`, "/t/done")
		s.move(-1)
		s.want(text+", Back after sending", state, "GET server,false,a,b,")
		s.move(-1)
		s.want(text+", Back twice after sending", state, "GET server,false,a,b,other")
	}
	noProblems2(t, s.Browser)
}

// Only the last 20 entries are kept.
func TestE2EChromeNavBackLimit(t *testing.T) {
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		return 200, `<h1>` + r.URL.Path + `</h1><form id="f"><input name="text"></form><a id="next" href="` + r.URL.Path + `x">next</a>`
	})
	s.open("/t/p")
	for i := range 21 {
		s.js(fmt.Sprintf(`$("#f input").value = "%d"`, i))
		s.click("#next")
	}
	s.move(-19) // the page that this leaves is one of them
	s.want("the 20th", `$("#f input").value`, "2")
	s.move(-1)
	s.want("the 21st", `$("#f input").value`, "")
}

// Fields that only their place tells apart are left out if that place can have changed.
func TestE2EChromeNavBackSameNames(t *testing.T) {
	for _, tc := range []struct{ name, before, after, want string }{
		{"one more", `<input name="n"><input name="n">`, `<input name="n"><input name="n"><input name="n">`, ",,"},
		{"other order", `<input name="n" value="a"><input name="n" value="b">`, `<input name="n" value="b"><input name="n" value="a">`, "b,a"},
		{"a row less", `<input name="l.0.n"><input name="l.1.n">`, `<input name="l.0.n">`, ""},
		{"a row less, first row", `<input name="l.1.n"><input name="l.0.n">`, `<input name="l.0.n">`, ""},
		{"rows as before", `<input name="l.0.n"><input name="l.1.n">`, `<input name="l.0.n"><input name="l.1.n">`, ",typed"},
		{"new default", `<input name="n" value="a">`, `<input name="n" value="b">`, "typed"},
		{"option gone", `<select name="n"><option selected>a<option>typed</select>`, `<select name="n"><option>a<option selected>b</select>`, "b"},
		{"option disabled", `<select name="n"><option selected>a<option>typed</select>`, `<select name="n"><option selected>a<option disabled>typed</select>`, "a"},
		{"list without a default", `<select name="n"><option>a<option>b</select>`, `<select name="n"><option>a<option>b</select>`, "b"},
		{"list not touched", `<input name="x"><select name="n"><option>a<option>b</select>`, `<input name="x"><select name="n"><option>a<option selected>b</select>`, "typed,b"},
		{"radio gone", `<input type="radio" name="n" value="a" checked><input type="radio" name="n" value="typed">`, `<input type="radio" name="n" value="a" checked>`, "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var views int
			s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
				if r.URL.Path != "/t/a" {
					return 200, `<h1>b</h1>`
				}
				if views++; views == 1 {
					return 200, `<h1>a</h1><form id="f">` + tc.before + `</form><a id="b" href="/t/b">b</a>`
				}
				return 200, `<h1>a</h1><form id="f">` + tc.after + `</form>`
			})
			s.open("/t/a")
			s.js(`const all = [...$("#f").elements], e = all[0].name === "x" ? all[0] : all.at(-1);
				e.type === "radio" ? e.checked = true : e.options ? e.selectedIndex = 1 : e.value = "typed"`)
			s.click("#b")
			s.move(-1)
			s.want("Back", `[...$("#f").elements].map((e) => e.type === "radio" ? e.checked : e.value)`, tc.want)
		})
	}
}

// Hidden IDs say which row is which, also when the server has other rows by now.
func TestE2EChromeNavBackRows(t *testing.T) {
	rows := func(ids ...string) string {
		var b strings.Builder
		for i, id := range ids {
			fmt.Fprintf(&b, `<p><input type="hidden" name="l.%[1]d.id" value="%[2]s"><input name="l.%[1]d.qty" value="1">
				<label><input type="radio" name="l.%[1]d.size" value="s" checked>s</label><label><input type="radio" name="l.%[1]d.size" value="m">m</label></p>`, i, id)
		}
		return b.String()
	}
	for _, tc := range []struct {
		name          string
		before, after []string
		want          string
	}{
		{"as before", []string{"a", "b"}, []string{"a", "b"}, "a=1s,b=5m"},
		{"other order", []string{"a", "b"}, []string{"b", "a"}, "b=5m,a=1s"},
		{"one more before it", []string{"a", "b"}, []string{"c", "a", "b"}, "c=1s,a=1s,b=5m"},
		{"another in its place", []string{"a", "b"}, []string{"a", "c"}, "a=1s,c=1s"},
		{"removed", []string{"a", "b"}, []string{"a"}, "a=1s"},
		{"new ones", []string{"", ""}, []string{"", ""}, "=1s,=5m"},
		{"one new one less", []string{"", "", ""}, []string{"", ""}, "=1s,=1s"},
		{"a second digit", strings.Split("a,c,d,e,f,g,h,i,j,k,b", ","), []string{"b"}, "b=5m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := tc.before
			s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
				if r.URL.Path != "/t/a" {
					ids = tc.after
					return 200, `<h1>b</h1>`
				}
				return 200, `<h1>a</h1><form id="f">` + rows(ids...) + `</form><a id="b" href="/t/b">b</a>`
			})
			s.open("/t/a")
			s.js(`const p = [...document.querySelectorAll("#f p")].at(-1); p.querySelector("[name$=qty]").value = "5"; p.querySelector("[value=m]").checked = true`)
			s.click("#b")
			s.move(-1)
			s.want("Back", `[...document.querySelectorAll("#f p")].map((p) => p.querySelector("[type=hidden]").value + "=" + p.querySelector("[name$=qty]").value + p.querySelector(":checked").value)`, tc.want)
		})
	}
}

// The totals of an invoice are right after Back, before anyone types.
func TestE2EChromeNavBackTotals(t *testing.T) {
	s := newFakeSite(t, nil)
	s.open("/invoices")
	s.js(`$("[name='lines.0.qty']").value = "42"`)
	s.click(`nav a[href="/about"]`)
	s.js(`globalThis.changes = 0; addEventListener("weft:change", () => { changes++; globalThis.first ??= $("[name='lines.0.qty']").value; })`)
	s.move(-1)
	s.want("Back", `[$("[name='lines.0.qty']").value, $("#total-quantity").textContent, first, changes]`, "42,42,42,1")
	noProblems(t, s.Browser, "totals")
}

func TestE2EChromeNavFilesStay(t *testing.T) {
	var got []string
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		invalid, status := "", 200
		if r.Method == "POST" {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
			}
			got = nil
			for _, name := range []string{"one", "many", "bad"} {
				for _, f := range r.MultipartForm.File[name] {
					got = append(got, name+"="+f.Filename)
				}
			}
			switch r.FormValue("mode") {
			case "rows": // as for weft:add
			case "ok":
				http.Redirect(w, r, "/t/done", http.StatusSeeOther)
				return 0, ""
			default:
				invalid, status = ` aria-invalid="true"`, 422
			}
		}
		// The first form has the same address, but is another one.
		return status, `<h1>Files</h1><form method="post"><input type="file" name="one"></form>
			<form id="f" method="post" enctype="multipart/form-data"><input name="mode"` + invalid + `><input type="file" name="one"><input type="file" name="many" multiple>
			<input type="file" name="one"><input type="file" name="bad"` + invalid + `><button>Save</button></form><input type="file" name="many" form="f">`
	})
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"a", "b", "c", "d"} {
		paths = append(paths, filepath.Join(dir, name))
		if err := os.WriteFile(paths[len(paths)-1], []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const state = `[...document.querySelectorAll("[type=file]")].map((e) => [...e.files].map((f) => f.name).join("+"))`
	s.open("/t/files")
	choose := func() {
		s.Run(chromedp.SetUploadFiles("#f [name=many]", paths[:2], chromedp.ByQuery),
			chromedp.SetUploadFiles(`#f [name=one] ~ [name=one]`, paths[2:3], chromedp.ByQuery),
			chromedp.SetUploadFiles("#f [name=bad]", paths[3:], chromedp.ByQuery),
			chromedp.SetUploadFiles("h1 ~ [name=many]", paths[3:], chromedp.ByQuery))
	}
	choose()
	s.js(`globalThis.old = $("#f")`)
	s.click("#f button")
	s.want("after a mistake", `$("#f") !== old && `+state, ",,a+b,c,,d")
	s.js(`$("[name=mode]").value = "ok"`)
	s.click("#f button")
	s.want("sent", `$("h1").textContent`, "Files")
	if want := []string{"one=c", "many=a", "many=b", "many=d"}; !slices.Equal(got, want) {
		t.Errorf("sent the files %q, want %q", got, want)
	}

	s.open("/t/files")
	choose()
	s.js(`$("[name=mode]").value = "rows"`)
	s.click("#f button")
	s.want("after weft:add by request", state, ",,,,,")
	noProblems2(t, s.Browser)
}

// noProblems2 ignores that Chrome logs answers with an error status.
func noProblems2(t *testing.T, b *navtest.Browser) {
	t.Helper()
	for _, p := range b.Problems() {
		if !strings.Contains(p, "422") {
			t.Error(p)
		}
	}
}

// A page with 2,000 fields must not make a click slower by more than 5 ms.
func TestE2EChromeNavManyFields(t *testing.T) {
	s := newFakeSite(t, func(w http.ResponseWriter, r *http.Request) (int, string) {
		if r.URL.Path == "/t/b" {
			return 200, `<h1>b</h1>`
		}
		var b strings.Builder
		b.WriteString(`<h1>a</h1><a id="b" href="/t/b">b</a><form id="f">`)
		for i := range 500 {
			fmt.Fprintf(&b, `<input name="l.%d.a"><textarea name="l.%[1]d.b"></textarea><input type="checkbox" name="l.%[1]d.c"><select name="l.%[1]d.d"><option selected>1<option>2<option>3</select>`, i)
		}
		return 200, b.String() + `</form>`
	})
	s.Run(emulation.SetDeviceMetricsOverride(800, 600, 1, false))
	fill := `for (const e of $("#f").elements) e.type === "checkbox" ? e.checked = true : e.options ? e.selectedIndex = 2 : e.value = "text";`
	// Each time in a new document, as the code is not compiled yet when people click. The
	// names of the functions are minified. Before the page changes, nav.js calls keep().
	var ms []float64
	for range 9 {
		s.open("/t/a")
		s.js(fill)
		var took float64
		s.Eval(`import(performance.getEntriesByType("resource").find((e) => e.name.includes("/chunks/fields-")).name).then((m) => {
			const keep = Object.values(m).find((f) => /\.size/.test(f)), t = performance.now();
			keep("test");
			return performance.now() - t;
		})`, &took)
		ms = append(ms, took)
	}
	slices.Sort(ms)
	t.Logf("keeping 2,000 changed fields takes %.1f ms, at most %.1f ms", ms[len(ms)/2], ms[len(ms)-1])
	if ms[len(ms)/2] > 20 { // 5 on a usual computer; the ones for CI are slow
		t.Errorf("keeping 2,000 fields takes %.1f ms", ms[len(ms)/2])
	}
	s.click("#b")
	s.move(-1)
	s.want("all are back", `[...$("#f").elements].filter((e) => e.type === "checkbox" ? e.checked : e.options ? e.selectedIndex === 2 : e.value === "text").length`, "2000")
}
