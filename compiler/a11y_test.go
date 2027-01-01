package compiler

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// accessibilityCase is the markup of a component, or a whole file if it starts
// with "package". Each «mark» is what one warning underlines.
type accessibilityCase struct {
	kind    string // server, page (the component of a route), or island
	markup  string
	code    string // of all warnings
	message string
}

var accessibilityWarnings = []accessibilityCase{
	// Names.
	{"server", `<«button»></button>`, nameWarning, "<button> has no name"},
	{"server", `<«button»>  <!-- close --> </button>`, nameWarning, ""},
	{"server", `<«button»>&nbsp;</button>`, nameWarning, ""},
	{"server", `<«button» type="button" aria-label=" "><svg viewBox="0 0 1 1"><path d="M0 0"/></svg></button>`, nameWarning, ""},
	{"server", `<«button»><img src="/x.png" alt=""></button>`, nameWarning, ""},
	{"server", `<«button» id="menu" data-open="no"><i class="icon"></i></button>`, nameWarning, ""},
	{"server", `<«button»><span aria-hidden="true">×</span></button>`, nameWarning, ""},
	{"server", `<«button»><svg aria-hidden="true"><title>Close</title></svg></button>`, nameWarning, ""},
	{"server", "<«button»>\nif ok {\n<svg/>\n} else {\n<br>\n}\n</button>", nameWarning, ""},
	{"server", `<label for="other">Other</label><input id="other"><«button» id="b"><svg/></button>`, nameWarning, ""},
	{"page", `<div><«button» role="switch" aria-checked="false"><i></i></button></div>`, nameWarning, ""},
	{"server", `<form><«button» role="switch" aria-checked="false"><i></i></button></form>`, nameWarning, ""},
	{"island", `<div><«button» type="button" on:click={save}><svg/></button></div>`, nameWarning, ""},
	{"island", "<ul>\nfor _, row := range rows key={row} {\n<li>{row}<«button» type=\"button\" on:click={() => remove(row())}><svg/></button></li>\n}\n</ul>", nameWarning, ""},
	{"server", `<«a» href="/"></a>`, nameWarning, "<a> has no name"},
	{"server", `<«a» href={name}><i class="icon"></i></a>`, nameWarning, ""},
	{"server", `<Card><«a» href="/"><svg/></a></Card>`, nameWarning, ""},
	{"server", `<«h1»></h1>`, nameWarning, "<h1> has no text"},
	{"server", `<«h2» class="title"><span> </span></h2>`, nameWarning, ""},
	{"server", `<form><«input» name="q"></form>`, nameWarning, "<input> has no label"},
	{"server", `<form>Search <«input» type="search" name="q" title="" aria-describedby="help"></form>`, nameWarning, ""},
	{"server", `<form><«select» name="size"><option>S</option></select></form>`, nameWarning, "<select> has no label"},
	{"server", `<form><«textarea» name="text"></textarea></form>`, nameWarning, "<textarea> has no label"},
	{"server", `<Card><form><«input» name="q"></form></Card>`, nameWarning, ""},
	{"server", "<table><tbody>\nfor _, item := range items {\n<tr><td>{item}</td><td><«input» type=\"checkbox\" name=\"pick\" value={item}></td></tr>\n}\n</tbody></table>", nameWarning, ""},
	{"page", `<div><«input» name="q"></div>`, nameWarning, ""},
	{"server", `<form><«input» type="radio" weft:field={field} value="a"></form>`, nameWarning, "<input> has no label"},
	{"server", `<form><«input» type="checkbox" weft:field={field} value="a"></form>`, nameWarning, "<input> has no label"},
	{"page", `<div><label for="«a»">A</label><label>B <input type="radio" weft:field={field} value="b"></label></div>`, idWarning, "labels nothing"},
	{"page", `<div><label for="a">A</label><input id="a"><«input» id="b"></div>`, nameWarning, ""},
	{"page", "<div>\nif ok {\n<«input» id=\"b\">\n}\n</div>", nameWarning, ""},
	{"island", `<form><«input» value={text} on:input={edit}></form>`, nameWarning, ""},
	{"server", `<«input» type="image" src="/go.png">`, nameWarning, "has no alt"},
	{"server", `<«input» type="IMAGE" src="/go.png" alt="">`, nameWarning, ""},
	{"server", `<«iframe» src="/map"></iframe>`, nameWarning, "<iframe> has no title"},
	{"server", `<«html»><head><title>A</title></head><body></body></html>`, nameWarning, "<html> has no lang"},
	{"server", `<«html» lang=""><head><title>A</title></head><body></body></html>`, nameWarning, ""},

	// IDs and the labels that use them.
	{"server", "<ul>\nfor _, item := range items {\n<li id=\"«row»\">{item}</li>\n}\n</ul>", idWarning, `id "row" is in a loop`},
	{"server", "for range items {\nawait x := later {\n<p id=\"«row»\">{x}</p>\n} pending {\n<p>wait</p>\n}\n}", idWarning, ""},
	{"island", "<ul>\nfor _, row := range rows key={row} {\n<li id=\"«row»\">{row}</li>\n}\n</ul>", idWarning, ""},
	{"server", "<p id=\"a\">1</p>\n<p id=\"«a»\">2</p>", idWarning, `id "a" is already used on line 3`},
	{"server", `<p id="a">1</p><p id="«a»">2</p><p id="«a»">3</p>`, idWarning, ""},
	{"server", "<p id=\"a\">1</p>\nif ok {\n<p id=\"«a»\">2</p>\n}", idWarning, ""},
	{"server", "if ok {\n<p id=\"a\">1</p>\n}\n<p id=\"«a»\">2</p>", idWarning, ""},
	{"server", "if ok {\n<p id=\"a\">1</p><p id=\"«a»\">2</p>\n}", idWarning, ""},
	{"server", "await x := later {\n<p id=\"a\">{x}</p>\n} pending {\n<p id=\"a\">wait</p>\n}\n<p id=\"«a»\">2</p>", idWarning, ""},
	{"server", `<Card><p id="a">1</p><p id="«a»">2</p></Card>`, idWarning, ""},
	{"server", `<form><label for="«emial»">Email</label><input id="email" title="Email"></form>`, idWarning, `no element here has the id "emial"`},
	{"page", `<label for="«emial»">Email</label><p id="email">x</p>`, idWarning, ""},

	// ARIA.
	{"server", `<p «aria-labeledby»="a">x</p>`, ariaWarning, `did you mean "aria-labelledby"?`},
	{"server", `<p «aria-foobarbaz»={name}>x</p>`, ariaWarning, "not an ARIA attribute, so it has no effect"},
	{"server", `<svg «aria-lable»="Close"/>`, ariaWarning, `did you mean "aria-label"?`},
	{"server", `<p aria-live="«on»">x</p>`, ariaWarning, "use one of polite, assertive, off"},
	{"server", `<a href="/" aria-current="«yes»">x</a>`, ariaWarning, ""},
	{"server", `<p aria-hidden="«true false»">x</p>`, ariaWarning, ""},
	{"server", `<p aria-relevant="«additions changes»">x</p>`, ariaWarning, ""},
	{"island", `<div><button type="button" aria-expanded="«open»" on:click={save}>x</button></div>`, ariaWarning, ""},
	{"server", `<div role="«buton»">x</div>`, ariaWarning, `did you mean "button"?`},
	{"server", `<div role="«widget»">x</div>`, ariaWarning, "not a role that browsers support"},

	// The keyboard.
	{"server", `<button «aria-hidden»="true">x</button>`, keyboardWarning, "<button> takes the keyboard focus"},
	{"server", `<a href="/" «aria-hidden»="true">x</a>`, keyboardWarning, ""},
	{"server", `<div tabindex="0" «aria-hidden»="true">x</div>`, keyboardWarning, ""},
	{"server", `<input «aria-hidden»="true">`, keyboardWarning, ""},
	{"server", `<div role="button" «tabindex»="3">x</div>`, keyboardWarning, `tabindex="3" puts`},
	{"island", `<div>{text}<span «on:click»={save}>Save</span></div>`, keyboardWarning, "the keyboard cannot reach this on:click"},
	{"island", `<div «on:click»={save}><b>Save</b> <svg role="img" aria-label="disk"/></div>`, keyboardWarning, ""},
	{"island", `<div><img src="/a.png" alt="A" «on:click»={save}></div>`, keyboardWarning, ""},
	{"island", "<ul>\nfor _, row := range rows key={row} {\n<li «on:click»={() => remove(row())}>{row}</li>\n}\n</ul>", keyboardWarning, ""},
}

var accessibilitySilent = []accessibilityCase{
	// A name that is there, or may be.
	{kind: "server", markup: `<button>Save</button><button>&times;</button>`},
	{kind: "server", markup: `<button>{name}</button><a href="/">{name}</a><h1>{name}</h1>`},
	{kind: "server", markup: `<button>{children}</button><h1>{children}</h1><a href="/">{children}</a>`},
	{kind: "server", markup: `<button><Icon/></button><h1><Icon/></h1><a href="/"><Icon/></a>`},
	{kind: "server", markup: `<button aria-label="Close"><svg/></button><button title="Close"><svg/></button>`},
	{kind: "server", markup: `<button aria-label={name}></button><a href="/" title={name}></a><h2 aria-label={name}></h2>`},
	{kind: "server", markup: `<b id="x">X</b><button aria-labelledby="x"></button>`},
	{kind: "server", markup: `<button><svg><title>Close</title></svg></button><button><svg aria-label="Close"/></button><button><svg aria-label={name}/></button>`},
	{kind: "server", markup: `<button><svg><g><text>Close</text></g></svg></button>`},
	{kind: "server", markup: `<svg><symbol id="close"><title>Close</title></symbol></svg><button><svg><use href="#close"/></svg></button>`},
	{kind: "server", markup: `<button><img src="/x.png" alt="Close"></button><a href="/"><img src="/x.png" alt={name}></a>`},
	{kind: "server", markup: `<a href="/"><picture><source srcset="/a.webp"><img src="/x.png" alt="Home"></picture></a>`},
	{kind: "server", markup: `<button><i class="icon" title="Close"></i></button><button><i aria-label="Close"></i></button>`},
	{kind: "server", markup: "<button>\nif ok {\nSave\n}\n</button>"},
	{kind: "server", markup: "<button>\nif ok {\n<br>\n} else if name == \"\" {\n<br>\n} else {\nSave\n}\n</button>"},
	{kind: "server", markup: "<ul>\nfor _, item := range items {\n<li><a href=\"/\">\nif ok {\n{item}\n}\n</a></li>\n}\n</ul>"},
	{kind: "server", markup: "<h1>\nawait x := later {\n{x}\n} pending {\n<br>\n}\n</h1>"},
	{kind: "server", markup: `<button><my-icon name="close"></my-icon></button><button is="my-button"></button>`},
	{kind: "server", markup: `<my-tooltip text="Close"><button><svg/></button></my-tooltip>`},
	{kind: "server", markup: `<my-card><template shadowrootmode="open"><button></button><slot></slot></template><h2></h2></my-card>`},
	{kind: "server", markup: `<div><template shadowrootmode="open"><button><slot></slot></button><input></template></div>`},
	{kind: "server", markup: `<h2><canvas></canvas></h2><button><canvas>chart</canvas></button>`},
	{kind: "server", markup: `<dialog><h2 id="dialog-title"></h2><button data-close=""></button></dialog>`},
	{kind: "server", markup: `<button><span data-count=""></span></button>`},
	{kind: "server", markup: `<a id="top"></a><a class="button">Menu</a>`},
	{kind: "server", markup: `<button hidden></button><div hidden><button></button><h1></h1></div><div inert><a href="/"></a></div>`},
	{kind: "server", markup: `<div style="display: none"><button></button></div><div class="hidden md:block"><h1></h1></div>`},
	{kind: "server", markup: `<div aria-hidden="true"><h1></h1></div><div aria-hidden={name}><h1></h1><button></button></div>`},
	{kind: "server", markup: `<a href="/" aria-hidden="true" tabindex="-1"><img src="/x.png" alt=""></a>`},
	{kind: "server", markup: `<h2 role="presentation"></h2><button role={name}></button><h2 role="img" aria-label="x"></h2>`},
	{kind: "server", markup: `<label>Dark <button><i></i></button></label><label for="b">B</label><button id="b"><i></i></button>`},
	{kind: "server", markup: `<label for={name}>B</label><button id="b"><i></i></button>`},
	{kind: "server", markup: `<Field><button><i></i></button></Field>`},
	{kind: "server", markup: `<button role="switch" aria-checked="false"><i></i></button>`},
	{kind: "server", markup: `<button><img src="/x.png"></button>`, code: imgAltWarning},

	// Fields.
	{kind: "server", markup: `<input name="q">`},
	{kind: "server", markup: `<div class="field"><input name={name}></div><section><select></select></section>`},
	{kind: "server", markup: `<form><Field><input name="q"><div><textarea></textarea></div></Field></form>`},
	{kind: "server", markup: `<form><label>Email <input name="email"></label><label><div><select></select></div> Size</label></form>`},
	{kind: "server", markup: `<label>Size <ul><li><input type="radio" name="size"></li></ul></label><label>B <Card><fieldset><select></select></fieldset></Card></label>`},
	{kind: "server", markup: `<label>Go <input type="image" src="/a.png"></label><label>Dark <form><button role="switch"></button></form></label>`},
	{kind: "server", markup: `<form><label for="a">A</label><input id="a"><textarea id="b"></textarea><label for="b">B</label></form>`},
	{kind: "server", markup: `<form><AuthLabel For="account-email"/><input id="account-email" type="email"></form>`},
	{kind: "page", markup: `<form><AuthLabel For="account-email"/><input id="account-email" type="email"></form>`},
	{kind: "server", markup: `<form><input id="q"></form>`},
	{kind: "page", markup: `<form><input id="q">{children}</form>`},
	{kind: "page", markup: `<form><label for={name}>Q</label><input id="q"></form>`},
	{kind: "page", markup: `<form><label for={name}>Q</label><input id={name}></form>`},
	{kind: "page", markup: `<form><my-label for="q">Q</my-label><input id="q"></form>`},
	{kind: "page", markup: `<form><input id={name}></form>`},
	{kind: "page", markup: "if ok {\n<label for=\"q\">Q</label>\n}\n<input id=\"q\">"},
	{kind: "server", markup: `<form><input aria-label="A"><input aria-labelledby="t"><input title="A"><input placeholder="A"><textarea placeholder={name}></textarea><select aria-label={name}></select></form>`},
	{kind: "server", markup: `<form><input type="hidden" name="a"><input type="submit"><input type="reset"><input type="button" value="A"><input type="HIDDEN"><input type={name}></form>`},
	{kind: "server", markup: `<form><input type="image" src="/a.png" alt="Go"><input type="image" src="/a.png" alt={name}><input type="image" src="/a.png" aria-label="Go"></form>`},
	{kind: "server", markup: `<form><input name="website" class="trap" tabindex="-1"><input type="file" class="picker" name="f"></form>`},
	{kind: "server", markup: `<form><div class="hidden"><input name="website"></div><input hidden><input style="display:none"></form>`},
	{kind: "server", markup: `<form><my-field><input name="q"></my-field></form>`},
	{kind: "server", markup: `<form><input type="hidden" weft:field={field}><label><input type="radio" weft:field={field} value="a"> A</label><input type="checkbox" weft:field={field} value="b" aria-label="B"></form>`},
	{kind: "server", markup: `<form><label for={name}>A</label><input type="radio" weft:field={field} value="a" id={name}></form>`},
	{kind: "page", markup: "package p\nimport \"github.com/weftwood/weftwood/render\"\ncomponent Page(field render.FormField) {\n<form><label for={field.ID()}>A</label><input weft:field={field}><label for=\"b\">B</label><input id=\"b\"></form>\n}"},
	{kind: "island", markup: `<div><input value={text} on:input={edit}></div>`},
	{kind: "server", markup: `<iframe src="/map" title="Map"></iframe><iframe src="/map" title={name}></iframe><iframe src="/a" aria-hidden="true" tabindex="-1"></iframe><iframe src="/a" hidden></iframe>`},
	{kind: "server", markup: `<html lang="en"><head><title>A</title></head><body></body></html>`},
	{kind: "server", markup: `<html lang={name}><head><title>A</title></head><body></body></html>`},

	// IDs.
	{kind: "server", markup: "for _, item := range items {\n<p id={item}>x</p>\n}"},
	{kind: "server", markup: "for i, item := range items {\nif i == 0 {\n<p id=\"first\">{item}</p>\n} else {\n<p>{item}</p>\n}\n}"},
	{kind: "server", markup: "for _, item := range items {\n<Card><p id=\"a\">{item}</p></Card>\n}"},
	{kind: "server", markup: "for _, item := range items {\n<svg><linearGradient id=\"g\"/><path fill=\"url(#g)\" d=\"M0 0\"/></svg>{item}\n}"},
	{kind: "server", markup: "if ok {\n<p id=\"a\">1</p>\n} else if name == \"\" {\n<p id=\"a\">2</p>\n} else {\n<p id=\"a\">3</p>\n}"},
	{kind: "server", markup: "if ok {\n<p id=\"a\">1</p>\n}\nif !ok {\n<p id=\"a\">2</p>\n}"},
	{kind: "server", markup: "await x := later {\n<p id=\"a\">{x}</p>\n} pending {\n<p id=\"a\">wait</p>\n} failed {\n<p id=\"a\">sorry</p>\n}"},
	{kind: "server", markup: `<Card><p id="a">1</p></Card><Card><p id="a">2</p></Card><p id="b"></p><Card><p id="b"></p></Card>`},
	{kind: "server", markup: `<p id="a">1</p><template><p id="a">2</p></template><p id="">3</p><p id="">4</p>`},
	{kind: "server", markup: `<label for="email">Email</label>`},
	{kind: "server", markup: `<form><label for="email">Email</label><AuthInput ID="email"/></form>`},
	{kind: "server", markup: `<form><label for="email">Email</label>{children}</form>`},
	{kind: "server", markup: `<form><label for="email">Email</label><input id={name}></form>`},
	{kind: "server", markup: `<form><label for="card">Card</label><div id="mount"></div></form>`},
	{kind: "server", markup: `<form><label for="date">Date</label><my-date name="date"></my-date><label for="">x</label></form>`},
	{kind: "page", markup: "<label for=\"a\">A</label>\nif ok {\n<select id=\"a\"></select>\n}"},

	// ARIA.
	{kind: "server", markup: `<p aria-live="polite" aria-atomic="TRUE" aria-relevant="additions text" aria-hidden="undefined" aria-expanded="">x</p>`},
	{kind: "server", markup: `<p aria-live={name} aria-level="2" aria-colindextext="A" aria-braillelabel="x" aria-description="x" aria-actions="a">x</p>`},
	{kind: "server", markup: `<my-tabs aria-foo="x" role="tabz" tabindex="4"></my-tabs>`},
	{kind: "server", markup: `<div role="doc-chapter">x</div><svg role="graphics-document" aria-label="x"/><div role="suggestion">x</div><div role="image" aria-label="x"></div><div role="">x</div>`},
	{kind: "server", markup: `<div role="switchable switch">x</div><div role={name}>x</div><span role="text">x</span>`},
	{kind: "island", markup: `<div><button type="button" aria-pressed={on} on:click={save}>x</button></div>`},

	// The keyboard.
	{kind: "server", markup: `<button aria-hidden="true" tabindex="-1">x</button><button aria-hidden="true" disabled>x</button><button aria-hidden="false">x</button>`},
	{kind: "server", markup: `<a aria-hidden="true">x</a><svg aria-hidden="true"/><div aria-hidden="true">x</div><input type="hidden" aria-hidden="true">`},
	{kind: "server", markup: `<button aria-hidden={name}>x</button><button aria-hidden="true" hidden>x</button><input class="trap" aria-hidden="true"><div aria-hidden="true" tabindex={name}>x</div>`},
	{kind: "server", markup: `<div tabindex="0">x</div><div tabindex="-1">x</div><div tabindex={name}>x</div>`},
	{kind: "island", markup: `<div tabindex="0" aria-hidden="true" on:focus={save}>x</div>`},
	{kind: "island", markup: `<div><button type="button" on:click={save}>x</button><a href="/" on:click={save}>x</a><label on:click={save}>x</label></div>`},
	{kind: "island", markup: `<div on:click={save}><button type="button">x</button></div>`},
	{kind: "island", markup: "<ul on:click={save}>\nfor _, row := range rows key={row} {\n<li>\nif on {\n<a href=\"/\">{row}</a>\n}\n</li>\n}\n</ul>"},
	{kind: "island", markup: `<div on:click={save}><server:Icon/></div>`},
	{kind: "island", markup: `<div><p role="button" tabindex="0" on:click={save}>x</p><p role="option" on:click={remove}>x</p><p tabindex="0" on:click={remove}>x</p></div>`},
	{kind: "island", markup: `<div><p on:click={save} on:keydown={edit}>x</p></div>`},
	{kind: "island", markup: `<div on:keydown={edit}><p on:click={save}>x</p></div>`},
	{kind: "island", markup: `<div><button type="button"><span on:click={save}>x</span></button></div>`},
	{kind: "island", markup: `<div><h2 on:click={save}>x</h2><button type="button" on:click={save}>x</button></div>`},
	{kind: "island", markup: `<div><div class="backdrop" on:click={save}></div>{text}</div>`},
	{kind: "island", markup: `<div><p on:click={(event) => event.stopPropagation()}>x</p></div>`},
	{kind: "island", markup: `<div><p aria-hidden="true" on:click={save}>x</p><canvas on:click={save}></canvas></div>`},
}

func (c accessibilityCase) source() string {
	if strings.HasPrefix(c.markup, "package") {
		return c.markup
	}
	if c.kind == "island" {
		return `package p
type PageProps struct { Rows []string }
component Icon() { <i>x</i> }
island component Page(props PageProps) {
state rows = props.Rows
state text = ""
state on = false
<script lang="ts">
const save = () => on.set(true)
const edit = (event: Event) => text.set("")
const remove = (row: string) => rows.update(all => all.filter(r => r !== row))
</script>
` + c.markup + "\n}\n"
	}
	return "package p\ncomponent Page(ok bool, name string, field render.FormField, items []string, later route.Later[string]) {\n" + c.markup + "\n}\n"
}

// check compiles src and returns the diagnostics.
func (c accessibilityCase) check(t *testing.T, src string) []Diagnostic {
	t.Helper()
	if c.kind != "page" {
		_, diags := Compile("file.weft", []byte(src))
		return diags
	}
	p := newParser("file.weft", []byte(src))
	program := p.parse()
	if !p.failed() {
		p.checkAccessibility(program, "Page")
	}
	return p.diagnostics
}

func TestAccessibilityWarnings(t *testing.T) {
	for _, tt := range accessibilityWarnings {
		marked := tt.source()
		src := strings.NewReplacer("«", "", "»", "").Replace(marked)
		var want []string
		for rest, before := marked, 0; ; {
			head, tail, ok := strings.Cut(rest, "«")
			if !ok {
				break
			}
			text, tail, _ := strings.Cut(tail, "»")
			at := before + len(head)
			line := 1 + strings.Count(src[:at], "\n")
			col := at - strings.LastIndexByte(src[:at], '\n')
			want = append(want, fmt.Sprintf("%d:%d-%d:%d %s warning", line, col, line, col+len(text), tt.code))
			rest, before = tail, at+len(text)
		}
		var got []string
		diags := tt.check(t, src)
		for _, d := range diags {
			got = append(got, fmt.Sprintf("%d:%d-%d:%d %s %s", d.Line, d.Column, d.EndLine, d.EndColumn, d.Code, d.Severity))
			if !strings.Contains(d.Message, tt.message) {
				t.Errorf("%s: message %q does not contain %q", tt.markup, d.Message, tt.message)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n got %v\nwant %v", tt.markup, diags, want)
		}
	}
}

func TestAccessibilitySilent(t *testing.T) {
	for _, tt := range accessibilitySilent {
		for _, d := range tt.check(t, tt.source()) {
			if d.Code != tt.code {
				t.Errorf("%s: %v", tt.markup, d)
			}
		}
	}
}

// A script can handle keys, fill a heading, or make a click that only helps the
// mouse.
func TestAccessibilityScript(t *testing.T) {
	for script, want := range map[string]int{
		`const save = () => on.set(true)`:                                2,
		`$root.addEventListener("click", () => {}); const save = 1`:      1,
		`window.addEventListener("keydown", () => {}); const save = 1`:   1,
		`document.addEventListener("keydown", () => {}); const save = 1`: 0,
		`const save = (e: Event) => e.stopPropagation()`:                 1,
	} {
		src := "package p\ntype PageProps struct{}\nisland component Page(props PageProps) {\nstate on = false\n<script lang=\"ts\">" +
			script + "</script>\n<div><p on:click={save}>{on}</p><h2></h2></div>\n}\n"
		if _, diags := Compile("file.weft", []byte(src)); len(diags) != want {
			t.Errorf("%s: %v", script, diags)
		}
	}
}

// Route files take another way through the compiler, which knows that no
// component calls a page.
func TestAccessibilityRoute(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	if err := os.Mkdir(app, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "go.mod"), []byte("module example.com/a\n"))
	write(t, filepath.Join(dir, "weft.json"), []byte(`{"routes": "app"}`))
	write(t, filepath.Join(app, "page.weft"), []byte("package app\ncomponent Page() {\n<input id=\"q\">\n}\ncomponent Part() {\n<input id=\"r\">\n}\n"))
	pkg, err := AnalyzePackage(app, os.ReadFile)
	if err != nil || len(pkg.Files) != 1 {
		t.Fatalf("%v, %v", pkg, err)
	}
	if d := pkg.Files[0].Diagnostics; len(d) != 1 || d[0].Code != nameWarning || d[0].Line != 3 {
		t.Fatalf("got %v", d)
	}
}

func TestAccessibilityLimit(t *testing.T) {
	bad := strings.Repeat("<button></button>\n", 60)
	if _, diags := Compile("file.weft", []byte("package p\ncomponent Page() {\n"+bad+"}\n")); len(diags) != 50 {
		t.Errorf("got %d warnings, want 50", len(diags))
	}
	out, diags := Compile("file.weft", []byte("package p\ncomponent Page() {\n"+bad+"<div>\n}\n"))
	if out != nil || len(diags) != 1 || diags[0].Severity != "error" {
		t.Errorf("warnings beside an error: %v", diags)
	}
}

// The check only reads: with and without it the output is the same.
func TestAccessibilityOutput(t *testing.T) {
	for _, tt := range slices.Concat(accessibilityWarnings, accessibilitySilent) {
		src := []byte(strings.NewReplacer("«", "", "»", "").Replace(tt.source()))
		output := func(check bool) []byte {
			p := newParser("file.weft", src)
			program := p.parse()
			p.planIslands(&program, nil)
			if check {
				p.checkAccessibility(program, "Page")
			}
			client, _ := p.generateClient(program)
			out, _, _, err := generate(*p, program)
			if err != nil || p.failed() {
				t.Fatalf("%s: %v %v", tt.markup, err, p.diagnostics)
			}
			return append(out, client...)
		}
		if !bytes.Equal(output(false), output(true)) {
			t.Errorf("%s: the check changed the output", tt.markup)
		}
	}
}

func TestAccessibilityOrder(t *testing.T) {
	_, diags := Compile("file.weft", []byte("package p\ncomponent Page() {\n<button></button>\n<p tabindex=\"1\">x</p>\n<h2></h2>\n}\n"))
	if len(diags) != 3 || diags[0].Line != 3 || diags[1].Line != 4 || diags[2].Line != 5 {
		t.Errorf("not in the order of the file: %v", diags)
	}
}
