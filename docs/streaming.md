# Streaming late sections

One slow query should not hold back the rest of a page. Start slow work in the
page loader with `route.Go`, and render its result in markup with `await`. If
the work finishes quickly (within 20 ms), Weftwood sends the complete buffered
page with `ETag` and `Content-Length` as usual. Otherwise it streams the shell
immediately and sends each late section as soon as it finishes.

## Author API

Start each slow operation in `load` with `route.Go`, storing the returned
`route.Later[T]` on `Data`. In the component, wait for it with `await`:

```go
package app

import (
	"context"
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct {
	Name  string
	Stats route.Later[[]Stat]
}

func load(r *http.Request, _ Params) (Data, error) {
	return Data{
		Name: "Ada",
		Stats: route.Go(r, func(ctx context.Context) ([]Stat, error) {
			return slowStats(ctx)
		}),
	}, nil
}

component Page(data Data) {
	<h1>{data.Name}</h1>
	await stats := data.Stats {
		<StatsTable Rows={stats} />
	} pending {
		<p>Loading…</p>
	} failed {
		<p>Could not load the stats.</p>
	}
}
```

- `pending` and `failed` are both optional, in that order.
- `await` works in any server component, at any depth, including inside `if`,
  `for`, `<tbody>`, and another `await` block. It is a compile error (`WEFT0027`)
  inside an `island` component; await the value in a server component and pass
  it as a prop instead.
- `stats` has the static type `T` of `route.Later[T]`. Use `await _ := ...` when
  you do not need the value.
- Islands rendered in the shell become interactive immediately while late
  sections are still pending. Islands used only inside an `await` block still
  have their code bundled and activate when their section arrives.
- Late functions receive a `context.Context` derived from the request without
  access to response headers or cookies. Its context is cancelled when the
  request ends, the client disconnects, or the page turns out to be a redirect
  or an error page. The handler never returns while a `route.Go` goroutine is
  still running.
- `route.Redirect` from late work sends people to its address; see
  [below](#redirects-from-late-work).
- Any other error or panic in late work (including `route.NotFound()` or
  `route.Status`) renders the `failed` block (or nothing if
  absent) and is reported through `route.Options.OnError` / `Logger` with status
  500. Client disconnects are not reported; a deadline that your own middleware
  puts on the request is. The zero `route.Later[T]` renders
  the `failed` block.

## Redirects from late work

A page that gets its data from another service may learn only there that the
session has ended. Return `route.Redirect` from the late function, also wrapped
in another error:

```go
Orders: route.Go(r, func(ctx context.Context) ([]Order, error) {
	orders, err := api.Orders(ctx, token)
	if errors.Is(err, api.ErrUnauthorized) { // the API answered 401
		return nil, route.Redirect("/login?next=/orders", http.StatusSeeOther)
	}
	return orders, err
}),
```

If nothing has been sent yet, the answer is the same as for a redirect from
`load`, with its status, headers, and cookies. If the page has begun to stream,
the browser goes to the address by itself, and Back leads to the page before.
Without JavaScript this works too.

- It is no error: nothing is logged, and the `failed` block does not appear.
- The value must be awaited on the page. The first redirect that settles counts,
  and the other late functions are cancelled. The response ends when they have
  returned, so they should stop when their context is cancelled.
- After the page has begun to stream, its status stays `200`, and it is too late
  for cookies. So delete a session cookie on the page that you redirect to.
- In an answer to a [live](live.md) request, such a value shows its `failed`
  block, and the live blocks of the open page go on.

Keep checks that decide who may see the page in `load`. People see the shell
before late work settles.

## When a page streams

After rendering the page, the router waits up to 20 ms for outstanding `Later`
values. If all settle within that window, the response is identical to a normal
buffered page: complete HTML, `ETag`, `304 Not Modified`, `Content-Length`, and
gzip.

Otherwise the router streams the shell (everything before `</body>`), flushes
it, and flushes each late section in completion order as it settles. Sections
are sent as [`<template for>`](https://html.spec.whatwg.org/multipage/scripting.html#attr-template-for),
which Chrome and Edge 150 and later put in place themselves, also when scripts
are slow, blocked, or off. A small
runtime module (`@weftwood/runtime/late`, under 1 KB gzipped) starts the islands
of late sections, and puts the sections in place in other browsers. It is loaded
only on responses that actually stream. With [enhanced navigation](navigation.md), the
page swaps at shell time and fills in late sections as they arrive; navigating
away mid-stream cancels the server work.

[Prefetching](navigation.md#prefetching) a page that would stream answers
`204 No Content` after those 20 ms and cancels its late work. The click then
loads the page as a stream. So resting on a link starts the slow queries once
without using them; add `data-weft-prefetch="off"` to the link to avoid that.

Safari shows nothing until a loading page has more than 200 characters of text.
So the router adds invisible text after the shell, which takes no space, and
removes it when the late module starts.

A streamed response carries `Weft-Late: 1`, `X-Accel-Buffering: no`, and
`Cache-Control: private, no-cache` by default. Gzip flushes per chunk.

## When a page does not stream

The router always waits for all values and sends a normal buffered response
when:

- Every `Later` settles within 20 ms.
- The request method is `HEAD` or anything other than `GET`.
- The response is a form re-render after a `POST` or an error page (`4xx`/`5xx`).
- The author set a public/shared `Cache-Control` (such as `route.Public(...)`,
  `s-maxage`, or bare `max-age`) or their own `ETag`.
- The request has the `?weft-late=wait` query parameter.
- The `http.ResponseWriter` cannot flush, or `Document.Head` was not written to
  the router's buffer.
- A `Later` was created by a layout's loader: layout work runs concurrently with
  page loaders and their `Later`s, but layout `Later`s are always waited for
  before the page is sent so layout shell hashes stay accurate.

A streamed response includes a `<noscript>` meta refresh to the same URL with
`weft-late=wait`, so browsers without JavaScript receive the complete page
automatically. Chrome without JavaScript shows each section as it arrives, and
then also follows the refresh.

If a stream breaks midway, the browser keeps the pending markup, sets
`data-weft-late="failed"` on `<html>`, and does not reload the page. If it breaks
inside a section, Chrome keeps the part that arrived.

Chrome also shows the first part of a large section before the rest arrives.
Islands wait for the end of the section. `<html>` has the attribute
`data-weft-hold` during that time.

## Trade-offs and costs

- **Status and headers are sent early.** Once streaming starts, the HTTP status
  is already `200` and headers/cookies cannot be changed. Put authentication
  checks and 404 lookups in the synchronous part of `load`, not in `route.Go`. Only
  [redirects](#redirects-from-late-work) work there too.
- **No `ETag` or `Content-Length`.** Streamed responses cannot be revalidated
  with `304 Not Modified` or cached by shared CDNs. Keep fast pages and public
  pages buffered.
- **Layout shift.** Pending markup is replaced in place when the real content
  arrives. Reserve space (such as a fixed min-height or skeleton rows) for late
  sections so the page does not jump.

See [examples/stream](../examples/stream) for a complete app with shell and late
islands, out-of-order completion, failing sections, and late table rows.
