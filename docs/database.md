# Database

Weftwood apps use `database/sql` with the driver you choose. The `migrate`
package creates and changes the tables, and the `query` package loads rows into
Go structs. They support PostgreSQL 14+ and SQLite 3.35+, and add no
dependencies and no tool to install.

## Queries

You write SQL, and say which Go type a row is:

```go
type Note struct {
    ID         int64
    Title      string
    ArchivedAt *time.Time // NULL is nil
}

var (
    notesOf    = query.New[Note](`SELECT id, title, archived_at FROM notes WHERE user_id = $1 ORDER BY id`)
    noteByID   = query.New[Note](`SELECT id, title, archived_at FROM notes WHERE id = $1 AND user_id = $2`)
    addNote    = query.New[int64](`INSERT INTO notes (user_id, title) VALUES ($1, $2) RETURNING id`)
    deleteNote = query.NewCommand(`DELETE FROM notes WHERE id = $1 AND user_id = $2`)
)

notes, err := notesOf.All(ctx, db, user.ID)
note, err := noteByID.One(ctx, db, id, user.ID)
id, err := addNote.One(ctx, db, user.ID, "Groceries")
deleted, err := deleteNote.Run(ctx, db, id, user.ID) // the number of rows
```

- `db` is a `*sql.DB`, or a `*sql.Tx` to do several things in one transaction.
- `One` returns `sql.ErrNoRows` if there is no row, and an error if there are
  several. In a page loader, turn the first into a 404:

  ```go
  if errors.Is(err, sql.ErrNoRows) {
      return Data{}, route.NotFound()
  }
  ```

- `Each` reads a large result row by row: `for note, err := range q.Each(ctx, db)`.
- A field matches the column with its name in snake case: `UserID` is `user_id`.
  Use the tag `db:"name"` for another name and `db:"-"` for a field that is not a
  column. Put a shared struct inside another one to add columns to it.
- A column without a field is an error, and so is a field without a column. A
  misspelled name never becomes an empty value.
- A column that can be `NULL` needs a pointer or `sql.Null[T]`.
- For optional filters, sorting and pages, see the next section. For other SQL that
  you put together at run time, use `query.All[Note](ctx, db, text, args...)` and
  `query.One`. Pass values in `args`, never inside the text.

## Transactions

`query.Tx` runs a function in a transaction, commits it when it returns `nil`, and
rolls it back on an error or panic (a panic continues after the rollback):

```go
err := query.Tx(ctx, db, func(tx *sql.Tx) error {
    if _, err := debit.Run(ctx, tx, fromID, amount); err != nil {
        return err
    }
    _, err := credit.Run(ctx, tx, toID, amount)
    return err
})
```

`query.TxRetry` does the same and retries transient conflicts with jittered backoff
(`MaxAttempts` defaults to 5; `Isolation` and `ReadOnly` pass through to `BeginTx`):

```go
err := query.TxRetry(ctx, db, &query.TxOptions{Isolation: sql.LevelSerializable}, func(tx *sql.Tx) error {
    // read and write using tx only
    return nil
})
```

- **The function can run more than once.** Do not put side effects that cannot be
  rolled back inside it — no sending email, no `live.Changed`, and no calls to external
  APIs. Run those after `TxRetry` returns `nil`, or enqueue a
  [background job](jobs.md#add-a-job) inside the transaction with `queue.In(tx)`.
- **Drivers that `TxRetry` recognizes:**
  - PostgreSQL: retries `40001` (serialization failure) and `40P01` (deadlock) with
    `pgx` or any driver whose error has `SQLState() string`.
  - SQLite: retries `SQLITE_BUSY` and `SQLITE_LOCKED` (including extended codes such
    as `SQLITE_BUSY_SNAPSHOT`) with `modernc.org/sqlite` or any driver whose error has
    `Code() int`. Drivers whose error does not implement `Code() int`, such as
    `github.com/mattn/go-sqlite3` and `github.com/ncruces/go-sqlite3`, are not retried
    automatically.
- Return the error of the database from the function, as it is or wrapped with `%w`.
  Otherwise `TxRetry` cannot see that it was a conflict.
- Other errors (such as constraint violations), panics and canceled contexts are never
  retried.

## Lists with filters, sorting and pages

`query.NewList` declares a query that people can filter and sort:

```go
var invoices = query.NewList[InvoiceRow](query.ListSQL{
    Select: `SELECT i.id, i.number, c.name AS customer, i.due_date
             FROM invoices i JOIN customers c ON c.id = i.customer_id`,
    Where:  `i.user_id = $1`,
    Order:  map[string]string{"due": "i.due_date", "customer": "c.name, i.number"},
    Key:    "i.id",
})

var (
    withStatus = invoices.Filter(`i.status = $1`)
    withText   = invoices.Filter(`lower(i.number) LIKE $1 OR lower(c.name) LIKE $1`)
)
```

A request picks the filters it needs, an order and a page:

```go
q := invoices.Query(user.ID).Order(sort, desc)
if status != "" {
    q.Where(withStatus, status)
}
if text != "" {
    q.Where(withText, "%"+strings.ToLower(text)+"%")
}
rows, total, err := q.Page(ctx, db, page, 20)
```

- In a page, `status`, `text`, `sort` and `page` come from its
  [`Query`](routing.md#values-in-the-address).
- `total` counts the rows on all pages. A page number after the last page gives the
  last page. `q.Count(ctx, db)` gives only this number, and
  `q.All(ctx, db)` returns every row, for example for an export.
- All SQL is fixed when the app starts. What people send only travels in arguments,
  and an unknown order sorts by the `Key`.
- `Where` holds for every row, whatever the filters are, so put the check of the owner
  there. Each filter counts its own arguments from `$1`.
- The `Key` is a column with another value in every row. Each order ends with it, so
  rows that are otherwise equal keep their place between pages. `desc` turns every
  column of an order around.
- `Select` ends before `WHERE`. For `GROUP BY` or `UNION`, select from a subquery:
  `SELECT … FROM (SELECT … GROUP BY …) AS totals`.

### Change all rows that match

An `Action` changes or deletes the rows of a list with the filters of the request, on all
pages. `$ROWS` stands for the `Key` of these rows:

```go
var setStatus = invoices.Action(`UPDATE invoices SET status = $1 WHERE id IN ($ROWS)`)

changed, err := q.Run(ctx, db, setStatus, "archived")
```

The `Where` of the list holds here too, so people cannot change the rows of others. The
arguments of the action start at `$1`. An action without `$ROWS` panics when the app starts.

## Test every query

One test checks all queries that the app declared with `New`, `NewCommand` and
`NewList`, with every filter, order and action, against the real tables:

```go
func TestQueries(t *testing.T) {
    db := testDB(t) // an empty database
    if _, err := migrate.Up(t.Context(), db, migrate.Postgres, migrations); err != nil {
        t.Fatal(err)
    }
    if err := query.Check(t.Context(), db); err != nil {
        t.Fatal(err)
    }
}
```

It reports wrong SQL, tables and columns that do not exist, and columns that do
not fit the struct, with the file and line of each query:

```
query at app/notes.go:12: ERROR: column "titel" does not exist (SQLSTATE 42703)
query at app/notes.go:15: the query has no column title for field Title of app.Note
```

So when a migration renames a column, the test lists the queries to change.
`Check` only sees packages that the test imports. It can't tell that a column may
be `NULL` or has another type than its field. It runs the queries in transactions
that it rolls back, so don't give it a database that matters.

## Migrations

Put numbered SQL files in a directory:

```sql
-- migrations/0001_notes.sql
CREATE TABLE notes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title TEXT NOT NULL
);
CREATE INDEX notes_title ON notes (title);
```

On SQLite, open the database [as for background jobs](jobs.md#sqlite), with
`db.SetMaxOpenConns(8)`, because many connections at once make it slow. Then a query inside
a transaction must use `tx`, and one inside a loop over open rows, such as
[`Each`](#queries), can wait forever for a second connection.

Run them when the app starts, before it serves:

```go
//go:embed migrations/*.sql
var migrations embed.FS

db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
applied, err := migrate.Up(ctx, db, migrate.Postgres, migrations)
```

`Up` runs the files that this database has not had yet, in the order of their
numbers, and returns their names. The files are inside the binary, so a deploy
is still one file. It records what ran in the table `weft_migrations`.

`migrate.Status(ctx, db, migrate.Postgres, migrations)` reports each file's
`Version`, `Name`, whether it is `Applied` (with its UTC `AppliedAt` time), and
whether its checksum has `Changed` since it ran. Unlike `Up`, `Status` does not
create `weft_migrations`, take locks, or modify the database.

`weft dev` restarts the app when a `.sql` file changes, so a new file runs as
soon as you save it. Save it when it is complete, because a file that ran can't
be changed.

## Rules

- **Names** are a number, `_` and words: `0002_add_tags.sql` or
  `20261227093000_add_tags.sql`. Two files with the same number are an error.
- **Do not change a file after it ran.** `Up` returns an error if you do. Add a
  new file instead. In development you can also delete the database.
- **Files from another branch** may have a lower number than files that already
  ran. They run at the next start.
- **There are no down migrations.** To undo a change, add a file that undoes it.

## When a file fails

Each file runs in one transaction, together with the record that it ran. If it
fails, the database is as it was before that file. Fix the file and start the
app again; there is nothing to repair. Files before it stay.

## Several servers

Servers that start at the same time take turns, so each file runs once. While a
new version starts, the old one still uses the database. Make changes that both
can use: add a column first, and remove the old one in a later deploy.

An older version starts on a newer database without an error, so you can go
back to the previous version of the app.

On PostgreSQL, changing a busy table waits for the queries that use it, and new
queries wait behind the change. Give up instead of blocking the app for long:

```sql
SET LOCAL lock_timeout = '5s';
ALTER TABLE notes ADD COLUMN archived BOOLEAN NOT NULL DEFAULT false;
```

The lock that makes servers take turns belongs to a connection. If you use
PgBouncer with transaction pooling, or a hosted database's pooled address, give
`Up` a `*sql.DB` with the direct address.

## Without a transaction

A few statements can't run in a transaction. Give such a statement its own file,
with this first line:

```sql
-- weft:no-transaction
CREATE INDEX CONCURRENTLY notes_created ON notes (created_at);
```

If a file like this fails, `Up` runs the whole file again at the next start. A
failed `CREATE INDEX CONCURRENTLY` leaves an invalid index, so the next start
says that it already exists. Run `DROP INDEX notes_created` and start again. Do
not add `IF NOT EXISTS`: it would accept the invalid index.

On SQLite you need this to rebuild a table that others refer to, because
`PRAGMA foreign_keys` has no effect in a transaction:

```sql
-- weft:no-transaction
PRAGMA foreign_keys = OFF;
BEGIN;
-- create the new table, copy the rows, drop the old table, rename the new one
COMMIT;
PRAGMA foreign_keys = ON;
```

SQLite has no lock for such a file, so start one process at a time when you add
one.

## Tables of other packages

`jobs` and `ratelimit` create their own tables with their `Migrate` methods.
You can call those after `Up`, or copy the SQL from `jobs.Schema()` into a file.
[`rollout.Share`](deploy.md#rolling-deploys) creates its tables too, unless you copied
`rollout.Schema()`.
