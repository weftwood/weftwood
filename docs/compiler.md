# The .weft compiler (v0)

A `.weft` file is a Go package file with additional `component` declarations. Each
component renders server HTML into an `io.Writer`.

```go
package views

import "strconv"

type Item struct {
    ID   int
    Name string
}

component Card(Title string, Items []Item) {
    <section class="card">
        <h2>{Title}</h2>
        if len(Items) == 0 {
            <p>No items yet</p>
        } else {
            <ul>
                for _, item := range Items {
                    <li data-id={strconv.Itoa(item.ID)}>{item.Name}</li>
                }
            </ul>
        }
        <Button Kind="primary">Save</Button>
        {children}
    </section>
}

component Button(Kind string) {
    <button type="button" class={Kind}>{children}</button>
}
```

## Generate and build

Run `go run ./cmd/weft gen` from this repository, or use an installed binary.

```sh
weft gen [dirs...]
weft gen -check [dirs...]
weft gen -json [dirs...]
```

Generation walks the specified directories recursively and defaults to the
working directory. It skips hidden entries and nested `vendor` and
`node_modules` directories. It leaves existing identical files untouched and
replaces changed files atomically. `-check` performs no writes and fails for
missing, changed, or orphaned generated files. Remove a generated file when
deleting or renaming its source. Compilation errors fail generation for the
affected source while other files are still processed.

Commit each generated `X_weft.go` beside its `X.weft`. Use `go build`,
`go test`, and `go vet` normally. The source package must be able to import
`github.com/weftwood/weftwood/render`. The compiler uses the Go standard library
for parsing and formatting, and the repository renderer for escaping.

From the repository root, `go run ./examples/hello-weft` serves the example at
`http://localhost:8080`.

## Go and markup

- Start with a Go package clause. Go imports follow the package clause, and
  ordinary Go declarations can appear before, between, or after components.
  Within Go regions, the standard Go grammar applies.
- Write `component Name(Props ...) { ... }` using an ASCII uppercase component
  name and typed, named Go parameters. Go's grouped parameters are supported.
  Use of variadic or unnamed parameters, `_`, or a prop named `children` is an
  error. Prop names used in markup are ASCII Go identifiers.
- Write HTML tags with a lowercase initial letter. HTML tag and attribute names
  are canonicalized to lowercase. Non-void elements require explicit closing
  tags. Void elements such as `<img>` and `<br>` allow a trailing slash and
  have no closing tag. `<!doctype html>` is supported with this spelling.
- Write a literal attribute value in single or double quotes, or a dynamic
  value as `name={expr}`. Go braces, strings, and comments inside an expression
  follow Go syntax. Attribute names are static. Recognized HTML boolean
  attributes support a bare name or a Go boolean expression. A false expression
  omits the attribute. Quoted values on HTML boolean attributes still express
  presence, so `disabled="false"` disables the control.
- An uppercase tag calls a component in the same Go package, including one from
  another `.weft` file. Props are case-sensitive. A quoted prop is a Go string
  literal and a bare prop supplies `true`. Dynamic props are typed Go values.
  Omitted props take their Go zero values. The generated Go build checks unknown
  components, unknown fields, and wrong prop types.
- A paired component call supplies its body as a child callback. A
  self-closing call or a paired call with an empty body supplies no callback.
  `{children}` renders the supplied callback at that spot. It emits nothing
  when the caller omitted children. Children capture the caller's Go variables
  and use the writer passed by the callee.
- Write `{expr}` to interpolate a string or integer, including named types
  with those underlying types. Signed and unsigned integers, including
  `uintptr`, use decimal notation. Use an explicit Go conversion for other
  types, such as `strconv.FormatBool(active)` or `value.String()`.
  Numeric values are accepted in ordinary quoted attributes and text. Dynamic
  URL attributes require strings. The generated Go code rejects unsupported
  types, including `any`, floating-point and boolean text values, and
  `fmt.Stringer` without an explicit method call.
- Start `if` or `for` at the beginning of a markup line after optional spaces
  or tabs. An `if` may have a Go initializer and ordinary `else if` and `else`
  clauses. `else` can follow its closing brace on the same or a later line.
  A loop uses Go's `for ... range` syntax. Parenthesize a composite literal or
  function literal when its opening brace would otherwise be at the top level
  of a control header. A header's opening markup brace follows Go's
  semicolon-insertion rules. Put general-purpose Go statements and computations
  in ordinary functions.
- Use `<!-- HTML comments -->` to emit a comment and `{/* template comments */}`
  to omit it from output. The latter form starts with the exact characters
  `{/*`. HTML comments contain literal text. Go comments work in Go regions and
  inside expressions and control headers.

### Whitespace and entities

Each run of text between markup nodes is normalized independently. A
single-line run is preserved, including spaces. For a run containing a newline,
the compiler trims indentation and trailing horizontal whitespace from each
line, discards empty lines, and joins the remaining lines with one space. Hence
newline-only indentation around tags and Go blocks disappears. Add an explicit
`&#32;` when a significant space would otherwise be trimmed at a node boundary.
`title` and `textarea` preserve their literal whitespace and allow text and
interpolation only. Raw-text elements retain literal whitespace.

Literal text and quoted attributes decode HTML entities with Go's
`html.UnescapeString` before HTML escaping. Write `&lt;`, `&#123;`, or
`&#125;` for literal markup delimiters. A line of text beginning with a
reserved control keyword can use a character reference for its first letter,
as in `&#105;f`. Dynamic strings are escaped as supplied, so their entity-like
text does not become markup.

## Generated code

The generated API for the example has the following shape.

```go
type CardProps struct {
    Title string
    Items []Item
}

func Card(w io.Writer, props CardProps, children render.Children) error
```

A props struct preserves both Go types and named JSX-style attributes across
files. Normal Go export rules apply to each field. Use `nil` when calling from
Go without children. Generated names reserve the corresponding `NameProps`
types in the source package.

The compiler groups adjacent static markup into a single `io.WriteString`
call and streams the result. Go control flow has the same scope and evaluation
rules as ordinary Go. Writer and child errors stop rendering and are returned
to the caller. A response may already have started when a writer returns an
error. An HTTP handler can render to a buffer when it needs to choose its
status before committing the response.

The generated file starts with `// Code generated by weft. DO NOT EDIT.`
Output is gofmt-formatted and deterministic for a given toolchain, source, and
basename. Go line directives use the source basename relative to the generated
file. They map declarations and embedded Go entry positions to `.weft` for
build and vet errors and panic stacks. These directives are fragment-level
mappings. Gofmt changes within a multiline Go fragment, or between tokens on a
line, can shift later diagnostic columns or lines. Compiler diagnostics use
original byte offsets and have no such formatting dependency.

## Escaping

Text and quoted attributes use the same escaping as `render.Text`. There is
no unescaped HTML interpolation. Literal markup and Go code are authored
source. Treat them with the same trust as handwritten Go and HTML.

Single URL attributes `action`, `background`, `cite`, `classid`, `codebase`,
`data`, `dynsrc`, `formaction`, `href`, `icon`, `itemid`, `longdesc`,
`lowsrc`, `manifest`, `poster`, `profile`, `src`, and `usemap` go through
`render.SafeURL` before HTML escaping. This applies to literals and dynamic
values. The helper rejects ASCII controls, trims leading and trailing ASCII
spaces, and accepts relative references, protocol-relative references, and
the case-insensitive schemes `http`, `https`, `mailto`, and `tel`. It
substitutes `#ZgotmplZ` for any other scheme, including `javascript:`,
`vbscript:`, and all `data:` URLs. Blocking all data URLs keeps the policy
uniform across attributes and avoids content-type and decoding exceptions.
The helper implements a scheme policy. Applications can impose their own host
or origin restrictions where needed.

Dynamic values are prohibited for the following contexts.

- `style`, names starting with `on`, and `srcdoc`
- URL lists and specialized URL syntaxes in `archive`, `attributionsrc`,
  `imagesrcset`, `itemtype`, `ping`, and `srcset`
- `script src`, `meta content`, `meta http-equiv`, and `param value`

`script`, `style`, `iframe`, `xmp`, `noembed`, `noframes`, and `noscript`
bodies accept static raw text. Use `{{` for a literal opening brace in raw
text. An unpaired opening brace is a compile error. For example,
`<style>p {{ color: red; }</style>` writes a literal CSS rule. Raw text keeps
its entities verbatim. Use a lowercase closing tag for raw-text elements.
Legacy `<!--` script escapes are unsupported.

## HTML structure

The compiler checks explicit opening and closing tags and rejects void closing
tags, content assigned to void elements, and repeated attribute names
(case-insensitive for HTML). Text following a void element is a sibling.
The compiler warns when an `img` lacks an `alt` attribute. Decorative images
can use `alt=""`.

The structural checks cover common browser repairs and accessibility issues.

- Paragraph-closing block tags such as `div`, `section`, lists, headings, and
  tables cannot occur under a `p`.
- Links cannot nest inside links and forms cannot nest inside forms.
- Buttons reject interactive descendants including links, buttons, inputs,
  labels, selects, textareas, embedded content, media, and elements with
  `tabindex`. Some of these checks are deliberately conservative.
- `li` must be a direct child of `ul`, `ol`, or `menu`. `tr` needs an
  explicit `thead`, `tbody`, or `tfoot` parent, and `td` and `th` need a
  direct `tr` parent.
- SVG, MathML, and `plaintext` are unsupported.

The checks follow markup in conditional branches, loops, and supplied callback
bodies. The compiler sees each component definition in isolation. It cannot
validate the HTML a callee or a child callback ultimately emits in a different
context. For example, declare a list's `li` elements within the list and use
components for their contents. This is a subset of the HTML content model.

## Diagnostics

Text diagnostics use `file:line:col: WEFTnnnn: message`, with one-based lines
and UTF-8 byte columns. Warnings append ` (warning)`. The compiler recovers
at delimiters and reports multiple errors when possible, with up to 50
diagnostics per file. `weft gen -json` prints one JSON object per compiler
diagnostic on stderr. Filesystem and staleness messages still use plain text.
`compiler.Compile` returns these same structured diagnostics as Go values.

```json
{"file":"page.weft","line":3,"column":1,"code":"WEFT0007","severity":"warning","message":"<img> is missing an alt attribute"}
```

| Code | Severity | Meaning |
| --- | --- | --- |
| WEFT0001 | Error | Invalid outer syntax, attribute, or comment |
| WEFT0002 | Error | Invalid embedded Go syntax or unsupported control header |
| WEFT0003 | Error | Unclosed, malformed, unexpected, or mismatched tag |
| WEFT0004 | Error | Closing tag for a void element |
| WEFT0005 | Error | Invalid HTML nesting |
| WEFT0006 | Error | Repeated HTML attribute or component prop |
| WEFT0007 | Warning | Missing `alt` on an image |
| WEFT0008 | Error | Unsupported HTML context or a dynamic value in a specialized context |
| WEFT0009 | Error | Client interactivity is not supported in compiler v0 |
| WEFT0010 | Error | Invalid or duplicate component name or prop declaration |
| WEFT0011 | Error | Markup nesting exceeded the 256-level parser limit |

## v0 limits and v1 decisions

v0 generates Go only. It reserves `on:*` attributes, template `island` syntax,
and unqualified `signal(...)` in embedded expressions or template statements.
Components are same-package calls with one default child slot. Generic component
declarations, raw HTML values, and Go statement blocks in markup are outside
the grammar.

Before adding islands and signals, the spec needs to settle the shared
contracts that Go and JavaScript code generation will depend on.

- How authors declare an island and its Go/TypeScript boundary, and which
  expressions can be lowered to both renderers.
- Which explicit public wire types cross the boundary, including integer
  precision, missing values, runtime validation, and schema versioning.
- How SSR emits stable marker and binding IDs on real elements or ranges,
  how the client adopts and disposes those ranges, and how the runtime handles
  nested owners, mismatches, and versions.
- Which branches and lists can be recreated in the browser, how keys and
  duplicates work, and what happens to opaque server-rendered children.
- How signals schedule, batch, compare, and clean up, and which layer owns a DOM
  attribute, property, event, or widget subtree. This includes activation and
  event replay policy.
- How server and browser escaping stay equivalent across the supported sinks,
  and how parity tests compare SSR DOM with client-created DOM.
