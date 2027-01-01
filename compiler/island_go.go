package compiler

import (
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/render"
)

func (g *generator) island(c component) {
	param, plan := c.params[0], c.island.plan
	if plan.propsAlias {
		g.emit("\ntype %sProps = %s\n", c.name.text, g.mapped(param.typ))
	}
	pos := g.position(c.name.at)
	g.emit("\n//line %s:%d:%d\n", g.fileName, pos.Line, max(1, pos.Column-len("func ")))
	g.emit("func %[2]s(%[1]sW %[1]sIO.Writer, %[3]s %[4]s, %[1]sChildren %[1]sRender.Children, %[1]sConfig ...%[1]sRender.IslandOptions) (%[1]sResult error) {\n",
		g.prefix, c.name.text, g.mapped(param.name), g.mapped(param.typ))
	g.emit("var %[1]sOK error\ndefer %[1]sRender.CatchIslandExpression(&%[1]sResult)\n", g.prefix)
	if plan.wholeWire || len(plan.wire) > 0 {
		keys := ""
		if !plan.wholeWire {
			for _, key := range plan.wire {
				keys += ", " + strconv.Quote(key)
			}
		}
		g.emit("%[1]sWire, %[1]sErr := %[1]sRender.WireState(%[2]s%[3]s)\nif %[1]sErr != %[1]sOK { return %[1]sErr }\n", g.prefix, param.name.text, keys)
	} else {
		g.emit("%[1]sWire := %[1]sRender.NoState\n", g.prefix)
	}
	start := g.code.Len()
	for _, name := range plan.uses {
		g.emit("_ = %s\n", name) // their markup is below, but their import must be used
	}
	for _, server := range plan.servers {
		g.emit("_ = %s\n", g.mapped(server.expr))
	}
	g.islandStates(plan.states)
	g.islandElement(plan.root, g.islandPrefix+c.name.text, "")
	g.flush()
	// A component can ignore the parameter with the only use of an import.
	for i, name := range plan.std {
		if !slices.Contains(plan.std[:i], name) && !mentions(g.code.String()[start:], name) {
			g.emit("_ = %s\n", name)
		}
	}
	g.emit("return %sOK\n}\n", g.prefix)
}

func (g *generator) islandStates(states []islandState) {
	for _, state := range states {
		g.emit("%s := %s\n_ = %s\n", state.goID, g.shared(state.init), state.goID)
	}
}

func startElement(el islandElement) string {
	mark := ""
	if el.id != 0 {
		mark = ` data-w-b="` + strconv.Itoa(el.id) + `"`
	}
	return "<" + el.tag + mark
}

func staticIslandAttr(a islandAttr) string {
	name := a.name.text
	if a.bare {
		return " " + name
	}
	value := a.attribute.value.text
	if urlAttrs[name] {
		value = render.SafeURL(value)
	}
	return " " + name + `="` + html.EscapeString(value) + `"`
}

func (g *generator) islandElement(el islandElement, root, key string) {
	for _, a := range el.attrs {
		if a.mode == "select" {
			code := g.mapped(a.attribute.value)
			if a.value != nil {
				code = g.shared(*a.value)
			}
			g.openChoice(code)
			defer g.closeChoice()
		}
	}
	g.static.WriteString(startElement(el))
	if root != "" {
		g.checked("%[1]sRender.GeneratedIslandAttrs(%[1]sW, %[2]q, %[1]sWire, %[1]sChildren, %[1]sConfig)", g.prefix, root)
	}
	if key != "" {
		g.static.WriteString(` data-k="`)
		g.islandValue("IslandValue", key)
		g.static.WriteByte('"')
	}
	for _, a := range el.attrs {
		if a.event != "" || a.mode == "select" {
			continue
		}
		name := a.name.text
		switch {
		case g.choice && el.tag == "option" && name == "value":
			switch {
			case a.value != nil:
				g.option(g.shared(*a.value))
			case a.dynamic:
				g.option(g.mapped(a.attribute.value))
			default:
				g.staticOption(a.attribute.value.text)
			}
		case a.value == nil && !a.dynamic:
			g.static.WriteString(staticIslandAttr(a))
		case a.value == nil:
			// Go-only attributes in immutable markup retain the v0 sinks.
			if booleanAttrs[name] {
				g.flush()
				g.emit("if %s {\n", g.mapped(a.attribute.value))
				g.static.WriteString(" " + name)
				g.flush()
				g.emit("}\n")
			} else {
				g.static.WriteString(" " + name + `="`)
				helper := "Value"
				if urlAttrs[name] {
					helper = "URL"
				} else if strings.HasPrefix(name, styleAttr) {
					helper = "StyleValue"
				}
				g.value(helper, a.attribute.value)
				g.static.WriteByte('"')
			}
		case booleanAttrs[name]:
			g.flush()
			g.emit("if %s {\n", g.shared(*a.value))
			g.static.WriteString(" " + name)
			g.flush()
			g.emit("}\n")
		default:
			g.static.WriteString(" " + name + `="`)
			switch a.mode {
			case "url":
				g.islandValue("URL", g.shared(*a.value))
			case "input-text":
				g.islandValue("IslandInputValue", g.shared(*a.value))
			default:
				g.islandValue("IslandValue", g.shared(*a.value))
			}
			g.static.WriteByte('"')
		}
	}
	if el.selfClosing {
		g.static.WriteString("/>")
		return
	}
	g.static.WriteByte('>')
	if el.list != nil {
		g.islandList(*el.list)
	} else if text, ok := el.text(); ok {
		g.islandValue("IslandTextarea", g.shared(text.value))
	} else {
		if el.tag == "textarea" && len(el.body) > 0 {
			if _, ok := el.body[0].(islandOpaque); ok {
				g.static.WriteByte('\n')
			}
		}
		g.islandNodes(el.body)
	}
	if !el.void {
		g.static.WriteString("</" + el.tag + ">")
	}
}

func (g *generator) shared(expr islandExpr) string {
	return g.mapped(fragment{expr.goCode, expr.at})
}

func (g *generator) islandValue(helper, code string) {
	g.checked("%[1]sRender.%[2]s(%[1]sW,\n(%[3]s),\n)", g.prefix, helper, code)
}

func marker(kind string, id int) string {
	return "<!--" + kind + strconv.Itoa(id) + "-->"
}

// marker writes a marker for the browser, unless it has nothing to find there.
func (g *generator) marker(kind string, id int) {
	if id != 0 {
		g.static.WriteString(marker(kind, id))
	}
}

func (g *generator) islandNodes(nodes []islandNode) {
	for _, n := range nodes {
		switch n := n.(type) {
		case literal:
			g.static.WriteString(string(n))
		case islandElement:
			g.islandElement(n, "", "")
		case islandText:
			g.marker("w:t", n.id)
			g.islandValue("IslandValue", g.shared(n.value))
			g.marker("/w:t", n.id)
		case islandBranch:
			g.flush()
			condition := g.mapped(n.header)
			if n.condition != nil {
				condition = g.shared(*n.condition)
			}
			g.emit("if %s {\n", condition)
			if n.id != 0 {
				g.static.WriteString("<!--w:b" + strconv.Itoa(n.id) + ":1-->")
			}
			g.islandNodes(n.yes)
			g.flush()
			g.emit("} else {\n")
			if n.id != 0 {
				g.static.WriteString("<!--w:b" + strconv.Itoa(n.id) + ":0-->")
			}
			g.islandNodes(n.no)
			g.flush()
			g.emit("}\n")
			g.marker("/w:b", n.id)
		case islandOpaque:
			g.marker("w:o", n.id)
			g.nodes([]node{n.node})
			g.marker("/w:o", n.id)
		}
	}
}

func (g *generator) islandList(list islandList) {
	g.flush()
	seen := g.prefix + "Seen" + strconv.Itoa(list.id)
	key := g.prefix + "Key" + strconv.Itoa(list.id)
	g.emit("%s := make(map[string]struct{})\nfor _, %s := range %s {\n", seen, list.goID, g.shared(list.items))
	g.emit("%s := %sRender.IslandKey(\n(%s),\n)\n", key, g.prefix, g.shared(list.key))
	g.checked("%sRender.UniqueIslandKey(%s, %s)", g.prefix, seen, key)
	g.islandStates(list.states)
	g.islandElement(list.row, "", key)
	g.islandNodes(list.rest)
	g.flush()
	g.emit("}\n")
}
