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

	defaultMaxRows = 100
	maxMaxRows     = 1000
	maxMaxItems    = 1000
	maxRowItems    = 10000 // of one field in all rows
)

type routeAction struct {
	function, selector, method                string
	form, prop, state, fieldsType, fieldNames string
	fields                                    []formField
	validate                                  bool
	shared                                    string // the form of another package that the type is, such as ui.InvoiceForm
	at                                        int    // of that name
	ownQuery                                  bool   // the page adds a query to form.URL itself
}

// maxFields is how many fields a form with rows or a maxitems tag can have, or 0
// for other forms. Those keep the limit of the route package, which this is added to.
func (a routeAction) maxFields() int {
	n := 0
	for _, f := range a.fields {
		n += f.maxItems
		for _, cell := range f.cells {
			if cell.kind == "list" {
				n += max(7, cell.maxItems) * f.maxRows
			}
			n += f.maxRows
		}
	}
	if n > 0 {
		n += 256
	}
	return n
}

func (a routeAction) hasRows() bool {
	return slices.ContainsFunc(a.fields, func(f formField) bool { return f.kind == "rows" })
}

// hasItems reports whether a field has a maxitems tag.
func (a routeAction) hasItems() bool {
	return slices.ContainsFunc(a.fields, func(f formField) bool {
		return f.maxItems > 0 || slices.ContainsFunc(f.cells, func(c formField) bool { return c.maxItems > 0 })
	})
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
	row                        string      // of rows: the name of their struct
	cells                      []formField // of rows: the fields of the struct
	minRows, maxRows           int
	maxItems                   int // of a []string, or 0 without the tag
	tagAt                      int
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
		a := routeAction{function: name, prop: "form", method: "Default"}
		form := "Form"
		if suffix := strings.TrimPrefix(name, "action"); suffix != "" {
			if suffix == "Default" {
				p.error(at, routeActionError, "use action for the default action; actionDefault is reserved")
				continue
			}
			a.selector = strings.ToLower(suffix[:1]) + suffix[1:]
			a.method, form, a.prop = suffix, suffix+"Form", a.selector+"Form"
		}
		// Pages from before form.URL had the query, such as those of the auth recipe with
		// a token, would otherwise have it twice.
		a.ownQuery = regexp.MustCompile("(?i)\\b" + a.prop + "\\.URL\\s*\\+\\s*[\"`][?&]").MatchString(p.src)
		a.setForm(form)
		f, ok := obj.Decl.(*ast.FuncDecl)
		if !ok || f.Type.TypeParams != nil ||
			!slices.Equal(routeTypes(f.Type.Params, imports), []string{"net/http.Request*", "Params", a.form, routeImport + ".FormErrors*"}) ||
			!slices.Equal(routeTypes(f.Type.Results, imports), []string{"error"}) {
			p.error(at, routeActionError, "expected func %s(r *http.Request, p Params, form %s, errors *route.FormErrors) error%s", name, a.form, formHint(a))
			continue
		}
		var spec *ast.TypeSpec
		if obj := file.Scope.Lookup(a.form); obj != nil {
			spec, _ = obj.Decl.(*ast.TypeSpec)
		}
		if spec == nil {
			p.error(at, routeActionError, "declare type %s struct in this page file%s", a.form, formHint(a))
			continue
		}
		from := packageType(spec.Type)
		if spec.Assign.IsValid() && spec.TypeParams == nil {
			if from == "" {
				p.error(pos(spec), formSchemaError, "%s must be a struct in this file, or a shared form such as type %[1]s = components.InvoiceForm; a shared form goes in a package outside the routes directory, such as components, with %s above it", a.form, formDirective)
				continue
			}
			a.shared, a.at = from, pos(spec.Type)
			rejectDeclared(p, file, pos, a.function, a.generated())
			rejectFormValidator(p, file, pos, imports, a)
			actions = append(actions, a)
			continue
		}
		structure, ok := spec.Type.(*ast.StructType)
		if !ok || spec.TypeParams != nil {
			hint := ""
			if from != "" {
				hint = fmt.Sprintf("; for a shared form, write type %s = %s", a.form, from)
			}
			p.error(pos(spec), formSchemaError, "%s must be a named, non-generic struct%s", a.form, hint)
			continue
		}
		rejectDeclared(p, file, pos, a.function, a.generated())
		a.fields = planFormFields(p, file, pos, structure, imports, false)
		for _, f := range a.fields {
			if f.kind == "rows" {
				rejectDeclared(p, file, pos, a.function, []string{a.rowsType(f), a.rowType(f)})
			}
		}
		a.validate = findFormValidator(p, file, pos, imports, a.form)
		actions = append(actions, a)
	}
	return actions
}

func (a *routeAction) setForm(name string) {
	a.form, a.state, a.fieldsType, a.fieldNames = name, name+"State", name+"Fields", name+"FieldNames"
}

// generated names what every form gets, besides the types of its rows.
func (a routeAction) generated() []string { return []string{a.state, a.fieldsType, a.fieldNames} }

// rejectDeclared reports declarations with the names of generated code.
func rejectDeclared(p *parser, file *ast.File, pos func(ast.Node) int, owner string, names []string) {
	for _, name := range names {
		if obj := file.Scope.Lookup(name); obj != nil {
			p.error(pos(obj.Decl.(ast.Node)), routeActionError, "%s is generated for %s; remove this declaration", name, owner)
		}
	}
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

func planFormFields(p *parser, file *ast.File, pos func(ast.Node) int, structure *ast.StructType, imports map[string]string, inRow bool) []formField {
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
			if row, fields := rowStruct(file, field.Type); fields != nil && !inRow {
				f.kind, f.row, f.maxRows = "rows", row, defaultMaxRows
				f.cells = planFormFields(p, file, pos, fields, imports, true)
				if p.failed() {
					continue
				}
				if !slices.ContainsFunc(f.cells, func(c formField) bool { return c.kind != "bool" && c.kind != "list" }) {
					p.error(pos(field.Type), formSchemaError, "%s needs a field that is not a checkbox or a list; browsers send nothing for those when they are empty, and the row would be lost", row)
					continue
				}
			}
		}
		if inRow && (f.isFile() || name == "FormRow") {
			p.error(pos(field), formSchemaError, "%s cannot be in a row; a row has no files, and FormRow is a name of the generated code", name)
			continue
		}
		if f.kind == "" {
			p.error(pos(field.Type), formSchemaError, "%s must be a supported form field type, a slice of a struct in this file (not inside another), or implement encoding.TextUnmarshaler", name)
			continue
		}
		if strings.TrimSuffix(routeType(field.Type, imports), "*") == "time.Time" {
			f.kind = "time"
		}
		at := pos(field)
		f.tagAt = at
		if field.Tag != nil {
			at = pos(field.Tag)
			f.tagAt = at
			raw, _ := strconv.Unquote(field.Tag.Value)
			if err := f.parseTags(raw); err != nil {
				p.error(at, formSchemaError, "%s: %v", name, err)
				continue
			}
		}
		for _, c := range f.cells {
			if c.maxItems*f.maxRows > maxRowItems {
				p.error(c.tagAt, formSchemaError, "%s: maxitems %d in each of %d rows is more than %d values; use a lower maxitems here or a lower maxrows on %s", c.name, c.maxItems, f.maxRows, maxRowItems, name)
			}
		}
		if f.kind == "time" && !f.temporal() {
			f.kind = "text" // RFC 3339
		}
		if (inRow || f.kind == "rows") && strings.Contains(f.key, ".") {
			p.error(at, formSchemaError, "the name of rows and their fields cannot have a dot")
		}
		f.secret = f.secret || f.inputType == "password"
		if seen[f.key] {
			p.error(at, formSchemaError, "form field name %q is repeated", f.key)
		}
		seen[f.key] = true
		fields = append(fields, f)
	}
	for _, f := range fields {
		list, _, _ := strings.Cut(f.key, ".")
		if list != f.key && slices.ContainsFunc(fields, func(f formField) bool { return f.kind == "rows" && f.key == list }) {
			p.error(pos(structure), formSchemaError, "form field name %q is like that of a row in %q", f.key, list)
		}
	}
	return fields
}

// rowStruct returns the struct for a type such as []Line.
func rowStruct(file *ast.File, expr ast.Expr) (string, *ast.StructType) {
	slice, _ := ast.Unparen(expr).(*ast.ArrayType)
	if slice == nil || slice.Len != nil {
		return "", nil
	}
	name, _ := ast.Unparen(slice.Elt).(*ast.Ident)
	if name == nil {
		return "", nil
	}
	obj := file.Scope.Lookup(name.Name)
	if obj == nil {
		return "", nil
	}
	spec, _ := obj.Decl.(*ast.TypeSpec)
	if spec == nil {
		return "", nil
	}
	fields, _ := spec.Type.(*ast.StructType)
	return name.Name, fields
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

// rowsType and rowType name the types of the state of a list and of its rows.
func (a routeAction) rowsType(f formField) string { return a.form + f.name + "Rows" }
func (a routeAction) rowType(f formField) string  { return a.form + f.name + "Row" }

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
	if f.minRows > f.maxRows {
		return fmt.Errorf("minrows must be at most maxrows")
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
	if f.kind == "rows" && key != "name" && key != "minrows" && key != "maxrows" {
		return fmt.Errorf("%s does not apply to rows; they have name, minrows and maxrows", key)
	}
	switch key {
	case "minrows", "maxrows":
		if f.kind != "rows" {
			return fmt.Errorf("%s requires a slice of a struct", key)
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > maxMaxRows || key == "maxrows" && n == 0 {
			return fmt.Errorf("%s must be a number up to %d", key, maxMaxRows)
		}
		if key == "minrows" {
			f.minRows = n
		} else {
			f.maxRows = n
		}
	case "maxitems":
		if f.kind != "list" {
			return fmt.Errorf("maxitems requires a []string field")
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > maxMaxItems {
			return fmt.Errorf("maxitems must be a number from 1 to %d", maxMaxItems)
		}
		f.maxItems = n
	case "name":
		if value == "" || strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return fmt.Errorf("name must be nonempty and have no whitespace or controls")
		}
		if value == "_weft_row" {
			return fmt.Errorf("the name _weft_row is for the buttons that add and remove rows")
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

// formHint says how the name of a form follows from that of its action.
func formHint(a routeAction) string {
	if a.function != "action" {
		return ""
	}
	return "; the form of action has the name Form, and an action with a name has its own, such as actionLogin with LoginForm"
}
