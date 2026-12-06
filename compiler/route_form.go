package compiler

import (
	"fmt"
	"go/ast"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/weftwood/weftwood/route"
)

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

type formField struct {
	name, key, kind, inputType string
	optional, required, secret bool
	minLength, maxLength       int
	min, max, step             string
	pattern, htmlPattern       string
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
		a.fields = planFormFields(p, pos, structure)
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

func planFormFields(p *parser, pos func(ast.Node) int, structure *ast.StructType) []formField {
	var fields []formField
	seen := make(map[string]bool)
	for _, field := range structure.Fields.List {
		if len(field.Names) != 1 || !field.Names[0].IsExported() {
			p.error(pos(field), formSchemaError, "form fields must be exported and declared individually")
			continue
		}
		name := field.Names[0].Name
		f := formField{name: name, key: strings.ToLower(name), minLength: -1, maxLength: -1}
		f.kind, f.optional = formFieldKind(field.Type)
		if f.kind == "" {
			p.error(pos(field.Type), formSchemaError, "%s must be a supported form field type or implement encoding.TextUnmarshaler", name)
			continue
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
		f.secret = f.secret || f.inputType == "password"
		if seen[f.key] {
			p.error(at, formSchemaError, "form field name %q is repeated", f.key)
		}
		seen[f.key] = true
		fields = append(fields, f)
	}
	return fields
}

func formFieldKind(expr ast.Expr) (kind string, optional bool) {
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
		if id, ok := ast.Unparen(t.Elt).(*ast.Ident); t.Len == nil && ok && id.Name == "string" {
			return "list", false
		}
	case *ast.StarExpr:
		if kind, optional := formFieldKind(t.X); !optional {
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

func (f *formField) parseTags(raw string) error {
	tags := make(map[string]bool)
	for raw = strings.TrimSpace(raw); raw != ""; raw = strings.TrimSpace(raw) {
		match := formTag.FindStringSubmatch(raw)
		if match == nil || (len(match[0]) < len(raw) && raw[len(match[0])] != ' ') {
			return fmt.Errorf("invalid struct tag syntax")
		}
		key, value := match[1], match[2]
		raw = raw[len(match[0]):]
		if tags[key] {
			return fmt.Errorf("duplicate %s tag", key)
		}
		tags[key] = true
		value, err := strconv.Unquote(value)
		if err != nil {
			return fmt.Errorf("invalid %s tag: %w", key, err)
		}
		if err := f.setTag(key, value); err != nil {
			return err
		}
	}
	if f.minLength >= 0 && f.maxLength >= 0 && f.minLength > f.maxLength {
		return fmt.Errorf("minlength must be at most maxlength")
	}
	if f.min != "" && f.max != "" {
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
		if err != nil || (f.kind != "string" && f.kind != "text") {
			return fmt.Errorf("%s needs a nonnegative integer on a text field", key)
		}
		if key == "minlength" {
			f.minLength = int(length)
		} else {
			f.maxLength = int(length)
		}
	case "type":
		switch value {
		case "email", "url", "text", "password":
			if f.kind == "string" || f.kind == "text" {
				f.inputType = value
				return nil
			}
		}
		return fmt.Errorf("type must be email, url, text, or password on a text field")
	case "pattern":
		if f.kind != "string" && f.kind != "text" {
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
		if !f.number() {
			return fmt.Errorf("%s requires a number field", key)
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
	default:
		return fmt.Errorf("unknown form tag %q", key)
	}
	return nil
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
