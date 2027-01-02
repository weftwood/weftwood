# File-based routes

Create an `app/` directory beside your Go main package. Put `"routes": "app"`
in `weft.json` to specify it explicitly, or give another direct-child Go
directory name. An existing `app/` is the default. Use an importable Go
package name throughout the route tree. Run `weft gen` from the app directory
for Go generation or `weft build` for Go and embedded assets.

| Name | Meaning |
| --- | --- |
| `page.weft` | Renders one URL |
| `layout.weft` | Wraps pages and status components beneath this directory |
| `not-found.weft` | Nearest 404 component |
| `error.weft` | Nearest 500 component |
| `route.weft` | Answers one URL without a page: [a file, JSON or a webhook](#files-json-and-webhooks) |
| `[id]` | One parameter, with a generated `string` field |
| `[...slug]` | One or more terminal segments, with a generated `[]string` field |
| `(group)` | Groups layouts and pages while leaving their URLs unchanged |
| `_private`, `.hidden` | Ignored directories |

Only these five `.weft` filenames participate in the route tree. Keep shared
Go in the routes root and keep separately compiled components in an ordinary
Go package. Go import paths disallow brackets and parentheses, so all route
Go output goes in the routes root, even when the source is deeply nested.
Generated registration TypeScript lives beside its source.

Static segments and group names use ASCII letters or digits first and may
continue with letters, digits, dots, underscores, hyphens, or tildes.
Parameters use lowercase ASCII words with optional digits and underscore
separators. For example, `[id]` generates `ID` and `[user_id]` generates
`UserID`. A parameter name and its generated Go field must each be unique
along a path. This grammar keeps URLs portable across filesystems and Go
source names predictable.

The generator uses Go's modern `net/http.ServeMux` patterns. For example,
`/` becomes `/{$}`, `/notes/[id]` becomes `/notes/{id}`, and
`/docs/[...slug]` becomes `/docs/{slug...}`. A static match wins over
an otherwise equivalent parameterized match. Generation reports duplicate
URLs and ambiguous overlaps before the app starts. Keep the Go 1.22+
ServeMux behavior enabled.

Links use one canonical spelling with no trailing slash except at the root.
As in Next.js, a request with one trailing slash gets a 308 redirect to the
same path without it, keeping the query: `/notes/?q=1` goes to `/notes?q=1`.
The redirect is sent only when the trimmed path is itself canonical, so
`//host/` never becomes an off-site redirect. Requests with an empty interior
segment or a literal dot-only segment get the root 404 UI. An empty catch-all
does not match, so `/docs` is 404 and `/docs/` redirects there when the only
route is `/docs/[...slug]`. Encoded characters
are decoded within each segment. An encoded slash remains part of that
segment's value.

## Pages, layouts, and metadata

Put the component and its optional loader in the same file. A page may use
`params Params`, `data Data` when it has a loader, both, or neither. A page can
also take [`query Query`](#values-in-the-address).
Declare the loader's result as `type Data` in the file. It can use any Go
type suitable for those props, including an alias such as
`type Data = SharedNote`. The loader signature is
`func load(r *http.Request, p Params) (Data, error)`.

```go
package app

import (
    "net/http"

    "github.com/weftwood/weftwood/route"
)

type Data struct{ Title string }

func load(_ *http.Request, p Params) (Data, error) {
    if p.ID != "welcome" {
        return Data{}, route.NotFound()
    }
    return Data{Title: "Welcome"}, nil
}

func metadata(_ Params, data Data) route.Metadata {
    return route.Metadata{
        Title: data.Title,
        Meta: map[string]string{"description": "The first note."},
    }
}

component Page(data Data, params Params) {
    <article data-note={params.ID}><h1>{data.Title}</h1></article>
}
```

A layout declares `component Layout(...)` and renders its descendants using
`{children}`. It supports the same typed props and optional loader. Its
`Params` contains the parameters at the layout's own location, including its
ancestor parameters. Loaders run from the outermost layout to the page. For
slow queries that should not block the rest of the page, start work with
`route.Go` and render it with `await`; see [streaming](streaming.md). For a part that updates itself, see
[live blocks](live.md).

The root layout owns the document. Give it `head render.Children` and place
`{head}` inside `<head>` to emit the selected metadata, stylesheet links,
modulepreloads, and eager scripts.

```go
package app

import "github.com/weftwood/weftwood/render"

component Layout(head render.Children) {
    <!doctype html>
    <html lang="en">
        <head><meta charset="utf-8">{head}</head>
        <body><main>{children}</main></body>
    </html>
}
```

With no custom root layout, the router supplies a minimal HTML document and
includes the same head fragment. Set `route.Options.Lang` to change the default
`<html lang="en">` attribute (the value is HTML-escaped). This lets a route tree
start with a single page. A custom root controls where the fragment appears.

Metadata is optional in any route file. Use
`func metadata(p Params) route.Metadata`, or
`func metadata(p Params, data Data) route.Metadata` when the file has a loader.
The last nonempty title and the deepest value for each meta name win. The
router serializes meta as escaped `<meta name="…" content="…">` tags, so it
can handle description, robots, and other named metadata. The next section shows
the other fields.

The generator gives the required component, its generated props, `Params`,
`Data`, `load`, and `metadata` a file-specific Go name. The required component
is `Page`, `Layout`, `NotFound`, or `Error` according to the filename. Other
top-level declarations, including helper components and island DTOs, share
the routes package namespace. If two or more route files declare the same name, each
of them has its own, so two pages can each have a helper `levelLabel`. No other file can
then use that name: to share a helper, declare it once, in one route file or in a `.go`
file. A name that a route file and a `.go` file both declare is still an error, and so is
a type that a struct embeds and another route file also declares.

## Values in the address

A list with a search, filters and pages keeps them in its address, as in
`/invoices?status=paid&page=2`. Declare them as `type Query`, and take them as the third
argument of `load`:

```weft
package app

import "net/http"

type Query struct {
    Text   string `name:"q"`
    Status string `oneof:"draft sent paid"`
    Page   int    `default:"1" min:"1"`
}

type Data struct{ Invoices []Invoice }

func load(r *http.Request, _ Params, q Query) (Data, error) {
    invoices, err := findInvoices(r.Context(), q.Text, q.Status, q.Page)
    return Data{Invoices: invoices}, err
}

component Page(data Data, query Query) {
    <h1>Invoices</h1>
    <form method="get" action={Path.Invoices()}>
        <label for="q">Search</label>
        <input id="q" type="search" name="q" value={query.Text}>
        <input type="hidden" name="status" value={query.Status}>
        <button>Search</button>
    </form>
    <a href={Path.InvoicesWith(InvoicesQuery{Text: query.Text, Status: "paid"})}>Only paid</a>
    for _, invoice := range data.Invoices {
        <p>{invoice.Number}</p>
    }
}
```

People edit addresses and keep old ones, so a wrong value is not an error. It becomes the
default, or the zero value without one: `?status=lost&page=-3` gives an empty `Status` and
page 1. `load` never sees a value that the tags don't allow.

| Type | In the address | Tags |
| --- | --- | --- |
| `string` | the text | `name`, `default`, `oneof` |
| `int`, `int64`, `float64` | `7`, `2.5` | `name`, `default`, `min`, `max` |
| `bool` | `true`, `1` or `on`, which a checkbox sends | `name` |
| `time.Time` | a date, `2027-01-31` | `name` |
| `[]string` | the name again for each value | `name`, `oneof` |

- The name in the address is the field's name in lower case, or that of the `name` tag.
- The zero value always stands for the default. So with `default:"1"`, a 0 in the address
  also gives 1.
- `Path.InvoicesWith(q)` is the link to the page with these values. It leaves out the
  defaults, so addresses stay short. The type of `q` has the name of the page too:
  `InvoicesQuery`. A field with another name or type does not compile.
- A form with `method="get"` sends only its own fields. Add a hidden one for each value
  that should stay, such as `status` above. Leave out the page to start at the first.
- A form with `method="post"` and `action={form.URL}` [keeps the query](#forms-and-actions) by
  itself.
- Other code can read the same address. An export in a [`route.weft`](#files-json-and-webhooks)
  file starts with `q := route.ReadQuery[InvoicesQuery](r)`.
- `weft gen` reports wrong fields, tags and defaults as WEFT0036.

A page that has nothing to load needs no `load` and no `Data`. `type Query` and the prop are
enough:

```weft
package app

type Query struct {
    Plan string `oneof:"free team" default:"free"`
}

component Page(query Query) {
    <p>You chose the {query.Plan} plan.</p>
}
```

[Lists](database.md#lists-with-filters-sorting-and-pages) put such values into a query, and
[tables](ui.md#tables) have the links for sorting and pages.

## Link previews and search engines

When someone shares a link, chat apps and social networks show a title, a text and
a picture. Put the picture in `public/`, name it in the root layout, and every page
has a preview with its own title and description:

```go
func metadata(_ Params) route.Metadata {
    return route.Metadata{
        Title:    "Boat Shop",
        Meta:     map[string]string{"description": "Small boats, made to order."},
        Property: map[string]string{"og:site_name": "Boat Shop"},
        Image:    route.Image{URL: "/preview.png", Alt: "A red boat", Width: 1200, Height: 630},
    }
}
```

Previews need full addresses, so tell the app its own. New apps read it from
`WEFT_BASE_URL`, which `weft dev` sets by itself:

```go
app.Routes(route.Options{
    BaseURL: os.Getenv("WEFT_BASE_URL"), // https://example.com
    // …
})
```

The router does not take the address from the request, because a visitor can put
any name in the `Host` header. Without `BaseURL`, addresses stay as you wrote them,
and the log has a warning if a picture needs one.

A page can say more about itself:

```go
func metadata(p Params, boat Data) route.Metadata {
    return route.Metadata{
        Title:      boat.Name,
        Meta:       map[string]string{"description": boat.Summary},
        Image:      route.Image{URL: boat.PhotoURL, Alt: boat.Name},
        Canonical:  Path.BoatsByID(p.ID),
        Alternates: []route.Alternate{
            {URL: Path.BoatsByID(p.ID), Lang: "en"},
            {URL: Path.DeBoatsByID(p.ID), Lang: "de"},
        },
        JSONLD: map[string]any{
            "@context": "https://schema.org",
            "@type":    "Product",
            "name":     boat.Name,
        },
    }
}
```

| Field | Writes | Layouts and the page |
| --- | --- | --- |
| `Property` | `<meta property="…">`, such as `og:type` or `article:author` | the deepest value for each property wins |
| `Image` | the picture of the preview | the last one wins |
| `Canonical` | `<link rel="canonical">`: the address that search engines list and browsers share, for a page that has several | only the page's own counts |
| `Alternates` | `<link rel="alternate">`: translations, or a feed with its `Type` and `Title` | all of them |
| `JSONLD` | [structured data](https://schema.org) for search engines, from any value that `encoding/json` can encode | all of them |

- With an `Image` or a `Property`, the router adds `og:title`, `og:description`,
  `og:type`, and `og:url` from `Canonical`. With an `Image` it also adds `twitter:card`.
  Set one of them yourself to change it. In a layout, that changes it for every page
  below, so leave out `og:title` there.
- Use a PNG or JPEG file. Most apps show no SVG. The router adds the content hash of a
  file in `public/` to its address, so that apps fetch a changed picture again.
- Structured data works with a strict `Content-Security-Policy`, and text in it
  cannot end the script element.
- For a sitemap, add `app/sitemap.xml/route.weft` as shown in
  [files, JSON and webhooks](#files-json-and-webhooks).

## HTTP and errors

The generated Go package exposes `Routes(route.Options) http.Handler`. Mount
it through the generated asset handler and wrap it with middleware as usual.
The notes example wraps its handler with `route.SecureHeaders` and Go's
`CrossOriginProtection`. See [security.md](security.md) and
[Notes main.go](../examples/notes/main.go).

Matched pages accept GET and HEAD. Pages with actions also accept POST.
Other methods receive `405 Method Not Allowed` with the supported methods
in `Allow`. HEAD prepares and renders
the representation to compute its headers and omits the body.
`route.Redirect(location, code)` accepts 301, 302, 303, 307, and 308 with a
local URL or explicit HTTP(S) URL. Loaders and actions can wrap redirect,
not-found, and status errors using `%w`.

A loader or action that returns `route.NotFound()` (or `route.Status(404)`)
selects the nearest `not-found.weft` and responds with 404. Returning
`route.Status(code)` for another 4xx or 5xx status selects the nearest
`error.weft` with that status. Other errors and panics select the nearest
`error.weft` and respond with 500. Each boundary uses the enclosing
layouts at its own location. If a layout fails, only the successfully
prepared layouts above it can wrap the boundary. Loaders that already
succeeded are reused during recovery. Unmatched requests use the root 404
boundary. The router supplies a generic response when a boundary is absent
and a generic 500 when a status component fails.

## Cookies, headers and status

Because loaders and actions do not take an `http.ResponseWriter`, the router
attaches a per-request response accumulator to `r.Context()` before running any
stage:

- `route.Header(r)` returns the `http.Header` map for the current request.
- `route.SetCookie(r, cookie)` appends a `Set-Cookie` header.
- `route.Status(code)` returns a control error for HTTP statuses `400`–`599`
  excluding `422` (which is reserved for form validation re-renders). Passing a
  code outside that range returns an ordinary error that becomes `500`.
- `route.ErrorStatus(r)` returns the active status code inside a `not-found.weft`
  or `error.weft` loader (for example `403`, `429`, or `500`), or `0` outside a
  status boundary.

```go
func load(r *http.Request, p Params) (Data, error) {
    if limited(r) {
        route.Header(r).Set("Retry-After", "60")
        return Data{}, route.Status(http.StatusTooManyRequests)
    }
    return Data{}, nil
}
```

Accumulated headers and cookies are applied to every response the router writes
for that request: `200`, `422` form re-renders, `not-found.weft` and
`error.weft` boundaries, `route.Redirect`, action PRG `303` redirects, form
protocol errors (`400`/`413`/`415`), and generic `404`/`500` fallbacks.
Router-owned headers (`Content-Type`, `Content-Length`, and `Location`) always
win over values placed in `route.Header(r)`. Calling `route.Header`,
`route.SetCookie`, or `route.ErrorStatus` on a nil or non-routed request is a
safe no-op and never panics.

**Failure rollback rule:** Headers and cookies set by a stage are kept when
that stage completes normally or returns a control error (`route.Redirect`,
`route.NotFound`, or `route.Status`). If a stage fails with an unexpected error
or panics during `load`, `action`, or render, the headers and cookies written
by that failed stage (and any inner stage beneath a failed layout) are
discarded, while those from earlier completed stages are preserved. For
example, a session cookie refreshed in a layout survives if the page loader
fails, whereas a `Cache-Control` header set by the failing page is dropped
before the `500` error boundary is written.

## Passing data from layouts

Use a typed `route.Key[T]` created with `route.NewKey[T]()` to pass request
data from a layout loader down to nested layouts, pages, actions, `422`
re-renders, and status boundaries:

```go
package app

import (
    "net/http"

    "github.com/weftwood/weftwood/route"
)

var currentUser = route.NewKey[User]()

// In layout.weft:
func load(r *http.Request, _ Params) (Data, error) {
    user, err := loadSessionUser(r)
    if err != nil {
        return Data{}, err
    }
    currentUser.Set(r, user)
    return Data{User: user}, nil
}

// In page.weft, action, or error.weft:
func load(r *http.Request, _ Params) (Data, error) {
    user, ok := currentUser.Get(r)
    ...
}
```

Values are scoped to a single request and never leak across concurrent
requests. They follow the same rollback rule as headers and cookies: values set
by a stage that fails unexpectedly or panics are discarded, while values from
completed ancestor layouts remain available to the error boundary. Calling
`Set` or `Get` on a nil or non-routed request is a safe no-op.

For a complete layout-guarded authentication setup using `route.Key`,
`route.LocalPath`, encrypted cookie sessions, and password hashing, see
[auth.md](auth.md).

## Errors and observability

Rendering is buffered before headers are written. A failure or panic discards
the partially rendered document and never writes error text or stack traces
into the HTML response.

Recovered panics in loaders, actions, and component renders are wrapped in
`*route.PanicError`, which preserves both `Value` and the `Stack` trace from
`runtime/debug.Stack()`. Panicking with a control error (such as
`panic(route.NotFound())`) is still treated as a `500` panic, not a `404`.

Set `route.Options.OnError` (`func(r *http.Request, status int, err error)`) to
report every `5xx` response (including `route.Status(503)` and failed
boundaries) and every recovered panic to Sentry, OpenTelemetry, or a custom
sink. `4xx` responses (such as `403`, `404`, `422`, and `429`) do not invoke
`OnError`.

```go
app.Routes(route.Options{
    OnError: func(r *http.Request, status int, err error) {
        var pe *route.PanicError
        if errors.As(err, &pe) {
            reportPanic(r, status, pe.Value, pe.Stack)
            return
        }
        reportError(r, status, err)
    },
})
```

When `Options.OnError` is nil, the router logs `5xx` errors and panics to
`Options.Logger` (defaulting to `slog.Default()`) with `method`, `path`,
`status`, `error`, and (for panics) `stack`. In dev, generation and compilation
diagnostics appear in the existing overlay; request-time errors continue to use
the server error handler and status UI.

### Why a page is slow

Under `weft dev`, the browser's developer tools show how long the parts of a
request took: open Network, select the request, and then Timing. There is a part
for each layout and page loader, action, query, `route.Go`, the rendering and the
compression. Layouts are numbered from the outside in. Queries have the place in the code where they are declared, such as
`15x query app/books.go:19`. A query that runs that often in one request is
usually in a loop, and one query with a join can replace it.

A request that takes longer than 200 ms also gets a line in the terminal:

```
slow: GET /books took 242 ms (load 238 ms, 15x query app/books.go:19 235 ms, render 2 ms)
```

Add a part of your own around other slow work, with the context of the request or
the one `route.Go` passes on:

```go
defer route.Time(ctx, "payment")()
```

In production nothing is measured, unless you set `OnTrace`. It gets the times of
each request once everything is written:

```go
route.Options{
    OnTrace: func(r *http.Request, t route.Trace) {
        if t.Duration > time.Second {
            slog.Warn("slow request", "pattern", t.Pattern, "took", t.Duration, "parts", t.Spans)
        }
    },
}
```

The browser gets no times in production. `route.SendTiming(r)` sends them with one
response, for example from the layout of the administrators' pages. They name
source files, so do not send them to everyone.

- A query with another context than that of the request, such as
  `context.Background()`, is missing.
- The time of `Query.Each` includes the loop around it.
- Browsers get the times with the first part of a page, so
  [late sections](streaming.md) that end afterwards are only in `OnTrace` and in
  the terminal.
- For [live blocks](live.md) and WebSockets, the request ends when the connection
  is open. A download or stream from a `route.weft` file lasts until its last byte.

## Forms and actions

Declare the form and its action in the page's Go section. The default
`action` takes `Form` and gives the page a `form FormState` prop. A named
`actionEdit` takes `EditForm` and gives the page an `editForm EditFormState`
prop. Forms, actions, and their generated state types are scoped to the file.

```go
package app

import (
    "net/http"

    "github.com/weftwood/weftwood/route"
)

type Form struct {
    Email string `required:"true" type:"email" maxlength:"120"`
}

func action(r *http.Request, _ Params, form Form, errs *route.FormErrors) error {
    if form.Email == "reserved@example.com" {
        errs.SetField(FormFieldNames().Email, "Choose another email address.")
    }
    return nil
}

component Page(form FormState) {
    <form method="post" action={form.URL}>
        <label for={form.Fields.Email.ID()}>Email</label>
        <input weft:field={form.Fields.Email}>
        if form.Fields.Email.Error() != "" {
            <p id={form.Fields.Email.ErrorID()}>{form.Fields.Email.Error()}</p>
        }
        if form.Error != "" {
            <p role="alert">{form.Error}</p>
        }
        <button type="submit">Save</button>
    </form>
}
```

`form.URL` is the address of the page with its query, so an action sees the same filter as
the page. On `/articles?q=steel`, the form for `actionBulk` posts to
`/articles?q=steel&action=bulk`. There, `route.ReadQuery[ArticlesQuery](r)` gives the filter,
and after the action people are back on `/articles?q=steel`. Everybody can write such a link,
so check what the query says as you check a form.
In a page that adds a query itself, with `form.URL + "?" + ...`, `form.URL` is without one.

For an address without a query, use the typed `Action` builder. For example,
`Action.Notes().Default()` returns `/notes` and
`Action.NotesByID(id).Delete()` returns `/notes/{id}?action=delete` with the
escaped ID. Unknown, empty, or repeated selectors return 404. A named action
requires its selector even when it is the page's only action.

Use individually declared exported fields. Each field defaults to its
lowercased Go name. `name:"..."` overrides the HTML name.
The compiler generates `FormFieldNames()` for `Form` and a corresponding
function for each named form, such as `EditFormFieldNames()`. These functions
are scoped to the page. Use the Go field name to select a `route.Field` handle,
even when the `name` tag changes the HTML name. Go reports misspelled selectors
when you build the page.

| Fields | Tags |
| --- | --- |
| Any | `name`, `required:"true"`, `secret:"true"` |
| String and text unmarshaler | `minlength`, `maxlength`, `pattern`, and `type` with `text`, `email`, `url`, `tel`, `search`, `password` or `color` |
| String and text unmarshaler, as a date or time | `type:"date"`, `type:"time"` or `type:"datetime-local"`, with `min`, `max` and `step` |
| `time.Time` and `*time.Time` | `type:"date"` or `type:"datetime-local"`, with `min`, `max` and `step` |
| `int`, `int64`, `uint`, `float64` and their pointers | `min`, `max`, `step` with a positive number or `any` |
| `[]string` | `maxitems`, for [more than 256 values](#many-values-in-one-field) |
| A slice of a struct, for [many rows](#forms-with-many-rows) | `name`, `minrows`, `maxrows` |
| `route.File` and `[]route.File` | `accept:"image/png,image/jpeg"` (MIME types or wildcards such as `image/*`), `maxsize:"5MB"` (`B`, `KB`, `MB`, `GB`, `KiB`, `MiB`, `GiB`) |

A checkbox uses `bool`. Absence means false. A `[]string` accepts repeated
keys, from a select, which then gets `multiple`, or from
[a group of checkboxes](#choices-and-hidden-fields). Repeated scalar values
are field errors and unknown fields are ignored. Empty optional numeric
pointers stay nil. Custom text types implement `encoding.TextUnmarshaler`.
Implement `encoding.TextMarshaler` to format their initial control values.
Length checks count UTF-16 code units, as the browser does, so an emoji
counts as 2. A submitted CRLF line break counts once, matching the LF a
textarea counts in the browser. Patterns use Go regexp syntax and match the entire
value. URL checks use Go's URL parser and require an absolute URL. Float
fields default to `step="any"`. A numeric step is measured from `min`, or
zero when absent. Set `min` on a stepped control to keep the browser's
step base consistent when the control displays an initial or submitted value.

A date or time field shows the browser's picker, and the server checks the
format and the limits again:

```go
type Form struct {
    Due    time.Time  `required:"true" type:"date" min:"2026-01-01"`
    Starts *time.Time `type:"datetime-local"`
    Alarm  string     `type:"time" min:"08:00" max:"18:30" step:"900"`
}
```

Write `min` and `max` the way the browser sends the value: `2026-12-31`, `18:30`
or `2026-12-31T18:30`. A `step` counts days for a date and seconds for the others.
Without one, the browser asks for whole days or minutes, and the server does not
check it. For limits that depend on today, use the form's `Validate` method.

### Error messages in other words or languages

Browsers show their own messages, in the visitor's language, for most mistakes. The
server's messages appear when a check runs only there. They are in English. To
change them, set `FormMessage`:

```go
app.Routes(route.Options{
    FormMessage: func(r *http.Request, p route.FormProblem) string {
        if language(r) != "de" {
            return "" // keeps p.Message, the English text
        }
        switch p.Rule {
        case "required":
            return "Bitte ausfüllen."
        case "minlength":
            return "Mindestens " + p.Limit + " Zeichen."
        }
        return "Bitte prüfen."
    },
})
```

`Rule` is the name of the struct tag that the value breaks: `required`, `minlength`,
`maxlength`, `pattern`, `type`, `min`, `max`, `step`, `maxsize`, `accept`, `maxitems`,
`minrows` or `maxrows`. `Limit` is the value of the tag, and `Type` the type of the input, such as
`email` or `date`. The rule is `single` when a field came several times but the form has one
value. [An app in several languages](languages.md) has the rest: addresses, texts and a switch.

Messages that you set with `errs.SetField` stay as they are. To word those in the same
place, report a rule of your own in `Validate` or an action:

```go
func (f Form) Validate(errs *route.FormErrors) {
    if f.End.Before(f.Start) {
        errs.Report(FormFieldNames().End, route.FormProblem{Rule: "order", Message: "Choose a later end."})
    }
}
```

Browsers send no time zone, so a decoded `time.Time` holds the submitted date and
clock time in UTC. To read it in another zone, use
`time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, zone)`.
An initial value shows the clock of its own location, so call `t.In(zone)` first.
An empty optional field leaves a `time.Time` zero and a `*time.Time` nil. Without a
`type` tag, a `time.Time` field expects RFC 3339 text such as
`2026-12-31T18:30:00Z`, which no picker sends.

The server compiler generates the decoder, validator, and control metadata.
The `weft:field={...}` attribute on an input, select, or textarea supplies the
control name, constraints that apply to the element, and error attributes.
It sets the input or textarea value. On a select use
`selected={form.Fields.Choice.HasValue(option)}` on each option. Use
`form.WithInitial(Form{...})` when passing state into a form component to
prefill values from a loader. The submitted form keeps its submitted values
on a 422. `form.Values` holds the decoded struct and
`form.Fields.Foo.Value()` exposes the raw display value, including failed
conversions. Password fields and fields tagged `secret:"true"` have blank
display values and zeroed typed values when rendered. Browsers may show an
empty number control for a submitted value that was never a valid number.

POST runs the layout loaders first so their auth redirects and 404s guard
the action. Keep shared authorization in a layout loader or check it in the
action itself. The router then parses and validates the body. A layout or action error
uses the route's normal redirect or status handling. An action panic uses
the 500 boundary. When built-in validation passes, the router calls the
optional `Validate(errs *route.FormErrors)` method on the form and then the
action if the form is still valid. Use `errs.SetField(handle, message)` and
`errs.Field(handle)` to record and read field messages. Use `errs.SetForm` for
a general error. A handle outside the submitted form sends its message to
`form.Error` if it is empty. Render `form.Error` alongside field errors, as
shown above. A non-nil action error takes precedence. With form errors the
router runs the page loader and renders a buffered 422 with the selected
action's state. The other forms retain their initial state. Successful actions
return nil for a 303 to the same page with the query of `form.URL`, but without
the action selector. Use `route.Redirect(location, http.StatusSeeOther)`
for a different destination. The page loader runs on the follow-up GET.

### Messages after a redirect

To say "Saved." on the page that follows a form, leave a message with `route.Flash`:

```go
func action(r *http.Request, p Params, form Form, errs *route.FormErrors) error {
    if err := save(r.Context(), form); err != nil {
        return err
    }
    route.Flash(r, "success", "Your changes are saved.")
    return nil
}
```

The next page shows it with `route.Flashed`, once:

```go
type Data struct {
    Message route.FlashMessage
}

func load(r *http.Request, _ Params) (Data, error) {
    return Data{Message: route.Flashed(r)}, nil
}

component Page(data Data) {
    <h1>Settings</h1>
    if data.Message.Text != "" {
        <p class={"message-" + data.Message.Kind} role="status">{data.Message.Text}</p>
    }
}
```

- The first argument after the request is a word of your choice for the look, such as
  `success` or `error`.
- A page that does not call `Flashed` leaves the message for the next one, for up to a
  minute. A page loaded ahead of a click does, too.
- The message is lost when the form has errors or the action fails.
- `Flash` also works in `route.weft` handlers and server functions that redirect.
- Show it in the page, or in the innermost layout that all these pages share. With
  [enhanced navigation](navigation.md), a layout that shows a message is replaced, and
  its islands start again.
- After the `<h1>` is a good place: enhanced navigation moves the focus there, so a
  screen reader reads the message next.
- The text travels in a cookie that scripts cannot read, but the visitor can. Up to
  2000 bytes fit.

POST accepts URL-encoded bodies and multipart bodies. For forms without file
fields, the default body limit is 1 MiB and can be set with
`route.Options.MaxFormBytes`; any file part on such a form receives 415. Forms
with `route.File` or `[]route.File` fields allow multipart bodies up to 32 MiB
(set with `route.Options.MaxUploadBytes`) and up to 16 uploaded files per request, while file parts sent for non-file
fields still receive 415. Both encodings allow at most 256 parts or fields, more with
[`maxitems`](#many-values-in-one-field) or [rows](#forms-with-many-rows), and
multipart retains at most 256 KiB of text field names and values. Limits return
413 without reading the rest of the body into memory, malformed bodies return
400, and unsupported content types return 415.

### Many values in one field

Each ticked row of a table is a field of its own in the request. So 300 of them are more
than the 256 fields that a form can have, and the answer is 413. Say with `maxitems` how
many values a `[]string` takes:

```go
type Form struct {
    IDs []string `name:"ids" maxitems:"1000"`
}
```

The form may then have that many fields more. One value too many is an error of that field,
"Enter at most 1000 values.", and the action does not run. The highest `maxitems` is 1000.
Without the tag, only the limits of the whole form apply.

The tag also works on a `[]string` in a [row](#forms-with-many-rows), for each row by
itself. There, `maxitems` times `maxrows` can be at most 10,000, so the 100 rows of a list
without `maxrows` can have 100 values each. The whole form must still fit in
`route.Options.MaxFormBytes`, and a multipart form in the 256 KiB above.

### Choices and hidden fields

Radio buttons, groups of checkboxes and hidden fields take `weft:field` beside a `type`:

```go
type Form struct {
    Ticket string   `required:"true" pattern:"day|week"`
    Days   []string
    Event  string   `required:"true"`
}

component Page(data Data, form FormState) {
    <Booking days={data.Days} form={form.WithInitial(Form{Event: data.EventID})} />
}

component Booking(days []Day, form FormState) {
    <form method="post" action={form.URL}>
        if form.Error != "" {
            <p role="alert">{form.Error}</p>
        }
        <input type="hidden" weft:field={form.Fields.Event}>
        if form.Fields.Event.Error() != "" {
            <p id={form.Fields.Event.ErrorID()} role="alert">{form.Fields.Event.Error()}</p>
        }
        <fieldset>
            <legend>Ticket</legend>
            <label><input type="radio" weft:field={form.Fields.Ticket} value="day"> One day</label>
            <label><input type="radio" weft:field={form.Fields.Ticket} value="week"> The week</label>
            if form.Fields.Ticket.Error() != "" {
                <p id={form.Fields.Ticket.ErrorID()} role="alert">{form.Fields.Ticket.Error()}</p>
            }
        </fieldset>
        <fieldset>
            <legend>Days</legend>
            for _, day := range days {
                <label><input type="checkbox" weft:field={form.Fields.Days} value={day.ID}> {day.Name}</label>
            }
            if form.Fields.Days.Error() != "" {
                <p id={form.Fields.Days.ErrorID()} role="alert">{form.Fields.Days.Error()}</p>
            }
        </fieldset>
        <button type="submit">Book</button>
    </form>
}
```

- Put each group in a `<fieldset>`. Its `<legend>` is the question, which screen readers say
  with each choice. Each choice needs a `<label>` around it.
- Show the error once, in the `<fieldset>` after the choices. Every radio button and checkbox
  of the group points to it.
- A **radio button** needs a `value`. It is checked if the field has this value, and one with
  `value=""` is checked if the field is empty. The field can be text, a number or a time, but
  not a `bool` or a `[]string`.
- A **checkbox with a `value`** is for a `[]string`. A checkbox for a `bool` needs no `type`
  and no `value`: `<input weft:field={form.Fields.News}>`.
- Radio buttons and checkboxes with a `value` get no `id`, as several would have the same one.
  Write your own if you need it.
- A **hidden field** gets its value from the form, so set it with `form.WithInitial`, as above. People
  cannot see or correct it: show its error where it is, and write a message that says
  what to do. A field that is a password or `secret:"true"` cannot be hidden, as its value would
  be in the page.
- `form.Fields.Days.Name()` is the name of a field, for controls that you write yourself. For
  example, a hidden input for each value of a `[]string`:
  `<input type="hidden" name={form.Fields.Days.Name()} value={day.ID}>`.

**Visitors can change every value, also hidden ones and the values of choices.** Check in the
action that the value is one that you offered, and that a record with a hidden ID belongs to the
user. A `pattern` such as `day|week` checks a fixed list of choices.

Rows can have them too. Each [row](#forms-with-many-rows) is a group of its own, and a hidden ID
says which record a row is:

```go
<input type="hidden" weft:field={row.ID}>
```

A new row has an empty ID. The action must check that each other ID belongs to what the user
edits, and that none comes twice. The page that
[edits an invoice](../examples/notes/app/invoices/[id]/page.weft) in the notes example does this.

### Forms with many rows

An invoice has lines, and a survey has questions. Give the form a slice of a struct,
and people can add and remove rows. This works without JavaScript too, and you write
none:

```go
type Line struct {
    Name string `required:"true" maxlength:"80"`
    Qty  int    `required:"true" min:"1"`
    Paid bool
}

type Form struct {
    Customer string `required:"true"`
    Lines    []Line `minrows:"1" maxrows:"50"`
}

component Page(form FormState) {
    <form method="post" action={form.URL}>
        <label for={form.Fields.Customer.ID()}>Customer</label>
        <input weft:field={form.Fields.Customer}>
        for i, row := range form.Fields.Lines.Rows {
            <fieldset>
                <legend>Line {i + 1}</legend>
                <label for={row.Name.ID()}>Product</label>
                <input weft:field={row.Name}>
                if row.Name.Error() != "" {
                    <p id={row.Name.ErrorID()}>{row.Name.Error()}</p>
                }
                <label for={row.Qty.ID()}>Quantity</label>
                <input weft:field={row.Qty}>
                <label><input weft:field={row.Paid}> Paid</label>
                <button weft:remove={row}>Remove line {i + 1}</button>
            </fieldset>
        }
        if form.Fields.Lines.Error() != "" {
            <p id={form.Fields.Lines.ErrorID()}>{form.Fields.Lines.Error()}</p>
        }
        <button weft:add={form.Fields.Lines}>Add line</button>
        <button type="submit">Save</button>
    </form>
}
```

`weft:add` adds an empty row and `weft:remove` takes its row away. Everything else that
people typed stays, and the cursor moves to the new row. Nothing is checked or saved: neither
`Validate` nor the action runs. Enter in a text field still saves the form.

Without JavaScript, the button sends the form and gets the page back with one row more or
less. The answer is a `200`, as nothing is wrong. Layout loaders do run, so that their access
checks hold. Passwords and chosen files are lost then, as browsers do not fill them in again.
This is also so with JavaScript, in the cases where the button still sends the form.

With JavaScript, the browser changes the rows without a request where it can be sure that the
result is the same. Chosen files and passwords in other rows and in the rest of the form then
stay, too. You write nothing for this, but the loop must have this form:

- It is `for i, row := range form.Fields.Lines.Rows`, or with `_` in place of `i`.
- Each row is one element, such as the `<fieldset>` above, without an `if`, a `for`, a
  component or text next to it. In the row, you can use all of them.
- `i` is only there as `{i}`, or as `{i + 1}` up to `{i + 9}`, in text and attributes, or as
  `strconv.Itoa(i + 1)` or `fmt.Sprint(i + 1)`.
- The row has a button with `weft:remove`, and no island, live part, `await` or `{children}`.
- The component does not use the rows elsewhere, such as in `len(form.Fields.Lines.Rows)`.

In all other loops, the button sends the form, as without JavaScript. So it does while the
form shows an error or a message with `role="alert"`, because only the server can take that
away, and when a script has changed the rows so that they no longer look like a new one.

The page has the empty row in a `<template>` after the last row. In CSS, use
`:last-of-type` rather than `:last-child` for the last row, and with Tailwind `gap-4` rather
than `space-y-4` around the rows. If other parts of the page depend on the rows, they change
with the next answer of the server. A [total](#totals-while-people-type) changes at once.

A new form shows `minrows` empty rows, and `form.WithInitial` fills in the rows you have.
The buttons are disabled at the limits, and the server checks them again. Without tags, a
list can be empty and has at most 100 rows. The highest `maxrows` is 1000; the whole form
must also fit in `Options.MaxFormBytes`.

In `Validate` and the action, name the row that a problem belongs to:

```go
for i, line := range form.Lines {
    if soldOut(line.Name) {
        errs.SetField(FormFieldNames().Lines.Row(i).Name, "This product is sold out.")
    }
}
```

`FormFieldNames().Lines.List` is the list as a whole. The rows arrive in the order of the
page, without gaps.

Declare the struct of a row in the same file as the form. Its fields take the same types and
tags as those of a form, but no files and no further rows. It needs one field that is not a
checkbox or a `[]string`, because browsers send nothing for those when they are empty. The same
goes for radio buttons without a choice. If a row has only such fields, add a hidden one, such
as the ID of the row. Give each button its own text, such as "Remove line 2", so that a screen reader can tell them
apart. The [notes example](../examples/notes/app/invoices/page.weft) has a complete page.

### Totals while people type

An invoice shows its total before anyone saves it. Write the total as a Go function, mark it
with `//weft:shared`, and call it in the `weft:calc` of an `<output>`. The server fills in the
result, and the browser computes it again with each key and each new or removed row, without a
request:

```go
package app

import (
    "net/http"
    "strconv"

    "example.com/shop/store"
    "github.com/weftwood/weftwood/route"
)

type Line struct {
    Name  string `required:"true" maxlength:"80"`
    Qty   int    `required:"true" min:"1" max:"1000"`
    Cents int    `required:"true" min:"0" max:"10000000"`
}

type Form struct {
    Lines []Line `minrows:"1" maxrows:"50"`
}

// Total is in cents.
//
//weft:shared
func Total(lines []Line) int {
    sum := 0
    for _, line := range lines {
        sum += line.Qty * line.Cents
    }
    return sum
}

// Dollars writes 123456 as $1234.56.
//
//weft:shared
func Dollars(cents int) string {
    if cents < 0 {
        return "-" + Dollars(-cents)
    }
    rest := strconv.Itoa(cents % 100)
    if len(rest) < 2 {
        rest = "0" + rest
    }
    return "$" + strconv.Itoa(cents/100) + "." + rest
}

// LineTotal is in cents, too.
//
//weft:shared
func LineTotal(line Line) int { return line.Qty * line.Cents }

//weft:shared
func WithTax(cents, percent int) int { return cents + cents*percent/100 }

type Data struct {
    TaxPercent int
}

func load(r *http.Request, _ Params) (Data, error) {
    percent, err := store.TaxPercent(r.Context())
    return Data{TaxPercent: percent}, err
}

func action(r *http.Request, _ Params, form Form, _ *route.FormErrors) error {
    percent, err := store.TaxPercent(r.Context())
    if err != nil {
        return err
    }
    return store.SaveInvoice(r.Context(), form.Lines, WithTax(Total(form.Lines), percent))
}

component Page(data Data, form FormState) {
    <form method="post" action={form.URL}>
        for i, row := range form.Fields.Lines.Rows {
            <fieldset>
                <legend>Line {i + 1}</legend>
                <label for={row.Name.ID()}>Product</label>
                <input weft:field={row.Name}>
                <label for={row.Qty.ID()}>Quantity</label>
                <input weft:field={row.Qty}>
                <label for={row.Cents.ID()}>Price in cents</label>
                <input weft:field={row.Cents}>
                <output weft:calc={Dollars(LineTotal(row.Values))}></output>
                <button weft:remove={row}>Remove line {i + 1}</button>
            </fieldset>
        }
        <button weft:add={form.Fields.Lines}>Add line</button>
        <p>Total: <output weft:calc={Dollars(Total(form.Values.Lines))}></output></p>
        <p>With tax: <output weft:calc={Dollars(WithTax(Total(form.Values.Lines), data.TaxPercent))}></output></p>
        <button type="submit">Save</button>
    </form>
}
```

**Compute the total again on the server**, as the action does here with the same function
and its own tax rate. Never put a total in a hidden field and save that: a visitor can send
any number. Values of the page such as `data.TaxPercent` are in the HTML, so visitors can
read and change them there. A struct goes with all of its exported fields. Pass nothing secret,
such as what you pay for a product.

`weft:calc` takes a call of a shared function, from this package or another one of your
module, or of `min`, `max` or a function of Go that [shared functions can
call](compiler.md#go-functions-in-islands). Its arguments can be:

- `form.Values`, or one field such as `form.Values.Lines`;
- in a loop over the rows of a form, `row.Values`, which is the row as a `Line`, or one field
  such as `row.Values.Qty`;
- a value of the page, as names with dots: `data.TaxPercent`, `data.Shop.Prices`, or
  `product.Cents` in a loop over products. It starts at a parameter of the component, or at a
  variable of a `for`, `if`, `await` or `live` around the output;
- strings, numbers, `true`, `false`, and other such calls.

The result is a string, bool, `int`, `int64` or `float64`, and always shows as text, never as
HTML. What such a function can do is in [Go functions in islands](compiler.md#go-functions-in-islands).

- The function gets what people have typed so far, before any check. A field that is empty or
  not a number is zero, and a number can be negative or far too large.
- Only fields on the page count. If a value from `form.WithInitial` has no field, add a
  hidden one, so that the browser and the action get it, too.
- A new form has no rows in `form.Values` yet, although it shows `minrows` empty ones. A
  function that counts rows should skip those that are empty.
- Secret fields, files, times, pointers and types with their own text format cannot go to the
  function. If the form has one, pass the fields that the function needs.
- `row.Values` equals the row in `form.Values.Lines`. An empty row that is not there yet has
  a `Line` without values. If `Line` has a field with the name `Values`, there is no
  `row.Values`.
- For a row in a component of its own, pass the row: `<LineFields row={row} />` with the
  parameter `row FormLinesRow`. For a form of the package `components`, the type is
  `components.InvoiceFormLinesRow`.
- A value of the page has a type that an [island prop](compiler.md#wire-data) can have, and it
  cannot be a call, an index or a sum. Compute those in `load`. If it is something that browsers
  cannot have, such as an integer beyond 2^53 or text that is not UTF-8, the page fails, as
  for an island.
- A value of the page stays as the server sent it until the page or its [live block](live.md)
  changes. So pass `form` to a component and not `form.Values.Lines`, which would not follow
  what people type.
- In a row with `weft:remove`, a value of the page cannot use `i` or `row`, as the browser
  copies the row. Only `row.Values` can differ there.
- If the function fails in the browser, such as with an integer beyond 2^53, the output is
  empty. If it panics on the server, such as in a division by zero, the page fails like any other.
- When a script of yours sets a field, it must send an `input` event for the total to follow.
- Without JavaScript, the total is that of the last answer of the server.

The output needs the generated route table of [file-based routes](#pages-layouts-and-metadata). In an
app without them, it keeps the text from the server.

### One form on several pages

A page for a new invoice and one for an existing invoice often have the same form. Write
it once, in a package outside the routes directory such as `components`, with
`//weft:form` directly above the struct. Its name ends in `Form`:

```go
// components/invoice_form.weft
package components

import "github.com/weftwood/weftwood/route"

type Line struct {
    Description string `required:"true"`
    Qty         int    `required:"true" min:"1"`
}

//weft:form
type InvoiceForm struct {
    Number string `required:"true" maxlength:"20"`
    Lines  []Line `minrows:"1"`
}

func (f InvoiceForm) Validate(errs *route.FormErrors) {
    if f.Number == "0" {
        errs.SetField(InvoiceFormFieldNames().Number, "Enter a number above 0.")
    }
}

component InvoiceFields(Form InvoiceFormState) {
    if Form.Error != "" {
        <p role="alert">{Form.Error}</p>
    }
    <label for={Form.Fields.Number.ID()}>Number</label>
    <input weft:field={Form.Fields.Number}>
    if Form.Fields.Number.Error() != "" {
        <p id={Form.Fields.Number.ErrorID()}>{Form.Fields.Number.Error()}</p>
    }
    for i, row := range Form.Fields.Lines.Rows {
        <fieldset>
            <legend>Line {i + 1}</legend>
            <label for={row.Description.ID()}>Description</label>
            <input weft:field={row.Description}>
            if row.Description.Error() != "" {
                <p id={row.Description.ErrorID()}>{row.Description.Error()}</p>
            }
            <label for={row.Qty.ID()}>Quantity</label>
            <input weft:field={row.Qty}>
            if row.Qty.Error() != "" {
                <p id={row.Qty.ErrorID()}>{row.Qty.Error()}</p>
            }
            <button weft:remove={row}>Remove line {i + 1}</button>
        </fieldset>
    }
    if Form.Fields.Lines.Error() != "" {
        <p id={Form.Fields.Lines.ErrorID()}>{Form.Fields.Lines.Error()}</p>
    }
    <button weft:add={Form.Fields.Lines}>Add line</button>
    <button type="submit">Save</button>
}
```

The prop `Form` starts with an uppercase letter, because pages in another package set it.

Each page names the form with `=`, and has its own action. Here `invoices` is a package of
your app that stores them:

```go
// app/invoices/new/page.weft
package app

import (
    "net/http"

    ui "example.com/shop/components"
    "example.com/shop/invoices"
    "github.com/weftwood/weftwood/route"
)

type Form = ui.InvoiceForm

func action(r *http.Request, _ Params, form Form, errs *route.FormErrors) error {
    id, err := invoices.Create(r.Context(), form)
    if err == invoices.ErrNumberTaken {
        errs.SetField(FormFieldNames().Number, "Another invoice has this number.")
        return nil
    }
    if err != nil {
        return err
    }
    return route.Redirect(Path.InvoicesByID(id), http.StatusSeeOther)
}

component Page(form FormState) {
    <h1>New invoice</h1>
    <form method="post" action={form.URL} enctype={form.Enctype}>
        <ui.InvoiceFields Form={form} />
    </form>
}
```

The other page fills in what is stored:

```go
// app/invoices/[id]/page.weft
package app

import (
    "net/http"

    ui "example.com/shop/components"
    "example.com/shop/invoices"
    "github.com/weftwood/weftwood/route"
)

type Form = ui.InvoiceForm

type Data struct{ Invoice Form }

func load(r *http.Request, p Params) (Data, error) {
    invoice, err := invoices.Find(r.Context(), p.ID)
    return Data{invoice}, err
}

func action(r *http.Request, p Params, form Form, _ *route.FormErrors) error {
    return invoices.Save(r.Context(), p.ID, form)
}

component Page(data Data, form FormState) {
    <h1>Invoice {data.Invoice.Number}</h1>
    <form method="post" action={form.URL} enctype={form.Enctype}>
        <ui.InvoiceFields Form={form.WithInitial(data.Invoice)} />
    </form>
}
```

- In the package of the form, the generated names start with its name: `InvoiceFormState`
  and `InvoiceFormFieldNames()`. In a page they are `FormState` and `FormFieldNames()`, as
  for any form.
- `Validate` belongs next to the struct. It runs on every page, before the action.
- A named action works the same way: `actionCreate` with `type CreateForm = ui.InvoiceForm`.
  Two actions of a page can have the same form. Each keeps its own values and errors.
- A file can have several forms. Put `//weft:form` above each one. The struct of a row goes
  in the same file.

### File uploads

Use `route.File` for a single file input and `[]route.File` for `multiple`.
Set `enctype={form.Enctype}` on `<form>` — generated form state sets
`form.Enctype` to `"multipart/form-data"` when the form has file fields and
`"application/x-www-form-urlencoded"` otherwise. `<input weft:field={...}>`
emits `type="file"`, `accept`, `required`, and `multiple` automatically and
never echoes a file value on a 422 re-render (text fields still keep their
submitted values). With [enhanced navigation](navigation.md#chosen-files), chosen files stay
after a mistake in another field. They are lost in the field that has the error itself,
without JavaScript, and when `weft:add` or `weft:remove` sends the form.

`route.File` exposes:

- `Name`: the client filename sanitized for display only (path separators,
  control characters, and BiDi overrides removed; never use it as a filesystem
  path)
- `Size`: uploaded size in bytes
- `ContentType`: lowercase `type/subtype` sniffed from the leading bytes with
  `http.DetectContentType`
- `ClientContentType`: the client's `Content-Type` header for reference only
  (never trusted for validation)
- `Empty() bool`, `Open() (io.ReadCloser, error)`, and `Bytes() ([]byte, error)`

An empty file part (no file selected in the browser) is treated as absent, and
a URL-encoded POST to a form with a required file field produces a normal 422
field error. `accept` validates against the sniffed `ContentType`, not the
client header. Uploaded files up to 64 KiB are spooled in memory; larger files
spill to a temporary file created with `os.CreateTemp` and removed
automatically when the request ends, including on validation failures, action
errors, and panics. Copy any file contents you want to keep before the action
returns.

Wrap the routes with `http.NewCrossOriginProtection().Handler(handler)`
to protect actions from cross-origin form submissions. See the create,
edit, delete, and image upload flows in the
[notes example](../examples/notes/app/notes/page.weft) and
[attachments example](../examples/notes/app/attachments/page.weft).

## Files, JSON and webhooks

A `route.weft` file answers a URL without a page, like `route.ts` in Next.js. It has one
Go function for each HTTP method. This one is `app/notes/export.csv/route.weft`:

```go
package app

import (
    "encoding/csv"
    "net/http"
)

func GET(w http.ResponseWriter, r *http.Request, _ Params) error {
    w.Header().Set("Content-Type", "text/csv; charset=utf-8")
    w.Header().Set("Content-Disposition", `attachment; filename="notes.csv"`)
    out := csv.NewWriter(w)
    for _, note := range notesOf(r) {
        if err := out.Write([]string{note.ID, note.Title}); err != nil {
            return err
        }
    }
    out.Flush()
    return out.Error()
}
```

Link to it like to a page, and tell the browser that it is a file:

```weft
<a href={Path.NotesExportCsv()} download>Download all notes</a>
```

- The functions are `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE` and `OPTIONS`. `GET`
  also answers `HEAD`, and other methods get a 405.
- **The layouts above the file run first**, as they do for pages and actions. A layout that
  asks people to sign in guards the files, too, and values it shares with
  [`route.Key`](#passing-data-from-layouts) are there. For a URL that needs no sign-in, put
  the file outside the group with that layout.
- A directory has either a `page.weft` or a `route.weft`.
- `w` is an ordinary `http.ResponseWriter`, so `http.ServeContent`, `http.ServeFile`,
  flushing for server-sent events, and libraries for WebSockets work.

Return errors as in a loader: `route.NotFound()`, `route.Status(code)`, `route.Redirect(...)`,
or any other error for a 500. If nothing has been written yet, a browser that asked for a page
sees the nearest `not-found.weft` or `error.weft`, and a program gets one line of text. After
that the status can no longer change, so the router reports the error and breaks the
connection. A download then fails, instead of looking complete. A function that returns `nil`
and writes nothing answers with a 204.

`route.Header` and `route.SetCookie` work here, too. What the function sets with
`w.Header()` wins. Answers to `GET` get `Cache-Control: private, no-cache` and others
`no-store`, unless you [choose something else](caching.md).

### JSON

`route.JSON` writes a value, and `route.ReadJSON` reads one from the request:

```go
func GET(w http.ResponseWriter, r *http.Request, p Params) error {
    note, ok := findNote(r, p.ID)
    if !ok {
        return route.NotFound()
    }
    return route.JSON(w, http.StatusOK, note)
}

func PUT(w http.ResponseWriter, r *http.Request, p Params) error {
    var change NoteChange
    if err := route.ReadJSON(r, &change); err != nil {
        return err // 400, 413 or 415
    }
    ...
}
```

Answers to `GET` get an `ETag` and are compressed, as pages are. `ReadJSON` accepts only
requests that say they are JSON, which a form on another site cannot do.

This is for other programs, such as a phone app. The pages of this app do not need it: use a
loader and an [action](#forms-and-actions), or let an island
[call a Go function](compiler.md#calling-the-server).

### Webhooks

A webhook is a `POST` from another service, which has no session. Put the file outside
layouts that ask for one, such as `app/hooks/payments/route.weft`, and check the signature
of the exact bytes that arrived. How it is made differs between services:

```go
func POST(w http.ResponseWriter, r *http.Request, _ Params) error {
    body, err := io.ReadAll(r.Body)
    if err != nil {
        return err
    }
    mac := hmac.New(sha256.New, []byte(os.Getenv("PAYMENTS_SECRET")))
    mac.Write(body)
    signature, err := hex.DecodeString(r.Header.Get("X-Signature"))
    if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
        return route.Status(http.StatusUnauthorized)
    }
    var event Event
    if err := json.Unmarshal(body, &event); err != nil {
        return route.Status(http.StatusBadRequest)
    }
    return handle(r.Context(), event) // nil answers 204
}
```

Services send an event again when the answer is late or an error, so make handling it twice
harmless, and give slow work to a [job](jobs.md). `http.NewCrossOriginProtection` lets
webhooks through, because it only stops requests from browsers.

The body can have `Options.MaxFormBytes`, which is 1 MiB if you do not set it. Reading more
fails, and returning that error answers 413. A function that takes larger files calls
`route.MaxBody(r, 50<<20)` before it reads.

## Typed links

Use `app.Path.NotesByID(id)` from another Go package and `Path.NotesByID(id)`
inside the routes package. Both return `string`, which the compiler sends
through the existing `render.SafeURL` and HTML-escaping sink in URL
attributes.

Method names read like the URL. Static segments are split at `-`, `_`, `.`
and `~` and capitalized, so `/sign-in` is `Path.SignIn()` and `/api_v2` is
`Path.APIV2()`. A parameter adds `By` and its field name, with a `Parts`
suffix for a catch-all. For example, `Path.Root()`,
`Path.NotesByID("welcome")`, `Path.UsersByUserIDPostsByPostID(userID, postID)`
and `Path.DocsBySlugParts("guide", "links")`. Arguments are named after the
parameters. Readable names can collide, as `/sign-in` and `/sign_in` do, and
`weft gen` reports such a collision with WEFT0018 so you can rename one
segment. See `routes_weft.go` for the complete API. Renaming a URL segment or parameter or removing a page removes
its old builder and breaks its callers at compile time. Moving a page into a
group preserves its URL and link API. Pages with a `Query` also have a link
[with values](#values-in-the-address), such as `Path.InvoicesWith(q)`.

Builders use `url.PathEscape` on each parameter or catch-all segment. Builders
return an empty string for an empty segment or an empty catch-all. Single and
double dots are emitted as `%2E` and `%2E%2E` so raw HTTP clients can round-trip
them as data. Browsers normalize even escaped dot-only segments during URL
parsing. Use another identifier representation for dot-only keys in links
intended for browser navigation.

## Route islands and tooling

Declare an island in the route file that uses it. For one that several pages
use, make a package beside the routes, such as `components/`, and call it like
any other component of a package:

```weft
package app

import "example.com/shop/components"

component Page() {
	<components.Counter Start={3} />
}
```

There is nothing to register. The generator gives each route file with islands
its own browser entry, and adds the islands of other packages that the file can
reach. It follows names from file to file through the app's Go module, so an
island inside a component, a Go helper or another route file counts too. A page
loads the islands of the files it needs, not of the whole package. Put each
large island in its own `.weft` file to keep pages small.

Two limits apply. Islands of different packages that pages use need different
names; `weft gen` reports a clash. And the generator cannot see a component that
`main` hands to the routes at run time, or one from another Go module. For the
first, mention the component in the route file, as in `var _ = parts.Banner`.
Copy a component of another module into the app.

`.weft` files in the routes directory must be named `page`, `route`, `layout`,
`not-found` or `error`. The router includes
entries for the rendered layout chain and the selected page or status
component, followed by one startup module. The build splits the runtime and
other shared imports and emits modulepreloads only for the selected entries.
The island-free parts of the tree need no JavaScript, unless the app turns on
[enhanced navigation](navigation.md), which adds one small module to every page
and swaps pages in place while keeping unchanged layouts and their islands.

Asset selection is per source file. Islands that a route file can reach belong
to that stage's entry, including when a markup branch skips an island. For a
handwritten shared or deferred entry, use the regular `js` config and
`route.Options.Scripts` to supply any shared eager modules. `route.Options.Styles`
lists the stylesheet entry names.

A routed `weft.json` can omit `js` and `css`. The `weft-route-` prefix is
reserved for generated entries. Commit the generated root Go files, sibling
TypeScript and asset output. `weft gen` prunes orphaned route files and
`weft gen -check` reports stale or orphaned output without writing.
`weft build -check` verifies the compiled assets as well. As you add, rename,
or delete route directories and files, `weft dev` rebuilds the route table
and refreshes the browser. Running generation from an individual route
directory still generates the complete owning routes package.

## List the routes

`weft routes` lists the pages and `route.weft` files of an app, and writes nothing:

```text
PATH         METHODS        ACTIONS         LAYOUTS                                  FILE
/            GET,HEAD       -               layout.weft                              page.weft
/notes/[id]  GET,HEAD,POST  default,delete  layout.weft -> (auth)/layout.weft(load)  (auth)/notes/[id]/page.weft
```

The layouts go from the outside in. `(load)` marks one with a `load`, which runs before the
page, its actions and its files, and can [send people to sign in](auth.md). Whether it does is
in its code, which the list does not read. It also leaves out the
[server functions](compiler.md#calling-the-server) of islands.

`weft routes -json` has the same and more for other programs. Both take the folder of an app as
an argument.
