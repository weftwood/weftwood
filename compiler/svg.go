package compiler

import (
	"regexp"
	"strings"
)

var svgTags = words("svg g defs symbol use title desc path circle ellipse line polyline polygon rect text tspan textPath clipPath mask pattern linearGradient radialGradient stop marker")
var svgAttrs = words("id class role xmlns xmlns:xlink href xlink:href viewBox preserveAspectRatio version " +
	"x x1 x2 y y1 y2 z cx cy r rx ry fx fy fr width height d points pathLength transform " +
	"fill fill-opacity fill-rule stroke stroke-width stroke-opacity stroke-linecap stroke-linejoin stroke-miterlimit stroke-dasharray stroke-dashoffset " +
	"opacity color display visibility overflow vector-effect shape-rendering pointer-events " +
	"clip-path clip-rule clipPathUnits mask maskUnits maskContentUnits " +
	"gradientUnits gradientTransform spreadMethod offset stop-color stop-opacity " +
	"patternUnits patternContentUnits patternTransform marker-start marker-mid marker-end markerUnits markerWidth markerHeight refX refY orient " +
	"font-family font-size font-weight text-anchor dominant-baseline alignment-baseline dx dy rotate textLength lengthAdjust startOffset")

// svgDynamicAttrs are numbers, lengths, shapes and keywords. Browsers never read a
// URL, CSS rules or a script from them, whatever the value is.
var svgDynamicAttrs = words("class width height stroke-width opacity " +
	"x x1 x2 y y1 y2 cx cy r rx ry d points viewBox transform pathLength offset dx dy rotate textLength startOffset " +
	"stroke-dasharray stroke-dashoffset fill-opacity stroke-opacity stop-opacity font-size text-anchor")
var svgColorAttrs = words("fill stroke color stop-color")
var svgTextTags = words("text tspan textPath title desc")
var svgPaintAttrs = words("fill stroke")
var svgResourceAttrs = words("clip-path mask marker-start marker-mid marker-end")
var svgAria = regexp.MustCompile(`^aria-[a-z][a-z0-9-]*$`)
var svgFragment = regexp.MustCompile(`^#[A-Za-z0-9_.:-]+$`)
var svgPaint = regexp.MustCompile(`^(?:[a-zA-Z]+|#[a-fA-F0-9]+|(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch)\([0-9%,.+/ -]+\))$`)

func (p *parser) validateSVG(el element) {
	if !svgTags[el.name.text] {
		p.span(el.name, svgError, "unsupported SVG element <%s>; use a case-sensitive SVG name from the supported subset", el.name.text)
	}
	for _, attr := range el.attrs {
		name, value := attr.name.text, attr.value.text
		aria := svgAria.MatchString(name)
		switch {
		case strings.HasPrefix(name, styleAttr):
		case !aria && !svgAttrs[name]:
			p.span(attr.name, svgError, "unsupported SVG attribute %q; SVG attribute names are case-sensitive", name)
		case attr.bare:
			p.span(attr.name, svgError, "SVG attribute %q requires a value", name)
		case attr.dynamic:
			if !aria && !svgDynamicAttrs[name] {
				hint := ""
				if svgColorAttrs[name] {
					hint = "; for a color from data, choose between classes, or set a CSS variable with style:--name={...} and read it in your CSS"
				}
				p.span(attr.name, svgError, "SVG attribute %q must be a static literal%s", name, hint)
			}
		case name == "href" || name == "xlink:href":
			if !svgFragment.MatchString(value) {
				p.span(attr.value, svgError, "SVG %s requires a same-document #fragment", name)
			}
		case name == "xmlns" && value != "http://www.w3.org/2000/svg",
			name == "xmlns:xlink" && value != "http://www.w3.org/1999/xlink":
			p.span(attr.value, svgError, "invalid SVG namespace URI")
		case svgPaintAttrs[name] || svgResourceAttrs[name]:
			value = strings.TrimSpace(value)
			if svgPaintAttrs[name] && svgPaint.MatchString(value) || svgResourceAttrs[name] && value == "none" {
				continue
			}
			if !strings.HasPrefix(value, "url(") || !strings.HasSuffix(value, ")") || !svgFragment.MatchString(value[4:len(value)-1]) {
				p.span(attr.value, svgError, "SVG %s requires a static value without an external URL", name)
			}
		}
	}
}

// The browser would have to create the children of an SVG in the SVG namespace.
const svgInIsland = "the children of an SVG in an island must be static; put values that change in its attributes, or draw the SVG in a server component"

// svgValue checks an {expression} between the tags of an SVG.
func (p *parser) svgValue(at int, value fragment) {
	switch {
	case p.island:
		p.error(at, svgError, svgInIsland)
	case value.text == "children":
		p.error(at, svgError, "{children} cannot be inside an SVG")
	case !svgTextTags[p.parent]:
		p.error(at, svgError, "<%s> shows no text; put the {expression} in <text>, <tspan>, <textPath>, <title> or <desc>", p.parent)
	}
}

// svgControl checks the keyword of a block between the tags of an SVG.
func (p *parser) svgControl(kind fragment) {
	switch {
	case p.island:
		p.span(kind, svgError, svgInIsland)
	case kind.text != "if" && kind.text != "for":
		p.span(kind, svgError, "SVG children must be static, or in an if or a for; put other blocks around the <svg>")
	}
}

// checkSVGChildren checks the markup of a component that an island calls.
func (ctx *islandPlanner) checkSVGChildren(el element) {
	for _, n := range el.body {
		switch n := n.(type) {
		case interpolation:
			ctx.parser.span(n.fragment, svgError, svgInIsland)
		case control:
			ctx.parser.span(n.header, svgError, svgInIsland)
		}
	}
}
