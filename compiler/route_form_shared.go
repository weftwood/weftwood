package compiler

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// formDirective marks a struct as a form that several pages can use.
const formDirective = "//weft:form"

func isFormDirective(c *ast.Comment) bool { return strings.TrimSpace(c.Text) == formDirective }

// markedTypes returns the types with the directive, and the directives that are
// not above a type.
func markedTypes(file *ast.File) (marked []*ast.TypeSpec, misplaced []*ast.Comment) {
	used := make(map[*ast.CommentGroup]bool)
	mark := func(spec *ast.TypeSpec, doc *ast.CommentGroup) {
		if doc != nil && slices.ContainsFunc(doc.List, isFormDirective) {
			used[doc] = true
			marked = append(marked, spec)
		}
	}
	for _, d := range file.Decls {
		gen, ok := d.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			spec := spec.(*ast.TypeSpec)
			if gen.Lparen.IsValid() {
				mark(spec, spec.Doc)
			} else {
				mark(spec, gen.Doc)
			}
		}
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			if !used[group] && isFormDirective(c) {
				misplaced = append(misplaced, c)
			}
		}
	}
	return marked, misplaced
}

// packageType returns a type such as ui.InvoiceForm as it is written, or "".
func packageType(expr ast.Expr) string {
	if sel, ok := ast.Unparen(expr).(*ast.SelectorExpr); ok {
		if pkg, ok := sel.X.(*ast.Ident); ok {
			return pkg.Name + "." + sel.Sel.Name
		}
	}
	return ""
}

// bindName and bindingName are what the pages with a shared form use.
func (a routeAction) bindName() string    { return "Bind" + a.form }
func (a routeAction) bindingName() string { return a.form + "Binding" }

// planSharedForms reads the forms with the directive in a file that is not a route.
// After an error, the parser has the diagnostics.
func (p *parser) planSharedForms(program program) []routeAction {
	if !bytes.Contains(p.masked, []byte(formDirective)) {
		return nil
	}
	fs := token.NewFileSet()
	file, err := goparser.ParseFile(fs, "", p.masked, goparser.ParseComments)
	if err != nil {
		p.goErrors(0, err)
		return nil
	}
	pos := func(n ast.Node) int { return fs.PositionFor(n.Pos(), false).Offset }
	marked, misplaced := markedTypes(file)
	for _, c := range misplaced {
		p.error(pos(c), formSchemaError, "put %s directly above a struct type, such as type InvoiceForm struct", formDirective)
	}
	imports := routeImports(file)
	owners := make(map[string]string) // of the generated names
	var forms []routeAction
	for _, spec := range marked {
		name := spec.Name.Name
		structure, ok := spec.Type.(*ast.StructType)
		if !ok || spec.Assign.IsValid() || spec.TypeParams != nil || !spec.Name.IsExported() {
			p.error(pos(spec), formSchemaError, "%s needs an exported, non-generic struct type, and %s is not one", formDirective, name)
			continue
		}
		if !strings.HasSuffix(name, "Form") {
			// The parser knows the state of a form by the end of its type.
			p.error(pos(spec), formSchemaError, "the name of a shared form must end in Form, such as %sForm", name)
			continue
		}
		var a routeAction
		a.setForm(name)
		a.fields = planFormFields(p, file, pos, structure, imports, false)
		a.validate = findFormValidator(p, file, pos, imports, name)
		names := append(a.generated(), a.bindName(), a.bindingName())
		for _, f := range a.fields {
			if f.kind == "rows" {
				names = append(names, a.rowsType(f), a.rowType(f))
			}
		}
		rejectDeclared(p, file, pos, name, names)
		for _, c := range program.components {
			if slices.Contains(names, c.name.text) {
				p.span(c.name, routeActionError, "%s is generated for %s; give this component another name", c.name.text, name)
			}
		}
		for _, generated := range names {
			if other := owners[generated]; other != "" {
				p.error(pos(spec), routeActionError, "%s is generated for %s and for %s; rename one of them", generated, other, name)
			}
			owners[generated] = name
		}
		forms = append(forms, a)
	}
	return forms
}

// writeSharedForms returns the code of the marked forms in a file. It needs the
// render package too, unless no form has a field.
func (p *parser) writeSharedForms(forms []routeAction) (imports, body string) {
	if len(forms) == 0 {
		return "", ""
	}
	var b strings.Builder
	prefix := compilerPrefix(p.src)
	fmt.Fprintf(&b, "\n//line %s_weft.go:1\n", strings.TrimSuffix(filepath.Base(p.file.Name()), ".weft"))
	for _, a := range forms {
		writeSharedForm(&b, a, prefix)
	}
	return fmt.Sprintf("import (\n%[1]sHTTP %[2]q\n%[1]sRoute %[3]q\n)\n", prefix, "net/http", routeImport) + formImports(forms, prefix), b.String()
}

func sharedFormNames(a routeAction, prefix string) formNames {
	base := prefix + a.form
	return formNames{
		base:  base,
		specs: prefix + "Specs.",
		param: prefix + "Specs *" + base + "Specs, ",
		arg:   prefix + "Specs, ",
		blank: true, // the pages that need it are not known here
	}
}

func writeSharedForm(b *strings.Builder, a routeAction, prefix string) {
	n := sharedFormNames(a, prefix)
	writeFormTypes(b, n, a, prefix)

	// The HTML ids differ from page to page, so each one makes its own specs.
	fmt.Fprintf(b, "type %sSpecs struct {\n", n.base)
	eachSpec := func(field func(n formNames, id string, f formField), rows func(f formField)) {
		for _, f := range a.fields {
			if f.kind != "rows" {
				field(n, "-"+f.name, f)
				continue
			}
			rows(f)
			for _, cell := range f.cells {
				field(n.row(f), "-"+f.name+"-"+cell.name, cell)
			}
		}
	}
	key := func(n formNames, f formField) string { return strings.TrimPrefix(n.spec(f), prefix+"Specs.") }
	eachSpec(func(n formNames, _ string, f formField) {
		fmt.Fprintf(b, "%s %sRender.FormFieldSpec\n", key(n, f), prefix)
	}, func(f formField) {
		fmt.Fprintf(b, "%s %sRender.FormRowsSpec\n", key(n, f), prefix)
	})
	fmt.Fprintf(b, "}\nfunc new%[1]sSpecs(id string) *%[1]sSpecs {\ns := &%[1]sSpecs{\n", n.base)
	eachSpec(func(n formNames, id string, f formField) {
		fmt.Fprintf(b, "%s: ", key(n, f))
		writeFormSpec(b, "id+"+strconv.Quote(id), f, prefix)
		b.WriteString(",\n")
	}, func(f formField) {
		fmt.Fprintf(b, "%s: %s,\n", key(n, f), formRowsSpec("id+"+strconv.Quote("-"+f.name), f, "", prefix))
	})
	b.WriteString("}\n")
	for _, f := range a.fields {
		if f.kind == "rows" {
			fmt.Fprintf(b, "s.%s.Blank = func(list %sRender.FormRows) any { return %sBlank(s, list) }\n", key(n, f), prefix, n.row(f).base)
		}
	}
	fmt.Fprintf(b, "return s\n}\nvar %[1]sDefaults = new%[1]sSpecs(%[2]q)\n", n.base, "weft-"+a.form)
	eachSpec(func(n formNames, _ string, f formField) { writeFormFieldRules(b, n, f, prefix) }, func(formField) {})
	for _, f := range a.fields {
		if f.kind == "rows" {
			writeFormRows(b, n, a, f, prefix)
		}
	}
	writeFormInitial(b, n, a, prefix)

	useSpecs := ""
	if len(a.fields) != 0 {
		useSpecs = fmt.Sprintf("%sSpecs := b.specs\n", prefix)
	}
	fmt.Fprintf(b, `
// %[1]s connects %[2]s to one action of a page. It is for generated code only.
type %[1]s struct { specs *%[3]sSpecs }

// %[4]s returns the binding for an action. The id starts the HTML ids of the
// form. It is for generated code only.
func %[4]s(id string) %[1]s { return %[1]s{new%[3]sSpecs(id)} }

// New returns the state of a form that was not submitted. It is for generated
// code only.
func (b %[1]s) New(url string) %[5]s {
%[6]sreturn %[5]s{%[7]sSpecs: b.specs, URL: url, Enctype: %[8]q, Fields: `,
		a.bindingName(), a.form, n.base, a.bindName(), a.state, useSpecs, prefix, a.enctype())
	writeNewFormFields(b, n, a, prefix)
	fmt.Fprintf(b, `}
}

// Submit checks a submitted form and calls act if its fields are fine. The state
// is nil if act accepted the form. It is for generated code only.
func (b %[1]s) Submit(r *%[2]sHTTP.Request, input %[2]sURL.Values, act func(%[3]s, *%[2]sRoute.FormErrors) error) (*%[4]s, error) {
%[5]s`, a.bindingName(), prefix, a.form, a.state, useSpecs)
	writeFormSubmit(b, n, a, prefix, "act(values, &errs)",
		fmt.Sprintf("&%s{%sSpecs: b.specs, Enctype: %q, ", a.state, prefix, a.enctype()))
	fmt.Fprintf(b, "\n// Uploads lists the file fields. It is for generated code only.\nfunc (b %s) Uploads() []%sRoute.UploadField {\nreturn ", a.bindingName(), prefix)
	if a.hasFiles() {
		writeFormUploads(b, a, prefix)
	} else {
		b.WriteString("nil\n")
	}
	about := "a form with rows can have, or 0 without rows. It is\n// for generated code only."
	if a.hasItems() {
		about = "the form can have. It is for generated code only."
	}
	fmt.Fprintf(b, "}\n\n// MaxFields is how many fields %s\nfunc (b %s) MaxFields() int { return %d }\n", about, a.bindingName(), a.maxFields())
}

// writeSharedFormUse writes what a page has for an action with a shared form. The
// compiler does not know its fields here, only the names in its package.
func writeSharedFormUse(b *strings.Builder, src *routeSource, a routeAction, prefix string) {
	base := src.prefix() + a.form
	pkg, name, _ := strings.Cut(a.shared, ".")
	var from routeAction
	from.setForm(name)
	fmt.Fprintf(b, "type %s = %s.%s\ntype %s = %s.%s\nvar %s = %s.%s\n",
		a.state, pkg, from.state, a.fieldsType, pkg, from.fieldsType, a.fieldNames, pkg, from.fieldNames)
	fmt.Fprintf(b, "var %sBinding = %s.%s(%q)\n", base, pkg, from.bindName(), src.formID(a))
	// The router finds a submitted form by its type, and another action of the
	// page can have the same form.
	fmt.Fprintf(b, "type %sSubmitted struct { state %s }\n", base, a.state)
	fmt.Fprintf(b, "func %sForPage(r *%sHTTP.Request) %s {\n", base, prefix, a.state)
	writeFormURL(b, src, a, prefix, "url :=")
	fmt.Fprintf(b, `if submitted, ok := %[1]sRoute.SubmittedForm[%[2]sSubmitted](r); ok {
submitted.state.URL = url
return submitted.state
}
return %[2]sBinding.New(url)
}
func %[2]sSubmit(r *%[1]sHTTP.Request, input %[1]sURL.Values) (any, error) {
state, err := %[2]sBinding.Submit(r, input, func(values %[3]s, errs *%[1]sRoute.FormErrors) error {
return %[4]s(r, %[5]sParamsFor(r), values, errs)
})
if state == nil { return nil, err }
return %[2]sSubmitted{*state}, err
}
`, prefix, base, a.form, a.function, src.prefix())
}

// rejectFormValidator reports a Validate method for a shared form, which only its
// own package can declare.
func rejectFormValidator(p *parser, file *ast.File, pos func(ast.Node) int, imports map[string]string, a routeAction) {
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Recv == nil || f.Name.Name != "Validate" || len(f.Recv.List) != 1 {
			continue
		}
		if strings.TrimSuffix(routeType(f.Recv.List[0].Type, imports), "*") == a.form {
			_, name, _ := strings.Cut(a.shared, ".")
			p.error(pos(f), routeActionError, "%s is a shared form; put its Validate method next to the type %s in its own package", a.form, name)
		}
	}
}

// formPackages finds the shared forms in the packages of the app's Go module.
type formPackages struct {
	moduleDir, module string
	read              func(string) ([]byte, error)
	packages          map[string]*formPackage // by import path; nil if it cannot be resolved
}

type formPackage struct {
	name  string
	forms map[string]bool
}

func newFormPackages(root string, read func(string) ([]byte, error)) *formPackages {
	f := &formPackages{read: read, packages: make(map[string]*formPackage)}
	if dir, err := filepath.Abs(root); err == nil {
		f.moduleDir, f.module = findModule(dir)
	}
	return f
}

// check reports the forms of a page that are not shared in their package. If the
// package is unknown or has errors, Go or the package itself says what is wrong.
func (f *formPackages) check(route *parsedRoute, actions []routeAction) {
	for _, a := range actions {
		if a.shared == "" {
			continue
		}
		name, form, _ := strings.Cut(a.shared, ".")
		if pkg := f.imported(route.file, name); pkg != nil && !pkg.forms[form] {
			route.error(a.at, formSchemaError, "%s is not a shared form; put %s above the struct %s, in a .weft file of that package", a.shared, formDirective, form)
		}
	}
}

// imported returns the package that a file knows by name.
func (f *formPackages) imported(file *ast.File, name string) *formPackage {
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || spec.Name != nil && spec.Name.Name != name {
			continue
		}
		if pkg := f.load(path); pkg != nil && (spec.Name != nil || pkg.name == name) {
			return pkg
		}
	}
	return nil
}

func (f *formPackages) load(path string) *formPackage {
	dir, ok := moduleDir(f.moduleDir, f.module, path)
	if !ok {
		return nil
	}
	pkg, seen := f.packages[path]
	if !seen {
		pkg = f.readForms(dir)
		f.packages[path] = pkg
	}
	return pkg
}

func (f *formPackages) readForms(dir string) *formPackage {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	pkg := &formPackage{forms: make(map[string]bool)}
	for _, entry := range entries {
		name := entry.Name()
		weft := strings.HasSuffix(name, ".weft")
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") || !weft && (strings.HasPrefix(name, "_") ||
			!strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_weft.go")) {
			continue
		}
		path := filepath.Join(dir, name)
		if !weft {
			if pkg.name == "" {
				if file, err := goparser.ParseFile(token.NewFileSet(), path, nil, goparser.PackageClauseOnly); err == nil {
					pkg.name = file.Name.Name
				}
			}
			continue
		}
		src, err := f.read(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil
		}
		p := newParser(path, src)
		p.parse()
		file, err := goparser.ParseFile(token.NewFileSet(), "", p.masked, goparser.ParseComments)
		if p.failed() || err != nil {
			return nil
		}
		pkg.name = file.Name.Name
		marked, _ := markedTypes(file)
		for _, spec := range marked {
			pkg.forms[spec.Name.Name] = true
		}
	}
	if pkg.name == "" {
		return nil
	}
	return pkg
}
