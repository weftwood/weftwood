package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

func writeRouteActions(b *strings.Builder, src *routeSource, prefix string) string {
	fmt.Fprintf(b, "func %sParamsFor(r *%sHTTP.Request) Params { return ", src.prefix(), prefix)
	writeRouteParams(b, src, prefix)
	b.WriteString("}\n")

	number, pattern, repeated := false, false, false
	for _, action := range src.actions {
		for _, field := range action.fields {
			number = number || field.number()
			pattern = pattern || field.pattern != ""
			repeated = repeated || field.kind == "list"
		}
		writeRouteForm(b, src, action, prefix)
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
	writeFormFieldHandles(b, a, base, prefix)
	fmt.Fprintf(b, "type %s struct {\n", a.fieldsType)
	for _, f := range a.fields {
		fmt.Fprintf(b, "%s %sRender.FormField\n", f.name, prefix)
	}
	fmt.Fprintf(b, "}\ntype %s struct {\nFields %s\nValues %s\nURL string\nEnctype string\nError string\nSubmitted bool\n}\n",
		a.state, a.fieldsType, a.form)
	for _, field := range a.fields {
		writeFormFieldSpec(b, src, a, field, prefix)
	}
	fmt.Fprintf(b, "func (s %s) WithInitial(values %s) %s {\nif s.Submitted { return s }\ns.Values = values\n", a.state, a.form, a.state)
	for _, field := range a.fields {
		writeInitialFormField(b, base, field, prefix)
	}
	writeRedactedForm(b, a, "s.Values")
	b.WriteString("return s\n}\n")

	fmt.Fprintf(b, "func %sForPage(r *%sHTTP.Request) %s {\n", base, prefix, a.state)
	fmt.Fprintf(b, "s, submitted := %sRoute.SubmittedForm[%s](r)\nif !submitted {\ns.Fields = %s{\n", prefix, a.state, a.fieldsType)
	for _, field := range a.fields {
		fmt.Fprintf(b, "%s: %sRender.NewFormField(&%s_%sSpec, nil, \"\"),\n", field.name, prefix, base, field.name)
	}
	b.WriteString("}\n}\n")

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
	enctype := "application/x-www-form-urlencoded"
	if a.hasFiles() {
		enctype = "multipart/form-data"
	}
	fmt.Fprintf(b, "s.URL = Action.%s(%s).%s()\ns.Enctype = %q\nreturn s\n}\n",
		pathMethod(src.node.segments), strings.Join(args, ", "), a.method, enctype)

	fmt.Fprintf(b, "func %sSubmit(r *%sHTTP.Request, input %sURL.Values) (any, error) {\nvar values %s\nerrs := %sRoute.NewFormErrors(r, %sFieldHandles[:])\n",
		base, prefix, prefix, a.form, prefix, base)
	if len(a.fields) != 0 {
		fmt.Fprintf(b, "fields := %s()\n", a.fieldNames)
	}
	if a.hasFiles() {
		fmt.Fprintf(b, "files := %sRoute.SubmittedFiles(r)\n", prefix)
	}
	for _, field := range a.fields {
		writeFormFieldParser(b, base, field, prefix)
	}
	if a.validate {
		b.WriteString("if !errs.Any() { values.Validate(&errs) }\n")
	}
	fmt.Fprintf(b, "if !errs.Any() {\nif err := %s(r, %sParamsFor(r), values, &errs); err != nil { return nil, err }\n}\n",
		a.function, src.prefix())
	b.WriteString("if !errs.Any() { return nil, nil }\n")
	writeRedactedForm(b, a, "values")
	fmt.Fprintf(b, "return %s{Values: values, Submitted: true, Error: errs.Form(), Fields: %s{\n", a.state, a.fieldsType)
	for _, field := range a.fields {
		raw := fmt.Sprintf("input[%q]", field.key)
		if field.secret || field.isFile() {
			raw = "nil"
		}
		fmt.Fprintf(b, "%s: %sRender.NewFormField(&%s_%sSpec, %s, errs.Field(fields.%s)),\n",
			field.name, prefix, base, field.name, raw, field.name)
	}
	b.WriteString("}}, nil\n}\n")
	if a.hasFiles() {
		// The route table passes this list to the router as Endpoint.Uploads.
		fmt.Fprintf(b, "var %sUploads = []%sRoute.UploadField{\n", base, prefix)
		for _, field := range a.fields {
			if field.isFile() {
				fmt.Fprintf(b, "{Name: %q, MaxSize: %d},\n", field.key, field.maxSize)
			}
		}
		b.WriteString("}\n")
	}
}

func writeFormFieldHandles(b *strings.Builder, a routeAction, base, prefix string) {
	fmt.Fprintf(b, "var %sFieldHandles = [...]%sRoute.Field{\n", base, prefix)
	for _, field := range a.fields {
		fmt.Fprintf(b, "%sRoute.GeneratedFormField(%q),\n", prefix, field.key)
	}
	fmt.Fprintf(b, "}\ntype %sFieldSet struct {\n", base)
	for _, field := range a.fields {
		fmt.Fprintf(b, "%s %sRoute.Field\n", field.name, prefix)
	}
	fmt.Fprintf(b, "}\nfunc %s() %sFieldSet {\nreturn %sFieldSet{\n", a.fieldNames, base, base)
	for i, field := range a.fields {
		fmt.Fprintf(b, "%s: %sFieldHandles[%d],\n", field.name, base, i)
	}
	b.WriteString("}\n}\n")
}

func writeRedactedForm(b *strings.Builder, a routeAction, target string) {
	declared := false
	for _, f := range a.fields {
		if f.secret || f.isFile() {
			if !declared {
				fmt.Fprintf(b, "var redacted %s\n", a.form)
				declared = true
			}
			fmt.Fprintf(b, "%s.%s = redacted.%s\n", target, f.name, f.name)
		}
	}
}

func writeFormFieldSpec(b *strings.Builder, src *routeSource, a routeAction, f formField, prefix string) {
	base := src.prefix() + a.form + "_" + f.name
	id := "weft-" + src.id + "-" + a.method + "-" + f.name
	fmt.Fprintf(b, "var %sSpec = %sRender.FormFieldSpec{Name:%q, ID:%q,\n", base, prefix, f.key, id)
	inputType, step := f.inputType, f.step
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
	b.WriteString("}\n")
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

func writeInitialFormField(b *strings.Builder, base string, f formField, prefix string) {
	spec := "&" + base + "_" + f.name + "Spec"
	dst, value := "s.Fields."+f.name, "values."+f.name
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
