# Database

Weftwood apps use `database/sql` with the driver you choose. The `migrate`
package creates and changes the tables. It supports PostgreSQL 14+ and SQLite
3.35+, and adds no dependencies and no tool to install.

## Set up

Put numbered SQL files in a directory:

```sql
-- migrations/0001_notes.sql
CREATE TABLE notes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title TEXT NOT NULL
);
CREATE INDEX notes_title ON notes (title);
```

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
