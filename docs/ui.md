# Weftwood UI kit

The UI kit is a copy-in registry of Weftwood components. The application owns
the installed source and can customize it. Run the gallery to try every
component in light and dark and submit a native form.

```sh
go run ./examples/ui-gallery
# http://127.0.0.1:8080
```

## Install and maintain components

From your app directory, with the `weft` CLI installed:

```sh
weft add button input label textarea select card badge alert checkbox switch dialog tabs tooltip combobox table date-picker theme-toggle
weft build
weft diff
weft diff combobox
weft update
weft update input
```

Use `-dir path/to/app` before the component names to target an app from
another directory. For example, from the Weftwood repository root run
`go run ./cmd/weft add -dir examples/ui-gallery button`.

- `add` copies the named components and their dependencies into
  `components/`. The directory is a Go package. Each component includes the
  shared theme and its MIT license. Input, Textarea and Select also install FieldError.
  Recipes such as `weft add auth` can also install route files into the app's
  routes directory (see [auth.md](auth.md)), and `weft add email` fills an
  `emails/` package (see [mail.md](mail.md)). A rerun preserves tracked files
  and reports collisions with differing untracked files.
- `diff` prints registry-to-local unified diffs for all installed components
  or a named component and its dependencies. A reported difference is
  successful output.
- `update` compares each local file with its recorded installation hash.
  It installs new files and refreshes unchanged ones. A modified or missing
  tracked file stays in place and causes a nonzero exit status. An update can
  apply other files in the same run. Review changes with `weft diff` and merge
  any customizations by hand.
- The files of the registry are formatted, so [`weft fmt`](compiler.md#format) does
  not change them. If you have older copies, run `weft update` before `weft fmt`,
  which would count as a change of yours.
- Commit `weft-ui.lock.json` beside the copied source and the generated build
  output. The lock records the last applied registry version and each file's
  baseline SHA-256, registry version, source path and license. Per-file versions
  track partial updates.

The sources are embedded in the CLI. The kit has original Weftwood source
under MIT, with no vendored widget, animation package, or runtime dependency.
The workbench and gallery builds need Go and standalone Tailwind v4.3.5.
The repository's [build guide](build.md#tailwind-css-v4) describes the CLI pin.

## Styles and server-selected theme

Enable Tailwind for an app's main CSS entry in `weft.json` and add these
imports. Use `@source` for directories containing the app's markup.

```css
@import "tailwindcss" source(none);
@import "./components/ui.css";
@source "./app";
@source "./components";
```

The stylesheet defines shadcn-style OKLCH variables such as
`--ui-background`, `--ui-card`, `--ui-border` and `--ui-primary`. Use them
directly or via Tailwind utilities such as `bg-ui-background` and
`text-ui-foreground`. The light and dark values use the element's color
scheme, so an explicit `data-theme` on a section can preview another theme.
Dialogs and tooltips have a short entrance animation, which visitors who
ask for reduced motion do not get.

### Change the look

The kit is quiet on purpose: grays, and one accent color that marks what is
selected, what has the focus and the main button. To make it yours, set the
variables after the imports. These two change most of it:

```css
:root {
  --ui-primary: light-dark(oklch(0.45 0.13 155), oklch(0.82 0.12 155));
  --ui-radius: .75rem;
}
```

Text needs a contrast of 4.5:1 with what is behind it, and the edge of a field
3:1. The kit's own colors have that in light and dark.

A few habits keep pages calm:

- One main button for each view. Use `outline` or `ghost` for the others, and
  `destructive` only for the button that deletes something.
- A link that acts as a button takes the class: `<a class="ui-button" href="/signup">`.
- Separate the rows of a list with lines or space, and do not put a Card in a Card.
- An empty list says what to do next.

When a form takes longer than 120 ms to send, its submit button shows a spinner in place
of the text. This needs [enhanced navigation](navigation.md#pending-state), and no code in
your app.

On touch screens, controls grow to 44 pixels and fields use 16 pixel text, so that
iPhones do not zoom in.

For a routed app, read `route.ThemeFromRequest(r)` in the root layout loader
and render its value on `<html data-theme={string(data)}>`. Include the
stylesheet in the document head. Pages are private by default, so shared caches
do not mix up the themes of visitors. A missing or invalid
`weft-theme` cookie defaults to `system`. The stylesheet follows
`prefers-color-scheme` for System. The browser has the selected theme in the
initial document and a render-blocking stylesheet for the first paint.
[Gallery layout](../examples/ui-gallery/app/layout.weft).

Mount `route.ThemeHandler("/")` at `/theme` inside the app's
`http.NewCrossOriginProtection()` wrapper and render
`<ThemeToggle Action="/theme" Theme={data} />`. The form posts the selected
value, sets a same-site, HTTP-only cookie, and follows a 303 redirect to
the app-supplied URL. The server sets Secure on HTTPS requests.
[Gallery handler](../examples/ui-gallery/main.go).

## Components

Render the component tags within the `components` package or call their
generated Go functions with the corresponding `Props` struct. A routed
template can expose a copied component under a local name with
`var Input = components.Input` and `type InputProps = components.InputProps`.
The gallery uses that approach to call composed components from its page
and layout.

| Component | Props and behavior |
| --- | --- |
| Button | `Type`, `Variant`, `Disabled`, and child content. Defaults to `type="button"`. Variants are `secondary`, `outline`, `ghost` and `destructive`. |
| Input | `Field render.FormField`, `Placeholder`, `Autocomplete`, and `Disabled`. Renders the bound field and its server error. |
| Label | `For` links child content to the input ID. |
| Textarea | `Field render.FormField`, `Placeholder`, and `Disabled`. Renders the bound field and its server error. |
| Select | `Field render.FormField`, `Options []SelectOption`, `Placeholder`, and `Disabled`. Selects the field's value and renders its server error. |
| Card | Wraps child content in a styled surface. The child content supplies section headings when appropriate. |
| Badge | `Variant` and child content. Variants include `secondary` and `outline`. |
| Alert | `Kind` (`success`, `warning`, `error` or `info`), `Title`, and child content. Its sign is hidden from screen readers. |
| Checkbox | `ID`, `Name`, `Checked`, `Disabled`, and a child label. Submits `on` when checked. |
| Switch | Same props and form behavior as Checkbox, with `role="switch"`. |
| Dialog | `ID`, `Title`, `Trigger`, and child content. Uses declarative `commandfor` buttons and native modal focus handling. |
| Tabs, Tab | `Tabs` takes a `Label` for the group. Each `Tab` in it takes `Group`, `Title`, `Open`, and its panel as child content. |
| Tooltip | `ID`, `Label`, and child content. A small button that explains something. |
| Combobox | `ID`, `Name`, `Label`, `Options []string`, plus optional `Value` and `Error`. `DatalistID` and `ErrorID` can override the generated IDs. |
| Table, SortHeader, Pagination | `Table` takes `Label` and wraps your `<thead>` and `<tbody>` in a focusable scroll region. `SortHeader` takes `Column`, `Sort`, `Dir`, `Base`, `Query`, and `Numeric`. `Pagination` takes `Page`, `Total`, `Base`, `Query`, and `Label`. |
| DatePicker | `Field render.FormField`, `Disabled`, and optional `Locale DateLocale`. Renders a bound date input with a lazy calendar popover on desktop. |
| ThemeToggle | `Action` and `Theme route.Theme` render a native POST form. |

Give Dialog, Tooltip and Combobox distinct ID bases within a document. Combobox
option values should be unique.

Dialog works without JavaScript. Browsers with
[command buttons](https://developer.mozilla.org/en-US/docs/Web/API/Invoker_Commands_API#browser_compatibility)
(Chrome 135, Firefox 144, Safari 26.2) open it as a modal dialog. Escape closes it, and
so does a click outside in browsers with
[`closedby`](https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Elements/dialog#browser_compatibility).
Remove `closedby="any"` from your copy if a stray click must not close it. Older browsers, from
Chrome 114, Firefox 125 and Safari 17, open it as a
[popover](https://developer.mozilla.org/en-US/docs/Web/API/Popover_API): it looks
the same, but the page behind it can still be reached with the keyboard.

A Select is a native `<select>`. On computers, browsers with
[customizable selects](https://developer.mozilla.org/en-US/docs/Learn_web_development/Extensions/Forms/Customizable_select)
show the open list in the kit's style too. Phones and other browsers show their own list.

### Alerts, tabs and tooltips

An Alert takes the kinds of [`route.Flash`](routing.md#messages-after-a-redirect), so a
message after a redirect needs one line in the layout or page:

```weft
if data.Message.Text != "" {
	<Alert Kind={data.Message.Kind}>{data.Message.Text}</Alert>
}
```

Tabs are `<details>` elements that share a name, so the browser closes one when another
opens, without JavaScript. The page has every panel, and `Open` marks the first one to show:

```weft
<Tabs Label="Install">
	<Tab Group="install" Title="Go" Open>
		<p>Run <code>go install</code>.</p>
	</Tab>
	<Tab Group="install" Title="Docker">
		<p>Run <code>docker pull</code>.</p>
	</Tab>
</Tabs>
```

`Group` has to be unique in the page. Screen readers announce each title as a button that
opens a section. Browsers that cannot place the titles in a row (before Chrome 131,
Firefox 143 and Safari 18.4) show the sections below each other. For parts of a page that
should have their own address, use links and [nested layouts](routing.md#pages-layouts-and-metadata) instead.

A Tooltip opens when its button is pressed, which also works on a phone, and closes with
Escape or a press outside it. Chrome 142 and later open it for the mouse and the keyboard
focus too. Browsers without
[anchor positioning](https://developer.mozilla.org/en-US/docs/Web/CSS/Guides/Anchor_positioning)
show it in the middle of the window. Put anything that people need in the page itself.

### Tables

`Table` wraps a native `<table>` in a horizontally scrollable region that keyboard users
can focus. The server sorts and pages through plain links, so tables need no JavaScript,
can be bookmarked, and update in place with [enhanced navigation](navigation.md).

Use `TableSort` and `TablePage` in your loader to read `sort`, `dir`, and `page` safely.
Give numeric columns `Numeric` on `SortHeader` and `class="ui-num"` on their cells so
numbers line up at the end. When there are no rows, tell people what to do next in plain
markup:

```weft
<Table Label="Orders">
	<thead>
		<tr>
			<SortHeader Column="name" Sort={data.Sort} Dir={data.Dir} Base="/orders" Query={data.Query}>Customer</SortHeader>
			<SortHeader Column="amount" Sort={data.Sort} Dir={data.Dir} Base="/orders" Query={data.Query} Numeric>Amount</SortHeader>
		</tr>
	</thead>
	<tbody>
		if len(data.Rows) == 0 {
			<tr>
				<td colspan="2">No orders yet. <a href="/orders/new">Create the first order</a>.</td>
			</tr>
		} else {
			for _, row := range data.Rows {
				<tr>
					<td>{row.Customer}</td>
					<td class="ui-num">{row.Amount}</td>
				</tr>
			}
		}
	</tbody>
</Table>
<Pagination Page={data.Page} Total={data.TotalPages} Base="/orders" Query={data.Query} Label="Orders pages" />
```

Clicking an active `SortHeader` flips the direction, keeps filter parameters in `Query`,
and returns to page 1. `Pagination` keeps the same parameters, marks the current page with
`aria-current="page"`, and renders plain text where there is no previous or next page.

### Dates

`DatePicker` renders a native `<input type="date">` bound with `weft:field` and its
`FieldError`. Declare a `time.Time`, `*time.Time`, or `string` field with `type:"date"`
and optional `min` and `max` tags in your [form struct](routing.md#forms-and-actions):

```go
type Form struct {
	Due time.Time `required:"true" type:"date" min:"2026-01-01" max:"2026-12-31"`
}
```

```weft
<Label For={form.Fields.Due.ID()}>Due date</Label>
<DatePicker Field={form.Fields.Due} />
```

On desktop browsers with JavaScript enabled, a calendar button opens a popover following
the [WAI-ARIA date picker dialog pattern](https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/examples/datepicker-dialog/).
Its script loads on first interaction without losing the first click. Typing into the
native input keeps working, and the calendar writes back to it and dispatches `input` and
`change` events. Without JavaScript, in browsers without the
[`scripting`](https://developer.mozilla.org/en-US/docs/Web/CSS/@media/scripting) media
feature (before Chrome 120, Firefox 113, Safari 17), or on touch screens, the browser's
own picker stays in place. Browsers without
[anchor positioning](https://developer.mozilla.org/en-US/docs/Web/CSS/Guides/Anchor_positioning)
and `anchor-scope` (before Chrome 131, Firefox 147, Safari 26) center the popover in the
window.

Pass `Locale` (`DateLocale`) to supply month names, weekday names (Sunday first), button
labels, or a different first day of the week (`1` for Monday through `7` for Sunday). The
default is English with Monday first.

### Typed form fields

Pass the generated field as a regular typed prop and keep `weft:field` on
the native element inside the copied component.

```go
<Label For={form.Fields.Email.ID()}>Email</Label>
<Input Field={form.Fields.Email} Autocomplete="email" />
<Textarea Field={form.Fields.Notes} />
<Label For={form.Fields.Country.ID()}>Country</Label>
<Select Field={form.Fields.Country} Options={countries} Placeholder="Choose a country" />
```

Here `countries` is a `[]SelectOption{{"fr", "France"}, {"jp", "Japan"}}`. Browsers can send
any value, so check in the action that it is one of the options.

The compiler gives the inner control its value, ID, name, applicable constraints,
and error attributes. FieldError renders the message at the ID referenced by
`aria-describedby`. The same path handles initial values and 422 responses.
The directive itself is native-element syntax. Use `Field={...}` on the
component call because component attributes must be Go prop identifiers.
[Gallery form](../examples/ui-gallery/components/gallery.weft),
[route form binding](routing.md#forms-and-actions).

### Enhance a Combobox

The server emits a text field and datalist for native use even if the module
is unavailable. Bundle the optional adapter as an external ES module.
For eager mounting, your entry can use:

```typescript
import { mountCombobox } from "../components/combobox.ts";

for (const widget of document.querySelectorAll<HTMLElement>("[data-ui-combobox]")) {
  mountCombobox(widget);
}
```

The adapter manages the listbox with DOM attributes and text properties.
It keeps DOM focus on the input, filters suggestions, navigates with
up/down arrows, accepts with Enter and dismisses with Escape. Text editing
keys retain their native behavior. Composition events defer filtering until
the IME commit. The live region announces result counts and selected values.
Without a selection the typed value remains available to the server for
validation. [WAI-ARIA combobox keyboard pattern](https://www.w3.org/WAI/ARIA/apg/patterns/combobox/).

`mountCombobox` returns a cleanup function that restores the native datalist.
The workbench calls it from an interaction island to keep the adapter out of
the eager bundle. Its eager entry records composition state so activation can
adopt text and focus in the middle of a deferred load.
[Workbench island entry](../examples/workbench/client/combobox.js).

## Development checks

```sh
go run ./cmd/weft build -check ./examples/workbench ./examples/ui-gallery
go test ./examples/workbench ./examples/ui-gallery -run E2E -v
```

Set `CHROME_PATH` if Chrome is installed in a nonstandard location. The
gallery checks the first rendered theme, no-JS theme and form submissions,
modal focus return, tabs, tooltips, accessible 422 errors, and Japanese IME input. The
workbench checks native behavior while its deferred module loads and when
the load fails, keyboard selection, and focus across board updates.
