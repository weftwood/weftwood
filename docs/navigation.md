# Enhanced navigation

Enhanced navigation makes same-origin links and form submissions feel like a
single-page app while keeping plain HTML underneath. On a click or submit,
Weftwood fetches the server-rendered page and swaps in only the part below the
deepest layout that did not change:

- Layouts that stay the same keep their DOM and their islands, so state, focus,
  open menus, and scroll positions inside them survive.
- A layout whose server output changed is replaced. A header that shows a
  different signed-in user after a login, for example, is never left stale.
- The browser does not tear down the page, re-parse CSS, or re-run scripts.

It is progressive enhancement. With JavaScript off, in older browsers, or
whenever anything unexpected happens, the browser navigates normally. It runs in
Chrome and Edge 135, Firefox 147 and Safari 26.2 or newer, which have the
[Navigation API](https://developer.mozilla.org/docs/Web/API/Navigation_API) and
say [which link or button](https://developer.mozilla.org/docs/Web/API/NavigateEvent/sourceElement)
was used.

## Turning it on

Enable it in both `weft.json` (so `weft build` bundles the navigation module)
and the router options:

```json
{
  "output": "webassets",
  "routes": "app",
  "navigation": true
}
```

```go
pages := app.Routes(route.Options{
	Assets:     webassets.Build,
	Styles:     []string{"style"},
	Navigation: true,
})
```

Every page then loads the navigation module (about 5 KB min+gzip, on top of
the 2.5 KB runtime). Pages with form fields load 1 KB more, which
[keeps what people typed](#what-back-keeps). Apps that do not enable it ship nothing extra.

## What is enhanced

| Interaction | Behavior |
| --- | --- |
| Same-origin link click, `navigation.navigate()` | Fetch, swap, push a history entry |
| Back / Forward | Fetch the entry's URL, swap, restore its scroll position |
| `GET` form | Like a link to the form's URL with its query |
| `POST` form | Fetch with the same encoding the browser would use (multipart only when the form or submitter asks for it). `303` follows to the result; `422`, and `200` for a new or removed row, re-render in place |
| Status pages (404, 500, ...) | Swapped like any page; the URL updates |

Not enhanced (the browser handles them): links with modifier keys,
`target` other than `_self`, `download`, `rel="external"`, other origins,
hash-only jumps on the same page, reloads, `/assets/` and `/__weft/` URLs, and
anything inside an element with `data-weft-nav="off"`:

```html
<a href="/export.csv" download>Download CSV</a>
<form method="post" action="/billing" data-weft-nav="off">...</form>
```

A link to something else than a page also works without these attributes: the browser opens
or saves it, and the address of the current page stays right. For a
[`route.weft`](routing.md#files-json-and-webhooks) file, the router answers such a request
without running your function, so a file is made only once. The attributes save that request.
A form that answers with a file needs `data-weft-nav="off"`.

## Prefetching

Weftwood loads a link's page shortly before the click, so the page is often
ready when the click arrives:

- **Mouse:** when the pointer has rested on a link for 65 ms.
- **Touch, or a quick click:** when the finger or button goes down.

A click uses that page without another request, or joins the request if it is
still running. The new page's scripts and styles are loaded too.

One page is kept at a time, and only while it is fresh. It is dropped when the
pointer moves to something else, when a touch turns into a scroll, after ten
seconds, after one use, and when a form is sent with `POST`. Leaving a link also
cancels its request.

These links wait for the click:

- links that enhanced navigation leaves to the browser, and links to the current
  page
- links inside an element with `data-weft-prefetch="off"`
- pages that answered `Cache-Control: no-store`, a status other than `2xx`, or
  something that is not HTML. They are asked for once, then left alone until
  the next `POST` or full load
- all links when the visitor has turned on data saving or is on a 2G connection

**A prefetch is a normal `GET`.** It runs the page's loaders for someone who may
never click, so expect more requests than page views. The request carries
`Weft-Nav: prefetch`, which a view counter can use to skip it, but a click then
sends no second request. If opening a page changes something, such as marking a
message as read, turn prefetching off for links to it:

```html
<a href="/messages/42" data-weft-prefetch="off">Your invoice</a>
```

Put the attribute on `<body>` to turn it off everywhere.

An island that changes data with its own `fetch` call does not drop the
prefetched page. If the next click must show the change, submit a form instead,
or turn prefetching off for that link.

## How the swap works

When navigation is on, the router wraps each layout's `{children}` in comment
markers that carry the layout's id and a hash of that layout's own output:

```html
<main><!--w:l:e276ac0e29ff9ae6:643294bcc963526d-->
  ...page or nested layout...
<!--/w:l:e276ac0e29ff9ae6--></main>
```

- The id comes from the layout file's path and is fixed at build time.
- The hash covers everything the layout wrote except its children and the
  document `<head>` (title, meta, and assets are merged separately). For the
  root layout this includes the `<html>` and `<body>` attributes, so a theme
  attribute change also counts.
- Comments never change the HTML content model, so layouts can put
  `{children}` anywhere, including inside tables and lists.

Requests carry the `Referer` that the browser would send: the address of the page that people
are on.

The client compares the marker chain of the current page with the new one. The
first layout whose id or hash differs is the swap boundary: everything inside
the layout above it is replaced, and everything outside it is kept. If no
layout matches, the whole `<body>` is replaced.

The server always runs every layout's loader. Layout guards (such as a
`RequireUser` layout), cookies, and headers behave exactly as on a full load;
only the client-side DOM work is skipped.

Responses are the same full HTML documents a normal request gets, byte for
byte. That keeps `ETag` / `304` revalidation, [caching](caching.md), and CDNs
correct with no `Vary` header. Markers and hashes cost the server about 90 ns per
layout and one allocation per request.

A layout that renders `{children}` twice or not at all gets no markers; pages
under it fall back to replacing the whole body.

## Marking the current link

Putting `aria-current="page"` directly in a layout changes its markup on every page, so
enhanced navigation replaces the layout and resets its islands and scroll position. Add
`weft:current` to the link instead:

```html
<nav aria-label="Main">
  <a href="/docs" weft:current="section">Docs</a>
  <a href="/benchmarks" weft:current>Benchmarks</a>
</nav>
```

- `weft:current` sets `aria-current="page"` if the link leads to the page that people are on.
  The server does it, so it works without JavaScript.
- `weft:current="section"` also sets `aria-current="true"` on the pages below the link:
  `/docs` is marked on `/docs/routing`, but not on `/docsearch`. A link to `/` is marked
  only on `/`.
- The query, the fragment and a slash at the end do not count. Links to other sites are
  never marked, and neither is any link on an error page.
- It belongs on an `<a>` with `href`, outside islands and without an `aria-current` of its own.

Style both states with `[aria-current]`, or only the page itself with `[aria-current="page"]`.

## Head, scripts, and styles

Before swapping, the client:

1. Updates `document.title`, the `<meta>` tags with a name or a property, canonical and
   alternate links, and structured data.
2. Adds new stylesheets and waits for them to load, so there is no flash of
   unstyled content. Stylesheets the new page does not use are removed after
   the swap.
3. Imports the new page's island modules with `import()`, which is allowed by
   `script-src 'self'` and shares the browser's module map. Each module runs
   once per page lifetime. A script of your own that changes elements of the page can
   listen to `weft:change` on `window`, which comes after each change by Weftwood: a new
   page, a late section or a live block. Islands do not need it.

Islands in the replaced region are deactivated bottom-up (each in its own
`try`, so one failing cleanup cannot block the others) before the old nodes are
removed. Islands in the new region are then activated as on a full load.

Everything stays strict-CSP clean: no inline scripts, no inline styles, no
`element.style`. The screen-reader announcer and focus styles use a
constructed stylesheet (`adoptedStyleSheets`).

## Focus, scroll, and announcements

- Open menus and dialogs close, also those in a layout that stays. A
  `popover="manual"` stays open. If a link only saves a file, the page stays, and so does
  a dialog, but a menu closes.
- After a navigation, focus moves to the first `[autofocus]` in the new
  content that is not in a dialog or popover, otherwise its first `<h1>`, otherwise the swapped container. A
  temporary `tabindex="-1"` is removed on blur, and mouse users see no focus
  ring.
- When a form comes back with errors (`422`) or with a row more or less, focus moves to the
  first `[aria-invalid="true"]` field in that form, otherwise its first `[role="alert"]`,
  otherwise its `[autofocus]`. It is found by its `id`, or by its `method`, `action` and
  place among such forms, so a page can have several.
- A visually hidden `role="status"` region announces the new page title.
- New entries scroll to the URL's fragment target or the top. Back and Forward
  restore the saved position.

A link that only changes a part of the page, such as the order of a table, should not
scroll. Put `data-weft-scroll="off"` on it, or on an element around it:

```html
<nav aria-label="Pages" data-weft-scroll="off"><a href="?page=2">2</a></nav>
<form method="get" data-weft-scroll="off">...</form>
```

If such a link or form leads to the same path, the page stays where it is, and the focus
moves to the new copy of the link or button that was used: the one with the same text. On
another path, and without JavaScript, the page starts at the top as usual.

## What Back keeps

People who leave a half-filled form and come back find it as they left it. After Back or
Forward, Weftwood puts back what they changed in the fields of that page: text, dates,
choices, checkboxes and radio buttons. Fields that they did not change show what the server
sends now. A link to the same page shows an empty form.

Never kept:

- passwords, hidden fields and chosen files
- fields with `autocomplete="off"`, on the field or its form, and fields for a password
  (`autocomplete="current-password"` or `"new-password"`)
- fields without a `name`, and fields in islands
- the form that was sent, if the answer was a redirect. Other forms on that page are kept.

If the server sends a form back with errors, people can follow a link and come back, too. The
text is there again, without the errors.

A field is found again by its form (the `id`, or else the `method` and `action`), its name,
its type and its place among the fields with that name. Where the place can have changed,
Weftwood leaves the field as the server sent it. So text in the
[rows of a form](routing.md#forms-with-many-rows) comes back only if the page has as many rows
as before. If each row has a [hidden ID](routing.md#choices-and-hidden-fields), the text comes
back in the row with that ID, also when other rows were added, removed or moved. Rows that were
added in the browser are not there after Back.

Scripts get no `input` or `change` event for this. `weft:change` comes after the fields have
their values, and [totals](routing.md#totals-while-people-type) are right. A form in a
[late section](streaming.md) gets its text when the section arrives; for such a section, a
second `weft:change` follows.

The text is only in the memory of the tab, for the last 20 pages. It is never stored or sent,
and a full page load ends it. This includes the first link after a deploy.

## Chosen files

When a form comes back with errors (`422`), chosen files stay chosen, except in a field that
has an error itself (`aria-invalid="true"`). The new form is found as described
[above](#focus-scroll-and-announcements). Without JavaScript, people choose their files again.

## Pending state

While a navigation is in flight, `<html>` has `data-weft-pending`, and a
submitted form has it too. After 120 ms `<html>` also gets `data-weft-slow`, so
a progress indicator can appear only for slow responses:

```css
html[data-weft-slow] body::before {
  content: ""; position: fixed; inset: 0 0 auto; height: 2px;
  background: var(--color-ui-primary);
}
```

In Safari, enhanced forms are sent from a `submit` listener on `window`, because of
a Safari bug with `form-action`. `form.submit()` and forms inside a shadow root do
not fire that event there. They still work, but links to other subdomains or ports
of your site then fail until the page is reloaded; use `form.requestSubmit()`.

While a `POST` form waits for its answer, it ignores further submits, also those of its other
buttons. So a double click reaches the server once. The second `submit` event still happens,
with `event.defaultPrevented` set. A button with `formmethod="dialog"` still closes its dialog.
A `GET` form, such as a search while typing, sends each submit, and the last one wins.

## Animated page changes

Ask for them in your CSS with the standard
[`@view-transition`](https://developer.mozilla.org/docs/Web/CSS/@view-transition)
rule. Without it, pages change at once.

```css
@media (prefers-reduced-motion: no-preference) {
  @view-transition { navigation: auto; }
  :root { view-transition-name: none; }
  main { view-transition-name: page; }
}
```

The old `<main>` now fades into the new one. The same rule animates full page
loads in browsers that support it: Chrome and Edge 126, Safari 18.2 and
Firefox 162 or newer. Put the rule in your own stylesheet; Weftwood does not look
inside files loaded with `@import`.

**What is animated ignores clicks until the animation ends**, a quarter of a second
unless you change it. That is why the example leaves `:root` out: the menu around
`<main>` keeps working.

Automated browser tests click faster than people do, so run them with reduced
motion: `reducedMotion: "reduce"` in Playwright, or Chrome's
`--force-prefers-reduced-motion` flag.

Going back can look different from going forward. Weftwood adds the type `back` or
`forward` to the types in your rule:

```css
@keyframes from-left { from { translate: -2rem 0; opacity: 0; } }
@keyframes from-right { from { translate: 2rem 0; opacity: 0; } }

:root:active-view-transition-type(forward)::view-transition-new(page) { animation-name: from-right; }
:root:active-view-transition-type(back)::view-transition-new(page) { animation-name: from-left; }
```

Full page loads do not get these two types.

An element with the same `view-transition-name` on both pages, such as a photo in a
list and on its own page, moves from one place to the other. Each name must be used
once per page, or the browser skips the animation.

A form that is shown again with its errors is not animated, and neither is a swipe
back that the browser animates itself. Late sections keep loading during an
animation.

## Failures and fallbacks

| Situation | `GET` | `POST` |
| --- | --- | --- |
| Network error | Full load of the URL | No resubmit: URL restored, form kept, `weft:error` on the form, and a text at its button |
| Response is not Weftwood HTML (wrong content type, no `weft-build` meta) | Full load | The same as for a network error (or full load of the redirect target if the POST redirected) |
| An error page of the app, such as a `500` | Shown | Shown |
| New deploy (the `weft-build` meta differs) | Full load | `303`: full load of the result (the mutation already happened). `422`, or a new or removed row: the form is shown, and the next navigation is a full load |
| Redirect to another origin | Full load | See below |
| A newer navigation starts | The older request is aborted and never painted | Same |

During a [rolling deploy](deploy.md#rolling-deploys), old and new servers can answer in
turn, so several links in a row can be full loads. This ends when all servers run the
same build.

A `POST` is never resubmitted automatically. If it fails, for example because the server is
down or a file is too large, people see this text before the button that they pressed, or at
the end of the form if there was none:

> Something went wrong, and this may not be saved. Please try again.

If a file was chosen, " A smaller file may help." follows. Screen readers announce the text.
It goes away when a form is sent again, and with the next page. The form keeps its text and
its files, and its button works again.

For other words or another language, put them on the form or on an element around it, such as
`<html>`. They replace the whole text and are never read as HTML:

```html
<html lang="de" data-weft-failed-text="Das hat nicht geklappt. Bitte noch einmal versuchen.">
```

The text is a `<p data-weft-failed>`. The [UI kit](ui.md) gives it the look of a field error;
without the kit, style it in your CSS. To show something else, listen for `weft:error` and
call `preventDefault()`, and there is no text:

```js
form.addEventListener("weft:error", (event) => {
  event.preventDefault();
  banner.hidden = false;
});
```

### Cross-origin redirects from actions

`fetch` cannot follow a redirect to another origin (for example a payment
provider). When an action returns `route.Redirect` to another origin and the
request came from enhanced navigation (it sends `Weft-Nav: 1`, or `Weft-Nav: prefetch`), the router
answers `204 No Content` with `Weft-Redirect: <url>` instead of a `303`. The
client then navigates there with `location.assign`, and only for `http:` and
`https:` URLs. Requests without the header get the normal `303`.

## What is verified

The Chrome end-to-end tests in `examples/notes` and `examples/auth` check:

- **Parity:** for every ordered pair of pages (including nested layouts,
  parameterized routes, catch-alls, uploads, and both 404 boundaries), the DOM
  after an enhanced navigation equals a fresh load of the same URL. The
  comparison covers attributes, text, comments, form values, title, metadata,
  stylesheets, and scripts.
- **Preservation:** unchanged layouts keep the same DOM nodes and island state;
  leaving a layout replaces it; signing in or out replaces the header.
- **Random walks:** seeded sequences of clicks, Back, Forward, valid and invalid
  form posts, and island clicks. After every step the page equals a fresh load
  (or a native form post), islands count each click exactly once, and there are
  no CSP violations, exceptions, or console errors. Rerun a failure with
  `WEFT_NAV_SEED=<seed>`; lengthen walks with `WEFT_NAV_STEPS`.
- **Animated page changes:** pages are equal to a fresh load with and without them.
  Links outside the animated part work while it runs, and a navigation cancelled
  before the swap changes nothing.
- **Leaks:** 150 navigations that mount and unmount islands leave the counts of
  documents, DOM nodes, and event listeners unchanged.
- **Prefetching:** one request for a hover and click, joining a running
  request, and dropping the page on leaving, scrolling, expiry, a form post, a
  failed request and a new deploy.
- **Forms:** what Back keeps and leaves out, also with two quick steps back, a navigation that
  is stopped, late sections and animations; files after an error; the text about a form that
  failed; the `Referer` of links, forms and Back.
- **Failures:** double clicks and double Enter, dropped requests, superseded navigations, deploy
  skew, `Weft-Redirect` (including refusing `javascript:`), and comment-marker
  injection in user content.

`examples/safari.mjs` runs links, Back and Forward, forms, sign-in, streaming,
dialogs and npm packages in Safari.

## Not yet

Planned for later versions: server-side partial responses (sending only the
changed part), keeping specific elements (such as a playing video) alive across
layout changes, and upload progress events.
