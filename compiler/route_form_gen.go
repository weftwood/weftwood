package compiler

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// formNames says what the generated code of a form calls its parts. The specs of
// a page's own form are package variables. Those of a shared form depend on the
// page that uses it, so they are fields of a struct, which functions get.
type formNames struct {
	base  string // of the names in the package
	specs string // before the name of a spec
	param string // that passes the specs of a shared form
	arg   string
	blank bool // pages have a blank row for the browser
}

func (n formNames) spec(f formField) string { return n.specs + f.name + "Spec" }

// row returns the names for the fields of a list of rows.
func (n formNames) row(f formField) formNames {
	n.base += "_" + f.name
	n.specs += f.name + "_"
	return n
}

func writeRouteActions(b *strings.Builder, src *routeSource, prefix string) string {
	fmt.Fprintf(b, "func %sParamsFor(r *%sHTTP.Request) Params { return ", src.prefix(), prefix)
	writeRouteParams(b, src, prefix)
	b.WriteString("}\n")
	for _, action := range src.actions {
		if action.shared != "" {
			writeSharedFormUse(b, src, action, prefix)
		} else {
			writeRouteForm(b, src, action, prefix)
		}
	}
	return formImports(src.actions, prefix)
}

// formImports returns the imports that only forms need.
func formImports(actions []routeAction, prefix string) string {
	number, pattern, repeated := false, false, false
	for _, action := range actions {
		for _, field := range action.fields {
			for _, f := range append(field.cells, field) {
				number = number || f.number()
				pattern = pattern || f.pattern != ""
				repeated = repeated || f.kind == "list" || f.secret && len(field.cells) != 0
			}
		}
	}
	var imports strings.Builder
	fmt.Fprintf(&imports, "import (\n%sURL %q\n", prefix, "net/url")
	if number {
		fmt.Fprintf(&imports, "%sStrconv %q\n", prefix, "strconv")
	}
	if pattern {
		fmt.Fprintf(&imports, "%sRegexp %q\n", prefix, "regexp")
	}
	if repeated {
		fmt.Fprintf(&imports, "%sSlices %q\n", prefix, "slices")
	}
	imports.WriteString(")\n")
	return imports.String()
}

func writeRouteForm(b *strings.Builder, src *routeSource, a routeAction, prefix string) {
	base := src.prefix() + a.form
	n := formNames{base: base, specs: base + "_", blank: src.blankRows}
	id := src.formID(a)
	writeFormTypes(b, n, a, prefix)
	for _, field := range a.fields {
		if field.kind == "rows" {
			blank := ""
			if n.blank {
				blank = n.row(field).base + "Blank"
			}
			fmt.Fprintf(b, "var %s = %s\n", n.spec(field), formRowsSpec(strconv.Quote(id+"-"+field.name), field, blank, prefix))
			for _, cell := range field.cells {
				writeFormFieldSpec(b, n.row(field), id+"-"+field.name, cell, prefix)
			}
			writeFormRows(b, n, a, field, prefix)
			continue
		}
		writeFormFieldSpec(b, n, id, field, prefix)
	}
	writeFormInitial(b, n, a, prefix)

	fmt.Fprintf(b, "func %sForPage(r *%sHTTP.Request) %s {\n", base, prefix, a.state)
	fmt.Fprintf(b, "s, submitted := %sRoute.SubmittedForm[%s](r)\nif !submitted {\ns.Fields = ", prefix, a.state)
	writeNewFormFields(b, n, a, prefix)
	b.WriteString("\n}\n")
	writeFormURL(b, src, a, prefix, "s.URL =")
	fmt.Fprintf(b, "s.Enctype = %q\nreturn s\n}\n", a.enctype())

	fmt.Fprintf(b, "func %sSubmit(r *%sHTTP.Request, input %sURL.Values) (any, error) {\n", base, prefix, prefix)
	writeFormSubmit(b, n, a, prefix, fmt.Sprintf("%s(r, %sParamsFor(r), values, &errs)", a.function, src.prefix()), a.state+"{")
	if a.hasFiles() {
		// The route table passes this list to the router as Endpoint.Uploads.
		fmt.Fprintf(b, "var %sUploads = ", base)
		writeFormUploads(b, a, prefix)
	}
}

// formID starts the HTML ids of a form.
func (s *routeSource) formID(a routeAction) string { return "weft-" + s.id + "-" + a.method }

// writeFormTypes writes the handles of a form's fields and the type of its state.
func writeFormTypes(b *strings.Builder, n formNames, a routeAction, prefix string) {
	writeFormFieldHandles(b, a, n.base, prefix)
	fmt.Fprintf(b, "type %s struct {\n", a.fieldsType)
	for _, f := range a.fields {
		if f.kind == "rows" {
			fmt.Fprintf(b, "%s %s\n", f.name, a.rowsType(f))
			continue
		}
		fmt.Fprintf(b, "%s %sRender.FormField\n", f.name, prefix)
	}
	fmt.Fprintf(b, "}\ntype %s struct {\nFields %s\nValues %s\nURL string\nEnctype string\nError string\nSubmitted bool\n",
		a.state, a.fieldsType, a.form)
	if n.param != "" {
		b.WriteString(strings.TrimSuffix(n.param, ", ") + "\n")
	}
	b.WriteString("}\n")
}

func writeFormInitial(b *strings.Builder, n formNames, a routeAction, prefix string) {
	fmt.Fprintf(b, "func (s %s) WithInitial(values %s) %s {\nif s.Submitted { return s }\ns.Values = values\n", a.state, a.form, a.state)
	if n.param != "" {
		// A state that no page made, such as in a preview, has no specs.
		fmt.Fprintf(b, "%[1]sSpecs := s.%[1]sSpecs\nif %[1]sSpecs == nil { %[1]sSpecs = %[2]sDefaults }\n", prefix, n.base)
	}
	for _, field := range a.fields {
		if field.kind == "rows" {
			fmt.Fprintf(b, "s.Fields.%s = %s_%sInitial(%svalues.%[1]s)\n", field.name, n.base, field.name, n.arg)
			continue
		}
		writeInitialFormField(b, n, "s.Fields", field, prefix)
	}
	writeRedactedForm(b, a, "s.Values", prefix)
	b.WriteString("return s\n}\n")
}

// writeNewFormFields writes the fields of a form without values.
func writeNewFormFields(b *strings.Builder, n formNames, a routeAction, prefix string) {
	fmt.Fprintf(b, "%s{\n", a.fieldsType)
	for _, field := range a.fields {
		if field.kind == "rows" {
			fmt.Fprintf(b, "%s: %s_%sInitial(%snil),\n", field.name, n.base, field.name, n.arg)
			continue
		}
		fmt.Fprintf(b, "%s: %sRender.NewFormField(&%s, nil, \"\"),\n", field.name, prefix, n.spec(field))
	}
	b.WriteString("}")
}

// writeFormURL assigns the address that a form of the page is sent to.
func writeFormURL(b *strings.Builder, src *routeSource, a routeAction, prefix, target string) {
	var args []string
	for _, segment := range src.node.segments {
		if segment.param != "" {
			expr := "params." + segment.field
			if segment.multi {
				expr += "..."
			}
			args = append(args, expr)
		}
	}
	if len(args) != 0 {
		fmt.Fprintf(b, "params := %sParamsFor(r)\n", src.prefix())
	}
	path := fmt.Sprintf("%s(%s)", pathMethod(src.node.segments), strings.Join(args, ", "))
	if a.ownQuery {
		fmt.Fprintf(b, "%s Action.%s.%s()\n", target, path, a.method)
		return
	}
	fmt.Fprintf(b, "%s %sRoute.FormURL(r, Path.%s, %q)\n", target, prefix, path, a.selector)
}

func (a routeAction) enctype() string {
	if a.hasFiles() {
		return "multipart/form-data"
	}
	return "application/x-www-form-urlencoded"
}

// writeFormSubmit writes the body of a function that checks a form. It runs call
// if the fields are fine. state is the start of the literal that it returns.
func writeFormSubmit(b *strings.Builder, n formNames, a routeAction, prefix, call, state string) {
	if a.hasItems() && !a.hasRows() {
		// The router refuses this itself for forms with the fixed limit of fields.
		fmt.Fprintf(b, "if %[1]sRoute.ChangesRows(input) { return nil, %[1]sRoute.Status(%[1]sHTTP.StatusBadRequest) }\n", prefix)
	}
	fmt.Fprintf(b, "var values %s\nerrs := %sRoute.NewFormErrors(r, %sFieldHandles[:])\n", a.form, prefix, n.base)
	if len(a.fields) != 0 {
		fmt.Fprintf(b, "fields := %s()\n", a.fieldNames)
	}
	if a.hasFiles() {
		fmt.Fprintf(b, "files := %sRoute.SubmittedFiles(r)\n", prefix)
	}
	for _, field := range a.fields {
		if field.kind == "rows" {
			writeFormRowsParser(b, n, field, prefix)
			continue
		}
		writeFormFieldParser(b, n.base, field, prefix)
	}
	if a.hasRows() {
		fmt.Fprintf(b, "if %sRoute.ChangesRows(input) {\nerrs = %[1]sRoute.FormErrors{}\n} else {\n", prefix)
	}
	if a.validate {
		b.WriteString("if !errs.Any() { values.Validate(&errs) }\n")
	}
	fmt.Fprintf(b, "if !errs.Any() {\nif err := %s; err != nil { return nil, err }\n}\n", call)
	b.WriteString("if !errs.Any() { return nil, nil }\n")
	if a.hasRows() {
		b.WriteString("}\n")
	}
	writeRedactedForm(b, a, "values", prefix)
	fmt.Fprintf(b, "return %sValues: values, Submitted: true, Error: errs.Form(), Fields: %s{\n", state, a.fieldsType)
	for _, field := range a.fields {
		if field.kind == "rows" {
			writeSubmittedFormRows(b, n, a, field, prefix)
			continue
		}
		fmt.Fprintf(b, "%s: %s,\n", field.name, submittedFormField(n, field, prefix))
	}
	b.WriteString("}}, nil\n}\n")
}

func writeFormUploads(b *strings.Builder, a routeAction, prefix string) {
	fmt.Fprintf(b, "[]%sRoute.UploadField{\n", prefix)
	for _, field := range a.fields {
		if field.isFile() {
			fmt.Fprintf(b, "{Name: %q, MaxSize: %d},\n", field.key, field.maxSize)
		}
	}
	b.WriteString("}\n")
}

func submittedFormField(n formNames, f formField, prefix string) string {
	raw := fmt.Sprintf("input[%q]", f.key)
	if f.secret || f.isFile() {
		raw = "nil"
	}
	return fmt.Sprintf("%sRender.NewFormField(&%s, %s, errs.Field(fields.%s))", prefix, n.spec(f), raw, f.name)
}

func writeFormFieldHandles(b *strings.Builder, a routeAction, base, prefix string) {
	fmt.Fprintf(b, "var %sFieldHandles = [...]%sRoute.Field{\n", base, prefix)
	for _, field := range a.fields {
		fmt.Fprintf(b, "%sRoute.GeneratedFormField(%q),\n", prefix, field.key)
		for _, cell := range field.cells {
			fmt.Fprintf(b, "%sRoute.GeneratedFormField(%q),\n", prefix, field.key+"."+cell.key)
		}
	}
	fmt.Fprintf(b, "}\ntype %sFieldSet struct {\n", base)
	for _, field := range a.fields {
		if field.kind == "rows" {
			fmt.Fprintf(b, "%s %s%[1]sRowsFieldSet\n", field.name, base)
			continue
		}
		fmt.Fprintf(b, "%s %sRoute.Field\n", field.name, prefix)
	}
	fmt.Fprintf(b, "}\nfunc %s() %sFieldSet {\nreturn %sFieldSet{\n", a.fieldNames, base, base)
	i := 0
	for _, field := range a.fields {
		if field.kind == "rows" {
			fmt.Fprintf(b, "%s: %s%[1]sRowsFieldSet{%[2]sFieldHandles[%[3]d]},\n", field.name, base, i)
		} else {
			fmt.Fprintf(b, "%s: %sFieldHandles[%d],\n", field.name, base, i)
		}
		i += 1 + len(field.cells)
	}
	b.WriteString("}\n}\n")

	i = 0
	for _, field := range a.fields {
		if field.kind == "rows" {
			list, row := base+field.name+"RowsFieldSet", base+field.name+"RowFieldSet"
			fmt.Fprintf(b, "type %s struct { List %sRoute.Field }\ntype %s struct {\n", list, prefix, row)
			for _, cell := range field.cells {
				fmt.Fprintf(b, "%s %sRoute.Field\n", cell.name, prefix)
			}
			fmt.Fprintf(b, "}\nfunc (s %s) Row(i int) %s {\nreturn %[2]s{\n", list, row)
			for j, cell := range field.cells {
				fmt.Fprintf(b, "%s: %sRoute.GeneratedFormCell(s.List, %sFieldHandles[%d], i),\n", cell.name, prefix, base, i+1+j)
			}
			b.WriteString("}\n}\n")
		}
		i += 1 + len(field.cells)
	}
}

// formRowsSpec returns the spec of a list. blank is the function for its blank row,
// if it has one.
func formRowsSpec(id string, f formField, blank, prefix string) string {
	if blank != "" {
		blank = ", Blank: " + blank
	}
	return fmt.Sprintf("%sRender.FormRowsSpec{Name: %q, ID: %s, Min: %d, Max: %d%s}", prefix, f.key, id, f.minRows, f.maxRows, blank)
}

// writeFormRows writes what a list of rows needs besides its handles and specs:
// the types of its state, and the rows of a form that is new.
func writeFormRows(b *strings.Builder, n formNames, a routeAction, f formField, prefix string) {
	row := n.row(f)
	var cells []string
	for _, cell := range f.cells {
		cells = append(cells, "&row."+cell.name)
	}
	fmt.Fprintf(b, "type %s struct {\n%sRender.FormRows\nRows []%s\n}\ntype %[3]s struct {\n%[2]sRender.FormRow\n", a.rowsType(f), prefix, a.rowType(f))
	for _, cell := range f.cells {
		fmt.Fprintf(b, "%s %sRender.FormField\n", cell.name, prefix)
	}
	values := f.hasRowValues()
	if values {
		fmt.Fprintf(b, "Values %s\n", f.row)
	}
	fmt.Fprintf(b, `}
func %[1]sState(list %[2]sRender.FormRows, count int, fill func(i int, row *%[4]s)) %[3]s {
	s := %[3]s{list, make([]%[4]s, count)}
	for i := range s.Rows {
		row := &s.Rows[i]
		fill(i, row)
		row.FormRow = list.Row(i, %[5]s)
	}
	return s
}
func %[1]sInitial(%[8]srows []%[6]s) %[3]s {
	count := max(len(rows), %[7]s.Min)
	return %[1]sState(%[2]sRender.NewFormRows(&%[7]s, count, -1, ""), count, func(i int, row *%[4]s) {
		if i >= len(rows) {
`, row.base, prefix, a.rowsType(f), a.rowType(f), strings.Join(cells, ", "), f.row, n.spec(f), n.param)
	for _, cell := range f.cells {
		fmt.Fprintf(b, "row.%s = %sRender.NewFormField(&%s, nil, \"\")\n", cell.name, prefix, row.spec(cell))
	}
	b.WriteString("return\n}\nvalues := &rows[i]\n_ = values\n")
	for _, cell := range f.cells {
		writeInitialFormField(b, row, "row", cell, prefix)
	}
	if values {
		b.WriteString("row.Values = *values\n")
		declared := false
		for _, cell := range f.cells {
			if cell.secret {
				if !declared {
					fmt.Fprintf(b, "var redacted %s\n", f.row)
					declared = true
				}
				fmt.Fprintf(b, "row.Values.%s = redacted.%[1]s\n", cell.name)
			}
		}
	}
	b.WriteString("})\n}\n")
	if !n.blank {
		return
	}
	fmt.Fprintf(b, "func %sBlank(%slist %sRender.FormRows) any {\nrows := make([]%s, 1)\nrow := &rows[0]\n", row.base, n.param, prefix, a.rowType(f))
	for _, cell := range f.cells {
		fmt.Fprintf(b, "row.%s = %sRender.NewFormField(&%s, nil, \"\")\n", cell.name, prefix, row.spec(cell))
	}
	fmt.Fprintf(b, "row.FormRow = list.Row(%sRender.RowIndex, %s)\nreturn rows\n}\n", prefix, strings.Join(cells, ", "))
}

// hasRowValues reports whether the state of a row has the row as the struct of the
// list, which a field with that name leaves no place for.
func (f formField) hasRowValues() bool {
	return !slices.ContainsFunc(f.cells, func(c formField) bool { return c.name == "Values" })
}

// writeFormRowsParser uses the code for the fields of a form, with the names it
// uses standing for those of a row.
func writeFormRowsParser(b *strings.Builder, n formNames, f formField, prefix string) {
	rows := prefix + f.name
	fmt.Fprintf(b, `%[1]s, %[1]sFocus := %[2]sRoute.SubmittedRows(input, &%[3]s, &errs, fields.%[4]s.List)
values.%[4]s = make([]%[5]s, len(%[1]s))
for i, input := range %[1]s {
	values, fields := &values.%[4]s[i], fields.%[4]s.Row(i)
`, rows, prefix, n.spec(f), f.name, f.row)
	for _, cell := range f.cells {
		writeFormFieldParser(b, n.row(f).base, cell, prefix)
	}
	b.WriteString("}\n")
}

func writeSubmittedFormRows(b *strings.Builder, n formNames, a routeAction, f formField, prefix string) {
	rows, row := prefix+f.name, n.row(f)
	fmt.Fprintf(b, `%[1]s: %[2]sState(%[3]sRender.NewFormRows(&%[6]s, len(%[4]s), %[4]sFocus, errs.Field(fields.%[1]s.List)), len(%[4]s), func(i int, row *%[5]s) {
	input, fields := %[4]s[i], fields.%[1]s.Row(i)
	_ = input
`, f.name, row.base, prefix, rows, a.rowType(f), n.spec(f))
	for _, cell := range f.cells {
		fmt.Fprintf(b, "row.%s = %s\n", cell.name, submittedFormField(row, cell, prefix))
	}
	if f.hasRowValues() {
		fmt.Fprintf(b, "row.Values = values.%s[i]\n", f.name)
	}
	b.WriteString("}),\n")
}

func writeRedactedForm(b *strings.Builder, a routeAction, target, prefix string) {
	declared := false
	for _, f := range a.fields {
		if slices.ContainsFunc(f.cells, func(c formField) bool { return c.secret }) {
			// The app still has the rows that it passed.
			fmt.Fprintf(b, "%[1]s.%[2]s = %[3]sSlices.Clone(%[1]s.%[2]s)\nfor i := range %[1]s.%[2]s {\nvar redacted %[4]s\n", target, f.name, prefix, f.row)
			for _, c := range f.cells {
				if c.secret {
					fmt.Fprintf(b, "%s.%s[i].%s = redacted.%[3]s\n", target, f.name, c.name)
				}
			}
			b.WriteString("}\n")
		}
		if f.secret || f.isFile() {
			if !declared {
				fmt.Fprintf(b, "var redacted %s\n", a.form)
				declared = true
			}
			fmt.Fprintf(b, "%s.%s = redacted.%s\n", target, f.name, f.name)
		}
	}
}

func writeFormFieldSpec(b *strings.Builder, n formNames, id string, f formField, prefix string) {
	fmt.Fprintf(b, "var %s = ", n.spec(f))
	writeFormSpec(b, strconv.Quote(id+"-"+f.name), f, prefix)
	b.WriteString("\n")
	writeFormFieldRules(b, n, f, prefix)
}

// control returns the type and step of the input for a field.
func (f formField) control() (inputType, step string) {
	inputType, step = f.inputType, f.step
	switch {
	case f.number():
		inputType = "number"
		if step == "" && f.kind == "float64" {
			step = "any"
		}
	case f.kind == "bool":
		inputType = "checkbox"
	case f.isFile():
		inputType = "file"
	case f.text():
		if f.secret && inputType == "" {
			inputType = "password"
		}
	}
	return inputType, step
}

// writeFormSpec writes the literal of a field's spec. id is a Go expression.
func writeFormSpec(b *strings.Builder, id string, f formField, prefix string) {
	fmt.Fprintf(b, "%sRender.FormFieldSpec{Name:%q, ID:%s,\n", prefix, f.key, id)
	inputType, step := f.control()
	for _, attr := range []struct{ field, value string }{
		{"Type", inputType}, {"Min", f.min}, {"Max", f.max}, {"Step", step}, {"Pattern", f.htmlPattern},
		{"Accept", strings.Join(f.accept, ",")},
		{"MinLength", formLength(f.minLength)}, {"MaxLength", formLength(f.maxLength)},
	} {
		if attr.value != "" {
			fmt.Fprintf(b, "%s:%q,\n", attr.field, attr.value)
		}
	}
	if f.required {
		b.WriteString("Required:true,\n")
	}
	if f.secret {
		b.WriteString("Secret:true,\n")
	}
	if f.kind == "list" || f.kind == "files" {
		b.WriteString("Multiple:true,\n")
	}
	b.WriteString("}")
}

// writeFormFieldRules writes the variables that check a field.
func writeFormFieldRules(b *strings.Builder, n formNames, f formField, prefix string) {
	base := n.base + "_" + f.name
	inputType, step := f.control()
	if len(f.accept) != 0 {
		fmt.Fprintf(b, "var %sAccept = []string{", base)
		for i, pattern := range f.accept {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(b, "%q", pattern)
		}
		b.WriteString("}\n")
	}
	if f.pattern != "" {
		fmt.Fprintf(b, "var %sPattern = %sRegexp.MustCompile(%q)\n", base, prefix, f.pattern)
	}
	if f.temporal() {
		fmt.Fprintf(b, "var %sTime = %sRoute.NewFormTimeRule(%q, %q, %q, %q)\n", base, prefix, inputType, f.min, f.max, step)
	} else if f.hasNumberRule() {
		if step == "" {
			step = "1"
		}
		fmt.Fprintf(b, "var %sNumber = %sRoute.NewFormNumberRule(%q, %q, %q)\n", base, prefix, f.min, f.max, step)
	}
}

func formLength(n int) string {
	if n < 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func (f formField) hasNumberRule() bool {
	return f.min != "" || f.max != "" || (f.step != "" && f.step != "any")
}

func writeInitialFormField(b *strings.Builder, n formNames, target string, f formField, prefix string) {
	spec := "&" + n.spec(f)
	dst, value := target+"."+f.name, "values."+f.name
	if f.secret || f.isFile() {
		fmt.Fprintf(b, "%s = %sRender.NewFormField(%s, nil, \"\")\n", dst, prefix, spec)
		return
	}
	if f.kind == "list" {
		fmt.Fprintf(b, "%s = %sRender.NewFormField(%s, %s, \"\")\n", dst, prefix, spec, value)
		return
	}
	if f.optional || f.kind == "bool" {
		fmt.Fprintf(b, "%s = %sRender.NewFormField(%s, nil, \"\")\n", dst, prefix, spec)
		if f.optional {
			fmt.Fprintf(b, "if %s != nil {\n", value)
		} else {
			fmt.Fprintf(b, "if %s {\n", value)
		}
	}
	expr := value
	if f.optional {
		expr = "*" + value
	}
	switch f.kind {
	case "int", "int64":
		expr = fmt.Sprintf("%sStrconv.FormatInt(int64(%s), 10)", prefix, expr)
	case "uint":
		expr = fmt.Sprintf("%sStrconv.FormatUint(uint64(%s), 10)", prefix, expr)
	case "float64":
		expr = fmt.Sprintf("%sStrconv.FormatFloat(%s, 'g', -1, 64)", prefix, expr)
	case "text":
		if !f.optional {
			value = "&" + value
		}
		expr = fmt.Sprintf("%sRoute.InitialFormText(%s)", prefix, value)
	case "time":
		expr = fmt.Sprintf("%sRoute.InitialFormTime(%q, %s)", prefix, f.inputType, expr)
	case "bool":
		expr = `"on"`
	}
	fmt.Fprintf(b, "%s = %sRender.InitialFormField(%s, %s)\n", dst, prefix, spec, expr)
	if f.optional || f.kind == "bool" {
		b.WriteString("}\n")
	}
}

func writeFormFieldParser(b *strings.Builder, base string, f formField, prefix string) {
	dst := "values." + f.name
	if f.isFile() {
		accept := "nil"
		if len(f.accept) != 0 {
			accept = base + "_" + f.name + "Accept"
		}
		if f.kind == "files" {
			fmt.Fprintf(b, "%s = %sRoute.MultiFormFiles(files[%q], %t, %d, %s, &errs, fields.%s)\n",
				dst, prefix, f.key, f.required, f.maxSize, accept, f.name)
		} else {
			fmt.Fprintf(b, "if parsed, ok := %sRoute.SingleFormFile(files[%q], %t, %d, %s, &errs, fields.%s); ok {\n%s = parsed\n}\n",
				prefix, f.key, f.required, f.maxSize, accept, f.name, dst)
		}
		return
	}
	if f.kind == "list" {
		fmt.Fprintf(b, "%s = %sSlices.Clone(input[%q])\n%sRoute.CheckFormList(%s, %t, &errs, fields.%s)\n", dst, prefix, f.key, prefix, dst, f.required, f.name)
		if f.maxItems > 0 {
			fmt.Fprintf(b, "%sRoute.CheckFormItems(%s, %d, &errs, fields.%s)\n", prefix, dst, f.maxItems, f.name)
		}
		return
	}
	raw := "raw"
	if f.kind == "bool" {
		raw = "_"
	}
	fmt.Fprintf(b, "if %s, ok := %sRoute.ScalarFormValue(input[%q], %t, %t, &errs, fields.%s); ok {\n",
		raw, prefix, f.key, f.required, f.kind == "bool", f.name)
	checkText := func() {
		if f.temporal() {
			fmt.Fprintf(b, "_, problem := %s_%sTime.Parse(raw)\nerrs.Report(fields.%s, problem)\n", base, f.name, f.name)
		} else if f.minLength >= 0 || f.maxLength >= 0 || f.pattern != "" || f.inputType == "email" || f.inputType == "url" || f.inputType == "color" {
			pattern := "nil"
			if f.pattern != "" {
				pattern = base + "_" + f.name + "Pattern"
			}
			fmt.Fprintf(b, "errs.Report(fields.%s, %sRoute.CheckFormText(raw, %d, %d, %s, %q))\n",
				f.name, prefix, f.minLength, f.maxLength, pattern, f.inputType)
		}
	}
	switch {
	case f.kind == "bool":
		fmt.Fprintf(b, "%s = true\n", dst)
	case f.kind == "string":
		fmt.Fprintf(b, "%s = raw\n", dst)
		checkText()
	case f.kind == "text":
		fn := "ParseOptionalFormText"
		if !f.optional {
			fn = "ParseFormText"
			fmt.Fprintf(b, "parsed := %s\n", dst)
		}
		target := dst
		if !f.optional {
			target = "parsed"
		}
		fmt.Fprintf(b, "if !%sRoute.%s(&%s, raw) {\nerrs.InvalidFormValue(fields.%s, %q)\n} else {\n", prefix, fn, target, f.name, f.inputType)
		if !f.optional {
			fmt.Fprintf(b, "%s = parsed\n", dst)
		}
		checkText()
		b.WriteString("}\n")
	case f.kind == "time":
		value := "parsed"
		if f.optional {
			value = "&parsed"
		}
		fmt.Fprintf(b, "parsed, problem := %s_%sTime.Parse(raw)\nif errs.Report(fields.%s, problem) {\n%s = %s\n}\n",
			base, f.name, f.name, dst, value)
	case f.number():
		writeFormNumberParser(b, base, dst, f, prefix)
	}
	b.WriteString("}\n")
}

func writeFormNumberParser(b *strings.Builder, base, dst string, f formField, prefix string) {
	if f.kind == "float64" {
		fmt.Fprintf(b, "parsed, valid := %sRoute.ParseFormFloat(raw)\n", prefix)
	} else {
		fmt.Fprintf(b, "integer, valid := %sRoute.ParseFormInteger(raw)\n", prefix)
		switch f.kind {
		case "int":
			fmt.Fprintf(b, "parsed, err := %sStrconv.Atoi(integer)\n", prefix)
		case "int64":
			fmt.Fprintf(b, "parsed, err := %sStrconv.ParseInt(integer, 10, 64)\n", prefix)
		case "uint":
			fmt.Fprintf(b, "number, err := %sStrconv.ParseUint(integer, 10, %sStrconv.IntSize)\nparsed := uint(number)\n", prefix, prefix)
		}
		b.WriteString("valid = valid && err == nil\n")
	}
	fmt.Fprintf(b, "if !valid {\nerrs.InvalidFormValue(fields.%s, \"number\")\n} else {\n", f.name)
	value := "parsed"
	if f.optional {
		value = "&parsed"
	}
	fmt.Fprintf(b, "%s = %s\n", dst, value)
	if f.hasNumberRule() {
		var canonical string
		switch f.kind {
		case "int", "int64":
			canonical = fmt.Sprintf("%sStrconv.FormatInt(int64(parsed), 10)", prefix)
		case "uint":
			canonical = fmt.Sprintf("%sStrconv.FormatUint(uint64(parsed), 10)", prefix)
		case "float64":
			canonical = fmt.Sprintf("%sStrconv.FormatFloat(parsed, 'g', -1, 64)", prefix)
		}
		fmt.Fprintf(b, "errs.Report(fields.%s, %s_%sNumber.Check(%s))\n", f.name, base, f.name, canonical)
	}
	b.WriteString("}\n")
}
