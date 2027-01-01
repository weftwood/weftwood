package compiler

import (
	"cmp"
	"go/token"
	"html"
	"slices"
	"strings"
)

const (
	formFieldAttr = "weft:field"
	addRowAttr    = "weft:add"
	removeRowAttr = "weft:remove"

	// styleAttr begins the attribute that style:--name={...} becomes.
	styleAttr = "data-style-"
)

// loadAttr on the call of an island says when the browser activates it. An app
// with file routes also downloads its code then.
const loadAttr = "weft:load"

// currentAttr marks an <a> whose aria-current follows the request URL without
// changing the hash of an enclosing layout.
const currentAttr = "weft:current"

// loadModes maps its values to constants of the render package.
var loadModes = map[string]string{"visible": "OnVisible", "idle": "OnIdle", "interaction": "OnInteraction"}

var headings = words("h1 h2 h3 h4 h5 h6")

var voidTags = words("area base br col embed hr img input link meta param source track wbr")
var rawTags = words("script style iframe xmp noembed noframes noscript")
var paragraphClosers = words("address article aside blockquote center details dialog dir div dl fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 header hgroup hr li listing main menu nav ol p plaintext pre search section summary table ul xmp")
var buttonContent = words("a audio button details embed iframe input label select textarea video object")
var booleanAttrs = words("allowfullscreen async autofocus autoplay checked controls default defer disabled formnovalidate hidden inert ismap itemscope loop multiple muted nomodule novalidate open playsinline readonly required reversed selected")

// optionalAttrs have a value that can be left out in HTML.
var optionalAttrs = words("contenteditable crossorigin download popover")
var urlAttrs = words("action background cite classid codebase data dynsrc formaction href icon itemid longdesc lowsrc manifest poster profile src usemap")
var specializedAttrs = words("archive attributionsrc imagesrcset itemtype ping srcdoc srcset style")

// jsxAttrs are names from React that browsers ignore.
var jsxAttrs = map[string]string{
	"classname": "use class",
	"htmlfor":   "use for",
	"key":       "lists in an island take it in the loop: for _, item := range items key={item.ID} {",
}

func words(s string) map[string]bool {
	set := make(map[string]bool)
	for word := range strings.FieldsSeq(s) {
		set[word] = true
	}
	return set
}

func (p *parser) parseElement() (element, bool) {
	start := p.i
	p.i++ // <
	name := p.tagName()
	svg := p.svg || name.text == "svg"
	server := !svg && p.island && strings.HasPrefix(name.text, "server:")
	if server {
		name = fragment{strings.TrimPrefix(name.text, "server:"), name.at + len("server:")}
	}
	el := element{name: name, svg: svg, call: !svg && componentTag(name.text), server: server}
	if server && !el.call {
		p.span(name, islandError, "use <server:Component .../> with an uppercase component name")
	}
	if name.text == "" || !letter(name.text[0]) || strings.Contains(name.text, ":") {
		p.error(start, syntaxError, "expected an HTML tag or component name after <")
		return el, false
	}
	if el.call {
		pkg, component, qualified := strings.Cut(name.text, ".")
		if !qualified {
			component = pkg
		}
		if !token.IsIdentifier(component) || !upperStart(component) {
			p.error(name.at, componentError, "invalid component name %q", name.text)
		}
	} else if !svg {
		el.name.text = strings.ToLower(name.text)
		el.void = voidTags[el.name.text]
	}

	var selfClosing bool
	seen := make(map[string]bool)
	for {
		before := p.i
		p.skipSpace()
		if p.take("/>") {
			selfClosing = true
			break
		}
		if p.take(">") {
			break
		}
		if p.eof() || p.has("<") || p.has("}") {
			p.error(p.i, syntaxError, "expected > after <%s", name.text)
			return el, false
		}
		if before == p.i {
			p.error(p.i, syntaxError, "expected whitespace before attribute")
		}
		attr, ok := p.parseAttr(el)
		if !ok {
			continue
		}
		if seen[attr.name.text] {
			p.error(attr.name.at, duplicateAttr, "duplicate attribute %q", attr.name.text)
		}
		seen[attr.name.text] = true
		if attr.name.text == loadAttr && !svg {
			el.load = p.loadMode(el, attr)
			continue
		}
		el.attrs = append(el.attrs, attr)
	}

	if !el.call && !svg && el.name.text == "script" && isGLSLScript(el) {
		if !p.island {
			p.error(start, clientSyntax, "<script lang=\"glsl\"> is only allowed in an island component")
		} else {
			p.error(start, islandError, "<script lang=\"glsl\"> must appear once in the island prelude, before markup")
		}
		if !selfClosing {
			if end := strings.Index(p.src[p.i:], "</script>"); end >= 0 {
				p.i += end + len("</script>")
			} else {
				p.i = len(p.src)
			}
		}
		return el, false
	}

	if svg {
		p.validateSVG(el)
		el.selfClosing = selfClosing
	} else if !el.call {
		p.validateElement(el, seen)
		if seen[formFieldAttr] {
			p.validateFormControl(el)
		}
		if seen[addRowAttr] || seen[removeRowAttr] {
			p.validateRowButton(el)
		}
		if seen[currentAttr] {
			p.validateCurrent(el)
		}
		if seen[calcAttr] {
			p.validateCalc(&el)
		}
		for _, a := range el.attrs {
			if instead := jsxAttrs[a.name.text]; instead != "" {
				p.report(a.name.at, jsxAttrWarning, "warning", "%q is not an HTML attribute; %s", p.src[a.name.at:a.name.at+len(a.name.text)], instead)
			}
		}
		if a := el.attr("value"); a != nil && !a.dynamic && el.name.text == "select" {
			p.report(a.name.at, jsxAttrWarning, "warning", "browsers ignore a fixed value on <select>; use selected on an <option>, or value={...}")
		} else if a != nil && el.name.text == "textarea" && !p.island {
			p.report(a.name.at, jsxAttrWarning, "warning", "browsers ignore value on <textarea>; put the text between the tags: <textarea>{text}</textarea>")
		}
		if el.name.text == "img" && !seen["alt"] {
			p.report(start, imgAltWarning, "warning", "<img> is missing an alt attribute")
		}
	}
	if server && !selfClosing {
		p.span(name, islandError, "use a self-closing server component call without children")
	}
	if el.void || selfClosing {
		if !el.void && !el.call && !svg {
			p.error(start, tagError, "<%s> requires an explicit closing tag", el.name.text)
		}
		return el, true
	}

	outer := p.parent
	if p.parent = ""; !el.call {
		p.parent = el.name.text
		p.ancestors = append(p.ancestors, el.name.text)
	}
	outerSVG := p.svg
	p.svg = svg
	switch {
	case !el.call && !svg && rawTags[el.name.text]:
		el.body = p.rawBody(el.name.text)
	case !el.call && (el.name.text == "title" || el.name.text == "textarea" || svg && el.name.text == "desc"):
		el.body = p.textBody(el.name.text)
	default:
		el.body = p.sequence(true)
	}
	p.svg = outerSVG
	if !el.call && !el.svg && seen[calcAttr] {
		p.emptyCalc(&el)
	}
	if !el.call && !el.svg && el.name.text == "textarea" && seen[formFieldAttr] {
		for _, child := range el.body {
			if text, ok := child.(literal); !ok || strings.TrimSpace(string(text)) != "" {
				p.span(el.name, formControlError, "a textarea with weft:field={...} gets its content from the field")
				break
			}
		}
	}
	if a := el.attr("value"); a != nil && a.dynamic && !el.call && !el.svg && el.name.text == "select" && !seen[formFieldAttr] {
		if multiple := el.attr("multiple"); multiple != nil {
			p.span(multiple.name, formControlError, "value={...} on a <select> chooses one option; with multiple, use selected on the options of a server-rendered component")
		}
		p.validateOptions(el.body)
	}
	p.parent = outer
	if !el.call {
		p.ancestors = p.ancestors[:len(p.ancestors)-1]
	}
	if !p.has("</") {
		p.error(start, tagError, "unclosed <%s>", name.text)
		return el, true
	}

	closeAt := p.i
	closeName := p.closeTag(svg)
	if closeName.text != el.name.text {
		p.error(closeName.at, tagError, "expected </%s>, found </%s>", el.name.text, closeName.text)
		// Reuse the closing tag if it belongs to an enclosing element.
		if slices.Contains(p.ancestors, closeName.text) {
			p.i = closeAt
		}
	}
	el.close = closeName
	return el, true
}

func (p *parser) loadMode(el element, a attribute) fragment {
	switch {
	case !el.call:
		p.span(a.name, componentError, `weft:load belongs on an island component, such as <Chart weft:load="visible" />`)
	case p.island && !el.server:
		p.span(a.name, islandError, "the components inside an island load with it; put weft:load where the island itself is used")
	case a.dynamic || a.bare || loadModes[a.value.text] == "":
		p.span(a.name, componentError, `use weft:load="visible", "idle" or "interaction"; without it, the island loads with the page`)
	default:
		return a.value
	}
	return fragment{}
}

func isGLSLScript(el element) bool {
	for _, a := range el.attrs {
		if a.name.text == "lang" && !a.dynamic && !a.bare && a.value.text == "glsl" {
			return true
		}
	}
	return false
}

func (p *parser) parseAttr(el element) (attribute, bool) {
	name := p.name()
	if name.text == "" {
		p.error(p.i, syntaxError, "expected a static attribute name")
		if p.take("{") {
			p.balanced(token.RBRACE)
		} else {
			p.i++
		}
		return attribute{}, false
	}
	event := !el.svg && strings.HasPrefix(strings.ToLower(name.text), "on:")
	style := strings.HasPrefix(name.text, "style:")
	if style {
		// The rest of the compiler sees the attribute that the generated CSS and
		// script read.
		variable, ok := strings.CutPrefix(name.text, "style:--")
		if el.call || !ok || strings.Trim(variable, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" || variable == "" {
			p.span(name, syntaxError, "style: sets a CSS variable of an HTML element, in lowercase, such as style:--width={...}; read it in your CSS with var(--width)")
			style = false
		} else {
			p.styles = append(p.styles, variable)
		}
		name.text = styleAttr + variable
	} else if event {
		if !p.island {
			p.client(name.at)
		} else if name.text != strings.ToLower(name.text) {
			p.span(name, scriptError, "use a lowercase event name")
		}
	} else if el.call && strings.ToLower(name.text) == formFieldAttr {
		p.span(name, formControlError, "weft:field={...} belongs on the control inside the component; pass it as a prop, such as Field={...}")
	} else if el.call && rowAttrs[strings.ToLower(name.text)] {
		p.span(name, formControlError, "%s={...} belongs on a <button> inside the component", name.text)
	} else if el.call && strings.ToLower(name.text) == currentAttr {
		p.span(name, componentError, "weft:current belongs on an <a> element, not on a component call")
	} else if el.call && strings.ToLower(name.text) == calcAttr {
		p.span(name, calcError, "weft:calc={...} belongs on an <output> inside the component; pass the form as a prop")
	} else if !el.svg && name.text != loadAttr && (el.call && !token.IsIdentifier(name.text) ||
		!el.call && strings.Contains(name.text, ":") && strings.ToLower(name.text) != formFieldAttr && strings.ToLower(name.text) != currentAttr && strings.ToLower(name.text) != calcAttr && !rowAttrs[strings.ToLower(name.text)]) {
		p.error(name.at, syntaxError, "invalid attribute name %q", name.text)
	}
	if !el.call && !el.svg {
		name.text = strings.ToLower(name.text)
	}
	a := attribute{name: name}
	end := p.i
	p.skipSpace()
	if !p.take("=") {
		p.i = end
		a.bare = true
		if style {
			p.error(name.at, syntaxError, "style:--name needs a {Go expression}")
			return a, true
		}
		if !el.call && !el.svg && !booleanAttrs[name.text] && !optionalAttrs[name.text] && !bareData(name.text) && name.text != formFieldAttr && !rowAttrs[name.text] && name.text != loadAttr && name.text != currentAttr && name.text != calcAttr {
			p.error(name.at, syntaxError, "attribute %q needs a quoted or dynamic value", name.text)
		}
		return a, true
	}
	p.skipSpace()
	if p.take("{") {
		a.dynamic = true
		if event && p.island {
			raw, _ := p.balanced(token.RBRACE)
			trimmed := strings.TrimSpace(raw.text)
			a.value = fragment{trimmed, raw.at + strings.Index(raw.text, trimmed)}
			return a, true
		}
		a.value = p.expression()
		if !el.call && !el.svg && unsafeDynamic(el.name.text, name.text) && !takesSources(el.name.text, name.text) {
			hint := ""
			if event, ok := strings.CutPrefix(name.text, "on"); ok {
				hint = "; handle events in an island component with on:" + event + "={...}"
			} else if name.text == "style" {
				hint = "; choose between classes, or set a CSS variable with style:--name={...}"
			} else if el.name.text == "base" {
				hint = "; it would redirect every relative URL of the page"
			}
			p.error(name.at, unsafeContext, "dynamic %q on <%s> is not supported%s", name.text, el.name.text, hint)
		}
		return a, true
	}
	if p.take("\"") || p.take("'") {
		quote := p.src[p.i-1]
		i := strings.IndexByte(p.src[p.i:], quote)
		if i < 0 {
			p.error(p.i-1, syntaxError, "unclosed quoted attribute")
			p.i = len(p.src)
		} else {
			a.value = fragment{html.UnescapeString(p.src[p.i : p.i+i]), p.i}
			p.i += i + 1
		}
		// The attributes of a custom element belong to its author.
		if event, ok := strings.CutPrefix(name.text, "on"); ok && !p.island && !el.call && !el.svg && !strings.Contains(el.name.text, "-") {
			p.error(name.at, unsafeContext, "%q would not run: the Content-Security-Policy blocks inline scripts; handle events in an island component with on:%s={...}", name.text, event)
		}
		return a, true
	}
	p.error(p.i, syntaxError, "expected a quoted value or {Go expression}")
	for !p.eof() && !space(p.src[p.i]) && !strings.ContainsRune("<>}", rune(p.src[p.i])) && !p.has("/>") {
		p.i++
	}
	return a, false
}

// bareData reports whether an attribute is one of the author's data attributes, which
// need no value. Those of the runtime have values that mean something.
func bareData(name string) bool {
	own, ok := strings.CutPrefix(name, "data-")
	return ok && own != "" && own != "weft" && !strings.HasPrefix(own, "weft-")
}

func unsafeDynamic(tag, attr string) bool {
	return strings.HasPrefix(attr, "on") || specializedAttrs[attr] ||
		(tag == "script" && attr == "src") ||
		(tag == "base" && attr == "href") ||
		(tag == "meta" && (attr == "content" || attr == "http-equiv")) ||
		(tag == "param" && attr == "value")
}

func (p *parser) closeTag(svg bool) fragment {
	start := p.i
	p.i += 2
	name := p.tagName()
	if !svg && !componentTag(name.text) {
		name.text = strings.ToLower(name.text)
	}
	p.skipSpace()
	if name.text == "" || !p.take(">") {
		p.error(start, tagError, "malformed closing tag")
	}
	return name
}

func (p *parser) unexpectedClose(name fragment) {
	if voidTags[name.text] {
		p.error(name.at, voidError, "void <%s> cannot have content or a closing tag", name.text)
	} else {
		p.error(name.at, tagError, "unexpected closing tag </%s>", name.text)
	}
}

func (p *parser) rawBody(tag string) []node {
	start := p.i
	var contents strings.Builder
	for !p.eof() && !p.rawClose(tag) {
		if p.take("{{") {
			contents.WriteString(p.src[start : p.i-1])
			start = p.i
			continue
		}
		if p.has("{") || (tag == "script" && p.has("<!--")) {
			p.error(p.i, unsafeContext, "dynamic or ambiguous raw text in <%s> is not supported", tag)
			p.i++
			for !p.eof() && !p.rawClose(tag) {
				p.i++
			}
			break
		}
		p.i++
	}
	contents.WriteString(p.src[start:p.i])
	return []node{literal(contents.String())}
}

func (p *parser) rawClose(tag string) bool {
	end := p.i + 2 + len(tag)
	return p.has("</") && end < len(p.src) && strings.EqualFold(p.src[p.i+2:end], tag) &&
		(p.src[end] == '>' || space(p.src[end]))
}

func (p *parser) textBody(tag string) []node {
	var nodes []node
	for !p.eof() && !p.has("}") && !p.rawClose(tag) {
		switch {
		case p.take("{/*"):
			p.templateComment()
		case p.take("{"):
			start := p.i - 1
			value := p.expression()
			if p.svg {
				p.svgValue(start, value)
			}
			nodes = append(nodes, interpolation{value})
		case p.take("<"):
			if p.svg {
				p.error(p.i-1, svgError, "<%s> in an SVG accepts text only", tag)
			} else {
				p.error(p.i-1, nestingError, "<%s> accepts text and interpolation only", tag)
			}
		default:
			start := p.i
			for !p.eof() && !strings.ContainsRune("<{}", rune(p.src[p.i])) {
				p.i++
			}
			nodes = append(nodes, literal(html.EscapeString(html.UnescapeString(p.src[start:p.i]))))
		}
	}
	return nodes
}

func (p *parser) validateElement(el element, attrs map[string]bool) {
	tag := el.name.text
	// Only the caller of a component knows the parent of its outermost elements, and
	// only the component that is called knows the parent of its children.
	parent, known := p.parent, p.parent != ""
	switch {
	case tag == "svg" || tag == "math" || tag == "plaintext":
		p.error(el.name.at, unsafeContext, "<%s> is not supported in compiler v0", tag)
	case p.island && headings[tag] && slices.ContainsFunc(p.ancestors, func(name string) bool { return headings[name] }):
		p.error(el.name.at, nestingError, "headings cannot nest inside other headings")
	case paragraphClosers[tag] && slices.Contains(p.ancestors, "p"):
		p.error(el.name.at, nestingError, "<%s> cannot occur inside <p>", tag)
	case tag == "a" && slices.Contains(p.ancestors, "a"):
		p.error(el.name.at, nestingError, "<a> cannot occur inside <a>")
	case (buttonContent[tag] || attrs["tabindex"]) && slices.Contains(p.ancestors, "button"):
		p.error(el.name.at, nestingError, "interactive <%s> cannot occur inside <button>", tag)
	case tag == "form" && slices.Contains(p.ancestors, "form"):
		p.error(el.name.at, nestingError, "<form> cannot occur inside <form>")
	case known && tag == "li" && parent != "ul" && parent != "ol" && parent != "menu":
		p.error(el.name.at, nestingError, "<li> must be a direct child of <ul>, <ol>, or <menu>")
	case known && tag == "tr" && parent != "tbody" && parent != "thead" && parent != "tfoot":
		p.error(el.name.at, nestingError, "<tr> must be inside an explicit <thead>, <tbody>, or <tfoot>")
	case known && (tag == "td" || tag == "th") && parent != "tr":
		p.error(el.name.at, nestingError, "<%s> must be a direct child of <tr>", tag)
	}
}

// validateOptions checks the markup in a <select value={...}>, whose options the
// compiler marks as selected.
func (p *parser) validateOptions(body []node) {
	const elsewhere = "a <select value={...}> needs its options in the same component, to select one of them"
	for _, n := range body {
		switch n := n.(type) {
		case interpolation:
			if n.text == "children" {
				p.span(n.fragment, formControlError, elsewhere)
			}
		case element:
			if n.call {
				if !p.island { // the island planner has its own error
					p.span(n.name, formControlError, elsewhere)
				}
				continue
			}
			if n.name.text == "option" {
				if a := n.attr("value"); a == nil {
					p.span(n.name, formControlError, "give each <option> of a <select value={...}> a value to compare with")
				}
				if a := n.attr("selected"); a != nil {
					p.span(a.name, formControlError, "the value={...} of the <select> decides which option is selected; remove selected")
				}
				continue
			}
			p.validateOptions(n.body)
		case control:
			for c := &n; c != nil; c = c.other {
				p.validateOptions(c.body)
			}
		case awaitNode:
			p.validateOptions(n.body)
			p.validateOptions(n.pending)
			p.validateOptions(n.failed)
		}
	}
}

var rowAttrs = words(addRowAttr + " " + removeRowAttr)
var rowButtonAttrs = words("type name value disabled autofocus formnovalidate")
var formControlAttrs = words("name id type value checked multiple required minlength maxlength min max step pattern aria-invalid aria-describedby")

func (p *parser) validateFormControl(el element) {
	if p.island || (el.name.text != "input" && el.name.text != "select" && el.name.text != "textarea") {
		p.span(el.name, formControlError, "weft:field={...} is supported on server-rendered input, select, and textarea")
		return
	}
	inputType := el.fieldType()
	if inputType != "" && inputType != "hidden" && el.attr("value") == nil {
		message := "a radio button with weft:field={...} needs a value, such as value=\"day\" or value={day.ID}"
		if inputType == "checkbox" {
			message = "a checkbox with type=\"checkbox\" and weft:field={...} is for a []string and needs a value, such as value=\"day\" or value={day.ID}; for a bool, write <input weft:field={...}>"
		}
		p.span(el.attr("type").name, formControlError, "%s", message)
	}
	for _, attr := range el.attrs {
		if attr.name.text == formFieldAttr && !attr.dynamic {
			p.span(attr.name, formControlError, "use weft:field={Go expression}")
		}
		switch choice := inputType == "radio" || inputType == "checkbox"; {
		case attr.name.text == "type" && el.name.text == "input":
			if inputType == "" {
				p.span(attr.name, formControlError, "weft:field={...} supplies the type attribute; only type=\"radio\", type=\"checkbox\" and type=\"hidden\" can stand beside it, as fixed text")
			}
			continue
		case choice && (attr.name.text == "value" || attr.name.text == "id"):
			continue
		}
		if attr.name.text == "value" && el.name.text == "select" {
			p.span(attr.name, formControlError, "with weft:field={...}, use selected={field.HasValue(option)} on each <option>")
		} else if formControlAttrs[attr.name.text] {
			p.span(attr.name, formControlError, "weft:field={...} supplies the %s attribute", attr.name.text)
		}
	}
}

// fieldType returns the type that an <input weft:field={...}> has in the markup:
// radio, checkbox or hidden, or "" if the field decides.
func (el element) fieldType() string {
	if el.call || el.svg || el.name.text != "input" || el.attr(formFieldAttr) == nil {
		return ""
	}
	if a := el.attr("type"); a != nil && !a.dynamic {
		if typ := strings.ToLower(a.value.text); typ == "radio" || typ == "checkbox" || typ == "hidden" {
			return typ
		}
	}
	return ""
}

func (p *parser) validateRowButton(el element) {
	attr := cmp.Or(el.attr(addRowAttr), el.attr(removeRowAttr))
	if p.island || el.name.text != "button" {
		p.span(el.name, formControlError, "%s={...} is supported on a server-rendered button", attr.name.text)
		return
	}
	if !attr.dynamic {
		p.span(attr.name, formControlError, "use %s={Go expression}", attr.name.text)
	}
	for _, other := range el.attrs {
		if rowButtonAttrs[other.name.text] || rowAttrs[other.name.text] && other.name != attr.name {
			p.span(other.name, formControlError, "a button with %s={...} cannot have %s", attr.name.text, other.name.text)
		}
	}
}

func (p *parser) validateCurrent(el element) {
	cur := el.attr(currentAttr)
	switch {
	case p.island:
		p.span(cur.name, islandError, "weft:current is not supported in island components")
	case el.name.text != "a":
		p.span(cur.name, componentError, "weft:current is only supported on <a> elements")
	case !cur.bare && (cur.dynamic || cur.value.text != "section"):
		p.span(cur.name, componentError, `use weft:current or weft:current="section"`)
	case el.attr("href") == nil:
		p.span(cur.name, componentError, "weft:current requires an href attribute on <a>")
	case el.attr("aria-current") != nil:
		p.span(cur.name, componentError, "weft:current sets aria-current automatically; remove aria-current")
	}
}
