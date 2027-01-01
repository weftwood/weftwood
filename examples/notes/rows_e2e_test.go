package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
	"github.com/weftwood/weftwood/internal/appbuild"
	"github.com/weftwood/weftwood/internal/navtest"
)

// rowsScript plays steps on the first form of a page and describes it after each.
const rowsScript = `(async (steps, server) => {
	const form = document.querySelector("main form"), squash = (s) => s.replace(/\s+/g, " ").trim();
	const now = () => document.querySelector("main form");
	const controls = () => [...now().querySelectorAll("input,textarea,select,button")];
	const show = () => {
		const out = [], names = [];
		for (const e of controls()) {
			names.push(e);
			// The server forgets passwords and files, and the browser keeps them.
			const value = e.type === "file" || e.type === "password" ? "" : e.value;
			out.push([e.localName, e.type, e.name, e.id, value, !!e.checked, e.disabled, e.localName === "button" ? squash(e.textContent) : "",
				[...(e.selectedOptions || [])].map((o) => o.value).join("+"), e.getAttribute("aria-label") || ""].join("|"));
		}
		for (const l of now().querySelectorAll("label")) out.push("label|" + l.htmlFor + "|" + squash(l.textContent) + "|" + names.indexOf(l.control));
		for (const l of now().querySelectorAll("[data-row]")) out.push("row|" + l.dataset.row + "|" + l.querySelector("th,legend").textContent);
		out.push("focus|" + names.indexOf(document.activeElement) + "|" + document.activeElement.name);
		return out.join("\n");
	};
	const states = [show()];
	for (const { op, at, text } of steps) {
		if (server) for (const t of document.querySelectorAll("[data-weft-rows]")) t.remove();
		const all = controls().filter((e) => !e.disabled && !/^(file|password)$/.test(e.type) && !e.closest("[hidden]"));
		const pick = (test) => { const found = all.filter(test); return found[at % (found.length || 1)]; };
		const e = {
			type: () => pick((e) => /^(text|number|textarea)$/.test(e.type)),
			tick: () => pick((e) => /^(checkbox|radio)$/.test(e.type)),
			choose: () => pick((e) => e.localName === "select"),
			add: () => pick((e) => e.name === "_weft_row" && e.value.startsWith("add:")),
			remove: () => pick((e) => e.name === "_weft_row" && e.value.startsWith("remove:")),
		}[op]();
		if (!e) { states.push(op + " nothing\n" + show()); continue; }
		const what = op + " " + e.name + " " + e.value;
		e.focus();
		if (op === "type") e.value = e.type === "number" ? String(text.length) : text;
		if (op === "choose") e.options[at % e.options.length].selected = true;
		if (op === "type" || op === "choose") e.dispatchEvent(new Event("input", { bubbles: true }));
		if (op === "tick") e.click();
		if (op === "add" || op === "remove") {
			const done = server && new Promise((r) => navigation.addEventListener("navigatesuccess", r, { once: true }));
			e.click();
			await done;
			if (!server && now() !== form) states.push("the page has another form");
		}
		states.push(what + "\n" + show());
	}
	return states;
})`

type rowsStep struct {
	Op   string `json:"op"`
	At   int    `json:"at"`
	Text string `json:"text"`
}

// compareRows plays the same random steps twice: with the buttons that work in the
// browser, and with those that ask the server.
func compareRows(t *testing.T, srv *navtest.Server, b *navtest.Browser, page string, sequences int, ops []string) {
	t.Helper()
	other := b.Tab(false)
	setMotion(other, "reduce")
	rng := rand.New(rand.NewPCG(7, 11))
	posts, changes := 0, 0
	for sequence := range sequences {
		steps := make([]rowsStep, 10)
		for i := range steps {
			steps[i] = rowsStep{ops[rng.IntN(len(ops))], rng.IntN(1000), "text " + strconv.Itoa(rng.IntN(100)) + strings.Repeat("x", rng.IntN(5))}
			if steps[i].Op == "type" && rng.IntN(4) == 0 {
				steps[i].Text = `<b> & "q" 'a' $& \1`
			}
		}
		arg, _ := json.Marshal(steps)
		var got, want []string
		b.Load(page)
		b.Mark()
		before := srv.Posts()
		b.Eval(rowsScript+"("+string(arg)+", false)", &got)
		if n := srv.Posts() - before; n != 0 || !b.Marked() {
			t.Fatalf("sequence %d: %d requests with the buttons that work in the browser", sequence, n)
		}
		other.Load(page)
		before = srv.Posts()
		other.Eval(rowsScript+"("+string(arg)+", true)", &want)
		posts += srv.Posts() - before
		for i := range max(len(got), len(want)) {
			if i >= len(got) || i >= len(want) || got[i] != want[i] {
				t.Fatalf("sequence %d of %s, state %d: %s", sequence, arg, i, navtest.Diff(got[min(i, len(got)-1)], want[min(i, len(want)-1)]))
			}
			if strings.HasPrefix(got[i], "add _") || strings.HasPrefix(got[i], "remove _") {
				changes++
			}
		}
	}
	if posts != changes || changes < 3*sequences {
		t.Errorf("%d requests for %d changes in %d sequences", posts, changes, sequences)
	}
	noProblems(t, b, "random steps")
}

// The buttons do in the browser what the server would do.
func TestE2EChromeInvoicesLikeServer(t *testing.T) {
	srv, server, b, _ := startNav(t)
	compareRows(t, srv, b, server.URL+app.Path.Invoices(), 20, []string{"type", "type", "tick", "add", "add", "remove"})
}

func TestE2EChromeInvoicesInstant(t *testing.T) {
	srv, server, b, _ := startNav(t)
	b.Load(server.URL + app.Path.Invoices())
	b.Mark()
	rows := func(step string, want int) {
		t.Helper()
		var got int
		b.Eval(`document.querySelectorAll(".invoice-row").length`, &got)
		if got != want {
			t.Fatalf("%s: %d rows, want %d", step, got, want)
		}
	}
	add, remove := chromedp.Click(`[value="add:lines"]`, chromedp.ByQuery), func(i int) chromedp.Action {
		return chromedp.Click(fmt.Sprintf(`[value="remove:lines:%d"]`, i), chromedp.ByQuery)
	}

	// The page stays. After navigation to it and back, a click still adds one row.
	b.Run(add)
	rows("add", 2)
	b.Run(chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/about"`)
	b.Settle()
	b.Run(chromedp.Click(`nav a[href="/invoices"]`, chromedp.ByQuery))
	b.WaitJS(`location.pathname === "/invoices"`)
	b.Settle()
	b.Run(add)
	rows("add after navigation", 2)
	b.Eval(`history.back()`, nil)
	b.WaitJS(`location.pathname === "/about"`)
	b.Settle()
	b.Eval(`history.forward()`, nil)
	b.WaitJS(`location.pathname === "/invoices"`)
	b.Settle()
	b.Run(add)
	rows("add after Back and Forward", 2)

	// Each click adds a row, but a double click removes only one.
	double := func(sel string) {
		t.Helper()
		var at []float64
		b.Eval(`(() => { const e = document.querySelector('`+sel+`'); e.scrollIntoView({ block: "center" }); const r = e.getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2]; })()`, &at)
		for _, count := range []int{1, 2} {
			b.Run(chromedp.MouseClickXY(at[0], at[1], chromedp.ClickCount(count)))
		}
	}
	double(`[value="add:lines"]`)
	var n int
	b.Eval(`document.querySelectorAll(".invoice-row").length`, &n)
	if n < 3 || n > 4 { // the button moves away from the pointer
		t.Fatalf("%d rows after a double click", n)
	}
	b.Eval(`for (let i = 0; i < 100; i++) document.querySelector('[value="add:lines"]').click()`, nil)
	rows("many clicks", 50)
	var disabled bool
	b.Eval(`document.querySelector('[value="add:lines"]').disabled`, &disabled)
	if !disabled {
		t.Error("the button still adds rows at the maximum")
	}
	b.Eval(`globalThis.clicks = 0; document.addEventListener("click", (e) => { if (e.target.closest("[value^=remove]")) clicks++; }, true)`, nil)
	double(`[value="remove:lines:3"]`)
	b.Eval(`clicks`, &n)
	if n != 2 {
		t.Fatalf("%d clicks on a button that removes a row, want 2", n)
	}
	rows("double click on remove", 49)
	b.Eval(`for (let i = 0; i < 100; i++) document.querySelector('[value="remove:lines:0"]').click()`, nil)
	rows("many clicks on remove", 1)
	b.Eval(`document.querySelector('[value="remove:lines:0"]').disabled`, &disabled)
	if !disabled {
		t.Error("the button still removes rows at the minimum")
	}
	if srv.Posts() != 0 || !b.Marked() {
		t.Fatalf("%d requests", srv.Posts())
	}

	// With errors on the page, the server answers. Its answer has none, and the
	// buttons work in the browser again.
	b.Run(add, chromedp.SetValue(`[name="customer"]`, "Acme", chromedp.ByQuery),
		chromedp.SetValue(`[name="lines.0.name"]`, "sold out", chromedp.ByQuery), chromedp.SetValue(`[name="lines.0.qty"]`, "1", chromedp.ByQuery),
		chromedp.SetValue(`[name="lines.1.name"]`, "Nuts", chromedp.ByQuery), chromedp.SetValue(`[name="lines.1.qty"]`, "2", chromedp.ByQuery))
	b.Do(chromedp.Click(`#new-invoice button:not([name]):not([hidden])`, chromedp.ByQuery))
	b.WaitJS(`!!document.querySelector("[aria-invalid]")`)
	b.Do(add)
	rows("add with errors", 3)
	if srv.Posts() != 2 {
		t.Fatalf("%d requests, want 2", srv.Posts())
	}
	b.Run(add, remove(3), remove(2))
	rows("add and remove after errors", 2)
	if srv.Posts() != 2 || !b.Marked() {
		t.Fatalf("%d requests, want 2", srv.Posts())
	}

	// So it does with a message that only the server can take away.
	b.Eval(`document.querySelector("#new-invoice").insertAdjacentHTML("afterbegin", '<p role="alert"></p>')`, nil)
	b.Run(add)
	rows("add with an empty alert", 3)
	b.Eval(`document.querySelector("#new-invoice [role=alert]").textContent = "Try again."`, nil)
	b.Do(remove(2))
	rows("remove with an alert", 2)
	if srv.Posts() != 3 {
		t.Fatalf("%d requests, want 3", srv.Posts())
	}

	// The server gets the rows of the page, in order.
	b.Run(remove(0), add, chromedp.SetValue(`[name="lines.1.name"]`, "Bolts", chromedp.ByQuery), chromedp.SetValue(`[name="lines.1.qty"]`, "3", chromedp.ByQuery))
	b.Do(chromedp.Click(`#new-invoice button:not([name]):not([hidden])`, chromedp.ByQuery))
	b.WaitJS(`!!document.querySelector("#invoices-list")`)
	var saved string
	b.Eval(`document.querySelector("#invoices-list ul").innerText.replace(/\s+/g, " ").trim()`, &saved)
	if saved != "Nuts × 2 Bolts × 3" {
		t.Errorf("saved %q", saved)
	}
	noProblems(t, b, "instant rows")
}

// rowsApp has what the invoices page does not: a shared form that is on the page
// twice, several lists with similar names, a table, all kinds of fields, a file and
// a password.
var rowsApp = map[string]string{
	"weft.json": `{"output": "webassets", "routes": "app", "navigation": true, "css": {"style": {"path": "app.css"}}}`,
	"app.css":   "body { color: black; }\n",
	"main.go": `package main

import (
	"fmt"
	"net"
	"net/http"

	"fixture/app"
	"fixture/webassets"
	"github.com/weftwood/weftwood/route"
)

func main() {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	fmt.Println(listener.Addr())
	pages := app.Routes(route.Options{Assets: webassets.Build, Styles: []string{"style"}, Navigation: true})
	panic(http.Serve(listener, route.SecureHeaders(webassets.Build.Mount(pages), route.SecureHeadersOptions{
		ContentSecurityPolicy: "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'",
	})))
}
`,
	"parts/order.weft": `package parts

import (
	"strconv"

	"github.com/weftwood/weftwood/route"
)

type Line struct {
	Name  string #required:"true"#
	Text  string
	Color string
	Size  string
	Tags  []string
	Paid  bool
}

type Note struct {
	Text string
}

//weft:form
type OrderForm struct {
	Elements string
	Secret   string     #secret:"true"#
	Doc      route.File
	Lines    []Line #minrows:"1" maxrows:"5"#
	Short    []Note #name:"line" maxrows:"3"#
	Odd      []Note #name:"a+b(x)[$&]" maxrows:"3"#
}

component Order(Form OrderFormState, Colors []string) {
	<form method="post" action={Form.URL} enctype={Form.Enctype}>
		<label for={Form.Fields.Elements.ID()}>Elements</label>
		<input weft:field={Form.Fields.Elements}>
		<label for={Form.Fields.Secret.ID()}>Secret</label>
		<input weft:field={Form.Fields.Secret}>
		<label for={Form.Fields.Doc.ID()}>Doc</label>
		<input weft:field={Form.Fields.Doc}>
		<table>
			<tbody>
				for i, row := range Form.Fields.Lines.Rows {
					<tr data-row={i}>
						<th>{i + 1}</th>
						<td>
							<textarea weft:field={row.Text} aria-label={"Text " + strconv.Itoa(i+1)}></textarea>
							<label for={row.Name.ID()}>Name {i + 1}</label>
							<input weft:field={row.Name}>
							if row.Name.Error() != "" {
								<p id={row.Name.ErrorID()}>{row.Name.Error()}</p>
							}
						</td>
						<td>
							<select weft:field={row.Color} aria-label={"Color " + strconv.Itoa(i+1)}>
								for _, color := range Colors {
									<option value={color} selected={row.Color.HasValue(color)}>{color}</option>
								}
							</select>
							for _, size := range Colors {
								<label>
									<input type="radio" name={"lines." + strconv.Itoa(i) + ".size"} value={size} checked={row.Size.HasValue(size)}>
									Size {size} of {i + 1}
								</label>
							}
							for _, tag := range Colors {
								<label>
									<input type="checkbox" name={"lines." + strconv.Itoa(i) + ".tags"} value={tag} checked={row.Tags.HasValue(tag)}>
									Tag {tag} of {i + 1}
								</label>
							}
							<label>
								<input weft:field={row.Paid}>
								Paid {i + 1}
							</label>
							<button weft:remove={row}><span>Remove line {i + 1}</span></button>
						</td>
					</tr>
				}
			</tbody>
		</table>
		<button weft:add={Form.Fields.Lines}><span>Add line</span></button>
		<ul>
			for i, row := range Form.Fields.Short.Rows {
				<li>
					<input weft:field={row.Text} aria-label={"Short " + strconv.Itoa(i+1)}>
					<button weft:remove={row}>Remove short {i + 1}</button>
				</li>
			}
		</ul>
		<button weft:add={Form.Fields.Short}>Add short</button>
		<div>
			for i, row := range Form.Fields.Odd.Rows {
				<p>
					<input weft:field={row.Text} aria-label={"Odd " + strconv.Itoa(i+1)}>
					<button weft:remove={row}>Remove odd {i + 1}</button>
				</p>
			}
		</div>
		<button weft:add={Form.Fields.Odd}>Add odd</button>
		<button type="submit">Save</button>
	</form>
}
`,
	"app/layout.weft": `package app

import "github.com/weftwood/weftwood/render"

component Layout(head render.Children) {
	<!doctype html>
	<html lang="en">
		<head>
			<meta charset="utf-8">
			<title>Rows</title>
			{head}
		</head>
		<body>
			<main>{children}</main>
		</body>
	</html>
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
	saved = fmt.Sprintf("%s, %s, %d bytes:", form.Elements, form.Secret, form.Doc.Size)
	for _, line := range form.Lines {
		saved += fmt.Sprintf(" [%s %s %s %s %v %t]", line.Name, line.Text, line.Color, line.Size, line.Tags, line.Paid)
	}
	saved += fmt.Sprint(" ", form.Short, " ", form.Odd)
	return nil
}

func actionOther(_ *http.Request, _ Params, _ OtherForm, _ *route.FormErrors) error { return nil }

component Page(data Data, form FormState, otherForm OtherFormState) {
	<parts.Order Form={form} Colors={[]string{"red", "green", "blue"}} />
	<parts.Order Form={otherForm} Colors={[]string{"red"}} />
	<pre id="saved">{data.Saved}</pre>
}
`,
}

func startRowsApp(t *testing.T) (*navtest.Server, string, *navtest.Browser) {
	t.Helper()
	return startFixture(t, rowsApp, func(h http.Handler) http.Handler { return h })
}

// startFixture builds and runs an app from its files, where # stands for a backquote.
func startFixture(t *testing.T, app map[string]string, wrap func(http.Handler) http.Handler) (*navtest.Server, string, *navtest.Browser) {
	t.Helper()
	b := navtest.New(t, 120*time.Second)
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{"go.mod": "module fixture\n\ngo 1.26.0\nrequire github.com/weftwood/weftwood v0.0.0\nreplace github.com/weftwood/weftwood => " + strconv.Quote(root) + "\n"}
	for name, text := range app {
		files[name] = strings.ReplaceAll(text, "#", "`")
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var stderr bytes.Buffer
	if code := appbuild.Run([]string{dir}, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	build := exec.Command("go", "build", "-o", "fixture", ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cmd := exec.Command(filepath.Join(dir, "fixture"))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var addr string
	if _, err := fmt.Fscanln(out, &addr); err != nil {
		t.Fatal(err)
	}
	srv := navtest.NewServer(wrap(httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: addr})))
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	setMotion(b, "reduce")
	return srv, server.URL + "/", b
}

func TestE2EChromeRowsApp(t *testing.T) {
	srv, page, b := startRowsApp(t)
	t.Run("like the server", func(t *testing.T) {
		compareRows(t, srv, b, page, 15, []string{"type", "tick", "tick", "choose", "add", "add", "remove"})
	})

	// The second form and the other lists stay as they are.
	b.Load(page)
	var counts string
	count := `[...document.querySelectorAll("form")].map((f) => ["lines", "line", "a+b(x)[$&]"].map((l) =>
		new Set([...f.querySelectorAll("[name]")].map((c) => c.name.split(".")).filter((n) => n[0] === l).map((n) => n[1])).size)).join(" ")`
	click := func(form int, value string) {
		b.Eval(fmt.Sprintf(`[...document.querySelectorAll("form")[%d].querySelectorAll("button")].find((b) => b.value === %q).click()`, form, value), nil)
	}
	for _, step := range []struct {
		form        int
		value, want string
	}{
		{1, "add:line", "1,0,0 1,1,0"},
		{0, "add:lines", "2,0,0 1,1,0"},
		{1, "add:a+b(x)[$&]", "2,0,0 1,1,1"},
		{1, "add:lines", "2,0,0 2,1,1"},
		{1, "remove:line:0", "2,0,0 2,0,1"},
		{1, "remove:a+b(x)[$&]:0", "2,0,0 2,0,0"},
		{1, "remove:lines:0", "2,0,0 1,0,0"},
	} {
		click(step.form, step.value)
		b.Eval(count, &counts)
		if counts != step.want {
			t.Fatalf("%s in form %d: %s, want %s", step.value, step.form, counts, step.want)
		}
	}

	// A row that goes takes nothing from the others. The file and the password stay,
	// and the server gets the rows without gaps.
	file := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(file, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.Load(page)
	posts := srv.Posts()
	var input *runtime.RemoteObject
	b.Run(chromedp.Evaluate(`document.querySelector("[type=file]")`, &input))
	b.Run(dom.SetFileInputFiles([]string{file}).WithObjectID(input.ObjectID))
	b.Eval(`{
		const f = document.querySelector("form"), at = (n) => [...f.querySelectorAll("[name]")].filter((c) => c.name === n), press = (v) => at("_weft_row").find((b) => b.value === v).click();
		at("elements")[0].value = "E"; at("secret")[0].value = "hunter2";
		press("add:lines"); press("add:lines"); press("add:line"); press("add:line"); press("add:line");
		for (const i of [0, 1, 2]) {
			at("lines." + i + ".name")[0].value = "n" + i; at("lines." + i + ".text")[0].value = "t" + i;
			at("lines." + i + ".color")[0].selectedIndex = i; at("lines." + i + ".size")[2 - i].checked = true;
			at("lines." + i + ".tags").forEach((c, k) => c.checked = k !== i); at("lines." + i + ".paid")[0].checked = i === 2;
			at("line." + i + ".text")[0].value = "s" + i;
		}
		press("remove:lines:1"); press("remove:line:0"); press("add:lines");
		at("lines.2.name")[0].value = "n3";
	}`, nil)
	if n := srv.Posts() - posts; n != 0 {
		t.Fatalf("%d requests", n)
	}
	b.Do(chromedp.Click(`form button:not([name])`, chromedp.ByQuery))
	b.WaitJS(`document.querySelector("#saved").textContent !== ""`)
	var saved string
	b.Eval(`document.querySelector("#saved").textContent`, &saved)
	if want := "E, hunter2, 5 bytes: [n0 t0 red blue [green blue] false] [n2 t2 blue red [red green] true] [n3  red  [] false] [{s1} {s2}] []"; saved != want {
		t.Errorf("saved %s\nwant  %s", saved, want)
	}
	noProblems(t, b, "all kinds of fields")
}
