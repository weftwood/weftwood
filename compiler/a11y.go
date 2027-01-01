package compiler

import (
	"cmp"
	"html"
	"slices"
	"strconv"
	"strings"
)

// ariaAttrs are the attributes of WAI-ARIA 1.3, with the values of those that
// have a fixed set. aria-actions is newer; axe-core and browsers know it.
var ariaAttrs = map[string]string{
	"aria-actions": "", "aria-activedescendant": "", "aria-braillelabel": "", "aria-brailleroledescription": "",
	"aria-colcount": "", "aria-colindex": "", "aria-colindextext": "", "aria-colspan": "", "aria-controls": "",
	"aria-describedby": "", "aria-description": "", "aria-details": "", "aria-errormessage": "", "aria-flowto": "",
	"aria-keyshortcuts": "", "aria-label": "", "aria-labelledby": "", "aria-level": "", "aria-owns": "",
	"aria-placeholder": "", "aria-posinset": "", "aria-roledescription": "", "aria-rowcount": "", "aria-rowindex": "",
	"aria-rowindextext": "", "aria-rowspan": "", "aria-setsize": "", "aria-valuemax": "", "aria-valuemin": "",
	"aria-valuenow": "", "aria-valuetext": "",

	"aria-atomic":          "true false",
	"aria-autocomplete":    "inline list both none",
	"aria-busy":            "true false",
	"aria-checked":         "true false mixed undefined",
	"aria-current":         "page step location date time true false",
	"aria-disabled":        "true false",
	"aria-dropeffect":      "copy execute link move none popup",
	"aria-expanded":        "true false undefined",
	"aria-grabbed":         "true false undefined",
	"aria-haspopup":        "true false menu listbox tree grid dialog",
	"aria-hidden":          "true false undefined",
	"aria-invalid":         "true false grammar spelling",
	"aria-live":            "polite assertive off",
	"aria-modal":           "true false",
	"aria-multiline":       "true false",
	"aria-multiselectable": "true false",
	"aria-orientation":     "horizontal vertical undefined",
	"aria-pressed":         "true false mixed undefined",
	"aria-readonly":        "true false",
	"aria-relevant":        "additions removals text all",
	"aria-required":        "true false",
	"aria-selected":        "true false undefined",
	"aria-sort":            "ascending descending other none",
}

// ariaRoles are the roles of WAI-ARIA 1.3 without the abstract ones, of
// DPUB-ARIA 1.1 and of WAI-ARIA Graphics, and text, which WebKit supports.
var ariaRoles = words("alert alertdialog application article banner blockquote button caption cell checkbox code columnheader combobox comment complementary contentinfo definition deletion dialog directory document emphasis feed figure form generic grid gridcell group heading image img insertion link list listbox listitem log main mark marquee math menu menubar menuitem menuitemcheckbox menuitemradio meter navigation none note option paragraph presentation progressbar radio radiogroup region row rowgroup rowheader scrollbar search searchbox sectionfooter sectionheader separator slider spinbutton status strong subscript suggestion superscript switch tab table tablist tabpanel term text textbox time timer toolbar tooltip tree treegrid treeitem " +
	"doc-abstract doc-acknowledgments doc-afterword doc-appendix doc-backlink doc-biblioentry doc-bibliography doc-biblioref doc-chapter doc-colophon doc-conclusion doc-cover doc-credit doc-credits doc-dedication doc-endnote doc-endnotes doc-epigraph doc-epilogue doc-errata doc-example doc-footnote doc-foreword doc-glossary doc-glossref doc-index doc-introduction doc-noteref doc-notice doc-pagebreak doc-pagefooter doc-pageheader doc-pagelist doc-part doc-preface doc-prologue doc-pullquote doc-qna doc-subtitle doc-tip doc-toc " +
	"graphics-document graphics-object graphics-symbol")

// namedRoles are the roles of links and buttons that need a name.
var namedRoles = words("button checkbox combobox link menuitem menuitemcheckbox menuitemradio option radio switch tab treeitem")

// opaqueTags have a name or content that their markup does not show. A <use>
// has the title of the symbol it shows.
var opaqueTags = words("audio canvas embed iframe input math meter noscript object progress script select slot style template textarea use video")

var interactiveTags = words("a audio button canvas details embed iframe input label object select summary textarea video")
var clickTags = words("article aside b dd div dl dt em figcaption figure footer h1 h2 h3 h4 h5 h6 header i img li main menu nav ol p pre section small span strong table tbody td tfoot th thead tr ul")

// unlabelledTags are never in a <label>, whoever calls the component. <div> and
// <section> can be: they are the root of many small components.
var unlabelledTags = words("aside body dialog fieldset footer form header html main nav ol table ul")

// a11y looks for markup in one component that some people cannot use. A false
// alarm is worse than a missed problem, so whatever the compiler cannot see
// counts as the missing part.
type a11y struct {
	*parser
	head   bool // {head} is markup
	island bool
	page   bool // the component of a route, which no other component calls
	keys   bool // the script of the island may handle keys, or have clicks that need none
	dom    bool // the script of the island may fill empty elements

	open       bool // other markup can appear in the component
	dynamicID  bool
	dynamicFor bool
	ids        map[string][]idUse
	labels     map[string]bool // values of for
	fors       []attribute     // whose target must be in this component
	unnamed    []unnamed
	handlers   map[string]bool // of clicks on interactive elements
	clicks     []attribute     // on other elements
}

type idUse struct {
	at     int
	branch *branch
}

// unnamed is an element that only a <label for> can name.
type unnamed struct {
	el      element
	message string
	button  bool // it has other ways to get a name, and rarely a <label>
}

// place is what an element inherits from those around it.
type place struct {
	silent bool // hidden, or in a custom element that may change it
	keys   bool // an outer element handles keys or is interactive
	form   bool
	label  labelling
	branch *branch
}

type labelling int

const (
	byCaller labelling = iota // the caller may have put the component in a <label>
	maybe                     // in a component that may have one
	never
	labelled
)

func (l labelling) inside(next labelling) labelling {
	if l == labelled {
		return l
	}
	return next
}

// branch is markup that is not always on the page.
type branch struct {
	outer *branch
	kind  string // if, for, await, or call
}

// checkAccessibility runs last, on a file without errors, so its warnings never
// take the place of an error. page names the component of a route file.
func (p *parser) checkAccessibility(program program, page string) {
	first := len(p.diagnostics)
	for _, c := range program.components {
		a := a11y{
			parser: p, head: c.head, island: c.island != nil, page: c.name.text == page,
			ids: make(map[string][]idUse), labels: make(map[string]bool), handlers: make(map[string]bool),
		}
		if a.island && c.island.script != nil {
			script := c.island.script.text
			a.keys = strings.Contains(script, "keydown") || strings.Contains(script, "keyup") || strings.Contains(script, "keypress") || passesOn(script)
			a.dom = strings.Contains(script, "$root") || strings.Contains(script, "document.")
			a.open = a.dom
		}
		var at place
		if a.page {
			at.label = never
		}
		a.nodes(c.body, at)
		a.finish()
	}
	slices.SortStableFunc(p.diagnostics[first:], func(a, b Diagnostic) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
}

func (p *parser) warn(f fragment, code, message string, args ...any) {
	n := len(p.diagnostics)
	p.report(f.at, code, "warning", message, args...)
	if len(p.diagnostics) > n {
		pos := p.position(f.at + len(f.text))
		p.diagnostics[n].EndLine, p.diagnostics[n].EndColumn = pos.Line, pos.Column
	}
}

func (a *a11y) nodes(nodes []node, at place) {
	in := func(kind string) place {
		inner := at
		inner.branch = &branch{at.branch, kind}
		return inner
	}
	for _, n := range nodes {
		switch n := n.(type) {
		case interpolation:
			a.open = a.open || n.text == "children" || a.head && n.text == "head"
		case element:
			if n.call {
				a.open = true
				inner := in("call")
				inner.label = at.label.inside(maybe)
				a.nodes(n.body, inner)
			} else {
				a.element(n, at)
			}
		case control:
			for c := &n; c != nil; c = c.other {
				a.nodes(c.body, in(n.kind))
			}
		case awaitNode:
			a.nodes(n.body, in("await")) // or live, which renders once, too
			a.nodes(n.pending, in("await"))
			a.nodes(n.failed, in("await"))
		}
	}
}

func (a *a11y) element(el element, at place) {
	tag := el.name.text
	if tag == "template" {
		a.open = true
		return
	}
	custom := customElement(el)
	a.open = a.open || custom || filledByScript(el)
	if !custom {
		a.aria(el)
	}
	a.id(el, at)
	if tag == "label" {
		if target := el.attr("for"); target != nil && target.dynamic {
			a.dynamicFor = true
		} else if has(el, "for") {
			a.labels[target.value.text] = true
			if at.form || a.page {
				a.fors = append(a.fors, *target)
			}
		}
	}

	hidden := el.attr("aria-hidden")
	if ariaHidden(el) && !at.silent && !custom && !unseen(el) && focusable(el) {
		a.warn(hidden.name, keyboardWarning, "<%s> takes the keyboard focus, but aria-hidden=\"true\" hides it from screen readers; remove aria-hidden, or take it out of the Tab order with tabindex=\"-1\"", tag)
	}
	at.silent = at.silent || custom || unseen(el) || hidden != nil && hidden.dynamic || ariaHidden(el)
	if !at.silent && !el.svg {
		a.name(el, at)
		a.click(el, at)
	}

	at.keys = at.keys || interactive(el) || handlesKeys(el)
	at.form = at.form || tag == "form"
	switch {
	case tag == "label":
		at.label = labelled
	case unlabelledTags[tag]:
		at.label = at.label.inside(never)
	}
	if !opaqueTags[tag] {
		a.nodes(el.body, at)
	}
}

// aria checks the attributes that are wrong wherever they are.
func (a *a11y) aria(el element) {
	for _, attr := range el.attrs {
		name, value := attr.name.text, attr.value.text
		if name == "tabindex" && !attr.dynamic {
			if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n > 0 {
				a.warn(attr.name, keyboardWarning, "tabindex=\"%d\" puts the element before the rest of the page in the Tab order; use tabindex=\"0\" and order the markup instead", n)
			}
		}
		if name == "role" && !attr.dynamic {
			roles := strings.Fields(strings.ToLower(value))
			if len(roles) > 0 && !slices.ContainsFunc(roles, func(role string) bool { return ariaRoles[role] }) {
				a.warn(attr.value, ariaWarning, "%q is not a role that browsers support, so it has no effect%s", value, suggest(roles[0], ariaRoles))
			}
		}
		if !strings.HasPrefix(name, "aria-") {
			continue
		}
		allowed, ok := ariaAttrs[name]
		if !ok {
			a.warn(attr.name, ariaWarning, "%q is not an ARIA attribute, so it has no effect%s", name, suggest(name, ariaAttrs))
			continue
		}
		if allowed == "" || attr.dynamic {
			continue
		}
		values, known := strings.Fields(strings.ToLower(value)), strings.Fields(allowed)
		list := name == "aria-relevant" || name == "aria-dropeffect"
		if len(values) > 1 && !list || slices.ContainsFunc(values, func(v string) bool { return !slices.Contains(known, v) }) {
			a.warn(attr.value, ariaWarning, "%q is not a value of %s; use one of %s", value, name, strings.Join(known, ", "))
		}
	}
}

func (a *a11y) id(el element, at place) {
	id := el.attr("id")
	if id == nil {
		a.dynamicID = a.dynamicID || namedByField(el)
		return
	}
	if id.dynamic {
		a.dynamicID = true
		return
	}
	name := id.value.text
	if name == "" {
		return
	}
	uses := a.ids[name]
	a.ids[name] = append(uses, idUse{id.value.at, at.branch})
	if el.svg { // copies of a gradient or a symbol are all the same
		return
	}
	if at.branch.repeats() {
		a.warn(id.value, idWarning, "id %q is in a loop, so several elements have it; make it different for each item", name)
		return
	}
	for _, use := range uses {
		if at.branch.within(use.branch) || use.branch.within(at.branch) {
			a.warn(id.value, idWarning, "id %q is already used on line %d; an id must be unique on the page", name, a.position(use.at).Line)
			return
		}
	}
}

// repeats reports whether a loop always renders the branch more than once. A
// condition in the loop may choose one item.
func (b *branch) repeats() bool {
	for b != nil && b.kind == "await" {
		b = b.outer
	}
	return b != nil && b.kind == "for"
}

// within reports whether everything in outer is on the page when b is. A
// component may leave out its children.
func (b *branch) within(outer *branch) bool {
	for ; b != outer; b = b.outer {
		if b == nil || b.kind == "call" {
			return false
		}
	}
	return true
}

// name looks for elements that a screen reader cannot name.
func (a *a11y) name(el element, at place) {
	tag := el.name.text
	if tag == "html" && !has(el, "lang") {
		a.warn(el.name, nameWarning, "<html> has no lang, which a screen reader needs to pronounce the text; add the language of the page, as in lang=\"en\"")
	}
	role, ok := staticRole(el)
	if !ok || role == "none" || role == "presentation" || has(el, "aria-label", "aria-labelledby", "title") {
		return
	}
	filled := filledByScript(el) || a.dom && leaf(el)
	switch {
	case tag == "iframe":
		if n, ok := tabindex(el); ok && n >= 0 {
			a.warn(el.name, nameWarning, "<iframe> has no title; say what it shows, as in title=\"Map\"")
		}
	case headings[tag]:
		if (role == "" || role == "heading") && !filled && !mayName(el.body) {
			a.warn(el.name, nameWarning, "<%s> has no text for a screen reader; put text in it, or use another element", tag)
		}
	case tag == "a" && el.attr("href") != nil, tag == "button":
		if role != "" && !namedRoles[role] || filled || mayName(el.body) {
			return
		}
		message := "<" + tag + "> has no name for a screen reader; put text in it, or add an aria-label that says what it does"
		plain := role == "" || role == "button" // others, such as a switch, often have a <label>
		if tag == "a" {
			a.warn(el.name, nameWarning, "%s", message)
		} else if at.label == never || at.label == byCaller && plain {
			a.unnamed = append(a.unnamed, unnamed{el, message, plain})
		}
	case tag == "input" || tag == "select" || tag == "textarea":
		a.control(el, at)
	}
}

func (a *a11y) control(el element, at place) {
	tag, kind := el.name.text, ""
	if typ := el.attr("type"); tag == "input" && typ != nil {
		if typ.dynamic {
			return
		}
		kind = strings.ToLower(typ.value.text)
	}
	switch kind {
	case "hidden", "submit", "reset", "button":
		return
	case "image":
		if at.label != maybe && at.label != labelled && !has(el, "alt") {
			a.unnamed = append(a.unnamed, unnamed{el, "<input type=\"image\"> has no alt; say what the button does, as in alt=\"Search\"", true})
		}
		return
	case "file":
		// CSS often hides it, and a button opens it.
		if el.attr("class") != nil {
			return
		}
	}
	// A field that the Tab key skips is often a trap for bots, hidden by CSS.
	n, ok := tabindex(el)
	if !ok || n < 0 || at.label != never || namedByField(el) || has(el, "placeholder") {
		return
	}
	a.unnamed = append(a.unnamed, unnamed{el, "<" + tag + "> has no label; put it in a <label> with text, or add an aria-label", false})
}

// namedByField reports whether weft:field gives an element the id that a label can
// name. Radio buttons and checkboxes with a value have none, as they share a field.
func namedByField(el element) bool {
	typ := el.fieldType()
	return el.attr(formFieldAttr) != nil && typ != "radio" && typ != "checkbox"
}

// click remembers clicks that the keyboard cannot make.
func (a *a11y) click(el element, at place) {
	click := el.attr("on:click")
	if !a.island || click == nil {
		return
	}
	if interactive(el) {
		a.handlers[click.value.text] = true
		return
	}
	// Without content it is a backdrop.
	if !clickTags[el.name.text] || a.keys || at.keys || handlesKeys(el) || leaf(el) && el.name.text != "img" ||
		passesOn(click.value.text) || mayInteract(el.body) {
		return
	}
	a.clicks = append(a.clicks, *click)
}

// finish reports what depends on the whole component.
func (a *a11y) finish() {
	for _, u := range a.unnamed {
		if id := u.el.attr("id"); id != nil {
			static := !id.dynamic
			if a.dynamicFor || static && a.labels[id.value.text] || !u.button && !(static && a.page && !a.open) {
				continue
			}
		}
		a.warn(u.el.name, nameWarning, "%s", u.message)
	}
	for _, target := range a.fors {
		if name := target.value.text; !a.open && !a.dynamicID && len(a.ids[name]) == 0 {
			a.warn(target.value, idWarning, "no element here has the id %q, so this <label> labels nothing", name)
		}
	}
	for _, click := range a.clicks {
		if !a.handlers[click.value.text] {
			a.warn(click.name, keyboardWarning, "the keyboard cannot reach this on:click; put it on a <button>, or on a link if it opens a page")
		}
	}
}

// has reports whether one of the attributes has a value, or may have one.
func has(el element, names ...string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		a := el.attr(name)
		return a != nil && (a.dynamic || strings.TrimSpace(a.value.text) != "")
	})
}

// staticRole returns the role that browsers use, or "" without a valid one.
func staticRole(el element) (string, bool) {
	a := el.attr("role")
	if a == nil {
		return "", true
	}
	for role := range strings.FieldsSeq(strings.ToLower(a.value.text)) {
		if ariaRoles[role] {
			return role, true
		}
	}
	return "", !a.dynamic
}

// tabindex returns the static tabindex, or 0 without one.
func tabindex(el element) (int, bool) {
	a := el.attr("tabindex")
	if a == nil {
		return 0, true
	}
	n, err := strconv.Atoi(strings.TrimSpace(a.value.text))
	return n, !a.dynamic && err == nil
}

func customElement(el element) bool {
	return strings.Contains(el.name.text, "-") || el.attr("is") != nil
}

// unseen reports whether an element is hidden from everyone until a script
// shows it, and perhaps completes it.
func unseen(el element) bool {
	for _, name := range []string{"hidden", "inert"} {
		if a := el.attr(name); a != nil && !a.dynamic {
			return true
		}
	}
	if a := el.attr("style"); a != nil {
		style := strings.ToLower(strings.Join(strings.Fields(a.value.text), ""))
		if strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden") {
			return true
		}
	}
	a := el.attr("class")
	return a != nil && !a.dynamic && slices.ContainsFunc(strings.Fields(a.value.text), func(class string) bool {
		return class == "hidden" || class == "invisible" || class == "d-none"
	})
}

func ariaHidden(el element) bool {
	a := el.attr("aria-hidden")
	return a != nil && !a.dynamic && strings.EqualFold(a.value.text, "true")
}

func leaf(el element) bool {
	return !slices.ContainsFunc(el.body, func(n node) bool {
		text, ok := n.(literal)
		return !ok || hasText(text)
	})
}

// filledByScript reports whether an element is empty but has a mark by which a
// script finds it.
func filledByScript(el element) bool {
	return !el.svg && !el.void && el.name.text != "select" && el.name.text != "textarea" && leaf(el) &&
		slices.ContainsFunc(el.attrs, func(a attribute) bool {
			return a.name.text == "id" || strings.HasPrefix(a.name.text, "data-")
		})
}

// hasText reports whether a literal is more than space or a comment.
func hasText(text literal) bool {
	return !strings.HasPrefix(string(text), "<") && strings.TrimSpace(html.UnescapeString(string(text))) != ""
}

// mayName reports whether content can give its element a name.
func mayName(nodes []node) bool {
	return slices.ContainsFunc(nodes, func(n node) bool {
		switch n := n.(type) {
		case literal:
			return hasText(n)
		case control:
			return mayName(n.body) || n.other != nil && mayName([]node{*n.other})
		case awaitNode:
			return mayName(n.body) || mayName(n.pending) || mayName(n.failed)
		case element:
			if n.call {
				return true
			}
			if ariaHidden(n) {
				return false
			}
			return customElement(n) || opaqueTags[n.name.text] || filledByScript(n) ||
				has(n, "alt", "aria-label", "aria-labelledby", "title") ||
				n.name.text == "img" && n.attr("alt") == nil || // has a warning of its own
				mayName(n.body)
		}
		return true
	})
}

func interactive(el element) bool {
	return interactiveTags[el.name.text] || customElement(el) ||
		el.attr("role") != nil || el.attr("tabindex") != nil || el.attr("contenteditable") != nil
}

func mayInteract(nodes []node) bool {
	return slices.ContainsFunc(nodes, func(n node) bool {
		switch n := n.(type) {
		case interpolation:
			return n.text == "children"
		case control:
			return mayInteract(n.body) || n.other != nil && mayInteract([]node{*n.other})
		case awaitNode:
			return true
		case element:
			return n.call || !n.svg && (n.name.text == "template" || interactive(n) || mayInteract(n.body))
		}
		return false
	})
}

// passesOn reports whether code only helps the mouse: it moves the focus, or
// keeps a click from an element around it.
func passesOn(code string) bool {
	return strings.Contains(code, "stopPropagation") || strings.Contains(code, "focus(")
}

func handlesKeys(el element) bool {
	return el.attr("on:keydown") != nil || el.attr("on:keyup") != nil || el.attr("on:keypress") != nil
}

func focusable(el element) bool {
	n, ok := tabindex(el)
	if !ok || n < 0 || el.attr("disabled") != nil || el.attr("on:focus") != nil {
		return false // or it passes the focus on
	}
	switch el.name.text {
	case "a":
		return el.attr("href") != nil || el.attr("tabindex") != nil
	case "button":
		return true
	case "input", "select", "textarea":
		// CSS often hides a field that a script or a trap for bots uses.
		typ := el.attr("type")
		return el.attr("class") == nil && (typ == nil || !typ.dynamic && !strings.EqualFold(typ.value.text, "hidden"))
	}
	return el.attr("tabindex") != nil
}

// suggest names the word that was probably meant.
func suggest[T any](word string, known map[string]T) string {
	best, least := "", 3
	for candidate := range known {
		if d := editDistance(word, candidate); d < least || d == least && candidate < best {
			best, least = candidate, d
		}
	}
	if best == "" {
		return ""
	}
	return "; did you mean " + strconv.Quote(best) + "?"
}

func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			cost := diagonal
			if a[i] != b[j] {
				cost++
			}
			diagonal = row[j+1]
			row[j+1] = min(cost, diagonal+1, row[j]+1)
		}
	}
	return row[len(b)]
}

// livePause is what a file says about pausing live blocks. Whether something is
// wrong depends on the whole app: one control is enough, on any of its pages.
type livePause struct {
	warning *Diagnostic // for the first live block, if the app has no control
	control bool        // it has one, or something that could be one
	from    []string    // names of the packages whose components it uses
}

func (p *parser) findPause(prog program) livePause {
	var found livePause
	script := func(decl *islandDecl) {
		if decl != nil && decl.script != nil {
			code := decl.script.text
			found.control = found.control || strings.Contains(code, "data-weft-pause") || strings.Contains(code, "weftPause")
		}
	}
	for _, c := range prog.components {
		script(c.island)
	}
	programHas(prog, func(n node) bool {
		switch n := n.(type) {
		case awaitNode:
			if n.live() && found.warning == nil {
				start, end := p.position(n.keyword.at), p.position(n.keyword.at+len(n.keyword.text))
				found.warning = &Diagnostic{
					File: start.Filename, Line: start.Line, Column: start.Column, EndLine: end.Line, EndColumn: end.Column,
					Code: pauseWarning, Severity: "warning",
					Message: `people cannot pause the live blocks of this app; add <button type="button" data-weft-pause="live">Pause updates</button>, for example to a layout`,
				}
			}
		case control:
			script(n.prelude)
		case element:
			if n.call {
				if pkg, _, ok := strings.Cut(n.name.text, "."); ok {
					found.from = append(found.from, pkg)
				}
				break
			}
			a := n.attr("data-weft-pause")
			found.control = found.control || customElement(n) || a != nil && (a.dynamic || a.value.text == "live")
		}
		return false
	})
	return found
}
