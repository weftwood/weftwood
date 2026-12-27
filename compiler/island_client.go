package compiler

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/weftwood/weftwood/client"
)

type clientGenerator struct {
	parser   *parser
	prefix   string
	name     string
	code     strings.Builder
	setup    strings.Builder
	mapped   []clientMapping
	imported map[string]string // name -> what the file's scripts import as it
}

type clientMapping struct {
	generated int
	source    fragment
}

func (p *parser) generateClient(program program) ([]byte, []clientMapping) {
	g := clientGenerator{parser: p, prefix: compilerPrefix(p.src), imported: make(map[string]string)}
	header := generatedHeader
	if p.islandPrefix != "" {
		header = routeHeader
	}
	hasShader, hasServer := false, false
	for _, c := range program.components {
		if c.island != nil && c.island.plan != nil && c.island.plan.shader != nil {
			hasShader = true
		}
		if c.island != nil && c.island.plan != nil && len(c.island.plan.servers) > 0 {
			hasServer = true
		}
	}
	for _, c := range program.components {
		if c.island == nil {
			continue
		}
		if g.code.Len() == 0 {
			fmt.Fprintf(&g.code, "%simport * as %sRuntime from %q;\nimport * as %sDOM from %q;\n",
				header, g.prefix, client.ImportPath, g.prefix, client.DOMImportPath)
			if hasShader {
				fmt.Fprintf(&g.code, "import * as %sShader from %q;\n", g.prefix, client.ShaderImportPath)
			}
			if hasServer {
				fmt.Fprintf(&g.code, "import * as %sServer from %q;\n", g.prefix, client.ServerImportPath)
			}
		}
		g.name = c.name.text
		if c.island.script != nil {
			c.island.script = g.imports(*c.island.script)
		}
		g.island(c)
	}
	if g.code.Len() == 0 {
		return nil, nil
	}
	g.code.WriteString(p.refs.sharedCode(g.code.String()))
	text := g.code.String()
	result := api.Transform(text, api.TransformOptions{Loader: api.LoaderTS, Format: api.FormatESModule, LogLevel: api.LogLevelSilent})
	for _, e := range result.Errors {
		at := 0
		if e.Location != nil {
			offset := lineOffset(text, e.Location.Line, e.Location.Column)
			for _, m := range g.mapped {
				if m.generated > offset {
					break
				}
				at = m.source.at + min(offset-m.generated, len(m.source.text))
			}
		}
		line := strings.TrimSpace(p.src[strings.LastIndexByte(p.src[:at], '\n')+1 : at])
		if line == "import" || strings.HasPrefix(line, "import ") {
			p.error(at, scriptError, "invalid import: %s; imports go at the top of an island's script, before other code", e.Text)
			continue
		}
		p.error(at, scriptError, "invalid island TypeScript: %s", e.Text)
	}
	if p.failed() {
		return nil, nil
	}
	return []byte(text + g.sourceMap(text)), g.mapped
}

func lineOffset(text string, line, column int) int {
	at := 0
	for i := 1; i < line; i++ {
		end := strings.IndexByte(text[at:], '\n')
		if end < 0 {
			return len(text)
		}
		at += end + 1
	}
	return min(len(text), at+column)
}

func (g *clientGenerator) emit(format string, args ...any) {
	fmt.Fprintf(&g.setup, format, args...)
}

func (g *clientGenerator) copy(f fragment) {
	g.mapped = append(g.mapped, clientMapping{g.setup.Len(), f})
	g.setup.WriteString(f.text)
}

func (g *clientGenerator) island(c component) {
	startMappings := len(g.mapped)
	g.emit("\n%sRuntime.island(%q, (%sRoot: %sRuntime.ElementOf<%q>, ",
		g.prefix, g.parser.islandPrefix+c.name.text, g.prefix, g.prefix, c.island.plan.root.tag)
	g.copy(c.params[0].name)
	g.emit(": %s) => {\n", c.island.plan.props.typeScript())
	g.states(c.island.plan.states, "  ")
	g.servers(c.island.plan.servers)
	if c.island.script != nil {
		g.emit("  const $root = %sRoot, $onCleanup = %sRuntime.onCleanup;\n", g.prefix, g.prefix)
		g.script(*c.island.script)
	}
	sites := g.prefix + "Sites"
	g.emit("  const %s = %sDOM.sites(%sRoot);\n", sites, g.prefix, g.prefix)
	g.element(c.island.plan.root, sites, "  ")
	if sh := c.island.plan.shader; sh != nil {
		canvas := g.prefix + "Root"
		if sh.canvas != 0 {
			canvas = fmt.Sprintf("%s.element<\"canvas\">(%d)", sites, sh.canvas)
		}
		g.shader(sh, canvas)
	}
	c.island.plan.wire, c.island.plan.wholeWire = g.reads(c.params[0].name.text, c.island.plan.props)
	g.emit("});\n")
	// Clone factories are hoisted while generating setup. The mapping offsets
	// for copied TypeScript start after this island's last hoisted factory.
	for i := startMappings; i < len(g.mapped); i++ {
		g.mapped[i].generated += g.code.Len()
	}
	g.code.WriteString(g.setup.String())
	g.setup.Reset()
}

// reads returns the keys of the props that the island's setup reads. Unless every
// use of the props names a key, it reports that the setup may read any of them.
func (g *clientGenerator) reads(props string, wire *wireType) (keys []string, all bool) {
	known := make(map[string]bool)
	for _, field := range wire.fields {
		known[field.json] = true
	}
	_, setup, _ := strings.Cut(g.setup.String(), ") => {\n")
	if strings.Contains(setup, `\u`) {
		return nil, true // perhaps the name, escaped
	}
	word := func(at int) bool { return at >= 0 && at < len(setup) && wordByte.MatchString(setup[at:at+1]) }
	for at := 0; ; at += len(props) {
		next := strings.Index(setup[at:], props)
		if next < 0 {
			break
		}
		at += next
		if word(at-1) || word(at+len(props)) {
			continue
		}
		if at > 0 && strings.HasPrefix(setup[at-1:], `"`+props+`"`) {
			continue // a string, such as the tag in element<"p">
		}
		m := propsKey.FindStringSubmatch(setup[at+len(props):])
		if m == nil || !known[m[1]+m[2]] {
			return nil, true
		}
		keys = append(keys, m[1]+m[2])
	}
	slices.Sort(keys)
	return slices.Compact(keys), false
}

var wordByte = regexp.MustCompile(`[\w$]`)

// propsKey matches .Key, ?.Key and ["Key"] after the name of the props.
var propsKey = regexp.MustCompile(`^(?:\s*\??\.\s*([\w$]+)|\["(\w+)"\])`)

func (g *clientGenerator) states(states []islandState, indent string) {
	for _, state := range states {
		g.emit("%sconst ", indent)
		g.copy(state.name)
		if state.computed {
			g.emit(" = %sRuntime.computed<%s>(() => %s);\n", g.prefix, state.init.typ.typeScript(), state.init.jsCode)
		} else {
			g.emit(" = %sRuntime.signal<%s>(%s);\n", g.prefix, state.init.typ.typeScript(), state.init.jsCode)
		}
	}
}

// imports moves the import declarations at the top of a script to the top level
// of the module, and returns the rest of the script.
func (g *clientGenerator) imports(script fragment) *fragment {
	end := 0
	for {
		start := skipJSSpace(script.text, end)
		length := importLength(script.text[start:])
		if length == 0 {
			break
		}
		end = start + length
		declaration := fragment{script.text[start:end], script.at + start}
		g.checkImport(declaration)
		g.mapped = append(g.mapped, clientMapping{g.code.Len(), declaration})
		g.code.WriteString(declaration.text + "\n")
	}
	return &fragment{script.text[end:], script.at + end}
}

var importedName = regexp.MustCompile(`(?:("(?:[^"\\]|\\.)*"|[^\s,{}"]+) as )?([^\s,{}"]+)`)

// checkImport reports a name that islands in a file import from two places.
// esbuild would silently give both islands the last one.
func (g *clientGenerator) checkImport(declaration fragment) {
	result := api.Transform(declaration.text, api.TransformOptions{
		Loader: api.LoaderTS, LogLevel: api.LogLevelSilent,
		TsconfigRaw: `{"compilerOptions": {"verbatimModuleSyntax": true}}`,
	})
	code := strings.TrimPrefix(string(result.Code), "import ")
	at := strings.LastIndex(code, " from ")
	if at < 0 {
		return
	}
	names, from := code[:at], strings.TrimSuffix(strings.TrimSpace(code[at+len(" from "):]), ";")
	if names[0] != '{' && names[0] != '*' {
		names = "default as " + names
	}
	for _, m := range importedName.FindAllStringSubmatch(names, -1) {
		name, source := m[2], cmp.Or(m[1], m[2])+" from "+from
		if first := g.imported[name]; first != "" && first != source {
			g.parser.error(declaration.at, scriptError, "this file already imports %s as %s; rename one of them with \"as\"", first, name)
		}
		g.imported[name] = source
	}
}

// importLength returns the length of the import declaration that s starts with,
// or zero.
func importLength(s string) int {
	rest, ok := strings.CutPrefix(s, "import")
	if !ok || rest == "" || !strings.ContainsRune(" \t\r\n{*'\"/", rune(rest[0])) {
		return 0
	}
	braces := 0
	for i := len("import"); ; {
		i = skipJSSpace(s, i)
		if i >= len(s) {
			return 0
		}
		switch c := s[i]; c {
		case '(', '=', '.', ';':
			return 0
		case '{':
			braces++
		case '}':
			braces--
		case '\'', '"':
			close := strings.IndexByte(s[i+1:], c)
			if close < 0 {
				return 0
			}
			i += close + 1
			if braces == 0 {
				return importTail(s, i+1)
			}
		}
		i++
	}
}

// importTail extends the end of an import over its attributes and semicolon.
func importTail(s string, end int) int {
	if with := skipJSSpace(s, end); strings.HasPrefix(s[with:], "with") {
		if open := skipJSSpace(s, with+len("with")); strings.HasPrefix(s[open:], "{") {
			if close := strings.IndexByte(s[open:], '}'); close > 0 {
				end = open + close + 1
			}
		}
	}
	if next := skipJSSpace(s, end); strings.HasPrefix(s[next:], ";") {
		return next + 1
	}
	return end
}

func skipJSSpace(s string, i int) int {
	for i < len(s) {
		end := -1
		switch {
		case strings.IndexByte(" \t\r\n", s[i]) >= 0:
			i++
			continue
		case strings.HasPrefix(s[i:], "//"):
			end = strings.IndexByte(s[i:], '\n')
		case strings.HasPrefix(s[i:], "/*"):
			if end = strings.Index(s[i+2:], "*/"); end >= 0 {
				end += 4
			}
		default:
			return i
		}
		if end < 0 {
			return len(s)
		}
		i += end
	}
	return i
}

func (g *clientGenerator) script(script fragment) {
	script.text = strings.TrimRight(script.text, " \t\r\n")
	g.copy(script)
	g.emit("\n")
}

func (g *clientGenerator) shader(sh *islandShader, canvas string) {
	name := g.parser.lineName
	if name == "" {
		name = filepath.Base(g.parser.file.Name())
	}
	g.emit("  %sShader.shader(%s, %s, [", g.prefix, canvas, jsQuote(sh.source))
	for i, u := range sh.uniforms {
		if i > 0 {
			g.emit(", ")
		}
		kind := 0
		if u.isInt {
			kind = 1
		}
		g.emit("[%s, %d, () => %s()]", jsQuote(u.name), kind, u.name)
	}
	g.emit("], %s, %d);\n", jsQuote(name), sh.baseLine)
}

func (g *clientGenerator) element(el islandElement, sites, indent string) {
	ref := fmt.Sprintf("%s.element<%q>(%d)", sites, el.tag, el.id)
	var choice *islandAttr
	for _, a := range el.attrs {
		name := a.name.text
		switch {
		case a.value != nil && !a.fixed && a.mode == "select":
			choice = &a // once its options are there
		case a.event != "":
			g.emit("%s%sDOM.listen(%s, %q, (", indent, g.prefix, ref, a.event)
			g.copy(a.attribute.value)
			g.emit("));\n")
		case a.value != nil && !a.fixed && a.mode == "number":
			g.emit("%s%sDOM.number(%s, () => %s);\n", indent, g.prefix, ref, a.value.jsCode)
		case a.value != nil && !a.fixed:
			g.emit("%s%sDOM.attribute(%s, %q, () => %s, %q);\n", indent, g.prefix, ref, name, a.value.jsCode, a.mode)
		}
	}
	if el.list != nil {
		g.list(*el.list, ref, indent)
	}
	if text, ok := el.text(); ok && el.textBinding {
		g.emit("%s%sDOM.textarea(%s, () => %s);\n", indent, g.prefix, ref, text.value.jsCode)
	}
	g.nodes(el.body, sites, indent)
	if choice != nil {
		g.emit("%s%sDOM.select(%s, () => %s);\n", indent, g.prefix, ref, choice.value.jsCode)
	}
}

func (g *clientGenerator) nodes(nodes []islandNode, sites, indent string) {
	for _, n := range nodes {
		switch n := n.(type) {
		case islandElement:
			g.element(n, sites, indent)
		case islandText:
			if n.id == 0 {
				continue
			}
			g.emit("%s%sDOM.text(%s.range(\"t%d\"), () => %s);\n", indent, g.prefix, sites, n.id, n.value.jsCode)
		case islandBranch:
			if n.id != 0 {
				g.branch(n, sites, indent)
			}
		}
	}
}

func (g *clientGenerator) branch(n islandBranch, sites, indent string) {
	ref := fmt.Sprintf("%s.range(\"b%d\")", sites, n.id)
	if n.adoptOnly {
		g.emit("%s%sDOM.adoptBranch(%s, [\n", indent, g.prefix, ref)
	} else {
		g.emit("%s%sDOM.branch(%s, () => %s, [\n", indent, g.prefix, ref, n.condition.jsCode)
	}
	for i, nodes := range [][]islandNode{n.no, n.yes} {
		inner := g.prefix + "Sites" + strconv.Itoa(n.id)
		if n.adoptOnly {
			g.emit("%s  (%s) => {\n", indent, inner)
		} else {
			name := g.hoist(n.id, strconv.Itoa(i), nodes)
			g.emit("%s  [%s, (%s) => {\n", indent, name, inner)
		}
		g.nodes(nodes, inner, indent+"    ")
		if n.adoptOnly {
			g.emit("%s  },\n", indent)
		} else {
			g.emit("%s  }],\n", indent)
		}
	}
	g.emit("%s]);\n", indent)
}

func (g *clientGenerator) list(n islandList, parent, indent string) {
	template := g.hoist(n.id, "", append([]islandNode{n.row}, n.rest...))
	rows := "rows"
	if len(n.rest) > 0 {
		rows = "groups"
	}
	sites := g.prefix + "Sites" + strconv.Itoa(n.id)
	signal := g.prefix + "RowSignal" + strconv.Itoa(n.id)
	g.emit("%s%sDOM.%s(%s, () => %s, (%s) => %s, %s, (%s, %s) => {\n",
		indent, g.prefix, rows, parent, n.items.jsCode, n.item, n.key.jsCode, template, sites, signal)
	g.emit("%s  const %s = () => %s();\n", indent, n.item, signal)
	g.states(n.states, indent+"  ")
	if n.script != nil {
		g.emit("%[1]s  const $root = %[2]sRoot, $onCleanup = %[2]sRuntime.onCleanup;\n", indent, g.prefix)
		g.script(*n.script)
	}
	g.element(n.row, sites, indent+"  ")
	g.nodes(n.rest, sites, indent+"  ")
	g.emit("%s});\n", indent)
}

func (g *clientGenerator) hoist(id int, suffix string, nodes []islandNode) string {
	name := fmt.Sprintf("%sTemplate%s_%d_%s", g.prefix, g.name, id, suffix)
	var html strings.Builder
	templateNodes(&html, nodes)
	fmt.Fprintf(&g.code, "const %s = %sDOM.template(%s);\n", name, g.prefix, jsQuote(html.String()))
	return name
}

func templateNodes(html *strings.Builder, nodes []islandNode) {
	for _, n := range nodes {
		switch n := n.(type) {
		case literal:
			html.WriteString(string(n))
		case islandText:
			if n.id != 0 {
				html.WriteString(marker("w:t", n.id) + marker("/w:t", n.id))
			}
		case islandBranch:
			html.WriteString(marker("w:b", n.id) + marker("/w:b", n.id))
		case islandElement:
			html.WriteString(startElement(n))
			for _, a := range n.attrs {
				if a.event == "" && a.value == nil {
					html.WriteString(staticIslandAttr(a))
				}
			}
			if n.selfClosing {
				html.WriteString("/>")
				continue
			}
			html.WriteByte('>')
			templateNodes(html, n.body)
			if !n.void {
				html.WriteString("</" + n.tag + ">")
			}
		}
	}
}

// Source maps refer to the .weft filename and never embed its Go source.
func (g *clientGenerator) sourceMap(code string) string {
	if len(g.mapped) == 0 {
		return ""
	}
	var out strings.Builder
	prevGenCol, prevSrcLine, prevSrcCol := 0, 0, 0
	hasSegment := false
	prevOffset := 0
	lineStart := 0
	for _, mapping := range g.mapped {
		offset, source := mapping.generated, mapping.source.at
		for part := range strings.SplitSeq(mapping.source.text, "\n") {
			for i := prevOffset; i < offset; i++ {
				if code[i] == '\n' {
					out.WriteByte(';')
					lineStart = i + 1
					prevGenCol = 0
					hasSegment = false
				}
			}
			genCol := utf16Len(code[lineStart:offset])
			pos := g.parser.position(source)
			srcLine := pos.Line - 1
			start := source - pos.Column + 1
			srcCol := utf16Len(g.parser.src[start:source])
			if hasSegment {
				out.WriteByte(',')
			}
			writeVLQ(&out, genCol-prevGenCol, 0, srcLine-prevSrcLine, srcCol-prevSrcCol)
			hasSegment = true
			prevGenCol, prevSrcLine, prevSrcCol = genCol, srcLine, srcCol
			prevOffset = offset
			offset += len(part) + 1
			source += len(part) + 1
		}
	}
	data, _ := json.Marshal(struct {
		Version  int      `json:"version"`
		Sources  []string `json:"sources"`
		Names    []string `json:"names"`
		Mappings string   `json:"mappings"`
	}{3, []string{filepath.Base(g.parser.file.Name())}, []string{}, out.String()})
	return "//# sourceMappingURL=data:application/json;base64," + base64.StdEncoding.EncodeToString(data) + "\n"
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func writeVLQ(out *strings.Builder, values ...int) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	for _, value := range values {
		digit := value << 1
		if value < 0 {
			digit = (-value << 1) | 1
		}
		for digit >= 32 {
			out.WriteByte(alphabet[(digit&31)|32])
			digit >>= 5
		}
		out.WriteByte(alphabet[digit])
	}
}
