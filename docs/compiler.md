# The .weft compiler

A `.weft` file is a Go package file with additional `component` declarations. Each
component renders server HTML into an `io.Writer`. An island component also generates
a browser module that adopts that HTML.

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

Commit the generated `X_weft.go` and, for sources containing islands,
`X_weft.client.ts` beside `X.weft`. Removing the last island makes its client
output stale. Generation removes that artifact if it has the generated header.
`-check` reports absent, stale, and orphaned artifacts for both targets.
Use `go build`, `go test`, and `go vet` normally. The source package imports
`github.com/weftwood/weftwood/render` from its generated Go. The compiler uses
the Go standard library to parse, check wire types, and format the server target.
The `weft` tool uses esbuild to parse TypeScript and build browser bundles.
Run `weft build` to generate both the component artifacts and embedded app assets.
See the [build guide](build.md).

From the repository root, `go run ./examples/hello-weft` serves the example at
`http://localhost:8080`.

[File-based routing](routing.md) uses the same component compiler. Route Go
outputs are collected in the routes root, with deterministic names based on
source paths. Route TypeScript stays beside its source. Route generation also
writes the route table and typed links and removes orphaned route outputs.

## Format

```sh
weft fmt [-check] [paths...]
```

`weft fmt` formats `.weft` files in one style, without options, as gofmt does for Go.
It formats the given files, and those in the given directories, by default the working
directory. Like `weft gen`, it skips hidden, `vendor` and `node_modules` directories.
It prints the names of the files it changed. `-check` writes nothing, prints the names
and fails if there are any. Use gofmt for `.go` files. [Editors](editor.md) can format
on save.

- Lines are indented with tabs, one more for each line with an open tag or block.
- Your line breaks stay, whatever the length of the lines. Several blank lines become
  one. A `}` and its `else`, `pending` or `failed` go on one line.
- Go code, expressions and headers of `if`, `for`, `await` and `live` look as gofmt writes
  them. Expressions and headers with comments stay as they are.
- Tags have one space between attributes and before `/>`, and none around `=`.
- An island's `<script>` moves as a whole to one tab below its tag. Its own style
  stays. A script does not move if it has a comment on several lines, and neither do
  lines in template literals.

Formatting never changes what a file does. Space that reaches the page stays: between
tags and words on a line, and in attribute values, `<textarea>`, `<title>`, `<style>`,
other `<script>` elements and HTML comments, with their line endings. Lines of text in
`<pre>` stay too, although the compiler [joins them](#whitespace-and-entities). `weft fmt` compiles a
file that it changed before and after, and reports an error instead of writing it if
the results differ. It also leaves files with errors alone.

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
  presence, so `disabled="false"` disables the control. Your own `data-`
  attributes need no value either: `<span data-picked>` is the same as
  `<span data-picked="">`. On a server-rendered
  `<a>` with `href`, `weft:current` or `weft:current="section"` sets
  `aria-current` from the request URL without changing the hash of an enclosing
  layout; see [enhanced navigation](navigation.md#marking-the-current-link).
  On a server-rendered `<output>`, `weft:calc={Total(form.Values.Lines)}` shows the
  result of a shared Go function and updates it while people type. It can also take a
  row, `row.Values`, and values of the page such as `data.TaxPercent`; see
  [totals](routing.md#totals-while-people-type).
- An uppercase tag calls a component in the same Go package, including one from
  another `.weft` file. Props are case-sensitive. A quoted prop is a Go string
  literal and a bare prop supplies `true`. Dynamic props are typed Go values.
  To call a component of another package, import it and add its name, as in
  `<ui.Card>` after `import ui "example.com/shop/components"`.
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

### Styles from data

A `style` attribute cannot have a dynamic value: the Content-Security-Policy of an app blocks
inline styles, so that text from a visitor cannot restyle the page. To give your CSS a
value from Go, set a CSS variable with `style:--name={...}`:

```go
<div class="bar" style:--share={row.Share} style:--color={row.Color}></div>
```

```css
.bar {
  width: calc(var(--share, 0) * 1%);
  background: var(--color, gray);
}
```

The value is a string or a number. The variable also works in the elements inside, in SVG,
and with Tailwind, as in `w-[calc(var(--share)*1%)]`. In an island it follows the state. A
name has lowercase letters, digits, `-` and `_`.

Your CSS decides what a value can change. A value cannot add other declarations or load a
file with `url()`. Check values from visitors all the same: a color can hide a text, and a
size can cover the page.

The page has the value in an attribute, `data-style-share`, which generated CSS reads with
`attr()`. This needs no JavaScript in Chrome 133, Firefox 155 and Safari 27.3 or newer. In
older browsers, a script of 0.4 kB sets the variables, and without JavaScript they get the
second value of `var()`, such as `gray` above. Only pages with `style:` load the CSS and the
script. They need [file routes](routing.md), and do nothing in [emails](mail.md), where you
can write `style` attributes with fixed values.

### Pictures in several sizes

A phone does not need the large file of a photo. Give `srcset` on an `<img>` or a
`<source>` a `[]render.ImageSource`, and the browser chooses the file:

```go
type Photo struct {
    URL, Alt string
    Sources  []render.ImageSource
}

func lake() Photo {
    return Photo{URL: "/photos/lake-1600.jpg", Alt: "A lake", Sources: []render.ImageSource{
        {URL: "/photos/lake-480.jpg", Width: 480},
        {URL: "/photos/lake-1600.jpg", Width: 1600},
    }}
}

component PhotoCard(Photo Photo) {
    <img src={Photo.URL} srcset={Photo.Sources} sizes="(min-width: 60rem) 50vw, 100vw"
        width="1600" height="900" loading="lazy" alt={Photo.Alt}>
}
```

- Your app makes the files, for example when somebody uploads a photo. Weftwood does not
  resize pictures. Photos from phones often lie on their side and carry a note (EXIF) that
  turns them. Browsers follow the note, but Go's `image/jpeg` ignores it and does not keep
  it, so turn the picture when you resize it.
- `Width` is the width of the file in pixels. For a picture that always has the same size
  on the page, such as an avatar, set `Density` instead: 1 for the normal file, 2 for the
  one with twice the pixels. Do not mix the two in one list.
- `sizes` says how wide the picture is on the page. Without it, the browser assumes the
  width of the window. It is for lists with `Width`.
- `width` and `height` give the browser the shape of the picture, so that the page does not
  move when the file arrives. In your CSS, add `height: auto` if you set the width there.
- `loading="lazy"` loads the picture when it comes near the window. Leave it out for
  pictures at the top of the page.

For several formats, put a `<source type="image/avif" srcset={...}>` for each in a
`<picture>`, before the `<img>`.

The addresses follow the [rules for URLs](#escaping). An address that they refuse is left
out with its size, and so is an empty one. If none is left, there is no `srcset`. Spaces
become `%20`, and commas at the start or end become `%2C`, because they separate the
addresses. Commas inside an address stay. A fixed value, as in
`srcset="/a.jpg 480w, /b.jpg 800w"`, is written as it is.

In an island, put the picture in a server component and [call it](#opaque-server-calls)
with `<server:PhotoCard .../>`. Emails cannot have `srcset`.

### Inline SVG

Write a lowercase `<svg>` with case-sensitive SVG element and attribute
names, including `viewBox`, `preserveAspectRatio`, `linearGradient`,
`stroke-width` and `stroke-linecap`. SVG allows self-closing elements.

```go
component Icon(label string, size int) {
    <svg viewBox="0 0 24 24" width={size} height={size} role="img" aria-label={label}>
        <path d="M5 12h14" fill="none" stroke="currentColor" stroke-width="2" />
    </svg>
}
```

An SVG can contain shapes, paths, groups, text, definitions, symbols, local references,
gradients, patterns, masks and markers.

Values from Go can be in these places:

- **Attributes.** `class`, lowercase `aria-*`, CSS variables with `style:--name`, and:
  - position and size: `x`, `x1`, `x2`, `y`, `y1`, `y2`, `cx`, `cy`, `r`, `rx`, `ry`, `width`,
    `height`, `viewBox`, `transform`, `offset`
  - shapes: `d`, `points`, `pathLength`
  - lines and opacity: `stroke-width`, `stroke-dasharray`, `stroke-dashoffset`, `opacity`,
    `fill-opacity`, `stroke-opacity`, `stop-opacity`
  - text: `dx`, `dy`, `rotate`, `textLength`, `startOffset`, `font-size`, `text-anchor`
- **Text**, in server components: `{expression}` in `text`, `tspan`, `textPath`, `title` and
  `desc`. It is escaped as in HTML.
- **`if`, `else` and `for`** between the elements, in server components.

These attributes take strings, integers and floats. Text in a server component takes strings
and integers, as in HTML: format a `float64` in Go, for example with `strconv.FormatFloat`.

All other attributes have a fixed value, such as `id`, `href`, `fill` and `stroke`. For a
color from data, choose between classes, or set a CSS variable with `style:--color={day.Color}`
and read it in your CSS with `fill: var(--color)`.

In an island, put the SVG inside an HTML root. Its attributes can change in the browser, but
its children are fixed: no `{expression}`, `if` or `for`. This is also true for a component
that the island calls. Put values that change in attributes, such as the `points` of a line,
or draw the SVG in a server component and call it with `<server:Name .../>`. A branch or row
of the island can contain a whole SVG.

The compiler rejects everything else with `WEFT0016`, including component calls,
`{children}`, `await` and `live` inside an SVG, `script`, `foreignObject`, `style`, inline
events and `on:event`. `href` and `xlink:href`, including on `use`, accept only literal
same-document references such as `#shape`. Fragment names use ASCII letters, digits, dots,
underscores, colons and hyphens. Paint accepts static color literals and local `url(#id)`
references. Mismatched closing tags use `WEFT0003`. MathML stays unsupported (`WEFT0008`).

### Charts

Draw a chart in a server component. This one is a line with a point for each day, and the
number next to the days with a low stock:

```go
component Stock(chart Chart) {
    <svg viewBox="0 0 400 120" role="img" aria-label={chart.Label}>
        <polyline points={chart.Points} fill="none" stroke="currentColor" stroke-width="2" />
        for _, day := range chart.Days {
            <circle cx={day.X} cy={day.Y} r="3"><title>{day.Name}: {day.Count}</title></circle>
            if day.Low {
                <text x={day.X} y={day.Y} dy="-8" text-anchor="middle">{day.Count}</text>
            }
        }
    </svg>
}
```

Go computes where the points are:

```go
type Chart struct {
    Label, Points string
    Days          []Day
}

type Day struct {
    Name        string
    Count, X, Y int
    Low         bool
}

// newChart places the counts from left to right in a drawing of 400 by 120, with a
// margin of 20. There is a name for each count.
func newChart(label string, names []string, counts []int) Chart {
    chart := Chart{Label: label}
    if len(counts) == 0 {
        return chart
    }
    low, high := slices.Min(counts), slices.Max(counts)
    var points []string
    for i, n := range counts {
        x, y := 200, 60 // the middle, for one value or equal ones
        if len(counts) > 1 {
            x = 20 + i*360/(len(counts)-1)
        }
        if high > low {
            y = 100 - (n-low)*80/(high-low)
        }
        points = append(points, fmt.Sprintf("%d,%d", x, y))
        chart.Days = append(chart.Days, Day{Name: names[i], Count: n, X: x, Y: y, Low: n < 5})
    }
    chart.Points = strings.Join(points, " ")
    return chart
}
```

With `role="img"`, a screen reader says only the `aria-label`, so write there what the chart
shows, such as "Lamps in stock: 4 on Friday, down from 12 on Monday", or put the numbers in a
table next to it.

In a [live block](live.md), the chart changes when its data does.

### Whitespace and entities

Each run of text between markup nodes is normalized independently. A
single-line run is preserved, including spaces. For a run containing a newline,
the compiler trims indentation and trailing horizontal whitespace from each
line, discards empty lines, and joins the remaining lines with one space. Hence
newline-only indentation around tags and Go blocks disappears. A space beside a tag
or an expression in the same line stays, as in `Updated by {name}`. Add an explicit
`&#32;` for a space between a line and a tag or expression in the next one.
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

The compiler groups adjacent static markup into a single `render.WriteStatic`
call (which inlines directly to `io.WriteString` in production builds and reads
live literal snapshots under `-tags weftdev`) and streams the result. Go control flow has the same scope and evaluation
rules as ordinary Go. Writer and child errors stop rendering and are returned
to the caller. A response may already have started when a writer returns an
error. An HTTP handler can render to a buffer when it needs to choose its
status before committing the response.

The generated file starts with `// Code generated by weft. DO NOT EDIT.`
Output is gofmt-formatted and deterministic for a given toolchain, source, and
module-relative path. Go line directives use the source basename relative to the generated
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
The `src` of an `<img>` in a server component also accepts `cid:`, for
[images in emails](mail.md#images-in-the-message). Islands do not.
The helper implements a scheme policy. Applications can impose their own host
or origin restrictions where needed.

Dynamic values are prohibited for the following contexts.

- `style` ([set a CSS variable](#styles-from-data)), names starting with `on`, and `srcdoc`
- URL lists and specialized URL syntaxes in `archive`, `attributionsrc`,
  `imagesrcset`, `itemtype`, and `ping`
- `srcset`, except on `<img>` and `<source>` in server components, where it takes
  [a list of sources](#pictures-in-several-sizes)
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
  direct `tr` parent. The outermost elements of a component can be any of these, so a
  table row can be a component.
- MathML and `plaintext` are unsupported. Inline SVG uses the subset described above.

The checks follow markup in conditional branches, loops, and supplied callback
bodies. The compiler sees each component definition in isolation. It cannot
validate the HTML a callee or a child callback ultimately emits in a different
context. For example, it does not notice a component with a `tr` that is called in a `div`,
where browsers drop the row's tags. This is a subset of the HTML content model.

### Accessibility

The compiler warns about markup that some people cannot use. The rules apply to server
components, islands, and emails.

- **Names** (`WEFT0030`). A `<button>`, a link, or a heading with nothing that a screen
  reader can say: only space, `alt=""`, an `<svg>` without text, or `aria-hidden`
  content. An `<input>`, `<select>`, or `<textarea>` without a label, `aria-label`,
  `title`, or placeholder. Hidden inputs need none. `<input type="image">` without `alt`, `<iframe>` without
  `title`, and `<html>` without `lang`.
- **IDs** (`WEFT0031`). A fixed `id` in a loop, the same `id` twice where both can be on
  the page at once, and a `<label for>` that matches nothing.
- **ARIA** (`WEFT0032`). An `aria-*` attribute or a `role` that does not exist, and a
  fixed value that the attribute does not take. The names are those of WAI-ARIA 1.3, with
  the roles for publishing and graphics.
- **Keyboard** (`WEFT0033`). `aria-hidden="true"` on an element that takes the focus, a
  positive `tabindex`, and `on:click` on an element such as a `<div>` that the keyboard
  cannot reach.
- **Live blocks** (`WEFT0035`). The app has [live blocks](live.md), but its pages have no
  control with `data-weft-pause="live"`. `weft gen`, `weft build` and `weft dev` report this
  once for the whole app; `weft check` and editors do not.

A warning means that there is a problem, so the compiler stays silent when something it
does not see could prevent it: a component call, `{children}`, a dynamic value, a
condition, a custom element, or a `<template>`. For example:

- A field without an `id` is reported in a page, or inside a `<form>`, `<table>`, or list.
  Elsewhere, the caller may have put the component in a `<label>`.
- A field with an `id` is reported only in the page component of a route that calls no
  component. Otherwise its label can be anywhere.
- An empty element is left to the script that fills it if it has an `id` or a `data-*`
  attribute, or if the script of its island uses `$root` or `document`. Hidden elements
  are left to the script that shows them.
- An `on:click` is not reported if the element is empty, if it contains or is in
  something interactive, if the island may handle keys for it, or if a button in the
  island has the same handler.

The compiler does not read CSS, so text from a `content` property is not a name. No
warning does not mean that a page is accessible: test it with a keyboard and a checker
such as axe.

## Diagnostics

`weft check` reports these together with Go's type errors and `go vet` problems, for
the whole app and without writing files. Go errors have the code `GO`. With `-json` it
prints one object per line in the format below. It ends with status 1 if there are
errors. When an imported Go package does not compile, it shows the errors in that package
in place of the import. With `"typescript": true` in `weft.json` it also checks the
[types in islands](#type-checking), with codes such as `TS2322`.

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
| WEFT0008 | Error | Unsupported HTML context, an inline event handler, or a dynamic value in a specialized context |
| WEFT0009 | Error | Client syntax outside an island or unsupported client declaration |
| WEFT0010 | Error | Invalid or duplicate component name or prop declaration, or a misplaced `weft:load` or `weft:current` |
| WEFT0011 | Error | Markup nesting exceeded the 256-level parser limit |
| WEFT0012 | Error | Invalid island props declaration, wire type, or JSON key |
| WEFT0013 | Error | Expression or type outside the Go and browser subset, including invalid `sortBy` arguments |
| WEFT0014 | Error | Unsupported island structure, control flow, or binding, including misplaced declarations and ambiguous server calls |
| WEFT0015 | Error | Invalid TypeScript fence, syntax, or event binding in an island or row |
| WEFT0016 | Error | Unsupported SVG tag or attribute, or a value, `if` or `for` where an SVG takes none |
| WEFT0017 | Error | Invalid route segment or nonterminal catch-all |
| WEFT0018 | Error | Duplicate or conflicting route pattern |
| WEFT0019 | Error | Missing route component or handler function, invalid route prop, or incorrect package |
| WEFT0020 | Error | Invalid route loader, metadata or handler function declaration |
| WEFT0021 | Error | Go source in a bracket or group directory |
| WEFT0022 | Error | Repeated route parameter, conflicting Go fields, or manual Params declaration |
| WEFT0023 | Error | Invalid action or form validation hook declaration, or a declaration with the name of generated form code |
| WEFT0024 | Error | Invalid form struct field or constraint tag, a misplaced `//weft:form`, or a [shared form](routing.md#one-form-on-several-pages) without it |
| WEFT0025 | Error | Invalid use of a generated form control, or of `value={...}` on a `<select>` |
| WEFT0026 | Error | Invalid GLSL shader fence, directive, or uniform declaration |
| WEFT0027 | Error | `await` or `live` block used inside an island component, or something in a `live` block that cannot be there |
| WEFT0028 | Warning | Attribute that browsers ignore, such as `className`, or `value` on a `<textarea>` |
| WEFT0029 | Error | `server` declaration that does not name a function that islands can call |
| WEFT0030 | Warning | Button, link, heading, field, or `<iframe>` without a name, or `<html>` without `lang` |
| WEFT0031 | Warning | `id` that is on the page more than once, or `<label for>` without its element |
| WEFT0032 | Warning | Unknown ARIA attribute or role, or invalid value |
| WEFT0033 | Warning | Problem for keyboard users, such as `on:click` on a `<div>` |
| WEFT0034 | Error | `weft fmt` would change what the file does; this is a bug in it |
| WEFT0035 | Warning | The app has live blocks, but no control to pause them |
| WEFT0036 | Error | Invalid field, tag or default in the `Query` of a page |
| WEFT0037 | Error | `weft:calc` with something other than a call of a shared function or one of Go that it can call, or a value that the function cannot take |
| WEFT0038 | Error | Use of a name that is [private to other route files](routing.md#pages-layouts-and-metadata), because two or more of them declare it, or such a name for an embedded type |

Island diagnostics and accessibility warnings can include `endLine` and `endColumn` in JSON. These fields
mark the exclusive end of the offending source span. Syntax errors from esbuild
are reported at the copied TypeScript or handler's position in the `.weft` file.
The client artifact includes a source map for copied TypeScript with no source
contents. The bundler uses it for errors such as unresolved imports when the
corresponding `.weft` source is available. Generated Go retains line directives for authored Go and shared
expressions.

## Islands

```go
package views

type CounterProps struct {
    Start int `json:"start"`
}

island component Counter(props CounterProps) {
    state count = props.Start
    <script lang="ts">
      const increment = () => count.update(n => n + 1)
    </script>
    <section>
        <button type="button" on:click={increment}>+</button>
        <output>{count}</output>
        <input value={count} disabled={count > 9}>
        if count > 9 {
            <p>Above 9</p>
        }
    </section>
}
```

The explicit `island` modifier keeps ordinary components server-only. The
island takes one named struct and has one real HTML
root. The caller supplies any external HTML parent required by that root. A
wire DTO can be declared in the same `.weft` file, a sibling `.weft` file, or
an ordinary package Go file selected by the generation host's Go build context.
`compiler.CompileAssets` reads these declarations and returns both targets.
`compiler.Compile` generates Go with wire declarations from its input.

The props, and the types of their fields, can also come from another package of
your Go module, so islands and the rest of the app can share them:

```go
import "example.com/shop/models"

type CartProps struct {
    Lines []models.Line `json:"lines"`
}
```

The rules below apply to every field of such a type, used or not: a struct with a
`time.Time` or an unexported field needs a DTO of its own. Types of other modules
and of the standard library cannot be used.

The generated function accepts the writer, the explicit DTO, the usual
children argument, and an optional `render.IslandOptions`. Pass `nil` for
children. There are no island slots. The attribute `data-state` is taken: the browser code
reads the state of an island from it, so give yours another name, such as `data-status`, in
the markup and in CSS. When the DTO has another name, the
compiler emits an alias for the usual `CounterProps` name used by component
calls. The registration name is the component name and must be unique across
the app's modules.

### Wire data

Every field must be exported and explicitly named. Types are strings,
booleans, signed or unsigned integers within ±(2^53−1), finite `float64`
values, nested wire structs, and slices of those types. The same rules apply
to named scalar types. `float32` is rejected; use `float64` so server and
browser values match. Use the field's Go spelling as its JSON key by default.
A `json:"key"` tag overrides it. Keys must be unique within the struct and use
ASCII letters, digits, and underscores, with a letter or underscore first. Tag
options, embedded fields, pointers, `float32`, maps, interfaces, recursive
types, and generic DTOs are outside the wire format.

Before SSR, the renderer projects the value into plain JSON and checks the
integer bound, finite `float64` values (rejecting `NaN` and `±Inf`), and UTF-8
validity. Negative zero serializes as `-0` so server and browser observe the
same value and print `0`. This projection ignores Go marshaling methods. All slices serialize as arrays, including byte slices. A
nil slice becomes an empty array. In shared expressions use the Go field name.
In the script use its wire key, for example `props.start` for `props.Start`.

The page holds only the fields that the browser code reads: in `state`, `computed`
and scripts, and in markup that depends on state. A field that only fixed markup
shows is written into the HTML and nowhere else. The compiler sees `props.start` and
`props["start"]`; any other use in a script, such as `const { start } = props` or
`send(props)`, sends every field. Do not rely on this to keep a secret: a later edit
can make the browser read the field.

### State, expressions, and events

Write each `state name = expression` or `computed name = expression` on
its own line before the optional `<script lang="ts">` fence and HTML root.
Initializers can read props and earlier declarations. SSR evaluates both
declaration kinds once in order. In the browser, `state` creates a writable
signal once per scope. `computed` creates a read-only derived signal that
re-evaluates on demand after its dependencies change.

Read either kind with `count()`. Update writable state with
`count.set(value)` or `count.update(fn)`. Replace slices and objects when
writing signals so the runtime can detect the change. Client writes must
preserve the initializer's wire shape. `$root` is the island's root
element and `$onCleanup(fn)` registers a disposer for the current setup
scope.

A list that the browser fills can start empty: `state rows = []Row{}`. `Row` is any type
that a prop can have, also of another package, and `[]string{}` or a named list type work
too. This is only for the whole initializer of a `state`, and only for an empty list. Pass
other values as props.

The fenced TypeScript runs inside setup. It can define handlers, closures,
and helpers. esbuild checks syntax and removes types. Import declarations go at
the top of the fence, before other code, and move to the top level of the
generated module. See [npm packages](packages.md). Fences in keyed rows cannot
have them, and export declarations are unsupported. Code in the fence is
trusted application code.

### Type checking

Put `"typescript": true` in `weft.json`, as `weft new` does, and `weft check` and the
editor report type errors in scripts and event handlers at their place in the `.weft`
file. The types come from your Go code:

```weft
island component Stepper(props StepperProps) {
	state count = props.Start
	<script lang="ts">
		count.set("two")      // TS2345: a string is not a number
		props.Begin           // TS2339: StepperProps has no such field
	</script>
	<input on:input={(event) => count.set(event.currentTarget.valueAsNumber)}>
}
```

- States are signals of their Go type, `$root` and `event.currentTarget` have the type
  of their HTML element, and `props` has the fields of the Go struct.
- Values from Go are read-only in TypeScript, because changing a list or an object in
  place updates nothing. Set a new one: `items.update((all) => [...all, item])`.
- The rules are TypeScript's `strict` ones. A `tsconfig.json` is not read.
- Files that scripts import are checked too, and npm packages bring their own types.
  Everything from a package without types is `any`, often until you install its
  `@types/` package.

It needs no Node.js. The first check downloads TypeScript 7.1.2 (11 MB) from the npm
registry to your cache directory and verifies its checksum. Set `WEFT_TSC_BIN` to use
another copy of the native `tsc`. `weft build` and `weft dev` do not check types.

Shared markup and state can use these expressions.

| Expressions | Contract |
| --- | --- |
| String, boolean, integer, and decimal float literals (`0.5`, `1e3`, `.5`), parentheses, props and row fields, state names | Go literal spelling and field names. Use UTF-8 strings, safe integers, and finite decimal floats. Hex floats and imaginary literals are rejected. |
| `+`, `-`, `*`, `/`, `%` on integers, unary `+` and `-` | Exact signed arithmetic. Division truncates toward zero and remainder uses the dividend's sign. Division by zero or an intermediate outside ±(2^53−1) fails. Go returns a render error and the browser raises an exception. |
| `+`, `-`, `*`, `/` on `float64`, unary `+` and `-` | IEEE 754 `float64` arithmetic evaluated at run time without FMA fusion or constant folding. `%` is rejected on floats. Division by zero or a non-finite result fails on both sides. Untyped integer literals combine with floats (`props.Price * 2`); integer and float values do not mix directly. |
| `float64(expr)` | Exact conversion from an integer (or float) expression to `float64`. `state x = 1` stays an integer; `state x = 1.0` is a float. |
| `+` on strings | Concatenation of strings. |
| `==`, `!=`, `<`, `<=`, `>`, `>=` | Compare equal scalar kinds, or a float with an untyped integer literal. String ordering is UTF-8 byte order. Booleans support equality and inequality. |
| `&&`, `\|\|`, `!` | Boolean operands with short-circuiting. |
| `len(value)` | UTF-8 bytes for strings, element count for slices. |
| `min(a, b)`, `max(a, b)` | Any number of integers, or of floats. |
| `strings.ToLower(name)` and other [functions of Go](#go-functions-in-islands) | The same ones that a shared function can call, with their import in the file. No wrapper is needed. |
| `Total(lines)` | A [function of yours](#go-functions-in-islands) with `//weft:shared`. |
| `sortBy(items, enabled, item, item.Field, "first", "second")` | Stably sort a copy of a slice by the given order of string keys. Unlisted keys follow listed keys, and ties preserve input order. A false flag returns the original slice. |

The `sortBy` key expression can read its item binding and shared literals.
It must return a string. Supply at least one distinct string literal in
the desired order.

Text and attribute bindings print `float64` values identically to JavaScript's
`String(n)` (for example `0.1`, `100`, `1e+21`, `1e-7`, and `0` for `-0`).

State references in markup implicitly read signals. Only the shared subset
can run in browser-created markup. Other calls, indexing, method calls,
other conversions, implicit coercion, and ternaries are outside it.
The compiler reports the offending expression's source span. For any control
whose value is browser-observed, replace arbitrary Go logic with wire fields or
shared operations. Outside browser-created ranges, Go-only interpolations, attributes, and
nonreactive loops can remain opaque. Opaque loops may contain fixed server
calls and prohibit state references, event bindings, and keyed ranges. An
`if` with a Go-only condition can contain bindings. Its selected branch
remains fixed after SSR.

Use `on:click={increment}` with a client-script identifier or a simple
inline arrow such as `on:click={() => count.update(n => n - 1)}`. Complex
handler expressions belong in the script. Event names are lowercase. The
compiler omits handlers from SSR. At activation it registers direct listeners
and disposes them with the island, branch, or row that owns them. Keep script
setup free of deliberate DOM or state writes if activation should leave the
server DOM untouched.

### Branches, lists, and sinks

Shared `if` and `else` branches can contain multiple sibling nodes. SSR writes
only the initial branch. The browser adopts it, then instantiates the alternate
from a hoisted template when the condition changes. A keyed range is the only
non-whitespace child of its list container, and each row starts with a real HTML
element.

```go
<ul>
    for _, task := range tasks key={task.ID} {
        state draft = task.Title
        <li>
            <strong>{task.Title}</strong>
            <input aria-label="New title" value={draft}
                on:input={(event) => draft.set(event.currentTarget.value)}>
        </li>
    }
</ul>
```

The range expression must be a shared slice. Its key may use the row item and
shared literals and operations, and must yield a string or integer. IDs should
be stable through edits and reorders. A row's client inline arrows can read
the current item by calling the row variable as a signal, for example
`on:click={() => remove(task().id)}`. SSR and browser rows use one compiled
template. Retained keys reuse their nodes even when their wire values change.
Use the correct explicit parents for tables, lists, and selects.

A row can have more after its first element, such as a `<dd>` for each `<dt>`, or an
`if` whose content comes and goes:

```go
<tbody>
    for _, order := range orders key={order.ID} {
        state open = false
        <tr>
            <td><button aria-expanded={open} on:click={() => open.set(!open())}>{order.Name}</button></td>
        </tr>
        if open {
            <tr><td>{order.Details}</td></tr>
        }
    }
</tbody>
```

All of it moves and goes away with the row. `$root` in the row's script is the first
element.

Row declarations and an optional TypeScript fence go before the row element.
They can read the item and declarations in enclosing scopes. A row's
`state` values initialize from its first item and survive item updates and
reordering. A row's `computed` values read the current item and their other
dependencies. The row fence runs once per key and can register row cleanup
with `$onCleanup`. Removing the key disposes that scope. Inserting it again
starts a fresh scope.

The workbench keeps the rename draft, validation message, and pending flag
in row state. A successful response replaces the public task on the item
signal and clears that row's message. The handler preserves the live field
value when it has focus or differs from the previous server title. It
accepts the new title as the draft when the field is untouched.

The compiler supports escaped text, ordinary quoted attributes, boolean
presence attributes, and URL attributes using the same scheme policy in both
targets. Raw text elements, inline event attributes, dynamic style and URL
lists, and `srcdoc` are outside this island grammar. The [spec](spec.md)
defines the markers and DOM parity rules.

### Form fields

A field shows a state, and its handler updates the state:

```go
<select value={size} on:change={(event) => size.set(event.currentTarget.value)}>
    <option value="s">Small</option>
    for _, extra := range props.Extra {
        <option value={extra}>{extra}</option>
    }
</select>
<textarea on:input={(event) => note.set(event.currentTarget.value)}>{note}</textarea>
<input type="date" value={day} on:input={(event) => day.set(event.currentTarget.value)}>
<input type="checkbox" checked={gift} on:change={(event) => gift.set(event.currentTarget.checked)}>
```

- `value={...}` on a `<select>` selects the option with that value. Each option needs
  a `value`. Options may be in branches, loops and keyed ranges, and may come later than
  the state. If no option matches, the browser shows the first one that is not disabled.
  This also works in components that are not islands. It does not support `multiple`.
- `{text}` must be all that is between the tags of a `<textarea>`. The state gets line
  breaks as `\n`.
- `value={...}` works on every `<input>` with a fixed `type` other than `file` and
  `image`, and `checked={...}` on checkboxes and radio buttons.

What a person enters stays until the state behind that field changes, also when they do
it before the island is active. A handler is optional.

`valueAsNumber` of an empty number field is `NaN`, which a state cannot show. Skip it:

```ts
const read = (event: Event) => {
    const value = (event.currentTarget as HTMLInputElement).valueAsNumber
    if (!Number.isNaN(value)) amount.set(value)
}
```

### Components in islands

An island can use ordinary components, also in branches and rows that the browser
creates:

```go
island component Cart(props CartProps) {
    state lines = props.Lines
    <section>
        <Badge Count={len(lines)} />
        <div>
            for _, line := range lines key={line.ID} {
                <LineRow Line={line}>
                    <button type="button" on:click={() => lines.update(all => all.filter(l => l !== line()))}>Remove</button>
                </LineRow>
            }
        </div>
    </section>
}

component Badge(Count int) {
    <span class="badge" hidden={Count == 0}>{Count}</span>
}

component LineRow(Line models.Line) {
    <div class="line">{Line.Name} {children}</div>
}
```

The compiler writes the markup of the component into the island. What depends on state
follows it, and the rest adds no JavaScript. A component can come from the same file,
another `.weft` file of the package, or another package of your Go module, and can use
other components.

In an island the component has to follow the rules of islands: shared expressions
only, and parameters of types that can be sent to the browser. If it breaks one, the
error is at the call and names the line in the component. A few things to know:

- Handlers and state belong to the island. Pass a button as content, as above.
- A component cannot have a loop, because loops in islands need a key. Write the loop
  in the island, around the component.
- A row can be a component if that starts with an HTML element.
- Routes keep their components to themselves: put shared ones in a package.
- The `<canvas>` of a shader has to be outside components, so that it is always there.

For a component that needs Go code and never changes, use a server call.

### Go functions in islands

Mark a Go function with `//weft:shared` to call it in the expressions of an island. The
server runs it as Go. For the browser, the compiler translates it to TypeScript, so a
price, a search or a check has one source:

```go
// Total is in cents, after a discount in percent.
//
//weft:shared
func Total(lines []Line, discount int) int {
    sum := 0
    for _, line := range lines {
        sum += line.Price * line.Quantity
    }
    return sum - sum*discount/100
}
```

```go
island component Cart(props CartProps) {
    state lines = props.Lines
    computed total = Total(lines, props.Discount)
    <p>{total} cents</p>
}
```

The function can be in a `.go` or `.weft` file of the island's package, or in another
package of your Go module, such as `pricing.Total(lines, discount)`. Your server code
and tests call it like any other function. It also works outside islands, for
[totals in a form](routing.md#totals-while-people-type). To use the result in a script, give it to a
`computed` and read that.

Both versions return the same result, to the last bit. So only a part of Go is
possible, and anything else is an error that names the line:

- **Values:** strings, booleans, `int`, `int64` and `float64`, and slices and structs
  of what can be [wire data](#wire-data). Arithmetic with smaller integers needs
  `int(x)` first.
- **Statements:** variables, `if`, `switch`, `for` over a slice, a number or a
  condition, `break`, `continue` and `return` of one value.
- **Calls:** other shared functions, `len`, `min`, `max`, `append`, conversions,
  `strconv.Itoa`, `utf8.RuneCountInString`, `Contains`, `HasPrefix`, `HasSuffix`,
  `Join`, `ToLower` and `TrimSpace` of `strings`, and `Abs`, `Ceil`, `Floor`, `Round`,
  `Sqrt` and `Trunc` of `math`.
- **No changes to what others hold:** a function can set its own variables, but not
  a field or an element. Build a new slice with `out = append(out, item)`, which can
  start as `append([]Line{}, lines...)`.
- **Products of floats:** write `float64(a*b) + c`. On many processors Go computes
  `a*b + c` with one rounding instead of two, and browsers do not.

An expression in an island can also call these functions of Go by itself, such as
`{200 - utf8.RuneCountInString(text)} characters left`. That counts the characters that
Go counts, so an emoji with several parts is more than one.

There are three differences. An integer beyond ±(2^53-1) is exact in Go and an error in
the browser, as is `items[:n]` with an `n` beyond the length but within the capacity.
And `strings.ToLower` changes only the letters that the Unicode version of Go, or of the
browser, knows.

### Calling the server

An island can also call a Go function that runs on the server, to search, load more or
save something. Mark the function with `//weft:server`. Its first parameter is the
request, and it returns an error, after a result if it has one:

```go
// Find searches the notes of the signed-in person.
//
//weft:server
func Find(r *http.Request, query string, limit int) ([]Note, error) {
    user, ok := auth.User.Get(r)
    if !ok {
        return nil, route.Status(http.StatusForbidden)
    }
    return notes.Search(r.Context(), user.ID, query, min(limit, 50))
}
```

Declare it in the island with `server`, and call it in the script:

```go
island component Search(props SearchProps) {
    state found = props.Notes
    server find = Find
    <script lang="ts">
        const look = async (event: Event) => {
            const field = event.currentTarget as HTMLInputElement
            found.set(await find(field.value, 20))
        }
    </script>
    <div>
        <input type="search" aria-label="Search" on:change={look}>
        <ul>
            for _, note := range found key={note.ID} { <li>{note.Title}</li> }
        </ul>
    </div>
}
```

There is no URL to choose, no JSON to write and no type to repeat. The function can be in
a `.go` or `.weft` file of the island's package, or in another package of your Go module,
such as `server find = notes.Find`. For an island in a route file, it can be in that same
file or in a `.go` file of the routes directory, but not in another route file. Arguments and results can be anything that can be
[wire data](#wire-data), and [`weft check`](#type-checking) knows their types.

**Anyone can send a request to a server function, with any arguments.** Arguments of the
wrong type are refused with status 400, but the function must check what the person may
see and do, as an action must.

- The layouts of the page run first, as they do for [actions](routing.md#forms-and-actions).
  A layout that sends people to the sign-in page also guards the functions of its pages,
  and the function can read what the layout stored with a `route.Key`.
- Only functions of the islands that the page or its layouts can show can be called through
  that page. The compiler follows the names in your code to find them. It does not find an
  island that a function other than `init` registers when the app starts. Its calls then
  fail with status 404, until the page names the island.
- Errors work as in a loader: `route.NotFound()`, `route.Status(403)` and
  `route.Redirect(...)`, which opens the other page. Any other error is reported with
  status 500, and the browser does not see its text. The call then throws an `Error` with
  the `status`. To show a message, return it as a part of the result.
- `route.SetCookie` works. The arguments can have up to `route.Options.MaxFormBytes`.
- Pass a signal to stop waiting, for example when the next key is pressed:
  `find(text, 20, { signal: controller.signal })`. This also cancels `r.Context()`.
- Requests of other websites cannot call it: browsers do not let them send its header.

It needs [file-based routes](routing.md). Prefer a form with an action for what should
also work without JavaScript. Pages without server functions do not load any code for
them, and pages with them load about 0.3 kB.

### Opaque server calls

Use a self-closing `<server:Component Prop={props.Field}/>` in fixed
markup within an island. The component uses the normal generated Go
component signature. It can render ordinary HTML and nested islands with
their own markers, activation modes, and module URLs. The parent compiler
emits an opaque range around the output and skips it during binding and
updates. The nested island activates independently through the runtime.
The workbench uses a fixed server call for its native create form and
interaction-loaded assignee widget.

Props on these calls can use Go expressions over server values. Use the
call under a parent that accepts ordinary flow content and give it the
correct HTML for that context. The compiler rejects reactive props,
component children, event bindings on the call, and calls in keyed rows
or reactive branches where the browser would have to create their HTML.
These placement and ownership errors use `WEFT0014`.

### When an island loads

An island starts with the page. If it is far down the page, or needs a large package, give
it `weft:load` where a page or component uses it:

```weft
<Chart Points={data.Sales} weft:load="visible" />
```

| Value | The island starts |
| --- | --- |
| `visible` | shortly before it is scrolled into view: half a screen away |
| `idle` | when the browser has nothing else to do |
| `interaction` | when someone presses, types or moves the focus in it |

Go writes its HTML in any case, so people and search engines see it at once. With
file-based routes, the browser also downloads its code only then, npm packages included. A
page with a chart of 25 kB further down starts 25 kB lighter. The code of an island loads with
the page if another use of it there has no `weft:load`.

- Someone can use an island before it has started. That starts it, whatever the value, and a
  click on a `<button type="button">` runs when the code is there. A form is sent as if
  there was no script, so it needs an `action` that works.
- Fields that someone changed meanwhile keep their new value. Once the code is there, each
  one gets one `input` event, and one `change` event if it had one, before the clicks run.
  So handlers save it as usual. They do not see each key, and not the focus. If someone is
  still typing, `change` comes when they leave the field. These events also reach listeners
  further up the page a second time.
- This begins with the first script of the page. If someone changes a field and leaves it
  before that, the handlers of an island do not hear of it.
- The code of a file loads as a whole. Put an island that loads later in its own file,
  not beside one that the same page needs at once.
- `weft:load` belongs on the island itself. On another component, Go reports too many
  arguments. Inside an island, it works on `<server:Chart />` calls, not on components that
  are part of the island.
- `weft build -pages` and [budgets](build.md) count only what loads with the page.
- If the code cannot load, the island sends a `weftwood:island-error` event and tries again
  when someone uses it.

### Bundling

With file-based routes, `weft build` finds the islands of each page, and there is nothing to
declare. The rest of this section is for apps without them.

Declare the generated TypeScript file as an entry in `weft.json`, or import
it for its registration side effect in an eager entry before calling
`start()` from `@weftwood/runtime`. Generated files leave startup to the
app's entry. A compiled module imports `@weftwood/runtime/dom` for its
bindings. Bundles without compiled islands omit this module.

There, `weft:load` only says when an island starts. To defer a source's island module too, set `"deferred": true` in the entry config
and use `render.IslandOptions{On: render.OnInteraction, Module: webassets.Build.URL("counter")}`
when rendering the island. Emit the startup entry as a regular module
script. For eager loading, put registration before startup in document
order or import registration from the startup entry.

Run `go run ./examples/counter-weft` for a server with counter and keyed task
islands. Use `/?lazy=1` for deferred counter activation. The list submits
native POST forms and uses the same handlers for JSON enhancement.
