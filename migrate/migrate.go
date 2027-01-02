// Package migrate brings an application's PostgreSQL or SQLite database up to
// date with numbered SQL files. It needs no driver of its own and no tool.
package migrate

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/weftwood/weftwood/internal/sqldb"
)

// Dialect selects the SQL for a database.
type Dialect int

const (
	Postgres Dialect = iota + 1 // PostgreSQL 14 or later
	SQLite                      // SQLite 3.35 or later
)

const (
	noTransaction = "-- weft:no-transaction"
	poll          = 100 * time.Millisecond
)

const table = `CREATE TABLE IF NOT EXISTS weft_migrations (
	version BIGINT PRIMARY KEY,
	name TEXT NOT NULL,
	checksum TEXT NOT NULL,
	applied_at BIGINT NOT NULL
)`

var (
	fileName = regexp.MustCompile(`^([0-9]{1,18})_[A-Za-z0-9_-]+\.sql$`)
	control  = regexp.MustCompile(`(?im)^\s*(?:BEGIN|START|COMMIT|ROLLBACK)(?:\s+(?:TRANSACTION|WORK|IMMEDIATE|EXCLUSIVE|DEFERRED))*\s*;`)
)

type migration struct {
	version  int64
	name     string
	sql      string
	checksum string
	bare     bool // without a transaction
}

// Up runs the .sql files of files that the database has not had yet, ordered by
// the number that starts their name, such as 0002_add_notes.sql. It returns the
// names of those it ran.
//
// Each file runs in a transaction together with the record that it ran, so a
// file that fails changes nothing. Files that come before it stay. Servers that
// start at once take turns, so call Up at every start, before serving.
//
// Up refuses to run anything if a file changed after it ran. It ignores records
// of files it does not know, because an older version of an app can start after
// a newer one.
func Up(ctx context.Context, db *sql.DB, dialect Dialect, files fs.FS) (applied []string, err error) {
	if db == nil {
		return nil, errors.New("migrate: the database is nil")
	}
	if dialect != Postgres && dialect != SQLite {
		return nil, errors.New("migrate: the dialect must be Postgres or SQLite")
	}
	list, err := read(files)
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	r := runner{conn, dialect}
	defer r.close()
	if applied, err = r.up(ctx, list); err != nil {
		return applied, fmt.Errorf("migrate: %w", err)
	}
	return applied, nil
}

// State describes one migration file and whether the database has run it.
type State struct {
	Version   int64
	Name      string
	Applied   bool
	AppliedAt time.Time // zero when not applied; UTC when applied
	Changed   bool      // true if Applied and the file's checksum differs from what ran
}

// Status reports each .sql file in files, ordered by version, along with
// whether the database has run it and whether the file has changed since.
// Unlike Up, Status does not create tables, take locks, or modify the database.
func Status(ctx context.Context, db *sql.DB, dialect Dialect, files fs.FS) ([]State, error) {
	if db == nil {
		return nil, errors.New("migrate: the database is nil")
	}
	if dialect != Postgres && dialect != SQLite {
		return nil, errors.New("migrate: the dialect must be Postgres or SQLite")
	}
	list, err := read(files)
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	var exists int
	existsQuery := "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'weft_migrations'"
	if dialect == Postgres {
		existsQuery = "SELECT CASE WHEN to_regclass('weft_migrations') IS NULL THEN 0 ELSE 1 END"
	}
	if err := db.QueryRowContext(ctx, existsQuery).Scan(&exists); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if exists == 0 {
		states := make([]State, 0, len(list))
		for _, m := range list {
			states = append(states, State{Version: m.version, Name: m.name})
		}
		return states, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT version, checksum, applied_at FROM weft_migrations")
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	defer rows.Close()
	type record struct {
		checksum  string
		appliedAt int64
	}
	done := make(map[int64]record)
	for rows.Next() {
		var version int64
		var rec record
		if err := rows.Scan(&version, &rec.checksum, &rec.appliedAt); err != nil {
			return nil, fmt.Errorf("migrate: %w", err)
		}
		done[version] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	states := make([]State, 0, len(list))
	for _, m := range list {
		state := State{Version: m.version, Name: m.name}
		if rec, ok := done[m.version]; ok {
			state.Applied = true
			state.AppliedAt = time.UnixMilli(rec.appliedAt).UTC()
			state.Changed = rec.checksum != m.checksum
		}
		states = append(states, state)
	}
	return states, nil
}

func read(files fs.FS) ([]migration, error) {
	var list []migration
	err := fs.WalkDir(files, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path.Ext(file) != ".sql" {
			return err
		}
		name := path.Base(file)
		m := fileName.FindStringSubmatch(name)
		if m == nil {
			return fmt.Errorf("%s: name it with a number and words, such as 0002_add_notes.sql", file)
		}
		data, err := fs.ReadFile(files, file)
		if err != nil {
			return err
		}
		// Git can change line ends, which is not a change of the migration.
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("%s is empty", file)
		}
		version, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return err
		}
		sum := sha256.Sum256([]byte(text))
		first, _, _ := strings.Cut(text, "\n")
		bare := strings.TrimSpace(first) == noTransaction
		if !bare && control.MatchString(text) {
			return fmt.Errorf("%s: remove BEGIN and COMMIT, each file already runs in a transaction; to do without one, start the file with %s", file, noTransaction)
		}
		list = append(list, migration{version, name, text, hex.EncodeToString(sum[:]), bare})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("found no .sql files; check the go:embed pattern")
	}
	slices.SortFunc(list, func(a, b migration) int { return cmp.Compare(a.version, b.version) })
	for i := 1; i < len(list); i++ {
		if list[i].version == list[i-1].version {
			return nil, fmt.Errorf("%s and %s have the same number", list[i-1].name, list[i].name)
		}
	}
	return list, nil
}

type runner struct {
	conn    *sql.Conn
	dialect Dialect
}

func (r runner) exec(ctx context.Context, query string, args ...any) error {
	_, err := r.conn.ExecContext(ctx, query, args...)
	return err
}

// drop closes the connection instead of giving it back to the pool, which also
// ends its transaction and its lock.
func (r runner) drop() {
	_ = r.conn.Raw(func(any) error { return driver.ErrBadConn })
}

// close ends the use of the connection. A PostgreSQL file can change settings
// of the connection, as those of pg_dump do, so the app does not get it back.
// A SQLite connection can be the whole database, so it stays.
func (r runner) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if r.dialect == Postgres {
		_ = r.exec(ctx, "SELECT pg_advisory_unlock("+strconv.Itoa(sqldb.MigrateLock)+")")
		r.drop()
	}
	_ = r.conn.Close()
}

func (r runner) up(ctx context.Context, list []migration) (applied []string, err error) {
	if r.dialect == Postgres {
		// Ask again and again instead of waiting inside one statement, which
		// would keep a snapshot that CREATE INDEX CONCURRENTLY waits for.
		if err := retry(ctx, func() (bool, error) {
			var ok bool
			err := r.conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock("+strconv.Itoa(sqldb.MigrateLock)+")").Scan(&ok)
			return ok, err
		}); err != nil {
			return nil, err
		}
	}
	if err := r.whenFree(ctx, table); err != nil {
		return nil, err
	}
	done, err := r.done(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		if sum, ok := done[m.version]; ok && sum != m.checksum {
			return nil, changed(m)
		}
	}
	for _, m := range list {
		if _, ok := done[m.version]; ok {
			continue
		}
		ran, err := r.run(ctx, m)
		if err != nil {
			return applied, fmt.Errorf("%s: %w", m.name, err)
		}
		if ran {
			applied = append(applied, m.name)
		}
	}
	return applied, nil
}

func changed(m migration) error {
	return fmt.Errorf("%s changed after it ran on this database; restore it and put the change in a new file (or, for a database you can lose, delete the database)", m.name)
}

func (r runner) done(ctx context.Context) (map[int64]string, error) {
	rows, err := r.conn.QueryContext(ctx, "SELECT version, checksum FROM weft_migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	done := make(map[int64]string)
	for rows.Next() {
		var version int64
		var sum string
		if err := rows.Scan(&version, &sum); err != nil {
			return nil, err
		}
		done[version] = sum
	}
	return done, rows.Err()
}

func (r runner) run(ctx context.Context, m migration) (ran bool, err error) {
	defer func() {
		if err == nil && ran {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := r.exec(ctx, "ROLLBACK"); err != nil && !strings.Contains(err.Error(), "no transaction is active") {
			r.drop()
		}
	}()
	if m.bare {
		if ran, err := r.ran(ctx, m); ran || err != nil {
			return false, err
		}
		if err := r.exec(ctx, m.sql); err != nil {
			return false, err
		}
	}
	start := "BEGIN"
	if r.dialect == SQLite {
		start = "BEGIN IMMEDIATE" // the lock that makes other processes wait
	}
	if err := r.whenFree(ctx, start); err != nil {
		return false, err
	}
	if !m.bare {
		if ran, err := r.ran(ctx, m); ran || err != nil {
			return false, err
		}
		if err := r.exec(ctx, m.sql); err != nil {
			return false, err
		}
	}
	if r.dialect == Postgres {
		// The file may have changed where tables are looked up.
		if err := r.exec(ctx, "RESET search_path"); err != nil {
			return false, err
		}
	}
	if err := r.exec(ctx, fmt.Sprintf("INSERT INTO weft_migrations (version, name, checksum, applied_at) VALUES (%d, '%s', '%s', %d)",
		m.version, m.name, m.checksum, time.Now().UnixMilli())); err != nil {
		return false, err
	}
	return true, r.exec(ctx, "COMMIT")
}

// ran reports whether another process ran m since up looked, which SQLite
// allows until BEGIN IMMEDIATE.
func (r runner) ran(ctx context.Context, m migration) (bool, error) {
	if r.dialect == Postgres {
		return false, nil
	}
	done, err := r.done(ctx)
	if err != nil {
		return false, err
	}
	sum, ok := done[m.version]
	if ok && sum != m.checksum {
		return true, changed(m)
	}
	return ok, nil
}

// whenFree runs a statement that can find a SQLite database locked. How long
// SQLite itself waits depends on the application's connection settings.
func (r runner) whenFree(ctx context.Context, query string) error {
	if r.dialect == Postgres {
		return r.exec(ctx, query)
	}
	return retry(ctx, func() (bool, error) {
		err := r.exec(ctx, query)
		if err != nil && (strings.Contains(err.Error(), "database is locked") || strings.Contains(err.Error(), "SQLITE_BUSY")) {
			return false, nil
		}
		return err == nil, err
	})
}

func retry(ctx context.Context, try func() (bool, error)) error {
	for {
		if ok, err := try(); ok || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for another process to finish its migrations: %w", ctx.Err())
		case <-time.After(poll):
		}
	}
}
