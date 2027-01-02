# Changelog

Before 1.0, a minor version (0.1 to 0.2) may break APIs. Each entry says what to
change.

## Unreleased

**New**

- Tests of pages have [`page.Forward()` and `page.Reload()`](docs/testing.md#visitors-and-links-from-emails),
  `page.Cookie(name)`, which sees `HttpOnly` cookies too, and `webtest.WithHeader(name, value)`,
  such as for `Accept-Language`.
- The email preview of `weft dev` shows the [images in a message](docs/mail.md#images-in-the-message).
  Files that it does not show stay in the list of attachments.
- [`query.Tx`](docs/database.md#transactions) runs a function in a transaction, and rolls back
  after an error or panic. `query.TxRetry` also runs it again after a deadlock or another conflict
  with a transaction that ran at the same time.
- Background jobs: [`EnqueueMany`](docs/jobs.md#add-a-job) adds many jobs of one kind at once, and
  [`ReviveDead` and `DiscardDead`](docs/jobs.md#failures) run or delete all dead jobs of a kind.

## v0.14.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.14.0`, `weft update` and
`weft build`, and deploy your app again. Your code needs no changes, unless `weft build` now
reports one of the mistakes in the last item.

**New**

- A [list with filters](docs/database.md#lists-with-filters-sorting-and-pages) can count its rows
  without loading them: `q.Count(ctx, db)`.
- `migrate.Status` tells which [migrations](docs/database.md#migrations) a database has had, when,
  and which files changed since. It only reads.
- [Early Hints](docs/deploy.md#early-hints): with `EarlyHints: true` in `route.Options`, browsers
  can fetch stylesheets and scripts while the loaders of a page still run.
- [`weft routes`](docs/routing.md#list-the-routes) lists the pages and `route.weft` files of an
  app, with their methods, actions and layouts. `weft routes -json` is for other programs.
- Jobs can run [every week or month](docs/jobs.md#schedules):
  `jobs.Weekly(time.Monday, 8, 0, time.UTC)` and `jobs.Monthly(31, 8, 0, time.UTC)`, which takes
  the last day of shorter months.
- `mail.NewSMTP` can [keep connections open](docs/mail.md#smtp) for the next messages, with
  `MaxIdle`. Call `Close` when the app stops.
- An [`Action` of a list](docs/database.md#change-all-rows-that-match) changes or deletes all rows
  that match the filters of a request, such as "archive all 312 results". `query.Check` covers it.
- Background jobs: [cancel a job that still waits](docs/jobs.md#cancel-a-job), and
  [limit how many jobs of one kind run at once](docs/jobs.md#limit-one-kind-of-job), so that slow
  exports do not hold up emails.
- Emails can [carry their images](docs/mail.md#images-in-the-message): attach a file with a
  `ContentID`, and show it with `<img src="cid:logo">`. Sending fails if the attachment is missing.
- `serve.Options` has an [access log](docs/deploy.md#access-logs-and-request-ids):
  `AccessLog: true` logs each request with its status, duration and an ID, which
  `serve.RequestID` gives to your own log messages.

**Fixed**

- With PostgreSQL, a server that [shares its files](docs/deploy.md#rolling-deploys) could fail to
  start with "deadlock detected" while another one ran a migration with `CREATE INDEX CONCURRENTLY`.
- A [`type Query`](docs/routing.md#values-in-the-address) whose tags can never work is an error
  now: a `min` above the `max`, a `min` or `max` of `NaN` or `Inf`, and an empty `oneof`. Until
  now such a field lost every value, or its limit did nothing.

## v0.13.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.13.0`, `weft update` and
`weft build`, and deploy your app again. Your code needs no changes.

**New**

- [Charts from Go](docs/compiler.md#charts): in an inline `<svg>` of a server component, text can
  have values, and `if` and `for` can stand between the elements. Attributes for position, shape
  and text, such as `points`, `d`, `cx`, `viewBox` and `transform`, take strings, integers and
  floats, in islands too. Colors, links and IDs stay fixed: for a color from data, use `class` or
  `style:--name`. In an island, the children of an SVG stay fixed, so draw the chart in a server
  component there.
- A state of an island can [start as an empty list](docs/compiler.md#state-expressions-and-events):
  `state rows = []Row{}`. It no longer needs a prop that is always empty. Other values still
  come in as props.
- A page with nothing to load can [read its address](docs/routing.md#values-in-the-address)
  without `load` and `Data`: `type Query` and `component Page(query Query)` are enough.
- Your own `data-` attributes need no value: `<span data-picked>` is the same as
  `<span data-picked="">`.
- Components with Tailwind can [let their caller change a class](docs/build.md#classes-that-a-caller-can-change):
  with `base:w-full` in the component, `w-40` from the caller always wins. New apps have this;
  others add one line to their stylesheet.
- `route.Redirect` from work that is still running [now works](docs/streaming.md#redirects-from-late-work):
  when another service answers 401 to a `route.Go` function, people get to the login page,
  also when the page has begun to appear, and without JavaScript. Until now the `failed` block
  appeared and a 500 was logged. This also counts for a layout around a 404 or error page.
- Two pages can have [helpers with the same name](docs/routing.md#pages-layouts-and-metadata).
  If two or more route files declare a function, type, variable, constant or component with the
  same name, each has its own. Until now this was the error `redeclared in this block`. If a
  third file uses such a name, the new error WEFT0038 names the files.
- Expressions in islands and `weft:calc` can call `min`, `max` and [functions of
  Go](docs/compiler.md#go-functions-in-islands) such as `strings.ToLower` and `strconv.Itoa`
  directly, without a `//weft:shared` function around them.
- `utf8.RuneCountInString` works in islands and shared functions, for example for
  `{200 - utf8.RuneCountInString(text)} characters left`.
- Go errors in `weft dev` and `weft check` show your own names, without the prefix of the
  generated code. The error for an `action` whose form is not called `Form` says which name
  goes with which.

## v0.12.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.12.0`, `weft update` and
`weft build`, and deploy your app again. Your code needs no changes, except in two cases:

- It shows a message of its own at `weft:error`: see the item about forms that could not be sent.
- It adds a query to `form.URL` in another way than with `+`: see the item about `form.URL`.

If your app uses SQLite, add `db.SetMaxOpenConns(8)`: see the item about it.

**New**

- [Totals while people type](docs/routing.md#totals-while-people-type) can show a result in each
  row of a form, with `row.Values`, and can use values of the page, such as a tax rate or a
  price list from the database: `weft:calc={WithTax(Total(form.Values.Lines), data.TaxPercent)}`.
  They can also be in a live block. Visitors can read and change values of the page, so compute
  the result again on the server.
- With several servers, a deploy no longer breaks pages for a moment: with the package
  `rollout`, old and new servers [share their built files](docs/deploy.md#rolling-deploys)
  through the app's PostgreSQL or SQLite database. Call `rollout.Share` at start. Pages that
  were open before the deploy keep working too, without `weft retain`.
- Under `weft dev`, a Go edit no longer signs you out if the app reads its session keys from
  `WEFT_SESSION_KEYS`: it gets a random key there that stays the same until you stop
  `weft dev`. A key of your own is kept. See [development](docs/dev.md).
- The guides show [live data from a database](docs/live.md#load-from-a-database) and
  [a test in Chrome](docs/testing.md#a-test-in-chrome).
- With enhanced navigation, [Back keeps what people typed](docs/navigation.md#what-back-keeps)
  in a half-filled form, as browsers do, also after the form came back with errors.
  Passwords, hidden fields, islands and fields with `autocomplete="off"` are left out. The
  text stays in the memory of the tab. Pages with fields load about 1 KB more for this.
- A form that could not be sent, because the server is down or a file is too large, now
  [says so](docs/navigation.md#failures-and-fallbacks) next to the button. Change the words with
  `data-weft-failed-text`, for example on `<html>`. If your app shows its own message at
  `weft:error`, call `event.preventDefault()` there, or people see both.
- [Pictures in several sizes](docs/compiler.md#pictures-in-several-sizes): `srcset={photo.Sources}`
  on an `<img>` or a `<source>` takes a `[]render.ImageSource` from Go, so that a phone can load
  a smaller file. Your app makes the files. In an island, put the picture in a server component
  and call it with `<server:Name .../>`.
- [Radio buttons, groups of checkboxes and hidden fields](docs/routing.md#choices-and-hidden-fields)
  take `weft:field`, also in rows: `<input type="radio" weft:field={form.Fields.Ticket} value="day">`,
  `<input type="checkbox" weft:field={form.Fields.Days} value={day.ID}>` for a `[]string`, and
  `<input type="hidden" weft:field={row.ID}>`. Visitors can change hidden values, so check in the
  action that a record belongs to the user. `form.Fields.Days.Name()` is the name of a field, for
  controls that you write yourself.
- The UI kit has a [Radio](docs/ui.md#typed-form-fields) component: `weft add radio`.
- A guide for [apps in several languages](docs/languages.md), with a small example in English and
  German: the language in the address, texts in Go, a start page that reads `Accept-Language`, a
  switch, search engines, forms, dates and prices.
- The words of the UI kit [can be in other languages](docs/ui.md#words-in-other-languages):
  `Close` of Dialog and Sheet, `Label` and `Dismiss` of Toast, `Previous` and `Next` of
  Pagination, `Label`, `Light`, `Dark` and `System` of ThemeToggle, and what the Combobox tells
  screen readers. Without them, the words stay English. Run `weft update` to get them.
- A form can take [more than 256 values in one field](docs/routing.md#many-values-in-one-field),
  such as the ticked rows of a long table: `maxitems:"1000"` on a `[]string`. One value too
  many is an error of that field, with the rule `maxitems` for `FormMessage`.

**Fixed**

- A double click or double Enter sends a form once with enhanced navigation. In Chrome, the
  second one cancelled the first request and sent the form again, after the action had run.
- `form.URL` keeps the [query of the page](docs/routing.md#forms-and-actions). On
  `/articles?q=steel`, an action now sees the filter, and people are back on the filtered list
  afterwards. For an address without the query, use `Action.Articles().Bulk()`. A page that
  adds its own query with `form.URL + "?" + ...` works as before. If your app adds one in
  another way, such as with `fmt.Sprintf`, remove that, or the query is there twice.
- A field that someone changes before the code of its island has loaded is no longer lost with
  [`weft:load`](docs/compiler.md#when-an-island-loads): its `input` and `change` handlers run
  once the code is there.
- The guides open SQLite with `db.SetMaxOpenConns(8)`. Without a limit, many requests at once
  were up to ten times slower. Add the line to your app too, and read
  [what to avoid with it](docs/jobs.md#sqlite).
- `webtest` is fast on long pages: a step on a page with 300 labelled checkboxes took 1.7
  seconds, and now takes about 20 milliseconds.
- For a `//weft:server` function in another route file, WEFT0029 now says where it is and where
  to move it.
- Under `weft dev`, the error of an island, such as a shader that does not compile, could
  disappear at once on a slow computer. It now stays until the page loads again.
- `webtest` stopped long scripts after 10 seconds also under `go test -race`, where they run more
  than ten times slower. The limit is a minute there.
- With enhanced navigation, a chosen file was lost after a mistake in another field of the
  form. It now stays chosen.
- Requests of enhanced navigation named their own address as `Referer`. They now name the
  page that people were on, so "do this and go back" works.
- `route.ThemeHandler` led to its `returnTo` page if the form had no `return` field. It now
  leads back to the page that people were on. `returnTo` is used if the `Referer` is missing
  or from another host.
- When a page imports a Go package that does not compile, `weft check` shows the errors in
  that package, with file and line, and not only "could not import". Editors show the first
  one at the import. For an import cycle, both name the packages in it.
- `weft check` no longer names a temporary file for a `go vet` problem in a `.weft` file.
- After an update of a [live block](docs/live.md) with a form in it, `weft:add` added a copy of
  the blank row from before the update.

## v0.11.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.11.0`, `weft update` and
`weft build`, and deploy your app again. Your code needs no changes. If your forms have
`weft:add`, and your CSS has `:last-child` or Tailwind's `space-y-4` for the rows, see the
third item below.

**New**

- [One form on several pages](docs/routing.md#one-form-on-several-pages): write a form's
  struct, its `Validate` and its markup once, in a package such as `components`, with
  `//weft:form` above the struct. A page uses it with `type Form = components.InvoiceForm`.
- In the UI kit, a [table](docs/ui.md#tables) can start from high to low, such as newest
  first: use `TableSortDesc` in place of `TableSort`. If the page has a `Query`, give its
  `Dir` the tags `default:"desc" oneof:"asc desc"`.
- In [forms with many rows](docs/routing.md#forms-with-many-rows), `weft:add` and
  `weft:remove` work in the browser without a request, so chosen files and passwords stay.
  Without JavaScript, or where the browser cannot be sure of the result, the button sends the
  form as before. Such a list has a `<template>` after its last row: if your CSS has
  `:last-child` for that row, use `:last-of-type`, and with Tailwind `gap-4` rather than
  `space-y-4` around the rows.
- [Totals while people type](docs/routing.md#totals-while-people-type): with
  `<output weft:calc={Total(form.Values.Lines)}></output>`, a form shows the result of a Go
  function marked `//weft:shared`, and the browser updates it with each key and each row,
  without a request. The action can save the result of the same function.

**Fixed**

- On Windows, the app kept running after `weft dev` was killed. Windows now ends all programs
  that `weft dev` started when it ends for any reason.
- On Windows, `weft dev` could wait forever at Ctrl-C if the app had started a program of its own.
- On Windows, a page could answer with "Development app proxy failed" in the moment when the
  app crashed. The request now waits for the next build.
- On Windows, `weft dev`, `weft build` and `weft fmt` failed if an editor or a virus scanner
  read a file that they replace. They now wait up to two seconds for it.
- On Windows, `weft check` showed some errors of `go vet` with `vet.exe: ` before the file name.
- On Windows, the parts of a request in `Server-Timing`, `Options.OnTrace` and the "slow" line of
  `weft dev` could be in the wrong order, because the clock there moves in steps.

## v0.10.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.10.0`, `weft update` and
`weft build`, and deploy your app again. Your code needs no changes. If your forms have
`weft:add` or `weft:remove`, see the third fix below.

**New**

- [Typed values in the address](docs/routing.md#values-in-the-address): a page's `load` can
  take a `Query` with its search, filters and page number, already checked. Links to it, such
  as `Path.InvoicesWith(q)`, are checked by the compiler.
- [Lists with filters, sorting and pages](docs/database.md#lists-with-filters-sorting-and-pages):
  `query.NewList` puts the SQL together for each request, and `query.Check` finds mistakes
  in every filter and order before people do.

**Fixed**

- With enhanced navigation, the focus was lost on a page with several forms when a form came
  back with errors, or when `weft:add` or `weft:remove` changed its rows. It now moves to the
  first problem or to the row in the form that was sent, also if no form has an `id`.
- With enhanced navigation, a menu stayed open after a click on a link in it that saves a file.
- `weft:add` and `weft:remove` answered with the status 422, so the browser's console showed an
  error although nothing was wrong. They now answer 200. If a test of your app expects the 422
  there, change it. In pages that are open while you deploy this version, these two buttons do
  nothing until the page is reloaded. What people typed stays, and saving works.
- In the UI kit, a table ignored `?dir=desc` in an address without `sort`. It now sorts its
  first column from high to low. Run `weft update`.
- In the UI kit, the link to the first page in a Pagination left a `?` at the end of the
  address. It now leads to `?page=1` if the address has no other values. Run `weft update`.

## v0.9.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.9.0`, `weft update` and
`weft build`, and deploy your app again. Your code needs no changes. If your app mounts a
Combobox with a script and uses enhanced navigation, see the last fix below.

**New**

- [Tables](docs/ui.md#tables) in the UI kit, with sorting and pages by links:
  `weft add table`. They need no JavaScript.
- [Dates](docs/ui.md#dates) in the UI kit: `weft add date-picker` puts a calendar on the
  browser's own date field. Phones keep theirs.
- [Menus, side panels and toasts](docs/ui.md#menus-side-panels-and-toasts) in the UI kit:
  `weft add menu sheet toast`. All three work without JavaScript.
- A component can start with a `<tr>`, `<td>`, `<th>` or `<li>`, so a table row can be a
  component of its own.
- `data-weft-scroll="off"` on a link or form [keeps the scroll position and the
  focus](docs/navigation.md#focus-scroll-and-announcements) if it leads to the same path.

**Fixed**

- With enhanced navigation, a menu or dialog in a layout stayed open after a click on a link
  in it, and an open dialog kept the new page out of reach. `popover="manual"` still stays.
- With enhanced navigation, the focus did not move to the heading of a page that has a Dialog.
- In browsers without anchor positioning, such as Safari before 26, a Tooltip opened in the
  corner of the window instead of its middle. Run `weft update`.
- The script in the docs that [mounts a Combobox](docs/ui.md#enhance-a-combobox) did so only
  on the first page. After enhanced navigation, a Combobox had the browser's plain list. Copy
  the new script: it listens to `weft:change`.

## v0.8.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.8.0`, `weft update` and
`weft build`, and deploy your app again. Your code needs no changes. If your pages have late
sections, upgrade soon: see the first fix below.

**New**

- [Forms with many rows](docs/routing.md#forms-with-many-rows), such as the lines of an
  invoice: a slice of a struct in a form, `weft:add` and `weft:remove` on buttons, and
  `minrows` and `maxrows`. What people typed stays, errors belong to one field of one row,
  and it works without JavaScript.
- [Styles from data](docs/compiler.md#styles-from-data): `style:--share={row.Share}` sets a CSS
  variable that your CSS reads, for charts, progress bars and colors. It keeps the strict
  policy against inline styles, and works without JavaScript in current browsers.
- `weft:current` on a link sets `aria-current="page"` when the link leads to the page that
  people are on, and `weft:current="section"` also marks it on the pages below. Unlike a
  condition in a layout, it [keeps the layout](docs/navigation.md#marking-the-current-link)
  in place from page to page.
- A warning (`WEFT0035`) if an app has live blocks and no control to pause them.
- `webtest.SkipIslands("Chart")` leaves out an island that needs a real browser, so that the
  rest of its page [can be tested](docs/testing.md#what-needs-a-real-browser). Packages that
  make an `Intl` formatter when they load no longer break a page before it is used.
- [Why a page is slow](docs/routing.md#why-a-page-is-slow): under `weft dev`, the browser's
  developer tools show how long each loader, query and late value of a request took, and the
  terminal names the slowest parts of a request over 200 ms. In production, `OnTrace` gets the
  same times, and `route.SendTiming(r)` sends them to a person you choose. `route.Time` adds
  parts of your own.

**Fixed**

- A page with several [late sections](docs/streaming.md) could repeat or lose a part
  of its HTML, or fail, if one of them was ready within 20 ms and another was not. This
  affects v0.2.0 to v0.7.1.
- `weft dev` shows what the app prints. Before, its logs, the errors of its pages and your own
  `fmt.Println` were only visible after a crash.
- A space beside a tag or an expression was lost in a text of several lines: `Updated by {name}`
  became "Updated bySam". Where you wrote `&#32;` in such a place, there can now be two spaces,
  which browsers show as one.
- `weft check` analyzed all routes again for each directory. With 250 pages it takes 1.5
  seconds now, and took more than a minute.
- Live sources that nothing uses any more, as in tests that make a new handler each time, are
  no longer kept in memory.
- The chart example in the guide about packages did not pass the type check.

## v0.7.1

To upgrade: run `go get github.com/weftwood/weftwood@v0.7.1`, `weft update` and
`weft build`, and deploy your app again.

**Security**

- A page could call the server functions (`//weft:server`) of another page if it used
  anything from that page's file, even a constant. The call then ran only the layouts of the
  first page. So if a public page used something from the file of a page behind a login, anyone
  could call the functions of that page, unless they check the visitor themselves. This
  affects v0.4.0 to v0.7.0.

## v0.7.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.7.0`, `weft update` and
`weft build`. `weft update` brings the new look. Values that you set for the `--ui-`
variables in your own CSS stay.

**New**

- A [tutorial](docs/tutorial.md) that makes a small app with a database, forms, a filter and
  tests. The finished app is in `examples/reading-list`.
- [Live blocks](docs/live.md): a part of a page can update itself when its data changes on the
  server. Write `live bid := data.Bid { … }` in markup and call `Changed` after a write. It
  reconnects by itself, asks every few seconds on networks that hold streams back, keeps typed
  text and the state of islands, and can be paused. Only pages that use it load its 2 kB.
  An app that runs in several processes can pass changes on with `route.RelayLive`.

**Better**

- The UI kit and new apps look calmer: neutral grays with one clear blue, lighter text
  weights, softer alerts and badges, drawn checkboxes and switches, and feedback on hover and
  press. Fields and controls are larger on touch screens. Field borders now have the contrast
  that WCAG asks for. See
  [change the look](docs/ui.md#change-the-look).
- The submit button of a form that takes a while to send shows a spinner.
- A `<select>` or `<textarea>` with only the class `ui-control` gets the kit's full style.
- The open list of a `<select>` has the kit's style on computers, in browsers that allow
  it. A click outside closes a dialog.
- New apps show a bar at the top when the next page takes a while.
- Tooltips start at their button, so they stay inside its column.
- Buttons have the variants `ghost` and `destructive`, and links can use the class
  `ui-button`.

**Fixed**

- After you delete a page or a component, `weft check` and the editor no longer report errors
  in the Go code that it left behind.
- A field with an error keeps its red border while the pointer is over it.
- With forced colors, such as Windows contrast themes, the focus shows on the open tab and
  on the chosen theme button.

## v0.6.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.6.0`, `weft update` and
`weft build`. The build is needed even if you change nothing, because generated Go code calls
functions that have changed.

**New**

- Form errors can be in the visitor's language, or in other words: set
  `route.Options.FormMessage`. See
  [error messages](docs/routing.md#error-messages-in-other-words-or-languages).
- `route.Flash` leaves a message such as "Saved." for the page after a redirect, and
  `route.Flashed` shows it once. See
  [messages after a redirect](docs/routing.md#messages-after-a-redirect).
- Islands can load later: `<Chart Points={data.Sales} weft:load="visible" />` downloads the
  chart's code, npm packages included, shortly before the chart is scrolled into view.
  `idle` and `interaction` work too. See
  [when an island loads](docs/compiler.md#when-an-island-loads).
- The UI kit has `select`, `alert`, `tabs` and `tooltip`. They work without JavaScript. Add
  them with `weft add select alert tabs tooltip`, after `weft update`. See
  [components](docs/ui.md#components).
- Form errors name the limit: "Enter at least 3 characters." instead of "Enter a longer
  value."

**Better**

- Pages no longer load an island's code because they use a type or function that is declared
  beside it. The documentation pages of Weftwood's site lost 27% of their JavaScript.
- Islands with `render.OnVisible` start half a screen before they are visible, so that they
  are ready when they are.

## v0.5.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.5.0`, `weft update` and
`weft build`. Nothing else has to change. For link previews, also set
`route.Options.BaseURL`.

**New**

- Downloads, JSON and webhooks have a place in `app/`: a `route.weft` file with Go functions
  such as `GET` and `POST`, like `route.ts` in Next.js. The layouts above it run first, so a
  layout that asks people to sign in guards files and data as it guards pages. See
  [files, JSON and webhooks](docs/routing.md#files-json-and-webhooks).
- `route.JSON` answers with JSON, with an `ETag` and compression, and `route.ReadJSON` reads it.
- Links to your pages can have a preview with a picture: set `Image` in `route.Metadata`, once
  in the root layout or for each page, and the public address in `route.Options.BaseURL`.
  `Canonical`, `Alternates`, `JSONLD` and `Property` are for search engines, translations,
  feeds and other Open Graph tags. See
  [link previews](docs/routing.md#link-previews-and-search-engines).
- `<a download>`, `popover`, `crossorigin` and `contenteditable` can stand without a value, as
  in HTML.

**Fixed**

- With enhanced navigation, a link to a download without the `download` attribute left the
  address of the file in the address bar, and the next pages loaded in full. Links and forms
  that lead to another site no longer leave an extra entry in the history.

**Faster**

- `route.SecureHeaders` lets the operating system send files, which takes less work for large
  ones.

## v0.4.1

To upgrade: run `go get github.com/weftwood/weftwood@v0.4.1`, `weft update` and
`weft build`. This adds the styles of the sign-in pages. Rules for the same classes in
your own CSS still win.

**Fixed**

- The pages of `weft add auth` had no layout of their own in a new app: the CSS for their
  classes was only in our example. It is part of `components/ui.css` now.
- Calls to [server functions](docs/compiler.md#calling-the-server) run the page's layouts
  before anything else. Before, someone who was not signed in could learn whether a page
  has a function with a certain name. They could not call it.
- A call that is refused, because its arguments are wrong or too large, keeps the cookies
  and headers that the layouts set, such as a renewed session, and is never cached.
- A `Weft-Redirect` header that a server function sets itself is ignored. Use
  `route.Redirect`, which checks the address.
- The guide to sign-in recommended `no-store` for all pages behind a login. That is not
  needed, because pages are private by default, and it made links load their page twice.

## v0.4.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.4.0`, `weft update` and
`weft build`, and read the entries marked **Change**. `weft build` can now stop at markup
that never worked, such as `onclick="..."`, and says what to write instead.

**New**

- Page changes can be animated with a few lines of CSS: the standard
  `@view-transition` rule now also works with enhanced navigation. See
  [animated page changes](docs/navigation.md#animated-page-changes).
- `weft check` and the editor find type errors in the TypeScript of islands, with the
  types of your Go props and states. New apps have it; in others, add
  `"typescript": true` to `weft.json`. It needs no Node.js. See
  [type checking](docs/compiler.md#type-checking).
- Islands can keep every kind of form field in sync with their state:
  `<select value={size}>`, `<textarea>{note}</textarea>`, and inputs for numbers, dates,
  times, colors, email addresses and URLs. `<select value={...}>` also works in
  components that are not islands. See [form fields](docs/compiler.md#form-fields).
- A row of a keyed list can have several elements, such as `<dt>` with `<dd>`, or a table
  row with a detail row that opens. See
  [lists](docs/compiler.md#branches-lists-and-sinks).
- Page forms have date and time fields: tag a `time.Time`, `*time.Time` or string with
  `type:"date"` or `type:"datetime-local"`, or a string with `type:"time"`. `min`, `max`
  and `step` are checked in the browser and on the server. The types `tel`, `search` and
  `color` are new too. See [forms and actions](docs/routing.md#forms-and-actions).
- The props of an island can use types from other packages of your module, such as
  `[]models.Line`, instead of a copy of them. See [islands](docs/compiler.md#islands).
- Islands can use ordinary components, such as `<Badge Count={count} />`, also with
  content and in rows and branches that the browser creates. See
  [components in islands](docs/compiler.md#components-in-islands).
- Mark a Go function with `//weft:shared` to use it in islands too. The compiler
  translates it to TypeScript with the same results, so a price or a search is written
  once. See [Go functions in islands](docs/compiler.md#go-functions-in-islands).
- Islands can call Go functions on the server. Mark a function with `//weft:server`,
  declare it in the island with `server find = notes.Find`, and `await find(text)` in the
  script. There is no URL, `fetch` or JSON to write, the types are checked, and the
  page's layouts guard it. See
  [calling the server](docs/compiler.md#calling-the-server).
- A limit for the JavaScript of each page: with `"budget": {"js": 15}` in `weft.json`,
  `weft build` fails when a page loads more than 15 kB, and shows what takes the room.
  `weft build -pages` lists the size of every page. See
  [a budget for JavaScript](docs/build.md#a-budget-for-javascript).
- The compiler warns about markup that some people cannot use: buttons, links, headings
  and fields without a name, repeated ids, labels without a target, misspelled ARIA
  attributes, and clicks that the keyboard cannot reach. It stays silent when a component
  or a dynamic value could supply what is missing. See
  [accessibility](docs/compiler.md#accessibility).
- `weft fmt` gives `.weft` files one style, without options, as gofmt does for Go. Editors
  can format on save. It compiles every file it changes before and after, and never
  writes one that would behave differently. The UI kit is formatted too: if you have
  copied components, run `weft update` before the first `weft fmt`. See
  [format](docs/compiler.md#format).
- Editors can find all references to a name and rename it everywhere: components with
  their closing tags, props, `state` in markup, TypeScript and shaders, and Go names, also
  in other packages and tests. The result is checked first. If the code would no longer
  compile, or a use cannot be followed for certain, nothing changes and the message says
  why. See [renaming](docs/editor.md#renaming).

**Faster**

- Late sections appear as soon as they arrive in Chrome and Edge 150 and later: the
  browser puts them in place itself, with the standard `<template for>`, also when
  scripts are slow, blocked, or off. On a slow connection the first ones show after
  333 ms instead of 492 ms. Other browsers work as before, and no app needs a change.
  See [streaming](docs/streaming.md#when-a-page-streams).
- A page with late sections announces all the files of the script that shows them. In
  apps with navigation, the browser used to find one of them a round trip later.
- `weft dev` shows edits of page structure without a Go build: new elements, wrappers,
  attributes and other tags appear about as fast as a text edit, in 76 ms instead of
  747 ms (median on an M-series Mac). Only edits of Go code still need a build.
- Islands send the browser only the props that its code reads, and nothing for values
  that no state can change. A page with an island in each of 50 rows renders in about
  15% less time and is 10% smaller. See [wire data](docs/compiler.md#wire-data).
- A `computed` whose result stays equal no longer updates what depends on it. Marking
  one selected row of 200 runs 2 updates instead of 200.
- Pages load less script: the browser runtime is 2.49 KB gzipped instead of 2.60 KB, and
  the modules for navigation and shaders shrank too. Updating a compiled keyed list of
  1,000 rows takes about 25% less time, and swapping two of its rows about 40% less.

**Change**

- `data-state` can lack fields that the island's own code does not read, or be absent.
  Tests and scripts outside the island should not read it.
- Inline event handlers such as `onclick="..."` are now a compiler error. They never
  ran under the Content-Security-Policy that Weftwood recommends. Use an island with
  `on:click={...}`. `<base href={...}>` with a changing value is an error too.
- `<select value={...}>` used to write an attribute that browsers ignore. It now selects
  an option, and is an error if an option has no `value`, or has `selected` too.

**Fixed**

- With enhanced navigation, a link or form that redirected to a page with late
  sections never showed those sections; their placeholders stayed.
- `route.Header(r)["ETag"] = ...` and other names that are not in canonical form now
  stop streaming, as `Header(r).Set` does. A page with `cache-control: public` could be
  streamed, and lost its own `ETag`.
- `<textarea>{text}</textarea>` lost a line break at the start of its text.
- `webtest` no longer hangs when a script moves an element before itself with
  `moveBefore`.
- `webtest` sends the `change` event when Enter is pressed in a field without a form.
- A closing tag in capitals, such as `</TITLE>`, gives an error that says so.
- `weft dev` no longer turns `Infinity` and `NaN` in an island's state into `null` when
  it reloads the page.

**Known limits**

- The VS Code extension is not in the Marketplace yet: build it from `editors/vscode`.
- TypeScript in islands has no completion or hover in editors, only errors.
- Methods, packages and names that only a script declares cannot be renamed yet.
- Safari on iOS is not tested. Chrome, Firefox and Safari on a computer are.

## v0.3.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.3.0`, `weft update` and
`weft build`, and read the entry marked **Change**.

**New**

- The `webtest` package tests pages, forms and islands without a browser: `page.Click`,
  `page.Fill`, `page.See`. It runs the app's real scripts, in milliseconds. `weft test`
  builds the app and runs its tests. See [testing](docs/testing.md).
- `weft lsp`, a language server for `.weft` files: compiler and Go errors while you
  type, completion, hover, go to definition and an outline. There is an extension for
  VS Code in `editors/vscode`. See [editor support](docs/editor.md).
- `weft check` reports every compiler error, Go type error and `go vet` problem at
  its place in the `.weft` or Go file, without writing files. `-json` is for tools.
- `weft dev` keeps the state of islands when an edit reloads the page. See
  [development](docs/dev.md#island-state).
- The `query` package loads rows into Go structs: `query.New[Note]("SELECT ...")`. One
  test with `query.Check` tries every query of the app against its tables. See
  [database](docs/database.md#queries).
- The `migrate` package runs numbered `.sql` files on PostgreSQL or SQLite when the app
  starts. A file that fails leaves nothing behind. See [database](docs/database.md#migrations).
- `weft docs` prints the guides for the installed version: by topic, by section, or by
  searching for words.
- `weft new` writes an `AGENTS.md` for coding agents. An existing app can copy it from
  a new one.
- Clearer errors for habits from React and other template languages: conditions with
  `&&`, `.map(...)`, `?:`, `{{ }}`, `onClick`, `style={...}`. `className`, `htmlFor`
  and `key` on an HTML element now give a warning.
- `weft dev` sets `WEFT_DEV=1` for the app, and restarts it when a `.sql` file changes.

**Faster**

- A compressed page that renders the same as before takes a third to a seventh of the
  time, because the app keeps the compressed copy, up to 4 MiB in all. It is also up to
  15% smaller. See [deployment](docs/deploy.md#compression).
- The state of an island is encoded 10 times faster and takes less space in the page.

**Change**

- `data-state` in the HTML of an island now has single quotes around it. Update tests
  that look for `&#34;` in it.

**Known limits**

- The VS Code extension is not in the Marketplace yet: build it from `editors/vscode`.
- The language server does not check the TypeScript inside islands.
- Safari on iOS is not tested. Chrome, Firefox and Safari on a computer are.

## v0.2.0

To upgrade: run `go get github.com/weftwood/weftwood@v0.2.0`, `weft update` and
`weft build`, and read the entries marked **Change**.

**Security**

- The login page of `weft add auth` checked its limit before the password and
  counted afterwards, so many guesses sent at once were all checked. It now counts
  first. IPv6 addresses count by /64 network. Run `weft update auth`. If you
  changed `app/auth.go` or the login page, see `weft diff`.

**New**

- Streaming: start slow work in a page loader with `route.Go` and render it with
  `await name := expr { ... } pending { ... } failed { ... }`. The rest of the page
  is sent at once, and each slow part when it is ready. Work done within 20 ms
  still gives a normal page. See [streaming](docs/streaming.md).
- Islands can use npm packages: write `import` lines at the top of the script. The
  build links the CSS that packages import, and copies their images and fonts.
  `?worker` bundles a web worker and `?url` gives the URL of a file. See
  [npm packages](docs/packages.md).
- Shaders: a `<script lang="glsl">` block in an island draws a WebGL2 shader on its
  `<canvas>`, with the island's state as uniforms. Weftwood handles resizing,
  pausing off screen, reduced motion and lost contexts. See
  [shaders](docs/shaders.md).
- The `ratelimit` package limits logins, emails and the like, in memory or shared
  by all servers through PostgreSQL or SQLite. See [rate limits](docs/ratelimit.md).
- Files in `public/` are served at the root of the site: `public/logo.png` is
  `/logo.png`. Fonts and images that a stylesheet uses get a content hash, so
  browsers keep them. See [public files](docs/build.md#public-files).
- Islands can use `float64` in props, state and expressions, with the same result
  on the server and in the browser. See [wire data](docs/compiler.md#wire-data).
- Pages can use islands from any package of the app, such as
  `<components.Counter />`. They used to stay inactive unless `weft.json` listed
  their code. See [route islands](docs/routing.md#route-islands-and-tooling).
- `weft dev` shows islands that fail in the browser in its error overlay.

**Change**

- Enhanced navigation loads a link's page when the pointer rests on it or presses
  it, so the click often shows it at once. This sends more `GET` requests. Turn it
  off for a link, or for everything inside an element, with
  `data-weft-prefetch="off"`. Do that for pages whose loader changes something. See
  [prefetching](docs/navigation.md#prefetching).
- In `AuthConfig`, `Limits` replaces `Limiter` and `EmailLimiter`.
- If your app already has a `public` directory for something else, rename it.
- A `.weft` file in the routes directory that is not a page, layout, not-found or
  error file is now an error. It used to be ignored.
- Asset URLs inside scripts are now absolute. Rebuild with `weft build`.

**Fixed**

- With enhanced navigation in Chrome and Edge 102 to 134, forms lost their uploaded
  files and `data-weft-nav="off"` was ignored. These browsers now load pages
  normally.
- In Safari, after a form was sent with enhanced navigation, links to another
  subdomain or port of the same site did nothing until the page was reloaded.
- Enhanced navigation keeps server-rendered shadow roots
  (`<template shadowrootmode="open">`).
- The Dialog component opens in browsers without command buttons, back to Safari
  17, and the UI kit has its colors in browsers without `light-dark()`. Run
  `weft update` to get both.
- `for _, x := range []string{"a"} {` in a component now says that the list needs
  parentheses.

**Known limits**

- Safari on iOS is not tested. Chrome, Firefox and Safari on a computer are.
- Leaving a page during its very first load does not cancel its slow parts.
- No editor support for `.weft` files yet.

## v0.1.0

The first release. It needs Go 1.26 or newer. App binaries contain only Weftwood
and the Go standard library.

**Pages and components**

- `.weft` components compile to Go functions that write escaped HTML. Tags call
  components of the same package, `<Card>`, or of an imported one, `<ui.Card>`.
- Islands run in the browser with signals, keyed lists and events, on a runtime
  of about 2.4 kB. Pages without islands need no JavaScript.
- File-based routes with layouts, typed links, loaders, typed forms with
  validation, uploads, caching and custom error pages.
- Enhanced navigation swaps pages in place and keeps layouts and their islands.

**Building an app**

- `weft new` creates an app, `weft dev` runs it with live reloads, and
  `weft build` embeds its assets, with Tailwind CSS if you want it.
- `weft add` copies in UI components, authentication and email templates.
- Encrypted cookie sessions, password hashing, signup by email link, login and
  password reset.
- Emails written as components, sent by SMTP, and shown in an inbox under
  `weft dev`.
- Background jobs and schedules in PostgreSQL or SQLite.

**Production**

- The `serve` package: time limits for slow clients, health probes and graceful
  shutdown.
- Compressed pages, immutable assets, security headers and cross-origin
  protection. `weft retain` keeps old assets for pages open during a deploy.

**Known limits**

- A page is sent when all of it is ready. Slow parts cannot be streamed yet.
- Browser tests run in Chrome only. Firefox and Safari are not tested yet.
- The rate limiters of the authentication recipe count in one process.
- No editor support for `.weft` files yet.
