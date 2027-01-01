package main

import (
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/internal/navtest"
)

// calcApp has a page whose output shows every value that its function gets, and pages
// that use the same component of a package.
var calcApp = map[string]string{
	"app/page.weft": `package app

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Name  string
	Memo  string
	Qty   int     #name:"amount" min:"1"#
	Price float64 #min:"0.5"#
	Count uint
	Size  string
	Tags  []string
	Paid  bool
}

type Form struct {
	Text  string
	Memo  string #name:"the-memo"#
	Mode  string
	Size  string
	On    bool
	N     int #min:"3"#
	Big   int64
	U     uint
	F     float64
	Twice string
	Pair  int
	Gone  int
	Tags  []string
	Many  []string
	Lines []Line #name:"items" maxrows:"4"#
}

func action(_ *http.Request, _ Params, _ Form, errs *route.FormErrors) error {
	errs.SetForm("Never saved.")
	return nil
}

//weft:shared
func quoted(s string) string { return strconv.Itoa(len(s)) + ":" + s }

//weft:shared
func quotedAll(list []string) string {
	out := []string{}
	for _, s := range list {
		out = append(out, quoted(s))
	}
	return "[" + strings.Join(out, ",") + "]"
}

//weft:shared
func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

//weft:shared
func number(n int) string { return "i" + strconv.Itoa(n) }

// exact writes a float as an integer times a power of 2.
//
//weft:shared
func exact(f float64) string {
	if f == 0 {
		if 1/f < 0 {
			return "-0"
		}
		return "0"
	}
	sign, e := "", 0
	if f < 0 {
		sign, f = "-", -f
	}
	for f < 4503599627370496 {
		f = f * 2
		e--
	}
	for f >= 9007199254740992 {
		f = f / 2
		e++
	}
	return sign + strconv.Itoa(int(f)) + "p" + strconv.Itoa(e)
}

//weft:shared
func Show(form Form) string {
	out := []string{
		quoted(form.Text), quoted(form.Memo), quoted(form.Mode), quoted(form.Size), yes(form.On),
		number(form.N), number(int(form.Big)), number(int(form.U)), exact(form.F),
		quoted(form.Twice), number(form.Pair), number(form.Gone), quotedAll(form.Tags), quotedAll(form.Many),
	}
	for _, line := range form.Lines {
		out = append(out, "{", quoted(line.Name), quoted(line.Memo), number(line.Qty), exact(line.Price),
			number(int(line.Count)), quoted(line.Size), quotedAll(line.Tags), yes(line.Paid), "}")
	}
	return strings.Join(out, " ")
}

component Page(form FormState) {
	<a href="/two">Two</a>
	<output id="show" form="all" weft:calc={Show(form.Values)}></output>
	<form method="post" action={form.URL} id="all">
		<input weft:field={form.Fields.Text} aria-label="a">
		<textarea weft:field={form.Fields.Memo} aria-label="a"></textarea>
		<select weft:field={form.Fields.Mode} aria-label="a">
			for _, mode := range ([]string{"", "one", "two words", "<b>&amp;"}) {
				<option value={mode} selected={form.Fields.Mode.HasValue(mode)}>{mode}</option>
			}
		</select>
		for _, size := range ([]string{"s", "m"}) {
			<input type="radio" name="size" value={size} checked={form.Fields.Size.HasValue(size)} aria-label="a">
		}
		<input weft:field={form.Fields.On} aria-label="a">
		<input weft:field={form.Fields.N} aria-label="a">
		<input weft:field={form.Fields.Big} aria-label="a">
		<input weft:field={form.Fields.U} aria-label="a">
		<input weft:field={form.Fields.F} aria-label="a">
		<input name="twice" aria-label="a">
		<input name="twice" aria-label="a" disabled>
		<input name="pair" value="7" aria-label="a">
		<input name="pair" aria-label="a" disabled>
		for _, tag := range ([]string{"x", "", "y z"}) {
			<input type="checkbox" name="tags" value={tag} aria-label="a">
		}
		<select name="many" multiple aria-label="a">
			<option value="1">1</option>
			<option value="2">2</option>
			<option value="3">3</option>
		</select>
		for i, row := range form.Fields.Lines.Rows {
			<div>
				<input weft:field={row.Name} aria-label="a">
				<textarea weft:field={row.Memo} aria-label="a"></textarea>
				<input weft:field={row.Qty} aria-label="a">
				<input weft:field={row.Price} aria-label="a">
				<input weft:field={row.Count} aria-label="a">
				for _, size := range ([]string{"s", "m"}) {
					<input type="radio" name={"items." + strconv.Itoa(i) + ".size"} value={size} checked={row.Size.HasValue(size)} aria-label="a">
				}
				for _, tag := range ([]string{"x", "y"}) {
					<input type="checkbox" name={"items." + strconv.Itoa(i) + ".tags"} value={tag} checked={row.Tags.HasValue(tag)} aria-label="a">
				}
				<input weft:field={row.Paid} aria-label="a">
				<button weft:remove={row}>Remove {i + 1}</button>
			</div>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
		<input type="file" name="ignored" aria-label="a">
	</form>
}
`,
	"pricing/pricing.go": `package pricing

import "strconv"

type Line struct {
	Cents int
	Qty   int
}

//weft:shared
func Total(cents, qty []int) int {
	sum := 0
	for i, c := range cents {
		sum += c * qty[i]
	}
	return sum
}

//weft:shared
func Dollars(cents int, sign string) string {
	rest := strconv.Itoa(cents % 100)
	if len(rest) < 2 {
		rest = "0" + rest
	}
	return sign + strconv.Itoa(cents/100) + "." + rest
}
`,
	"parts/form.weft": `package parts

type Line struct {
	Cents int
	Qty   int #name:"quantity"#
}

//weft:form
type OrderForm struct {
	Note  string
	Extra int
	Lines []Line #minrows:"2"#
}
`,
	"parts/sum.go": `package parts

import "fixture/pricing"

//weft:shared
func Sum(lines []Line) int {
	cents := []int{}
	qty := []int{}
	for _, line := range lines {
		cents = append(cents, line.Cents)
		qty = append(qty, line.Qty)
	}
	return pricing.Total(cents, qty)
}
`,
	"parts/bold.weft": `package parts

//weft:shared
func Bold(note string) string { return "<b>" + note + "</b>" }
`,
	"parts/order.weft": `package parts

import "fixture/pricing"

component Order(Form OrderFormState) {
	<form method="post" action={Form.URL}>
		<input weft:field={Form.Fields.Note} aria-label="Note">
		<input weft:field={Form.Fields.Extra} aria-label="Extra">
		for _, row := range Form.Fields.Lines.Rows {
			<input weft:field={row.Cents} aria-label="Cents">
			<input weft:field={row.Qty} aria-label="Quantity">
		}
		<output class="total" weft:calc={pricing.Dollars(Sum(Form.Values.Lines), "$")}></output>
		<output class="note" weft:calc={Bold(Form.Values.Note)}></output>
		<output class="extra" weft:calc={Same(Form.Values.Extra)}></output>
		<button type="reset">Reset</button>
		<button type="submit">Save</button>
	</form>
}

//weft:shared
func Same(n int) int { return n }
`,
	"app/two/page.weft": `package app

import (
	"net/http"

	"fixture/parts"
	"github.com/weftwood/weftwood/route"
)

type (
	Form      = parts.OrderForm
	OtherForm = parts.OrderForm
)

func action(_ *http.Request, _ Params, _ Form, errs *route.FormErrors) error {
	errs.SetForm("No.")
	return nil
}

func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }

component Page(form FormState, otherForm OtherFormState) {
	<a href="/again">Again</a>
	<a href="/plain">Plain</a>
	<parts.Order Form={form.WithInitial(parts.OrderForm{Note: "a & <i>", Lines: []parts.Line{{Cents: 250, Qty: 3}, {Cents: 5, Qty: 1}}})} />
	<parts.Order Form={otherForm} />
}
`,
	"app/again/page.weft": `package app

import (
	"net/http"

	"fixture/parts"
	"github.com/weftwood/weftwood/route"
)

type Form = parts.OrderForm

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

component Page(form FormState) {
	<a href="/two">Two</a>
	<parts.Order Form={form} />
}
`,
	"app/inner/page.weft": `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct{ Qty int }

type Form struct{ Lines []Line }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

//weft:shared
func Sum(lines []Line) int {
	sum := 0
	for _, line := range lines {
		sum += line.Qty
	}
	return sum
}

component Grand(form FormState) {
	<b>of <output weft:calc={Sum(form.Values.Lines)}></output></b>
}

component Page(form FormState) {
	<form method="post" action={form.URL}>
		for i, row := range form.Fields.Lines.Rows {
			<p>
				<input weft:field={row.Qty} aria-label="Quantity">
				<Grand form={form} />
				<button weft:remove={row}>Remove {i + 1}</button>
			</p>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
	</form>
}
`,
	"app/plain/page.weft": `package app

component Page() {
	<a href="/two">Two</a>
	<a href="/again">Again</a>
}
`,
}

func init() {
	for _, name := range []string{"weft.json", "app.css", "main.go", "app/layout.weft"} {
		calcApp[name] = rowsApp[name]
	}
}

// The output shows what the Go function returns for the form that the browser sends.
func TestE2EChromeCalcLikeServer(t *testing.T) { calcLikeServer(t, calcApp, 700) }

func calcLikeServer(t *testing.T, app map[string]string, steps int) {
	answers := make(chan string, 1)
	srv, page, b := startFixture(t, app, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				next.ServeHTTP(w, r)
				return
			}
			r.Header.Del("Accept-Encoding")
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			maps.Copy(w.Header(), rec.Header())
			w.WriteHeader(rec.Code)
			w.Write(rec.Body.Bytes())
			answers <- rec.Body.String()
		})
	})
	shown := regexp.MustCompile(`(?s)<output id="show"[^>]*>(.*?)</output>`)
	integers := regexp.MustCompile(` i(-?\d+)`)
	texts := []string{"", " ", "1", "42", "-7", "2", "1e2", "5.0", "5.5", "-0", "0.1", "1e400", "-1e400", "1e-400", "007", ".5", "5.", "+5", "1e", "1E+2", " 5", "5 ", "0x10",
		"1_000", "Infinity", "NaN", "٣", "12.50e1", "1250e-2", "1250e-3", "0e99999999999999999999", "1e99999999999999999999", "5.00000000000000000001",
		"0.1e1", "9007199254740991", "9007199254740993", "-9007199254740993", "9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809",
		"18446744073709551615", "18446744073709551616", "1e19", "3.141592653589793238", "1.7976931348623157e308", "4.9e-324", "0.30000000000000004",
		"a b", "é😀\u2028", "<b>&amp;\"'", "one\ntwo\r\nthree\rfour", "\n", "a+b=c&d%20"}
	b.Load(page)
	b.Mark()
	b.Eval(`{
		globalThis.form = document.querySelector("#all");
		globalThis.sink = document.createElement("iframe");
		sink.name = "sink";
		document.body.append(sink);
		globalThis.controls = (s) => [...document.querySelectorAll("#all " + s)].filter((e) => !e.closest("[hidden]"));
		globalThis.play = async ({ op, at, text }) => {
			const pick = (list) => list[at % list.length];
			const say = (e) => { e.dispatchEvent(new Event("input", { bubbles: true })); e.dispatchEvent(new Event("change", { bubbles: true })); };
			let e;
			if (op === "type") {
				e = pick(controls("textarea, input:not([type=checkbox],[type=radio],[type=file],[type=submit])"));
				if (e.type === "number") e.type = "text";
				e.value = text;
				at % 2 ? say(e) : e.dispatchEvent(new Event("input", { bubbles: true }));
			}
			if (op === "tick") pick(controls("[type=checkbox],[type=radio]")).click();
			if (op === "choose") { e = pick(controls("option")); e.selected = !e.selected || !e.parentNode.multiple; say(e.parentNode); }
			if (op === "able") { e = pick(controls("[name=twice],[name=pair],[name=on][type=hidden]")); e.disabled = !e.disabled; say(form); }
			if (op === "add") controls("[value='add:items']")[0].click();
			if (op === "remove") controls("[value^='remove:items']")[at % 4]?.click();
			if (op === "reset") { form.reset(); await new Promise((r) => setTimeout(r)); }
			return document.querySelector("#show").textContent;
		};
	}`, nil)
	rng := rand.New(rand.NewPCG(3, 5))
	ops := []string{"type", "type", "type", "type", "type", "type", "type", "tick", "tick", "choose", "able", "add", "add", "remove"}
	empty, rows, kinds := 0, 0, map[string]int{}
	for i := range steps {
		step := rowsStep{ops[rng.IntN(len(ops))], rng.IntN(1000), texts[rng.IntN(len(texts))]}
		if rng.IntN(25) == 0 {
			step.Op = "reset"
		}
		kinds[step.Op]++
		arg, _ := json.Marshal(step)
		var got string
		b.Eval("play("+string(arg)+")", &got)
		if n := srv.Posts(); n != i || !b.Marked() {
			t.Fatalf("step %d, %s: %d requests, want none", i, arg, n-i)
		}
		b.Eval(`new Promise((done) => {
			sink.onload = () => done(true);
			form.target = "sink";
			HTMLFormElement.prototype.submit.call(form);
			form.removeAttribute("target");
		})`, nil)
		var answer string
		select {
		case answer = <-answers:
		case <-b.Ctx.Done():
			t.Fatalf("step %d, %s: the server got no form", i, arg)
		}
		match := shown.FindStringSubmatch(answer)
		if match == nil {
			t.Fatalf("step %d, %s: no output in the answer", i, arg)
		}
		want := html.UnescapeString(match[1])
		rows = max(rows, strings.Count(want, "{"))
		// Shared functions have an error in the browser for these, and none in Go.
		for _, n := range integers.FindAllStringSubmatch(want, -1) {
			if n, err := strconv.Atoi(n[1]); err != nil || n > 1<<53-1 || n < -(1<<53-1) {
				want = ""
				empty++
				break
			}
		}
		if got != want {
			t.Fatalf("step %d, %s:\nthe page has  %q\nthe server has %q", i, arg, got, want)
		}
	}
	t.Logf("%d steps %v, %d with an integer beyond 2^53, at most %d rows", steps, kinds, empty, rows)
	if empty == 0 || empty > steps/2 || rows != 4 || len(kinds) != 7 {
		t.Error("the steps leave out too much")
	}
	problems := b.Problems()
	for _, p := range problems {
		if !strings.Contains(p, "2^53") {
			t.Error(p)
		}
	}
	if len(problems) == 0 {
		t.Error("no error was reported for an integer beyond 2^53")
	}
}

// Two pages use the component of a package. They have no island and no rows that the
// browser changes.
func TestE2EChromeCalcPages(t *testing.T) {
	srv, page, b := startFixture(t, calcApp, func(h http.Handler) http.Handler { return h })
	check := func(b *navtest.Browser, step, want string) {
		t.Helper()
		var got string
		b.Eval(`[...document.querySelectorAll("form")].map((f) => [...f.querySelectorAll("output")].map((o) => o.textContent).join(" ")).join(" | ")`, &got)
		if got != want {
			t.Fatalf("%s: %s, want %s", step, got, want)
		}
	}
	typeIn := func(b *navtest.Browser, form int, name, value string) {
		t.Helper()
		b.Eval(fmt.Sprintf(`{ const e = document.querySelectorAll("form")[%d].querySelector('[name=%q]'); e.value = %q; e.dispatchEvent(new Event("input", { bubbles: true })); }`, form, name, value), nil)
	}
	scripts := func(b *navtest.Browser) (s string) {
		b.Eval(`[...document.querySelectorAll("script[src]")].map((s) => s.src).join(" ")`, &s)
		return s
	}
	b.Load(page + "plain")
	if s := scripts(b); strings.Contains(s, "weft-route-calc") {
		t.Errorf("a page without an output loads %s", s)
	}
	b.Load(page + "two")
	if s := scripts(b); !strings.Contains(s, "weft-route-calc") || strings.Contains(s, "weft-route-rows") {
		t.Errorf("the page loads %s", s)
	}
	b.Mark()
	const start = "$7.55 <b>a & <i></b> 0 | $0.00 <b></b> 0"
	check(b, "WithInitial", start)

	// Each output follows its own form, and is written only if it changes.
	b.Eval(`globalThis.writes = 0; new MutationObserver((l) => writes += l.length).observe(document.body, { subtree: true, childList: true, characterData: true })`, nil)
	typeIn(b, 1, "lines.0.cents", "1999")
	typeIn(b, 1, "lines.0.quantity", "1e1")
	check(b, "typing in the second form", "$7.55 <b>a & <i></b> 0 | $199.90 <b></b> 0")
	typeIn(b, 0, "note", "x")
	check(b, "typing in the first form", "$7.55 <b>x</b> 0 | $199.90 <b></b> 0")
	typeIn(b, 0, "note", "x")
	var writes int
	b.Eval(`new Promise((r) => setTimeout(() => r(writes)))`, &writes)
	if writes != 2 {
		t.Errorf("%d changes of the page, want 2", writes)
	}

	// One that fails is empty, and the others go on.
	typeIn(b, 0, "extra", "9007199254740993")
	typeIn(b, 0, "note", "y")
	check(b, "an integer beyond 2^53", "$7.55 <b>y</b>  | $199.90 <b></b> 0")
	if p := b.Problems(); len(p) == 0 || !strings.Contains(p[0], "2^53") {
		t.Errorf("problems %v", p)
	}
	typeIn(b, 0, "extra", "4")
	check(b, "a smaller integer", "$7.55 <b>y</b> 4 | $199.90 <b></b> 0")
	b.Run(chromedp.Click(`form button[type=reset]`, chromedp.ByQuery))
	b.WaitJS(`document.querySelector("output.note").textContent !== "<b>y</b>"`)
	check(b, "reset", "$7.55 <b>a & <i></b> 0 | $199.90 <b></b> 0")

	// Links and Back, without a new document.
	link := func(path string) {
		t.Helper()
		b.Do(chromedp.Click(`a[href="/`+path+`"]`, chromedp.ByQuery))
		b.WaitJS(`location.pathname === "/` + path + `"`)
	}
	link("again")
	check(b, "a link", "$0.00 <b></b> 0")
	typeIn(b, 0, "lines.1.cents", "5")
	typeIn(b, 0, "lines.1.quantity", "3")
	check(b, "typing after a link", "$0.15 <b></b> 0")
	link("two")
	check(b, "another link", start)
	link("plain")
	link("again")
	typeIn(b, 0, "note", "z")
	check(b, "a page after one without outputs", "$0.00 <b>z</b> 0")
	if !b.Marked() || srv.Posts() != 0 {
		t.Fatal("the browser loaded a page")
	}
	b.Load(page + "plain")
	b.Mark()
	link("two")
	check(b, "a link from a page without outputs", start)

	// The answer with an error has the values that people sent.
	typeIn(b, 0, "lines.0.cents", "100")
	typeIn(b, 0, "note", "sent")
	b.Do(chromedp.Click(`form button[type=submit]`, chromedp.ByQuery))
	check(b, "an answer with an error", "$3.05 <b>sent</b> 0 | $0.00 <b></b> 0")
	if srv.Posts() != 1 || !b.Marked() {
		t.Errorf("%d requests", srv.Posts())
	}
	noProblems(t, b, "pages")

	// A component in a row can show the total of all rows.
	b.Load(page + "inner")
	b.Mark()
	b.Eval(`const add = document.querySelector("[value^=add]"); add.click(); add.click()`, nil)
	check(b, "two rows", "0 0")
	typeIn(b, 0, "lines.0.qty", "3")
	typeIn(b, 0, "lines.1.qty", "4")
	check(b, "typing in a row", "7 7")
	b.Eval(`document.querySelector("[value^=remove]").click()`, nil)
	check(b, "one row", "4")
	if srv.Posts() != 1 || !b.Marked() {
		t.Errorf("%d requests", srv.Posts())
	}
	noProblems(t, b, "a component in a row")

	// After a full load, the browser fills in what people typed.
	plain := b.Tab(true)
	plain.Load(page + "again")
	plain.Run(chromedp.SendKeys(`[name=note]`, "kept", chromedp.ByQuery))
	for _, cached := range []bool{true, false} {
		// A window that the page has opened keeps the browser from storing it as it is.
		plain.Eval(fmt.Sprintf(`globalThis.old = 1; %t || void open("/plain", "other", "popup"); true`, cached), nil)
		plain.Eval(`setTimeout(() => document.querySelector('a[href="/two"]').click()); true`, nil)
		plain.WaitURL(page + "two")
		check(plain, "a link that loads the page", start)
		plain.Eval(`setTimeout(() => history.back()); true`, nil)
		plain.WaitURL(page + "again")
		plain.Settle()
		var note, kind string
		plain.Eval(`document.querySelector("[name=note]").value`, &note)
		plain.Eval(`String(globalThis.old)`, &kind)
		t.Logf("Back: %q, the same document: %s", note, kind)
		if note != "kept" || cached != (kind == "1") {
			t.Fatal("the browser did not go back as this test needs it")
		}
		check(plain, "Back", "$0.00 <b>kept</b> 0")
	}
	noProblems(t, b, "old values")
}

func TestE2EChromeInvoicesTotal(t *testing.T) {
	srv, server, b, _ := startNav(t)
	b.Load(server.URL + app.Path.Invoices())
	b.Mark()
	total := func(step, want string) {
		t.Helper()
		var got string
		b.Eval(`document.querySelector("#total-quantity").textContent`, &got)
		if got != want {
			t.Fatalf("%s: the total is %q, want %q", step, got, want)
		}
	}
	packs := func(step, want string) {
		t.Helper()
		var got string
		b.Eval(`[...document.querySelectorAll(".packs")].map((o) => o.textContent).join(",")`, &got)
		if got != want {
			t.Fatalf("%s: the packs are %q, want %q", step, got, want)
		}
	}
	total("a new form", "0")
	packs("a new form", "")
	keys := func(i int, text string) {
		b.Run(chromedp.SendKeys(fmt.Sprintf(`[name="lines.%d.qty"]`, i), text, chromedp.ByQuery))
	}
	keys(0, "4")
	total("typing", "4")
	packs("typing", "1 pack")
	b.Run(chromedp.Click(`[value="add:lines"]`, chromedp.ByQuery))
	total("a new row", "4")
	packs("a new row", "1 pack,")
	keys(1, "12")
	total("typing in the new row", "16")
	packs("typing in the new row", "1 pack,2 packs")
	b.Run(chromedp.Click(`[value="remove:lines:0"]`, chromedp.ByQuery))
	total("without the first row", "12")
	packs("without the first row", "2 packs")
	if srv.Posts() != 0 || !b.Marked() {
		t.Fatalf("%d requests", srv.Posts())
	}
	b.Eval(`document.querySelector("[data-weft-rows]").remove()`, nil) // so that the server adds the row
	b.Do(chromedp.Click(`[value="add:lines"]`, chromedp.ByQuery))
	total("a new row from the server", "12")
	packs("a new row from the server", "2 packs,")
	if srv.Posts() != 1 {
		t.Fatalf("%d requests, want 1", srv.Posts())
	}
	noProblems(t, b, "total")
}
