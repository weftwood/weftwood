# Tutorial: a reading list

You build a small app from start to finish: a list of books in a SQLite database, with a
form, a page for each book, a filter that works while you type, and tests. It ends as one
file that you can copy to a server.

You need Go 1.26 or later and nothing else. The finished app is in
[examples/reading-list](../examples/reading-list).

## 1. Create the app

```sh
go install github.com/weftwood/weftwood/cmd/weft@latest
weft new reading-list
cd reading-list
go tool weft dev
```

Open `http://127.0.0.1:3000`. Leave `weft dev` running: it rebuilds the app when you save a
file, and shows errors in the browser. Use a second terminal for the other commands.

- `app/` has the pages. `app/page.weft` is `/`, and `app/layout.weft` is around every page.
- `components/` has the UI components. They are yours to change.
- `main.go` starts the server.
- Files that end in `_weft.go` or `_weft.client.ts`, and `webassets/`, are generated.

The new app has a page with messages as an example. Remove it, and the tests for it, and add
two components that you need later:

```sh
rm -r app/messages app/messages.go main_test.go
go tool weft add alert badge
```

The menu in `app/layout.weft` still has a link to that page. Links like `Path.Messages()`
are Go functions, so the error in your browser tells you that the page is gone. Remove the
link and change the name of the app, so that the `nav` element is:

```weft
<nav class="mx-auto flex h-14 max-w-2xl items-center gap-6 px-6 text-sm" aria-label="Main">
	<a class="font-semibold tracking-tight" href={Path.Root()}>Reading list</a>
</nav>
```

Change the title at the top of the file too:

```weft
func metadata(_ Params) route.Metadata {
	return route.Metadata{
		Title:    "Reading list",
		Meta:     map[string]string{"description": "Built with Weftwood."},
		Property: map[string]string{"og:site_name": "Reading list"},
	}
}
```

## 2. Add the database

Weftwood uses `database/sql` from Go's standard library, with the driver you choose. This
one is written in Go, so you need no C compiler:

```sh
go get modernc.org/sqlite
```

Tables are made by migrations: numbered SQL files that each run once. Create
`migrations/0001_books.sql`:

```sql
CREATE TABLE books (
	id INTEGER PRIMARY KEY,
	title TEXT NOT NULL,
	author TEXT NOT NULL,
	notes TEXT NOT NULL,
	read BOOLEAN NOT NULL DEFAULT FALSE
);
```

Pages need a way to reach the database. Create `app/db.go`, which puts it in the context of
each request. There is no global variable, so every test can have its own database:

```go
package app

import (
	"context"
	"database/sql"
	"net/http"
)

type dbKey struct{}

// WithDB gives every request that next handles the database.
func WithDB(db *sql.DB, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), dbKey{}, db)))
	})
}

func dbOf(r *http.Request) *sql.DB {
	return r.Context().Value(dbKey{}).(*sql.DB)
}
```

Now open the database in `main.go`. The imports are:

```go
import (
	"context"
	"database/sql"
	"embed"
	"flag"
	"log"
	"net/http"
	"os"

	_ "modernc.org/sqlite"

	"github.com/weftwood/weftwood/migrate"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"

	"reading-list/app"
	"reading-list/webassets"
)
```

Add this above `newHandler`. The migrations become part of the program, and run when it
starts:

```go
//go:embed migrations/*.sql
var migrations embed.FS

// openDB opens the database and brings its tables up to date.
func openDB(ctx context.Context, file string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// More connections at once make SQLite slower. Code that holds one, such as a
	// transaction or a loop over open rows, must not ask for a second.
	db.SetMaxOpenConns(8)
	if _, err := migrate.Up(ctx, db, migrate.SQLite, migrations); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
```

`newHandler` takes the database:

```go
func newHandler(db *sql.DB) http.Handler {
```

It wraps the pages in `WithDB`, in the line that mounts them:

```go
handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(app.WithDB(db, pages)))
```

And `main` opens the database first. `/readyz` tells a load balancer whether the app can
answer, so it asks the database:

```go
func main() {
	addr := flag.String("addr", "", "listen address (default: all interfaces at $PORT, or 127.0.0.1:8080)")
	file := flag.String("db", "books.db", "file of the database")
	flag.Parse()
	db, err := openDB(context.Background(), *file)
	if err != nil {
		log.Fatal(err)
	}
	err = serve.Run(newHandler(db), serve.Options{Addr: *addr, LivePath: "/livez", ReadyPath: "/readyz", Ready: db.PingContext})
	db.Close()
	if err != nil {
		log.Fatal(err)
	}
}
```

Save, and reload the page. It is the same as before, but there is a new file `books.db`.
Add `books.db*` to `.gitignore`.

## 3. Show and add books

Start with the component that shows the list. Create `components/book-list.weft`:

```weft
package components

import "strconv"

// BookItem is what the list shows of a book.
type BookItem struct {
	ID     int
	Title  string
	Author string
	Read   bool
}

component BookList(Books []BookItem) {
	<ul class="divide-y divide-ui-border border-y border-ui-border">
		for _, b := range Books {
			<li class="flex items-center justify-between gap-4 py-4">
				<div>
					<a class="font-medium hover:underline" href={"/books/" + strconv.Itoa(b.ID)}>{b.Title}</a>
					<p class="text-sm text-ui-muted-foreground">{b.Author}</p>
				</div>
				if b.Read {
					<Badge Variant="secondary">Read</Badge>
				}
			</li>
		}
	</ul>
}
```

A `.weft` file is Go with components. HTML is written as it is, `{…}` shows a value and
escapes it, and `if` and `for` are the ones from Go. The links lead to a page that you make
in the next step.

Create `app/books.go` with every query that the app needs:

```go
package app

import (
	"github.com/weftwood/weftwood/query"

	ui "reading-list/components"
)

// Book is a row of the table books.
type Book struct {
	ID     int
	Title  string
	Author string
	Notes  string
	Read   bool
}

var (
	allBooks   = query.New[ui.BookItem](`SELECT id, title, author, read FROM books ORDER BY id DESC`)
	bookByID   = query.New[Book](`SELECT id, title, author, notes, read FROM books WHERE id = $1`)
	addBook    = query.NewCommand(`INSERT INTO books (title, author, notes) VALUES ($1, $2, $3)`)
	toggleRead = query.NewCommand(`UPDATE books SET read = NOT read WHERE id = $1`)
	deleteBook = query.NewCommand(`DELETE FROM books WHERE id = $1`)
)
```

`query.New` says which Go type a row is. The list does not show the notes, so its query does
not load them. You test all of these queries with one line in step 6.

Replace `app/page.weft`:

```weft
package app

import (
	"net/http"
	"strings"

	"github.com/weftwood/weftwood/route"

	ui "reading-list/components"
)

type Data struct {
	Books   []ui.BookItem
	Message route.FlashMessage
}

func load(r *http.Request, _ Params) (Data, error) {
	books, err := allBooks.All(r.Context(), dbOf(r))
	return Data{Books: books, Message: route.Flashed(r)}, err
}

// The tags are checked in the browser and again on the server.
type Form struct {
	Title  string `required:"true" maxlength:"120"`
	Author string `required:"true" maxlength:"120"`
	Notes  string `maxlength:"500"`
}

func (f Form) Validate(errs *route.FormErrors) {
	if strings.TrimSpace(f.Title) == "" {
		errs.SetField(FormFieldNames().Title, "Enter a title.")
	}
}

func action(r *http.Request, _ Params, form Form, _ *route.FormErrors) error {
	title := strings.TrimSpace(form.Title)
	if _, err := addBook.Run(r.Context(), dbOf(r), title, form.Author, form.Notes); err != nil {
		return err
	}
	route.Flash(r, "success", title+" is on your list.")
	return nil // back to this page
}

component Page(data Data, form FormState) {
	<h1 class="text-3xl font-semibold tracking-tight">Reading list</h1>
	if data.Message.Text != "" {
		<ui.Alert Kind={data.Message.Kind}>{data.Message.Text}</ui.Alert>
	}
	<ui.Card>
		<form class="grid gap-4" method="post" action={form.URL}>
			<div class="grid gap-4 sm:grid-cols-2">
				<div class="grid content-start gap-1.5">
					<ui.Label For={form.Fields.Title.ID()}>Title</ui.Label>
					<ui.Input Field={form.Fields.Title} />
				</div>
				<div class="grid content-start gap-1.5">
					<ui.Label For={form.Fields.Author.ID()}>Author</ui.Label>
					<ui.Input Field={form.Fields.Author} />
				</div>
			</div>
			<div class="grid gap-1.5">
				<ui.Label For={form.Fields.Notes.ID()}>Notes</ui.Label>
				<ui.Textarea Field={form.Fields.Notes} />
			</div>
			<div><ui.Button Type="submit">Add book</ui.Button></div>
		</form>
	</ui.Card>
	if len(data.Books) == 0 {
		<p class="rounded-xl border border-dashed border-ui-border px-6 py-10 text-center text-sm text-ui-muted-foreground">No books yet. Add the first one.</p>
	} else {
		<ui.BookList Books={data.Books} />
	}
}
```

- `load` runs before the page is shown and returns its `Data`.
- `Form` describes the form. Its tags become attributes such as `required` in the browser,
  and the server checks them again. `Validate` is for rules that tags cannot express.
- `action` runs when a valid form is sent. Then the visitor is sent back to the page, so
  that a reload does not add the book twice. `route.Flash` leaves a message for that page.
- `ui.Input` shows the error of its field and keeps what the visitor typed.

Try it: add a book, then send a title that is only spaces. The form works without
JavaScript, too.

## 4. A page for each book

The directory `[id]` matches any text in the address, which the page gets as `Params.ID`.
Create `app/books/[id]/page.weft`:

```weft
package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/weftwood/weftwood/route"

	ui "reading-list/components"
)

type Data struct {
	Book Book
}

func load(r *http.Request, p Params) (Data, error) {
	id, err := strconv.Atoi(p.ID)
	if err != nil {
		return Data{}, route.NotFound()
	}
	book, err := bookByID.One(r.Context(), dbOf(r), id)
	if errors.Is(err, sql.ErrNoRows) {
		return Data{}, route.NotFound()
	}
	return Data{Book: book}, err
}

func metadata(_ Params, data Data) route.Metadata {
	return route.Metadata{Title: data.Book.Title}
}

type ToggleForm struct{}

func actionToggle(r *http.Request, p Params, _ ToggleForm, _ *route.FormErrors) error {
	_, err := toggleRead.Run(r.Context(), dbOf(r), p.ID)
	return err // nil goes back to this page
}

type DeleteForm struct{}

func actionDelete(r *http.Request, p Params, _ DeleteForm, _ *route.FormErrors) error {
	if _, err := deleteBook.Run(r.Context(), dbOf(r), p.ID); err != nil {
		return err
	}
	route.Flash(r, "success", "The book is deleted.")
	return route.Redirect(Path.Root(), http.StatusSeeOther)
}

component Page(data Data, toggleForm ToggleFormState, deleteForm DeleteFormState) {
	<article class="grid justify-items-start gap-6">
		<a class="text-sm text-ui-muted-foreground hover:text-ui-foreground" href={Path.Root()}>← All books</a>
		<div class="grid gap-1">
			<h1 class="text-3xl font-semibold tracking-tight text-balance">{data.Book.Title}</h1>
			<p class="text-ui-muted-foreground">by {data.Book.Author}</p>
		</div>
		if data.Book.Read {
			<ui.Badge Variant="secondary">Read</ui.Badge>
		} else {
			<ui.Badge Variant="outline">Unread</ui.Badge>
		}
		if data.Book.Notes != "" {
			<p class="whitespace-pre-wrap text-pretty">{data.Book.Notes}</p>
		}
		<div class="flex flex-wrap gap-2">
			<form method="post" action={toggleForm.URL}>
				<ui.Button Type="submit">
					if data.Book.Read {
						Mark as unread
					} else {
						Mark as read
					}
				</ui.Button>
			</form>
			<form method="post" action={deleteForm.URL}>
				<ui.Button Type="submit" Variant="outline">Delete</ui.Button>
			</form>
		</div>
	</article>
}
```

- `route.NotFound()` shows `app/not-found.weft` with the status 404. Try `/books/99`.
- A page can have several forms. `ToggleForm` belongs to `actionToggle` and to the
  `toggleForm` that `Page` takes. These two have no fields, only a button.
- Both change data, so they are forms and not links. Browsers and search engines may open
  any link they see.

## 5. Filter while typing

So far the browser runs none of your code. A filter that reacts to each key needs some, so
make the list an island: a component that Go renders first and that then keeps running in
the browser. Replace `components/book-list.weft`:

```weft
package components

import (
	"strconv"
	"strings"
)

// BookItem is what the list shows of a book.
type BookItem struct {
	ID     int
	Title  string
	Author string
	Read   bool
}

type BookListProps struct {
	Books []BookItem
}

//weft:shared
func matching(books []BookItem, text string, unread bool) []BookItem {
	var found []BookItem
	for _, b := range books {
		if unread && b.Read {
			continue
		}
		if strings.Contains(strings.ToLower(b.Title+" "+b.Author), strings.ToLower(text)) {
			found = append(found, b)
		}
	}
	return found
}

//weft:shared
func bookURL(id int) string { return "/books/" + strconv.Itoa(id) }

island component BookList(props BookListProps) {
	state text = ""
	state unread = false
	computed visible = matching(props.Books, text, unread)
	<section class="grid gap-4" aria-label="Books">
		<div class="flex flex-wrap items-center gap-4">
			<input class="ui-control min-w-48 flex-1" type="search" aria-label="Filter books" placeholder="Filter by title or author" on:input={(event) => text.set(event.currentTarget.value)}>
			<label class="ui-choice"><input class="ui-checkbox" type="checkbox" on:change={(event) => unread.set(event.currentTarget.checked)}> Unread only</label>
		</div>
		<ul class="divide-y divide-ui-border border-y border-ui-border">
			for _, b := range visible key={b.ID} {
				<li class="flex items-center justify-between gap-4 py-4">
					<div>
						<a class="font-medium hover:underline" href={bookURL(b.ID)}>{b.Title}</a>
						<p class="text-sm text-ui-muted-foreground">{b.Author}</p>
					</div>
					if b.Read {
						<Badge Variant="secondary">Read</Badge>
					}
				</li>
			}
		</ul>
		if len(visible) == 0 {
			<p class="text-sm text-ui-muted-foreground">No book matches.</p>
		}
	</section>
}
```

- `state` is a value that changes, and `computed` follows from others. When the visitor
  types, `text` changes, then `visible`, and then the list.
- `//weft:shared` makes a Go function work in the browser as well. The compiler translates
  it to TypeScript, so the first list and the filtered one follow the same rule.
- `key` tells the rows apart, so that a row that stays is not built again.
- The browser gets the props of an island, here every `BookItem`. Give an island only what
  visitors may see.

The page did not change: it still says `<ui.BookList Books={data.Books} />`.

## 6. Test it

`webtest` opens pages, fills in forms and runs islands, in Go and without a browser. Create
`main_test.go`:

```go
package main

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/weftwood/weftwood/query"
	"github.com/weftwood/weftwood/webtest"
)

func testDB(t *testing.T) *sql.DB {
	db, err := openDB(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestQueries(t *testing.T) {
	if err := query.Check(t.Context(), testDB(t)); err != nil {
		t.Fatal(err)
	}
}

func add(page *webtest.Page, title, author string) {
	page.Fill("Title", title)
	page.Fill("Author", author)
	page.Click("Add book")
	page.See(title + " is on your list.")
}

func TestBook(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/")
	page.See("No books yet.")
	add(page, "Dune", "Frank Herbert")

	page.Click("Dune")
	page.At("/books/1")
	page.Click("Mark as read")
	page.See("Mark as unread")

	page.Click("Delete")
	page.At("/")
	page.See("The book is deleted.")
	page.See("No books yet.")
}

func TestFilter(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/")
	add(page, "Dune", "Frank Herbert")
	add(page, "Emma", "Jane Austen")
	list := page.Within("ul")

	page.Fill("Filter books", "herb")
	list.See("Dune")
	list.DontSee("Emma")

	page.Fill("Filter books", "")
	page.Click("Emma")
	page.Click("Mark as read")
	page.Click("All books")
	page.Check("Unread only")
	page.Within("ul").See("Dune")
	page.Within("ul").DontSee("Emma")
}

func TestNeedsTitle(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/")
	page.Fill("Title", "   ")
	page.Fill("Author", "Frank Herbert")
	page.Click("Add book")
	page.Status(422)
	page.See("Enter a title.")
}

func TestMissingBook(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/books/7")
	page.Status(404)
	page.See("Page not found")
}
```

`query.Check` runs every query against the real tables, and reports columns that do not
exist or do not fit the struct.

```sh
go tool weft check
go tool weft test
```

`weft check` lists all errors in Go, `.weft` and TypeScript code. `weft test` builds the app
and runs its tests.

## 7. Ship it

```sh
go tool weft build
go build -o bin/reading-list .
./bin/reading-list -db books.db
```

The program has the pages, scripts, styles and migrations in it. Copy that one file to a
server and run it there. It listens at `127.0.0.1:8080`, or on all interfaces at `$PORT` if
that is set.

## What next

- Let people sign in, so that each has their own list: [authentication](auth.md).
- Use PostgreSQL: [database](database.md).
- Read what else a page can do: [routes](routing.md) and [components](compiler.md).
- Before many people use it: [running in production](deploy.md).
