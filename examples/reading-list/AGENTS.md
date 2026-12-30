# Working on reading-list

This is a [Weftwood](https://github.com/weftwood/weftwood) app: Go on the server, with
`.weft` files for pages and components. `.weft` looks like JSX but is not. Expressions
are Go, and there is no React.

## Commands

```sh
go tool weft check                 # after every edit: all errors, by file and line
go tool weft fmt                   # formats .weft files; gofmt is for .go files
go tool weft test                  # before you finish: writes generated files, runs tests
go tool weft docs                  # guides for this version
go tool weft docs routing forms    # one section
go tool weft docs file uploads     # search
```

Do not edit `*_weft.go`, `*_weft.client.ts` or `webassets/`. `weft build` and `weft test` write them.
Commit them with your change.

## Pages

`app/notes/[id]/page.weft` is `/notes/{id}`. The same directory can have `layout.weft`,
`error.weft` and `not-found.weft`. A `route.weft` in place of `page.weft` answers without a
page, for downloads, JSON and webhooks: `go tool weft docs routing files`. No other `.weft`
files go in `app/`: components belong in `components/`.

Give public pages a `Title`, a description and a `Canonical` in `route.Metadata`, and set
`Image` in the root layout for link previews: `go tool weft docs routing link previews`.

```weft app/notes/[id]/page.weft
package app

import (
	"net/http"
	"strconv"

	"github.com/weftwood/weftwood/route"

	"reading-list/components"
)

type Data struct {
	Title string
	Tags  []string
	Score float64
}

func load(r *http.Request, p Params) (Data, error) {
	if p.ID == "missing" {
		return Data{}, route.NotFound()
	}
	return Data{Title: "Note " + p.ID, Tags: []string{"go"}, Score: 0.5}, nil
}

component Page(data Data) {
	<h1>{data.Title}</h1>
	<p>{strconv.FormatFloat(data.Score, 'f', 1, 64)}</p>
	if len(data.Tags) == 0 {
		<p>No tags</p>
	} else {
		<ul>
			for _, tag := range data.Tags {
				<li>{tag}</li>
			}
		</ul>
	}
	<components.Stepper Start={1} Label="Copies" />
}
```

- `if` and `for` start on their own line. There is no `&&`, `?:` or `.map()` in markup.
- `{x}` shows strings and integers. Convert other types first.
- HTML attribute names: `class`, `for`. `style` cannot be dynamic.
- Components start with an uppercase letter. Their body is `{children}`.
- Forms: a `Form` struct with tags, a `func action`, and a `form FormState` prop. See
  `app/messages/page.weft` and `go tool weft docs routing forms`.

## Interactive parts

Only an `island component` runs in the browser. It takes one struct with `json` tags,
which is sent to the browser, so never put secrets in it.

```weft components/stepper.weft
package components

type StepperProps struct {
	Start int    `json:"start"`
	Label string `json:"label"`
}

island component Stepper(props StepperProps) {
	state count = props.Start
	computed many = count > 9
	<script lang="ts">
		const add = () => count.update((n) => n + 1)
	</script>
	<div>
		<button type="button" on:click={add}>{props.Label}: {count}</button>
		if many {
			<p>That is a lot.</p>
		}
	</div>
}
```

- In the script, read state with `count()` and write it with `count.set(value)` or
  `count.update(fn)`. In markup, write `{count}`.
- A list in an island needs a key: `for _, task := range tasks key={task.ID} {`.
- An island's expressions can call your Go functions that are marked `//weft:shared`.
  Do not write the same rule again in TypeScript.
- To ask the server something from a script, do not write `fetch`. Mark a Go function
  `//weft:server`, `func Find(r *http.Request, text string) ([]Note, error)`, put
  `server find = Find` beside the island's state, and call `await find(text)`. Check in
  the function what the person may do: anyone can call it.
- An island that is far down the page or needs a large package gets `weft:load`:
  `<Chart Points={data.Sales} weft:load="visible" />`. Its code then loads on scroll. Give
  it its own file.
- Prefer links and forms to an island. They work without JavaScript and navigate fast.

## Tests

Test pages, forms and islands with `webtest`, as in `main_test.go`. It finds things by the
words a person sees and needs no browser and no mocks. Do not add Playwright or jsdom.

```go
page := webtest.Open(t, newHandler(), "/messages")
page.Fill("Name", "Ada")
page.Click("Send")
page.Within("li", "Ada").See("Hello")
```

When a step fails, its message lists what is on the page. See `go tool weft docs testing`.

## Rules

- Pages run under a strict Content-Security-Policy: no inline scripts, inline styles or
  event attributes.
- Before you add a Go module or an npm package, check if `go tool weft docs` covers the
  need: login, SQL queries, database migrations, email, jobs, rate limits and
  streaming are built in.
