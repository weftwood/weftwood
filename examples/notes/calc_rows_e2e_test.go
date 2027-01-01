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
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/internal/navtest"
)

// calcRowsApp has outputs in the rows of its forms, and outputs with data of the page.
var calcRowsApp = map[string]string{
	// Each function returns every value that it got, as one exact text.
	"show/show.go": `package show

import (
	"strconv"
	"strings"
)

type Item struct {
	Name  string #json:"n"#
	Rate  float64
	Off   int
	On    bool
	Notes []string
}

type Data struct {
	Text  string
	Items []Item
	None  []Item
	Empty []string
}

//weft:shared
func Text(s string) string { return strconv.Itoa(len(s)) + ":" + s }

//weft:shared
func Texts(list []string) string {
	out := []string{}
	for _, s := range list {
		out = append(out, Text(s))
	}
	return "[" + strings.Join(out, ",") + "]"
}

//weft:shared
func Yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

//weft:shared
func Int(n int) string { return "i" + strconv.Itoa(n) }

// Float writes a float as an integer times a power of 2.
//
//weft:shared
func Float(f float64) string {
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
func Items(list []Item) string {
	out := []string{}
	for _, item := range list {
		out = append(out, Text(item.Name)+" "+Float(item.Rate)+" "+Int(item.Off)+" "+Yes(item.On)+" "+Texts(item.Notes))
	}
	return "<" + strings.Join(out, ";") + ">"
}

//weft:shared
func All(text string, items, none []Item, empty []string) string {
	return Text(text) + Items(items) + Items(none) + Texts(empty)
}
`,
	"app/page.weft": `package app

import (
	"net/http"
	"strconv"
	"strings"

	"fixture/show"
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

type Extra struct {
	Text string
	N    int64
}

type Form struct {
	N      int
	Lines  []Line  #name:"items" minrows:"1" maxrows:"4"#
	Extras []Extra #name:"item" maxrows:"3"#
}

type Data struct {
	Page show.Data
	Tax  int
}

func load(_ *http.Request, _ Params) (Data, error) {
	return Data{show.Data{
		Text:  "2000000010 \"<&>' </output> \r\n\u2028 \U0001F600 \x00",
		Items: []show.Item{{Name: "2000000012", Rate: 0.1, Off: -5, On: true, Notes: []string{"a"}}, {Name: "x", Rate: 1e21}, {Rate: 5e-324}},
		Empty: []string{},
	}, 2000000011}, nil
}

func action(_ *http.Request, _ Params, _ Form, errs *route.FormErrors) error {
	errs.SetForm("Never saved.")
	return nil
}

//weft:shared
func Row(line Line) string {
	return strings.Join([]string{"{", show.Text(line.Name), show.Text(line.Memo), show.Int(line.Qty), show.Float(line.Price),
		show.Int(int(line.Count)), show.Text(line.Size), show.Texts(line.Tags), show.Yes(line.Paid), "}"}, " ")
}

//weft:shared
func Everything(line Line, lines []Line, items []show.Item, text string, tax int) string {
	out := []string{Row(line)}
	for _, other := range lines {
		out = append(out, Row(other))
	}
	return strings.Join(out, " ") + show.Items(items) + show.Text(text) + strconv.Itoa(tax)
}

//weft:shared
func ExtraRow(extra Extra, n, tax int) string {
	return show.Text(extra.Text) + " " + show.Int(int(extra.N)) + " " + show.Int(n) + " " + show.Int(tax)
}

//weft:shared
func Same(s string) string { return s }

component ExtraFields(row FormExtrasRow, form FormState, tax int) {
	<output weft:calc={ExtraRow(row.Values, form.Values.N, tax)}></output>
	<input weft:field={row.Text} aria-label="a">
	<input weft:field={row.N} aria-label="a">
}

component Page(data Data, form FormState) {
	<form method="post" action={form.URL} id="all">
		<input weft:field={form.Fields.N} aria-label="a">
		for i, row := range form.Fields.Lines.Rows {
			<div>
				<output weft:calc={Row(row.Values)}></output>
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
				if data.Tax > 0 {
					<p><output weft:calc={Everything(row.Values, form.Values.Lines, data.Page.Items, data.Page.Text, data.Tax)}></output></p>
				}
				<output weft:calc={Same(row.Values.Name)}></output>
				<output>{i + 1}</output>
				<button weft:remove={row}>Remove {i + 1}</button>
			</div>
		}
		<button weft:add={form.Fields.Lines}>Add</button>
		for i, row := range form.Fields.Extras.Rows {
			<p>
				<ExtraFields row={row} form={form} tax={data.Tax} />
				<button weft:remove={row}>Remove {i + 1}</button>
			</p>
		}
		<button weft:add={form.Fields.Extras}>Add</button>
		<output weft:calc={show.All(data.Page.Text, data.Page.Items, data.Page.None, data.Page.Empty)}></output>
	</form>
}
`,
	"pricing/pricing.go": `package pricing

type Line struct {
	Cents int
	Qty   int
}

type Rates struct {
	Percent int
	Names   []string
}

//weft:shared
func Tax(cents, qty int, rates Rates) int { return cents * qty * (100 + rates.Percent) / 100 }
`,
	"parts/order.weft": `package parts

import "fixture/pricing"

type Line struct {
	Cents int
	Qty   int #name:"quantity"#
}

//weft:form
type OrderForm struct {
	Note  string
	Lines []Line #minrows:"1" maxrows:"9"#
}

//weft:shared
func Count(line Line, lines []Line) int { return line.Qty * 100 + len(lines) }

component LineFields(Row OrderFormLinesRow, Rates pricing.Rates) {
	<input weft:field={Row.Cents} aria-label="Cents">
	<input weft:field={Row.Qty} aria-label="Quantity">
	<output weft:calc={pricing.Tax(Row.Values.Cents, Row.Values.Qty, Rates)}></output>
}

component Order(Form OrderFormState, Rates pricing.Rates) {
	<form method="post" action={Form.URL}>
		<input weft:field={Form.Fields.Note} aria-label="Note">
		for _, row := range Form.Fields.Lines.Rows {
			<div>
				<output weft:calc={Count(row.Values, Form.Values.Lines)}></output>
				<LineFields Row={row} Rates={Rates} />
				<button weft:remove={row}>Remove</button>
			</div>
		}
		<button weft:add={Form.Fields.Lines}>Add</button>
		<button type="submit">Save</button>
	</form>
}
`,
	"app/two/page.weft": `package app

import (
	"net/http"
	"strconv"

	"fixture/parts"
	"fixture/pricing"
	"github.com/weftwood/weftwood/route"
)

type (
	Form      = parts.OrderForm
	OtherForm = parts.OrderForm
)

type Data struct{ Rates pricing.Rates }

func load(r *http.Request, _ Params) (Data, error) {
	n, _ := strconv.Atoi(r.URL.Query().Get("percent"))
	data := Data{pricing.Rates{Percent: n}}
	if r.URL.Query().Has("bad") {
		data.Rates.Names = []string{"a\xff"}
	}
	if r.URL.Query().Has("large") {
		data.Rates.Percent = 1 << 53
	}
	return data, nil
}

func action(_ *http.Request, _ Params, _ Form, errs *route.FormErrors) error {
	errs.SetForm("No.")
	return nil
}

func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }

component Page(data Data, form FormState, otherForm OtherFormState) {
	<a href="/two?percent=50">More</a>
	<parts.Order Form={form} Rates={data.Rates} />
	<parts.Order Form={otherForm.WithInitial(parts.OrderForm{Lines: []parts.Line{{Cents: 200, Qty: 1}, {Cents: 300, Qty: 2}, {Cents: 400, Qty: 3}}})} Rates={data.Rates} />
}
`,
	"app/live.go": `package app

import (
	"context"
	"sync/atomic"

	"fixture/pricing"
	"github.com/weftwood/weftwood/route"
)

var percent atomic.Int64

var liveRates = route.NewLive("rates", func(context.Context, struct{}) (pricing.Rates, error) {
	return pricing.Rates{Percent: int(percent.Load())}, nil
})
`,
	"app/bump/page.weft": `package app

import "net/http"

type Data struct{}

func load(_ *http.Request, _ Params) (Data, error) {
	percent.Add(10)
	liveRates.Changed(struct{}{})
	return Data{}, nil
}

component Page(data Data) {
	<p>Done</p>
}
`,
	"app/live/page.weft": `package app

import (
	"net/http"

	"fixture/parts"
	"fixture/pricing"
	"github.com/weftwood/weftwood/route"
)

type Form struct {
	Cents int
	Qty   int
}

type OtherForm = parts.OrderForm

type Data struct{ Rates route.Live[pricing.Rates] }

func load(r *http.Request, _ Params) (Data, error) {
	rates, err := liveRates.Get(r, struct{}{})
	return Data{rates}, err
}

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }

component Page(data Data, form FormState, otherForm OtherFormState) {
	<button type="button" data-weft-pause="live">Pause</button>
	<form method="post" action={form.URL} id="tax">
		<input weft:field={form.Fields.Cents} aria-label="Cents">
		<input weft:field={form.Fields.Qty} aria-label="Quantity">
		live rates := data.Rates {
			<b id="percent">{rates.Percent}</b>
			<output weft:calc={pricing.Tax(form.Values.Cents, form.Values.Qty, rates)}></output>
		}
	</form>
	live rates := data.Rates {
		<parts.Order Form={otherForm} Rates={rates} />
	}
}
`,
	"app/shadow/page.weft": `package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Line struct{ Cents int }

type Form struct {
	Cents int
	Lines []Line #minrows:"2"#
}

type Data struct {
	Cents int
	List  []Line
}

func load(_ *http.Request, _ Params) (Data, error) { return Data{1, []Line{{20}, {30}}}, nil }

func action(_ *http.Request, _ Params, _ Form, _ *route.FormErrors) error { return nil }

//weft:shared
func Two(a, b int) int { return a*1000 + b }

component Page(data Data, form FormState) {
	<form method="post" action={form.URL}>
		<input weft:field={form.Fields.Cents} aria-label="Cents">
		<output weft:calc={Two(form.Values.Cents, data.Cents)}></output>
		for _, data := range data.List {
			<output weft:calc={Two(form.Values.Cents, data.Cents)}></output>
		}
		for _, form := range form.Fields.Lines.Rows {
			<input weft:field={form.Cents} aria-label="Cents">
			<output weft:calc={Two(form.Values.Cents, data.Cents)}></output>
		}
	</form>
}
`,
}

func init() {
	for _, name := range []string{"weft.json", "app.css", "main.go", "app/layout.weft"} {
		calcRowsApp[name] = rowsApp[name]
	}
}

// All outputs show what the Go functions return for the form that the browser sends.
func TestE2EChromeCalcRowsLikeServer(t *testing.T) {
	answers := make(chan string, 1)
	srv, page, b := startFixture(t, calcRowsApp, func(next http.Handler) http.Handler {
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
	blank := regexp.MustCompile(`(?s)<template.*?</template>`)
	shown := regexp.MustCompile(`(?s)<output[^>]*>(.*?)</output>`)
	integers := regexp.MustCompile(`\bi(-?\d+)`)
	texts := []string{"", "", " ", "1", "42", "-7", "2", "1e2", "5.0", "5.5", "-0", "0.1", "1e400", "007", "5.", "0x10", "Infinity", "NaN",
		"2000000010", "2000000013", "9007199254740991", "9007199254740993", "9223372036854775808", "1.7976931348623157e308", "4.9e-324",
		"a b", "é😀\u2028", "<b>&amp;\"'</output>", "one\ntwo\r\nthree\rfour", "\n", "lines.0.name"}
	b.Load(page)
	b.Mark()
	b.Eval(`{
		globalThis.form = document.querySelector("#all");
		globalThis.sink = document.createElement("iframe");
		sink.name = "sink";
		document.body.append(sink);
		globalThis.controls = (s) => [...document.querySelectorAll("#all " + s)].filter((e) => !e.closest("[hidden]"));
		globalThis.outputs = () => [...document.querySelectorAll("output")].map((o) => o.textContent);
		globalThis.play = async ({ op, at, text }) => {
			const pick = (list) => list[at % list.length];
			if (op === "type") {
				const e = pick(controls("textarea, input:not([type=checkbox],[type=radio],[type=submit])"));
				if (e.type === "number") e.type = "text";
				e.value = text;
				e.dispatchEvent(new Event("input", { bubbles: true }));
			}
			if (op === "tick") pick(controls("[type=checkbox],[type=radio]")).click();
			if (op === "add") pick(controls("[value^='add:']")).click();
			if (op === "remove") pick(controls("[value^='remove:']")).click();
			if (op === "reset") { form.reset(); await new Promise((r) => setTimeout(r)); }
			return outputs();
		};
	}`, nil)
	rng := rand.New(rand.NewPCG(8, 13))
	ops := []string{"type", "type", "type", "type", "type", "tick", "add", "add", "remove"}
	const steps = 400
	sizes, empty, kinds := map[int]int{}, 0, map[string]int{}
	for i := range steps {
		step := rowsStep{ops[rng.IntN(len(ops))], rng.IntN(1000), texts[rng.IntN(len(texts))]}
		if rng.IntN(40) == 0 {
			step.Op = "reset"
		}
		kinds[step.Op]++
		arg, _ := json.Marshal(step)
		var got []string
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
		var want []string
		for _, match := range shown.FindAllStringSubmatch(blank.ReplaceAllString(answer, ""), -1) {
			text := html.UnescapeString(match[1])
			// Shared functions have an error in the browser for these, and none in Go.
			if slices.ContainsFunc(integers.FindAllStringSubmatch(text, -1), func(n []string) bool {
				v, err := strconv.Atoi(n[1])
				return err != nil || v > 1<<53-1 || v < -(1<<53-1)
			}) {
				text = ""
				empty++
			}
			want = append(want, text)
		}
		sizes[len(want)]++
		if !slices.Equal(got, want) {
			t.Fatalf("step %d, %s:\nthe page has  %q\nthe server has %q", i, arg, got, want)
		}
	}
	t.Logf("%d steps %v, outputs on the page %v, %d of them with an integer beyond 2^53", steps, kinds, sizes, empty)
	if empty == 0 || len(sizes) < 12 || len(kinds) != 5 {
		t.Error("the steps leave out too much")
	}
	for _, p := range b.Problems() {
		if !strings.Contains(p, "2^53") {
			t.Error(p)
		}
	}
}

// outputs returns the texts of the outputs, with a | between two forms.
func outputs(b *navtest.Browser) (got string) {
	b.Eval(`[...document.querySelectorAll("form")].map((f) => [...f.querySelectorAll("output")].map((o) => o.textContent).join(" ")).join(" | ")`, &got)
	return got
}

func typeIn(b *navtest.Browser, form int, name, value string) {
	b.Eval(fmt.Sprintf(`{ const e = document.querySelectorAll("form")[%d].querySelector('[name=%q]'); e.focus(); e.value = %q; e.dispatchEvent(new Event("input", { bubbles: true })); }`, form, name, value), nil)
}

func TestE2EChromeCalcRowsPages(t *testing.T) {
	srv, page, b := startFixture(t, calcRowsApp, func(h http.Handler) http.Handler { return h })
	check := func(step, want string) {
		t.Helper()
		if got := outputs(b); got != want {
			t.Fatalf("%s: %q, want %q", step, got, want)
		}
	}
	press := func(form int, value string) {
		t.Helper()
		b.Eval(fmt.Sprintf(`document.querySelectorAll("form")[%d].querySelector('[value=%q]').click()`, form, value), nil)
	}

	// Two forms of another package. Each row has its count with the number of rows, and
	// its price with tax.
	b.Load(page + "two?percent=10")
	b.Mark()
	check("a new page", "1 0 | 103 220 203 660 303 1320")
	press(1, "add:lines")
	check("a new row", "1 0 | 104 220 204 660 304 1320 4 0")
	typeIn(b, 1, "lines.3.cents", "100")
	typeIn(b, 1, "lines.3.quantity", "4")
	check("typing in the new row", "1 0 | 104 220 204 660 304 1320 404 440")
	press(1, "remove:lines:3")
	check("without the last row", "1 0 | 103 220 203 660 303 1320")
	press(1, "remove:lines:1")
	check("without the middle row", "1 0 | 102 220 302 1320")
	typeIn(b, 1, "lines.1.cents", "1000")
	check("typing in the row that moved up", "1 0 | 102 220 302 3300")
	press(1, "remove:lines:0")
	check("without the first row", "1 0 | 301 3300")
	typeIn(b, 0, "lines.0.quantity", "2")
	typeIn(b, 0, "lines.0.cents", "50")
	check("typing in the other form", "201 110 | 301 3300")
	if srv.Posts() != 0 || !b.Marked() {
		t.Fatalf("%d requests", srv.Posts())
	}

	// The same page with other data.
	b.Do(chromedp.Click(`a[href="/two?percent=50"]`, chromedp.ByQuery))
	b.WaitJS(`location.search === "?percent=50"`)
	check("a link", "1 0 | 103 300 203 900 303 1800")
	press(0, "add:lines")
	typeIn(b, 0, "lines.1.quantity", "2")
	typeIn(b, 0, "lines.1.cents", "50")
	check("typing after the link", "2 0 202 150 | 103 300 203 900 303 1800")
	if !b.Marked() {
		t.Fatal("the browser loaded a page")
	}
	b.Do(chromedp.Click(`form button[type=submit]`, chromedp.ByQuery))
	check("an answer with an error", "2 0 202 150 | 103 300 203 900 303 1800")
	// An answer with other data: this address has no percent.
	b.Eval(`document.querySelector("form").setAttribute("action", "/two"); true`, nil)
	b.Do(chromedp.Click(`form button[type=submit]`, chromedp.ByQuery))
	check("an answer with other data", "2 0 202 100 | 103 200 203 600 303 1200")
	if srv.Posts() != 2 {
		t.Fatalf("%d requests, want 2", srv.Posts())
	}
	noProblems(t, b, "two forms")

	// Each name has its innermost meaning.
	b.Load(page + "shadow")
	check("names", "1 20 30 1 1")
	typeIn(b, 0, "cents", "5")
	typeIn(b, 0, "lines.1.cents", "7")
	check("typing with names in names", "5001 5020 5030 1 7001")
	noProblems(t, b, "names")

	// What browsers cannot have stops the page, as it does for an island.
	for query, status := range map[string]int{"percent=1": 200, "bad": 500, "large": 500} {
		resp, err := http.Get(page + "two?" + query)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("%s: status %d, want %d", query, resp.StatusCode, status)
		}
	}
}

// After an update, an output has the new data and what people typed.
func TestE2EChromeCalcLive(t *testing.T) {
	srv, page, b := startFixture(t, calcRowsApp, func(h http.Handler) http.Handler { return h })
	check := func(step, want string) {
		t.Helper()
		if got := outputs(b); got != want {
			t.Fatalf("%s: %q, want %q", step, got, want)
		}
	}
	bump := func(percent int) {
		t.Helper()
		b.Eval(`fetch("/bump").then((r) => r.ok)`, nil)
		b.WaitJS(fmt.Sprintf(`document.querySelector("#percent").textContent === "%d"`, percent))
	}
	b.Load(page + "live")
	b.Mark()
	b.WaitJS(`document.documentElement.dataset.weftLive === "on"`)
	check("a new page", "0 | 1 0")
	typeIn(b, 1, "lines.0.cents", "1000")
	typeIn(b, 1, "lines.0.quantity", "2")
	typeIn(b, 0, "qty", "3")
	typeIn(b, 0, "cents", "100")
	check("typing", "300 | 201 2000")
	// The outputs never show the text of the server, which has no values.
	b.Eval(`globalThis.seen = []; const note = () => { seen.push([...document.querySelectorAll("output")].map((o) => o.textContent).join(" ")); requestAnimationFrame(note); }; note()`, nil)
	bump(10)
	check("an update", "330 | 201 2200")
	bump(20)
	check("another update", "360 | 201 2400")
	var seen []string
	b.Eval(`[...new Set(seen)]`, &seen)
	for _, s := range seen {
		if s != "300 201 2000" && s != "330 201 2200" && s != "360 201 2400" {
			t.Errorf("the page has shown %q", s)
		}
	}

	// A new row is a copy of the blank one, which has the new data, too.
	b.Eval(`document.querySelector("[value='add:lines']").click()`, nil)
	typeIn(b, 1, "lines.1.cents", "100")
	typeIn(b, 1, "lines.1.quantity", "1")
	check("a new row after an update", "360 | 202 2400 102 120")
	if srv.Posts() != 0 || !b.Marked() {
		t.Fatalf("%d requests", srv.Posts())
	}
	noProblems(t, b, "live")
}
