# Live blocks

A live block is a part of a page that updates itself when its data changes on the
server: the highest bid, a count of messages, the state of an order. The rest of the page
stays an ordinary page. Without JavaScript the block shows what it had when the page was
loaded.

Use one where people wait for something to change, or act on what they see. For most
pages, loading them again is simpler and enough.

## Make one

1. Declare a source, which loads the data for a key:

   ```go
   // app/live.go
   package app

   var liveBid = route.NewLive("bid", func(ctx context.Context, auction string) (Bid, error) {
   	return highestBid(ctx, auction)
   })
   ```

2. Get the value in `load`, and show it in a `live` block:

   ```go
   // app/auctions/[id]/page.weft
   type Data struct {
   	Bid route.Live[Bid]
   }

   func load(r *http.Request, p Params) (Data, error) {
   	bid, err := liveBid.Get(r, p.ID)
   	return Data{Bid: bid}, err
   }

   component Page(data Data) {
   	<h1>Auction</h1>
   	live bid := data.Bid {
   		<p>Highest bid: ${bid.Amount} by {bid.Name}</p>
   	}
   }
   ```

3. Say when it has changed, after every write:

   ```go
   if err := saveBid(ctx, id, form); err != nil {
   	return err
   }
   liveBid.Changed(id)
   ```

After a transaction, call `Changed` once it is committed, not inside it. `Changed` returns
at once, and costs next to nothing when nobody looks at the value.

`bid` has the type that the source returns. A block can be anywhere in a server component,
in a layout, in a `<tbody>` or in an `await` block. It can hold components and islands. It
cannot hold another live block, an `await` block or `{children}` (`WEFT0027`).

An update shows what loading the page again would show. So a message for one time does not
belong in a block: put the fields and errors of a [form](routing.md#forms-and-actions) and a `Flashed`
message outside it. For the state of a form, the compiler tells you (`WEFT0027`). A
[total](routing.md#totals-while-people-type) can be in a block: after an update, the browser
computes it from the new data and what people have typed.

## Load from a database

The function of a source does not see the request, so it cannot take the database from
there, as the pages in the [tutorial](tutorial.md#2-add-the-database) do. Make the source
where you have the database, and put both in the request. This example adds a page to the
tutorial's app. `WithDB` runs once for each app, so the source is made once too:

```go
// app/db.go
package app

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/weftwood/weftwood/query"
	"github.com/weftwood/weftwood/route"
)

var allTitles = query.New[string](`SELECT title FROM books ORDER BY id`)

// store is what the pages of one app share.
type store struct {
	db     *sql.DB
	titles *route.LiveSource[struct{}, []string]
}

type storeKey struct{}

// WithDB gives every request that next handles the database and its live data.
func WithDB(db *sql.DB, next http.Handler) http.Handler {
	s := &store{db: db}
	s.titles = route.NewLive("titles", func(ctx context.Context, _ struct{}) ([]string, error) {
		return allTitles.All(ctx, db)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), storeKey{}, s)))
	})
}

func storeOf(r *http.Request) *store {
	return r.Context().Value(storeKey{}).(*store)
}

func dbOf(r *http.Request) *sql.DB { return storeOf(r).db }
```

A page gets the source from the request, and calls `Changed` after it has written:

```weft
// app/titles/page.weft
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct {
	Titles route.Live[[]string]
}

func load(r *http.Request, _ Params) (Data, error) {
	titles, err := storeOf(r).titles.Get(r, struct{}{})
	return Data{Titles: titles}, err
}

type Form struct {
	Title string `required:"true" maxlength:"120"`
}

func action(r *http.Request, _ Params, form Form, _ *route.FormErrors) error {
	if _, err := addBook.Run(r.Context(), dbOf(r), form.Title, "Unknown", ""); err != nil {
		return err
	}
	storeOf(r).titles.Changed(struct{}{})
	return nil
}

component Page(data Data, form FormState) {
	<h1>Titles</h1>
	<button type="button" data-weft-pause="live">Pause updates</button>
	live titles := data.Titles {
		<ul>
			for _, title := range titles {
				<li>{title}</li>
			}
		</ul>
	}
	<form method="post" action={form.URL}>
		<label for={form.Fields.Title.ID()}>Title</label>
		<input weft:field={form.Fields.Title}>
		<button type="submit">Add</button>
	</form>
}
```

Call `Changed` in the other actions that change the titles too. `main.go` stays as it is.

In a test, each `newHandler` has its own source, which reads the database that you give it.
`testDB` is the function from the [tutorial's tests](tutorial.md#6-test-it):

```go
// live_test.go
package main

import (
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestTitlesAreLive(t *testing.T) {
	h, other := newHandler(testDB(t)), newHandler(testDB(t))
	ada, alan := webtest.Open(t, h, "/titles"), webtest.Open(t, h, "/titles")
	grace := webtest.Open(t, other, "/titles") // another app, with its own database

	alan.Fill("Title", "Dune")
	alan.Click("Add")
	ada.See("Dune")

	grace.Fill("Title", "Emma")
	grace.Click("Add")
	grace.See("Emma")
	grace.DontSee("Dune")
	ada.DontSee("Emma")
}
```

## The key says who may see it

After a change, the source loads the value once for each key, however many pages show it.
So everything that the value depends on must be in the key. For the messages of one person,
the key is that person:

```go
messages, err := liveMessages.Get(r, currentUser(r).ID)
```

A key can be any type that `==` can compare, such as a struct with a user and a project. Use
`struct{}` for a value that there is only one of. The function of a source gets a context
without the values of the request, so it cannot use the signed-in user by mistake.

The markup itself is made for each visitor. A block may use other data of the page, which
stays as it was when the page was opened.

Do not change a value that you got from a source, such as the items of a slice: other pages
are reading the same one.

## What stays when a block updates

The browser changes only what is different between the old and the new markup of the server.
So the text in a field, the place of the cursor, an open `<details>`, scrolling and the
focus stay, unless the server changes that very thing. Even then, a field keeps what
someone is typing in it.

- Give the items of a list an `id`, or `data-k` with a unique value. Then an item that
  moves keeps its state.
- An island keeps its state while its props stay the same. With other props it starts
  again. Put an island that people type in outside the block, or do not pass it what
  changes.

## Let people pause it

Things that change by themselves can make a page hard to read. When a page updates more than
now and then, [WCAG 2.2.2](https://www.w3.org/WAI/WCAG22/Understanding/pause-stop-hide.html)
asks for a way to stop it. This button does, with no script of your own:

```html
<button type="button" data-weft-pause="live">Pause updates</button>
```

It gets `aria-pressed`, so keep its text the same in both states. Updates stay paused on the
next pages, until people press it again or load a page anew. It then shows at once what has
changed meanwhile. `weft build` warns (`WEFT0035`) if an app with live blocks has no such
control.

A screen reader does not read updates aloud. Add `aria-live="polite"` to a short text that
matters, inside the block, and not to a whole list.

## Show the connection

`<html>` has the attribute `data-weft-live` on pages with live blocks:

| Value | Meaning |
| --- | --- |
| `on` | The page is up to date. |
| `off` | The server cannot be reached. The page keeps trying. |
| `paused` | The visitor has paused the updates. |
| `ended` | The page, or the visitor's access to it, is gone. The page asks once more when its tab is shown again. |

```css
[data-weft-live="off"] main::before { content: "Reconnecting…"; }
html:not([data-weft-live]) [data-weft-pause] { display: none; }
```

The second rule hides the button while there is nothing to pause, and without JavaScript.

## How it works

The page asks for its own address once more, with the header `Weft-Live`. The server runs the
layouts and `load` as for a reload, keeps the live blocks, and sends those that change as
[server-sent events](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events).
All blocks of a page share one connection.

- **Access.** Your layouts decide on every connection, as they do for the page. The server
  ends a connection after five to six minutes and the browser opens a new one, so that is
  how long someone who has signed out can still get updates.
- **Nothing is missed.** The browser says which version of each block it has. After a
  lost connection or a restart of the server, it gets what is different, once.
- **Many changes.** Changes less than a tenth of a second apart are shown together.
- **Slow networks and proxies.** Some networks hold a stream back until it is complete.
  The browser notices after ten seconds, asks every five seconds instead, and tries a
  stream again later. It does the same where streams are cut off.
- **Hidden tabs** close their connection after ten seconds and catch up when they are
  shown. Over HTTP/1.1, browsers allow only six connections to a site for all tabs together,
  so serve the app over HTTP/2, which nearly every proxy does.
- **Errors.** When loading a change fails, the error is reported once through
  `route.Options.OnError`, pages keep what they show, and the source tries again. When the
  function returns `route.NotFound()`, pages keep what they show and stop.

The module for this is about 2 kB, and only pages with live blocks load it. An open page
costs the server less than 80 kB of memory, and a change reaches 1,000 open pages in about
20 milliseconds on a laptop.

## Behind a proxy

The response has the headers that keep nginx and most CDNs from holding it back. A proxy
must allow a response that lasts: the server writes something every 20 seconds, and the
usual limits are 60 seconds or more. `serve.Run` ends the streams when the app shuts down, so
they do not hold up a deploy.

## More than one server

`Changed` updates the pages that are connected to the same process. When the app runs in
several, pass each change on to the others. `route.RelayLive` gives you a short message for
every change, and `route.LiveChanged` takes it in the other processes. PostgreSQL can carry
it, here with [pgx](https://github.com/jackc/pgx):

```go
func relayLive(ctx context.Context, pool *pgxpool.Pool) {
	route.RelayLive(func(message string) {
		if _, err := pool.Exec(ctx, "SELECT pg_notify('live', $1)", message); err != nil {
			slog.Error("tell other servers of a change", "error", err)
		}
	})
	go func() {
		for ctx.Err() == nil {
			if err := listen(ctx, pool); err != nil && ctx.Err() == nil {
				slog.Error("listen for changes", "error", err)
				time.Sleep(time.Second)
			}
		}
	}()
}

func listen(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN live"); err != nil {
		return err
	}
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if err := route.LiveChanged(n.Payload); err != nil {
			slog.Error("change from another server", "error", err)
		}
	}
}
```

Call `relayLive` in `main` before the server starts. Keys must then be values that
`encoding/json` can write and read, and PostgreSQL takes messages of up to 8,000 bytes. If a
message gets lost, a page shows the change after six minutes at most.

## Two visitors in a test

Live blocks also work in [tests without a browser](testing.md):

```go
ada, alan := webtest.Open(t, h, "/auctions/clock"), webtest.Open(t, h, "/auctions/clock")
alan.Fill("Bid", "200")
alan.Click("Place bid")
ada.See("Highest bid: $200")
```

See [examples/live](../examples/live) for a small auction with a live list, a live page and
tests in Chrome.
