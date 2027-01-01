package webtest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

// A step that asked every label about every field did not end on these pages
// before the browser stopped it.
func TestLongPage(t *testing.T) {
	const n = 3000
	page := webtest.Open(t, app(map[string]string{"/": longForm(n), "/x": "Sent"}), "/")
	page.Check("Row 700")
	page.Fill("Note 700", "here")
	page.Press("Tab")
	page.Press("Tab")
	if got := page.Eval(`document.activeElement.name`); got != "ids" {
		t.Errorf("Tab went to %s, want the next checkbox, past the group of radio buttons", got)
	}
	failures, _ := record(func(t testing.TB) {
		webtest.Open(t, app(map[string]string{"/": longForm(n)}), "/").Check("Row 5000")
	})
	if !strings.Contains(failures, `no checkbox is called "Row 5000"; there are checkbox "Row 0", radio button "A"`) {
		t.Errorf("failures: %.300s", failures)
	}
	page.Click("Send")
	page.See("Sent")
	if got := page.URL(); !strings.Contains(got, "ids=700&") || !strings.Contains(got, "note700=here&") || strings.Count(got, "kind") != n/4 {
		t.Errorf("sent %.300s", got)
	}
}

// What a lookup remembers must not outlive a change of the page.
func TestLabelsFollowThePage(t *testing.T) {
	const fields = `<input type="checkbox" id="one" name="one"><input type="checkbox" id="two" name="two">`
	for _, test := range []struct{ name, html, change string }{
		{"for", `<label for="one">Pick</label>` + fields, `document.querySelector("label").htmlFor = "two"`},
		{"id", `<label for="one">Pick</label>` + fields, `document.querySelector("#one").id = "was"; document.querySelector("#two").id = "one"`},
		{"second element with the id", `<label for="one">Pick</label><p></p>` + fields, `document.querySelector("p").innerHTML = '<input type="checkbox" id="one" name="two">'`},
		{"first of two with the id goes", `<label for="x">Pick</label><input type="checkbox" id="x" name="one"><input type="checkbox" id="x" name="two">`, `document.querySelector("#x").remove()`},
		{"label moves", `<div><input type="checkbox" name="one"><label>Pick</label></div><div id="to"><input type="checkbox" name="two"></div>`, `const l = document.querySelector("label"), d = document.querySelector("#to"); d.before(l); l.append(d.firstChild)`},
		{"field moves", `<label>Pick <b></b></label>` + fields, `document.querySelector("b").append(document.querySelector("[name=two]"))`},
	} {
		const checked = `[...document.querySelectorAll(":checked")].map((e) => e.name).join()`
		t.Run(test.name, func(t *testing.T) {
			// Between two steps.
			page := webtest.Open(t, app(map[string]string{"/": test.html}), "/")
			page.Eval(`{ const first = document.querySelector("label").control; if (first) first.labels.length; }`)
			page.See("Pick")
			page.Eval(`{ ` + test.change + ` }`)
			page.Check("Pick")
			if got := page.Eval(checked); got != "two" {
				t.Errorf("after the change, Check chose %q, want two", got)
			}
			// In an event of the step that found the label, before its click.
			page = webtest.Open(t, app(map[string]string{"/": `<button>Pick</button>` + test.html + `<output></output>`}), "/")
			page.Eval(`document.querySelector("button").addEventListener("pointerdown", () => {
				const all = [...document.querySelectorAll("input")];
				const count = () => all.map((e) => e.name + e.labels.length).join();
				const before = count();
				{ ` + test.change + ` }
				all.push(...document.querySelectorAll("p input"));
				document.querySelector("output").value = document.querySelector("label").control.name + " " + (before !== count());
			})`)
			page.Within("button").Text()
			page.Eval(`document.querySelectorAll("label").forEach((l) => { l.firstChild.data = "Label"; })`)
			page.Click("Pick")
			if got := page.Eval(`document.querySelector("output").value`); got != "two true" {
				t.Errorf("in an event, the label belongs to %q, want two, with the numbers of labels changed", got)
			}
		})
	}
}

// The quick answers are those of the slow definitions in the HTML standard.
func TestLookupsAgree(t *testing.T) {
	var fields strings.Builder
	for i := range 6 {
		fmt.Fprintf(&fields, `<label for="a%d">L%d</label><input id="a%d" name="n%d"><label>W%d <select id="a%d"></select> <button>B</button></label>`, i%4, i, i%3, i%2, i, i)
	}
	html := `<form id="f"><input type="radio" name="r" form="g"><input type="radio" name="r"><input type="radio"></form>
<form id="g"><label for="h">Hidden</label><input type="hidden" id="h"><label for="none">None</label><label for="">Empty</label><input id="">
<input type="radio" name="r" form="f" checked><input type="radio" name="r" form="nowhere"><input type="image" form="f"></form>
<input type="radio" name="r" checked><template><label for="a0">T</label><input id="a0"></template>` + fields.String()
	page := webtest.Open(t, app(map[string]string{"/": html}), "/")
	got := page.Eval(`{
		const all = [...document.querySelectorAll("*")], bad = [];
		const byId = (id) => all.find((e) => e.getAttribute("id") === id) ?? null;
		const labelable = (e) => e && e.matches("button,input,select") && e.type !== "hidden";
		const controlOf = (l) => l.hasAttribute("for") ? (labelable(byId(l.htmlFor)) ? byId(l.htmlFor) : null) : [...l.querySelectorAll("button,input,select")].find(labelable) ?? null;
		const formOf = (e) => e.hasAttribute("form") ? byId(e.getAttribute("form")) : e.closest("form");
		const same = (what, a, b) => { if (a.length !== b.length || a.some((x, i) => x !== b[i])) bad.push(what); };
		for (const e of all) {
			if (e.matches("button,input,select")) {
				same("labels of " + e.outerHTML, [...e.labels], all.filter((l) => l.localName === "label" && controlOf(l) === e));
				same("form of " + e.outerHTML, [e.form], [formOf(e)]);
			}
			if (e.localName === "form") same("elements of " + e.id, [...e.elements], all.filter((x) => x.matches("button,input,select") && x.type !== "image" && formOf(x) === e));
			if (e.type === "radio") {
				const was = all.filter((x) => x.checked);
				e.checked = true;
				same("group of " + e.outerHTML, all.filter((x) => x.checked), all.filter((x) => x === e || (was.includes(x) && !(e.name && x.name === e.name && formOf(x) === formOf(e)))));
			}
		}
		bad.join("\n");
	}`)
	if got != "" {
		t.Error(got)
	}
}
