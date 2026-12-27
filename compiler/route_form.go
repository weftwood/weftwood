package compiler

import (
	"fmt"
	"go/ast"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/weftwood/weftwood/route"
)

func init() {
	formControlAttrs["accept"] = true
}

const (
	routeActionError = "WEFT0023"
	formSchemaError  = "WEFT0024"
	formControlError = "WEFT0025"
)

type routeAction struct {
	function, selector, method                string
	form, prop, state, fieldsType, fieldNames string
	fields                                    []formField
	validate                                  bool
}

func (a routeAction) hasFiles() bool {
	return slices.ContainsFunc(a.fields, func(f formField) bool { return f.isFile() })
}

type formField struct {
	name, key, kind, inputType string
	optional, required, secret bool
	minLength, maxLength       int
	min, max, step             string
	pattern, htmlPattern       string
	accept                     []string
	maxSize                    int64
}

var (
	namedAction = regexp.MustCompile(`^action[A-Z][A-Za-z0-9]*$`)
	formTag     = regexp.MustCompile(`^([^\s":]+):("(?:[^"\\]|\\.)*")`)
)

func planRouteActions(p *parser, src *routeSource, file *ast.File, pos func(ast.Node) int, imports map[string]string) []routeAction {
	var declarations []*ast.Object
	for name, obj := range file.Scope.Objects {
		if name == "action" || namedAction.MatchString(name) {
			declarations = append(declarations, obj)
		}
	}
	slices.SortFunc(declarations, func(a, b *ast.Object) int {
		return pos(a.Decl.(ast.Node)) - pos(b.Decl.(ast.Node))
	})
	var actions []routeAction
	for _, obj := range declarations {
		name := obj.Name
		at := pos(obj.Decl.(ast.Node))
		if src.kind != pageRoute {
			p.error(at, routeActionError, "declare %s in a page.weft file", name)
			continue
		}
		a := routeAction{function: name, form: "Form", prop: "form", method: "Default"}
		if suffix := strings.TrimPrefix(name, "action"); suffix != "" {
			if suffix == "Default" {
				p.error(at, routeActionError, "use action for the default action; actionDefault is reserved")
				continue
			}
			a.selector = strings.ToLower(suffix[:1]) + suffix[1:]
			a.method, a.form, a.prop = suffix, suffix+"Form", a.selector+"Form"
		}
		a.state, a.fieldsType, a.fieldNames = a.form+"State", a.form+"Fields", a.form+"FieldNames"
		f, ok := obj.Decl.(*ast.FuncDecl)
		if !ok || f.Type.TypeParams != nil ||
			!slices.Equal(routeTypes(f.Type.Params, imports), []string{"net/http.Request*", "Params", a.form, routeImport + ".FormErrors*"}) ||
			!slices.Equal(routeTypes(f.Type.Results, imports), []string{"error"}) {
			p.error(at, routeActionError, "expected func %s(r *http.Request, p Params, form %s, errors *route.FormErrors) error", name, a.form)
			continue
		}
		var spec *ast.TypeSpec
		if obj := file.Scope.Lookup(a.form); obj != nil {
			spec, _ = obj.Decl.(*ast.TypeSpec)
		}
		if spec == nil {
			p.error(at, routeActionError, "declare type %s struct in this page file", a.form)
			continue
		}
		structure, ok := spec.Type.(*ast.StructType)
		if !ok || spec.Assign.IsValid() || spec.TypeParams != nil {
			p.error(pos(spec), formSchemaError, "%s must be a named, non-generic struct", a.form)
			continue
		}
		for _, name := range []string{a.state, a.fieldsType, a.fieldNames} {
			if obj := file.Scope.Lookup(name); obj != nil {
				p.error(pos(obj.Decl.(ast.Node)), routeActionError, "%s is generated for %s; remove this declaration", name, a.function)
			}
		}
		a.fields = planFormFields(p, pos, structure, imports)
		a.validate = findFormValidator(p, file, pos, imports, a.form)
		actions = append(actions, a)
	}
	return actions
}

func findFormValidator(p *parser, file *ast.File, pos func(ast.Node) int, imports map[string]string, form string) bool {
	found := false
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Recv == nil || f.Name.Name != "Validate" || len(f.Recv.List) != 1 {
			continue
		}
		receiver := routeType(f.Recv.List[0].Type, imports)
		if receiver != form && receiver != form+"*" {
			continue
		}
		if found || !slices.Equal(routeTypes(f.Type.Params, imports), []string{routeImport + ".FormErrors*"}) ||
			len(routeTypes(f.Type.Results, imports)) != 0 {
			p.error(pos(f), routeActionError, "expected one Validate(errors *route.FormErrors) method on %s or *%s", form, form)
			continue
		}
		found = true
	}
	return found
}

func planFormFields(p *parser, pos func(ast.Node) int, structure *ast.StructType, imports map[string]string) []formField {
	var fields []formField
	seen := make(map[string]bool)
	for _, field := range structure.Fields.List {
		if len(field.Names) != 1 || !field.Names[0].IsExported() {
			p.error(pos(field), formSchemaError, "form fields must be exported and declared individually")
			continue
		}
		name := field.Names[0].Name
		f := formField{name: name, key: strings.ToLower(name), minLength: -1, maxLength: -1}
		f.kind, f.optional = formFieldKind(field.Type, imports)
		if f.kind == "" {
			p.error(pos(field.Type), formSchemaError, "%s must be a supported form field type or implement encoding.TextUnmarshaler", name)
			continue
		}
		if strings.TrimSuffix(routeType(field.Type, imports), "*") == "time.Time" {
			f.kind = "time"
		}
		at := pos(field)
		if field.Tag != nil {
			at = pos(field.Tag)
			raw, _ := strconv.Unquote(field.Tag.Value)
			if err := f.parseTags(raw); err != nil {
				p.error(at, formSchemaError, "%s: %v", name, err)
				continue
			}
		}
		if f.kind == "time" && !f.temporal() {
			f.kind = "text" // RFC 3339
		}
		f.secret = f.secret || f.inputType == "password"
		if seen[f.key] {
			p.error(at, formSchemaError, "form field name %q is repeated", f.key)
		}
		seen[f.key] = true
		fields = append(fields, f)
	}
	return fields
}

func formFieldKind(expr ast.Expr, imports map[string]string) (kind string, optional bool) {
	if routeType(expr, imports) == routeImport+".File" {
		return "file", false
	}
	switch t := ast.Unparen(expr).(type) {
	case *ast.Ident:
		switch t.Name {
		case "bool", "string", "int", "int64", "uint", "float64":
			return t.Name, false
		default:
			return "text", false
		}
	case *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr:
		return "text", false
	case *ast.ArrayType:
		if t.Len == nil {
			if id, ok := ast.Unparen(t.Elt).(*ast.Ident); ok && id.Name == "string" {
				return "list", false
			}
			if routeType(t.Elt, imports) == routeImport+".File" {
				return "files", false
			}
		}
	case *ast.StarExpr:
		if kind, optional := formFieldKind(t.X, imports); !optional {
			switch kind {
			case "text", "int", "int64", "uint", "float64":
				return kind, true
			}
		}
	}
	return "", false
}

func (f formField) number() bool {
	return f.kind == "int" || f.kind == "int64" || f.kind == "uint" || f.kind == "float64"
}

// temporal reports whether the browser shows a date or time picker.
func (f formField) temporal() bool {
	return f.inputType == "date" || f.inputType == "time" || f.inputType == "datetime-local"
}

func (f formField) text() bool {
	return f.kind == "string" || f.kind == "text" || f.kind == "time"
}

func (f formField) isFile() bool {
	return f.kind == "file" || f.kind == "files"
}

func (f *formField) parseTags(raw string) error {
	tags := make(map[string]string)
	for raw = strings.TrimSpace(raw); raw != ""; raw = strings.TrimSpace(raw) {
		match := formTag.FindStringSubmatch(raw)
		if match == nil || (len(match[0]) < len(raw) && raw[len(match[0])] != ' ') {
			return fmt.Errorf("invalid struct tag syntax")
		}
		key, value := match[1], match[2]
		raw = raw[len(match[0]):]
		if _, ok := tags[key]; ok {
			return fmt.Errorf("duplicate %s tag", key)
		}
		value, err := strconv.Unquote(value)
		if err != nil {
			return fmt.Errorf("invalid %s tag: %w", key, err)
		}
		tags[key] = value
	}
	// What the others may say depends on the type.
	if value, ok := tags["type"]; ok {
		if err := f.setTag("type", value); err != nil {
			return err
		}
	}
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		if err := f.setTag(key, tags[key]); err != nil {
			return err
		}
	}
	if f.minLength >= 0 && f.maxLength >= 0 && f.minLength > f.maxLength {
		return fmt.Errorf("minlength must be at most maxlength")
	}
	if f.temporal() {
		if f.minLength >= 0 || f.maxLength >= 0 || f.pattern != "" {
			return fmt.Errorf("minlength, maxlength and pattern do not apply to type %s", f.inputType)
		}
		if f.min != "" && f.max != "" {
			min, _ := route.ParseFormTime(f.inputType, f.min)
			max, _ := route.ParseFormTime(f.inputType, f.max)
			if min.After(max) {
				return fmt.Errorf("min must be at most max")
			}
		}
	} else if f.min != "" && f.max != "" {
		min, _ := new(big.Rat).SetString(f.min)
		max, _ := new(big.Rat).SetString(f.max)
		if min.Cmp(max) > 0 {
			return fmt.Errorf("min must be at most max")
		}
	}
	return nil
}

func (f *formField) setTag(key, value string) error {
	switch key {
	case "name":
		if value == "" || strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return fmt.Errorf("name must be nonempty and have no whitespace or controls")
		}
		f.key = value
	case "required", "secret":
		if value != "true" && value != "false" {
			return fmt.Errorf("%s must be true or false", key)
		}
		if key == "required" {
			f.required = value == "true"
		} else {
			f.secret = value == "true"
		}
	case "minlength", "maxlength":
		length, err := strconv.ParseUint(value, 10, 31)
		if err != nil || !f.text() {
			return fmt.Errorf("%s needs a nonnegative integer on a text field", key)
		}
		if key == "minlength" {
			f.minLength = int(length)
		} else {
			f.maxLength = int(length)
		}
	case "type":
		switch value {
		case "text", "email", "url", "tel", "search", "password", "color", "date", "time", "datetime-local":
			if !f.text() {
				break
			}
			if f.kind == "time" && value == "time" {
				return fmt.Errorf("a time without a date does not fit time.Time; use a string")
			}
			f.inputType = value
			return nil
		}
		return fmt.Errorf("type must be text, email, url, tel, search, password, color, date, time, or datetime-local on a text field")
	case "pattern":
		if !f.text() {
			return fmt.Errorf("pattern requires a text field")
		}
		anchored := "\\A(?:" + value + ")\\z"
		if _, err := regexp.Compile(anchored); err != nil {
			return fmt.Errorf("invalid pattern: %w", err)
		}
		pattern, err := formHTMLPattern(value)
		if err != nil {
			return fmt.Errorf("invalid pattern: %w", err)
		}
		f.pattern, f.htmlPattern = anchored, pattern
	case "min", "max", "step":
		if f.temporal() {
			return f.setTimeTag(key, value)
		}
		if !f.number() {
			return fmt.Errorf("%s requires a number field, or type date, time, or datetime-local", key)
		}
		if key == "step" && value == "any" {
			f.step = value
			return nil
		}
		if !validFormBound(value) {
			return fmt.Errorf("%s must be a finite decimal number", key)
		}
		switch key {
		case "min":
			f.min = value
		case "max":
			f.max = value
		case "step":
			step, _ := new(big.Rat).SetString(value)
			if step.Sign() <= 0 {
				return fmt.Errorf("step must be positive or any")
			}
			f.step = value
		}
	case "accept":
		if !f.isFile() {
			return fmt.Errorf("accept requires a route.File field")
		}
		patterns, err := parseAcceptTag(value)
		if err != nil {
			return err
		}
		f.accept = patterns
	case "maxsize":
		if !f.isFile() {
			return fmt.Errorf("maxsize requires a route.File field")
		}
		size, err := parseMaxSizeTag(value)
		if err != nil {
			return err
		}
		f.maxSize = size
	default:
		return fmt.Errorf("unknown form tag %q", key)
	}
	return nil
}

func (f *formField) setTimeTag(key, value string) error {
	if key == "step" {
		if n, err := strconv.ParseUint(value, 10, 31); err != nil || n == 0 {
			unit := "seconds"
			if f.inputType == "date" {
				unit = "days"
			}
			return fmt.Errorf("step must be a positive number of %s", unit)
		}
		f.step = value
		return nil
	}
	if _, ok := route.ParseFormTime(f.inputType, value); !ok {
		example := map[string]string{"date": "2026-12-31", "time": "18:30", "datetime-local": "2026-12-31T18:30"}
		return fmt.Errorf("%s must look like %s", key, example[f.inputType])
	}
	if key == "min" {
		f.min = value
	} else {
		f.max = value
	}
	return nil
}

func parseAcceptTag(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, fmt.Errorf("accept must list one or more MIME types such as image/png or image/*")
	}
	var patterns []string
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(value, ",") {
		entry := strings.ToLower(strings.TrimSpace(part))
		if !validAcceptEntry(entry) {
			return nil, fmt.Errorf("invalid accept MIME type %q; use type/subtype or type/*", strings.TrimSpace(part))
		}
		if !seen[entry] {
			seen[entry] = true
			patterns = append(patterns, entry)
		}
	}
	return patterns, nil
}

func validAcceptEntry(entry string) bool {
	if entry == "*/*" {
		return true
	}
	major, minor, ok := strings.Cut(entry, "/")
	if !ok || !validMIMEToken(major) {
		return false
	}
	if minor == "*" {
		return true
	}
	return validMIMEToken(minor)
}

func validMIMEToken(s string) bool {
	if s == "" || len(s) > 127 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '&', '-', '^', '_', '.', '+':
		default:
			return false
		}
	}
	return true
}

func parseMaxSizeTag(value string) (int64, error) {
	i := 0
	for i < len(value) && value[i] >= '0' && value[i] <= '9' {
		i++
	}
	if i == 0 || i == len(value) {
		return 0, fmt.Errorf("maxsize %q must be a positive integer followed by B, KB, MB, GB, KiB, MiB, or GiB", value)
	}
	n, err := strconv.ParseUint(value[:i], 10, 64)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("maxsize %q must be a positive size", value)
	}
	var mult uint64
	switch value[i:] {
	case "B":
		mult = 1
	case "KB":
		mult = 1_000
	case "MB":
		mult = 1_000_000
	case "GB":
		mult = 1_000_000_000
	case "KiB":
		mult = 1 << 10
	case "MiB":
		mult = 1 << 20
	case "GiB":
		mult = 1 << 30
	default:
		return 0, fmt.Errorf("maxsize %q has unsupported unit %q; use B, KB, MB, GB, KiB, MiB, or GiB", value, value[i:])
	}
	if n > uint64(math.MaxInt64)/mult {
		return 0, fmt.Errorf("maxsize %q overflows int64", value)
	}
	return int64(n * mult), nil
}

func validFormBound(value string) bool {
	_, valid := route.ParseFormFloat(value)
	if !valid || len(value) > 128 {
		return false
	}
	if _, exponent, ok := strings.Cut(strings.ToLower(value), "e"); ok {
		n, err := strconv.Atoi(exponent)
		return err == nil && n >= -1000 && n <= 1000
	}
	return true
}
