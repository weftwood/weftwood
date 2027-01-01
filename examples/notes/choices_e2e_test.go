package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/webtest"
)

const oddChoice = `a "b" & <c> 'ü'`

// choicesApp has a shared form twice on a page, with radio buttons, checkboxes and
// hidden fields that are bound to it, also in rows. The first field of a row is hidden
// and comes last in the markup.
var choicesApp = map[string]string{
	"parts/order.weft": `package parts

type Line struct {
	ID   int
	Gone bool
	Size string
	Tags []string
	Name string
}

//weft:form
type OrderForm struct {
	Ref    string
	Ticket string #required:"true"#
	Days   []string #required:"true"#
	Lines  []Line #minrows:"1" maxrows:"5"#
}

var Tickets = []string{"day", "a \"b\" & <c> 'ü'"}

component Order(Form OrderFormState) {
	<form method="post" action={Form.URL}>
		<input type="hidden" weft:field={Form.Fields.Ref}>
		<fieldset>
			<legend>Ticket</legend>
			for _, ticket := range Tickets {
				<label><input type="radio" weft:field={Form.Fields.Ticket} value={ticket}> {ticket}</label>
			}
			if Form.Fields.Ticket.Error() != "" {
				<p class="error" id={Form.Fields.Ticket.ErrorID()}>{Form.Fields.Ticket.Error()}</p>
			}
		</fieldset>
		<fieldset>
			<legend>Days</legend>
			for _, day := range ([]string{"Mon", "Tue"}) {
				<label><input type="checkbox" weft:field={Form.Fields.Days} value={day}> {day}</label>
			}
			if Form.Fields.Days.Error() != "" {
				<p class="error" id={Form.Fields.Days.ErrorID()}>{Form.Fields.Days.Error()}</p>
			}
		</fieldset>
		for i, row := range Form.Fields.Lines.Rows {
			<fieldset data-row={i}>
				<legend>Line {i + 1}</legend>
				<label for={row.Name.ID()}>Name {i + 1}</label>
				<input weft:field={row.Name}>
				for _, size := range ([]string{"", "s", "m"}) {
					<label><input type="radio" weft:field={row.Size} value={size}> Size {size}</label>
				}
				for _, tag := range ([]string{"x", "y"}) {
					<label><input type="checkbox" weft:field={row.Tags} value={tag}> Tag {tag}</label>
				}
				<button weft:remove={row}>Remove line {i + 1}</button>
				<input type="hidden" weft:field={row.Gone}>
				<input type="hidden" weft:field={row.ID}>
			</fieldset>
		}
		<button weft:add={Form.Fields.Lines}>Add line</button>
		<button type="submit">Save</button>
	</form>
}
`,
	"app/page.weft": `package app

import (
	"fmt"
	"net/http"

	"fixture/parts"
	"github.com/weftwood/weftwood/route"
)

type (
	Form      = parts.OrderForm
	OtherForm = parts.OrderForm
)

var saved string

type Data struct{ Saved string }

func load(*http.Request, Params) (Data, error) { return Data{saved}, nil }

func action(_ *http.Request, _ Params, form Form, _ *route.FormErrors) error {
	saved = fmt.Sprintf("%s|%s|%v|%v", form.Ref, form.Ticket, form.Days, form.Lines)
	return nil
}

func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }

component Page(data Data, form FormState, otherForm OtherFormState) {
	<parts.Order Form={form.WithInitial(Form{Ref: "a \"b\" & <c> 'ü'", Lines: []parts.Line{{ID: 7, Gone: true, Size: "s"}, {ID: 8}}})} />
	<parts.Order Form={otherForm.WithInitial(OtherForm{Ticket: "day"})} />
	<pre id="saved">{data.Saved}</pre>
}
`,
}

func init() {
	for _, name := range []string{"weft.json", "app.css", "main.go", "app/layout.weft"} {
		choicesApp[name] = rowsApp[name]
	}
}

func TestE2EChromeChoices(t *testing.T) {
	srv, page, b := startFixture(t, choicesApp, func(h http.Handler) http.Handler { return h })
	t.Run("like the server", func(t *testing.T) {
		compareRows(t, srv, b, page, 12, []string{"type", "tick", "tick", "tick", "add", "add", "remove"})
	})
	plain := b.Tab(true)
	plain.Run(emulation.SetScriptExecutionDisabled(true))
	for _, tc := range []struct {
		name string
		b    *navtest.Browser
		js   bool
	}{{"with JavaScript", b, true}, {"without JavaScript", plain, false}} {
		t.Run(tc.name, func(t *testing.T) { chooseInRows(t, srv, tc.b, page, tc.js) })
	}
	noProblems(t, b, "choices")
}

func chooseInRows(t *testing.T, srv *navtest.Server, b *navtest.Browser, page string, js bool) {
	b.Load(page)
	before := srv.Posts()
	press := func(value string) {
		t.Helper()
		click := chromedp.Click(`form button[value="`+value+`"]`, chromedp.ByQuery)
		if js {
			b.Run(click)
		} else {
			b.Do(click)
		}
	}
	pick := func(name, value string) {
		t.Helper()
		b.Run(chromedp.Click(fmt.Sprintf(`form [name=%q][value=%q]`, name, value), chromedp.ByQuery))
	}
	check := func(step, want, focus string) {
		t.Helper()
		var got []string
		// Without JavaScript, the browser moves the focus (autofocus) a moment after the load.
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			b.Eval(`(() => {
				const a = document.activeElement;
				return [[...document.querySelector("form").querySelectorAll("[data-row]")].map((r) => r.querySelector("[name$='.id']").value + ":" +
					[...r.querySelectorAll(":checked")].map((c) => c.value).join("")).join(" "), a.name + "=" + a.value];
			})()`, &got)
			if got[0] == want && (focus == "" || got[1] == focus) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s: %q, want %q with the focus on %q", step, got, want, focus)
			}
		}
	}
	check("start", "7:s 8:", "")
	press("add:lines")
	check("add", "7:s 8: :", "lines.2.size=")
	pick("lines.1.size", "m")
	pick("lines.2.size", "s")
	pick("lines.2.tags", "y")
	check("choose", "7:s 8:m :sy", "")
	press("add:lines")
	pick("lines.3.size", "m")
	check("add again", "7:s 8:m :sy :m", "")
	press("remove:lines:1")
	check("remove in the middle", "7:s :sy :m", "lines.1.size=")
	press("add:lines")
	check("add after that", "7:s :sy :m :", "lines.3.size=")
	press("remove:lines:0")
	check("remove the first", ":sy :m :", "lines.0.size=")
	if n := srv.Posts() - before; js != (n == 0) {
		t.Errorf("%d requests", n)
	}

	// Without a choice, the browser does not send the form.
	if js {
		var valid bool
		b.Eval(`document.querySelector("form").checkValidity()`, &valid)
		if valid {
			t.Error("the browser sends a form without the required choice")
		}
	}
	// The other form has its own group: a choice here leaves it alone.
	pick("ticket", "day")
	b.Run(chromedp.Evaluate(`document.querySelectorAll("form [name=ticket]")[1].click()`, nil))
	pick("days", "Tue")
	var other []bool
	b.Eval(`[...document.querySelectorAll("form [name=ticket]")].map((c) => c.checked)`, &other)
	if fmt.Sprint(other) != "[false true true false]" {
		t.Errorf("the radio buttons of two forms: %v", other)
	}
	b.Do(chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#saved").textContent !== ""`)
	var saved string
	b.Eval(`document.querySelector("#saved").textContent`, &saved)
	if want := oddChoice + "|" + oddChoice + "|[Tue]|[{0 false s [y] } {0 false m [] } {0 false  [] }]"; saved != want {
		t.Errorf("saved %s\nwant  %s", saved, want)
	}
}

// A page with the forms of a visitor who finds everything by its label.
func TestChoicesByLabel(t *testing.T) {
	_, address, _ := startFixture(t, choicesApp, func(h http.Handler) http.Handler { return h })
	target, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	page := webtest.Open(t, httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host}), "/")
	form := page.Within(`form[action="/"]`)
	form.Choose("Ticket", oddChoice)
	form.Check("Mon")
	form.Check("Tue")
	form.Uncheck("Mon")
	form.Within("fieldset", "Line 1").Check("Size m")
	form.Choose("Line 2", "Size s")
	form.Within("fieldset", "Line 2").Check("Tag x")
	form.Click("Save")
	page.Within("#saved").See(oddChoice + "|" + oddChoice + "|[Tue]|[{7 true m [] } {8 false s [x] }]")

	// The server finds nothing chosen. Each radio button has the message, which shows once.
	page.Open("/")
	page.SkipBrowserChecks()
	form = page.Within(`form[action="/"]`)
	form.Choose("Line 1", "Size m")
	form.Click("Save")
	page.Status(422)
	form = page.Within(`form[action="/"]`)
	if html := form.HTML(); strings.Count(html, `class="error"`) != 2 || strings.Count(html, `-Ticket-error"`) != 3 {
		t.Errorf("the messages: %s", html)
	}
	if html := form.Within("fieldset", "Line 1").HTML(); strings.Count(html, `value="m" checked`) != 1 || strings.Count(html, " checked") != 1 {
		t.Errorf("the choice of line 1 is lost: %s", html)
	}
}

// The browser and the server read bound radio buttons, checkboxes and hidden fields in
// the same way.
func TestE2EChromeCalcChoices(t *testing.T) {
	app := maps.Clone(calcApp)
	page := app["app/page.weft"]
	for _, change := range [][2]string{
		{`type="radio" name="size" value={size} checked={form.Fields.Size.HasValue(size)}`, `type="radio" weft:field={form.Fields.Size} value={size}`},
		{`type="checkbox" name="tags" value={tag}`, `type="checkbox" weft:field={form.Fields.Tags} value={tag}`},
		{`type="radio" name={"items." + strconv.Itoa(i) + ".size"} value={size} checked={row.Size.HasValue(size)}`, `type="radio" weft:field={row.Size} value={size}`},
		{`type="checkbox" name={"items." + strconv.Itoa(i) + ".tags"} value={tag} checked={row.Tags.HasValue(tag)}`, `type="checkbox" weft:field={row.Tags} value={tag}`},
		{`<input weft:field={form.Fields.On} aria-label="a">`, `<input type="hidden" weft:field={form.Fields.On}><input type="hidden" weft:field={form.Fields.Gone}>`},
		{`<input weft:field={row.Count} aria-label="a">`, `<input type="hidden" weft:field={row.Count}>`},
		{"for i, row", "for _, row"},
		{"Remove {i + 1}", "Remove"},
	} {
		if strings.Count(page, change[0]) != 1 {
			t.Fatalf("the page has changed: %s", change[0])
		}
		page = strings.Replace(page, change[0], change[1], 1)
	}
	app["app/page.weft"] = page
	calcLikeServer(t, app, 400)
}
