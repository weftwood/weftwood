// Package rollout lets the servers of an app share their built files through
// the app's PostgreSQL or SQLite database. During a rolling deploy, old and new
// servers run side by side, and a page of one build can ask a server with
// another build for its scripts and styles.
//
// It needs no dependency outside the standard library, and apps that do not
// import it link no database code.
package rollout

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/internal/sqldb"
)

// Dialect selects the SQL for a database.
type Dialect int

const (
	Postgres Dialect = iota + 1 // PostgreSQL 14 or later
	SQLite                      // SQLite 3.35 or later
)

const (
	// keepBuilds is the number of builds whose files stay in the database.
	keepBuilds = 5
	// maxFile limits one version of a file, which is one parameter of a query.
	maxFile = 32 << 20
)

// The files of a build are a JSON array of names. Its id is the hash of that
// array: names contain a content hash, so builds with the same names have the
// same files. started_at is in Unix milliseconds. SQLite takes BYTEA as the name
// of any type, and keeps the bytes as they are.
//
// Share looks only for the last table, so that one must be created last.
const schema = `CREATE TABLE IF NOT EXISTS weft_rollout_files (
	name TEXT PRIMARY KEY,
	raw BYTEA NOT NULL,
	gzip BYTEA
);
CREATE TABLE IF NOT EXISTS weft_rollout_builds (
	id TEXT PRIMARY KEY,
	files TEXT NOT NULL,
	started_at BIGINT NOT NULL
);
`

// Schema returns the SQL of the tables, for use with a migration tool. It is
// the same for every dialect. Share creates the tables if they do not exist.
func Schema() string { return schema }

// Share stores the files of build in the database, and lets build serve the
// files that other servers stored there. Call it once at start, before the
// server listens. Any number of servers can call it at the same time.
//
// The database keeps the files of the 5 builds that started last. When Share
// returns an error, it has stored nothing, and build serves only its own files.
//
// Under weft dev there is only one server and its files change all the time, so
// Share does not use the database.
func Share(ctx context.Context, db *sql.DB, dialect Dialect, build *assets.Build) error {
	if db == nil {
		return errors.New("rollout: the database is nil")
	}
	if dialect != Postgres && dialect != SQLite {
		return errors.New("rollout: the dialect must be Postgres or SQLite")
	}
	if build == nil {
		return errors.New("rollout: the build is nil")
	}
	if build.Live() {
		return nil
	}
	s := store{db, dialect == Postgres}
	names, err := s.share(ctx, build)
	if err != nil {
		return fmt.Errorf("rollout: %w", err)
	}
	build.OnMissing(newFinder(names, s.list, s.read).find)
	return nil
}

type store struct {
	db       *sql.DB
	postgres bool
}

// share returns the names of all files that are in the database afterwards.
func (s store) share(ctx context.Context, build *assets.Build) ([]string, error) {
	own, err := build.Files()
	if err != nil {
		return nil, err
	}
	if own == nil {
		own = []string{} // [] in JSON, not null
	}
	// CREATE needs a permission that an app with a migration tool may not have,
	// even if the table exists.
	var n int
	if s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM weft_rollout_builds`).Scan(&n) != nil {
		if err := sqldb.Migrate(ctx, s.db, s.postgres, schema, sqldb.RolloutLock); err != nil {
			return nil, fmt.Errorf("create the tables: %w", err)
		}
	}
	// One server at a time, so that they cannot block each other. Each statement
	// must see what the servers before this one did, whatever the default of the
	// database is.
	opts := &sql.TxOptions{}
	begin := fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d)`, sqldb.RolloutLock)
	if s.postgres {
		opts.Isolation = sql.LevelReadCommitted
	} else {
		// SQLite waits for the write lock only if the transaction starts with a
		// write. This one changes nothing.
		begin = `DELETE FROM weft_rollout_builds WHERE id = ''`
	}
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, begin); err != nil {
		return nil, err
	}
	stored, err := queryNames(ctx, tx)
	if err != nil {
		return nil, err
	}
	have := set(stored)
	for _, name := range own {
		if have[name] {
			continue
		}
		if err := s.insert(ctx, tx, build, name); err != nil {
			return nil, fmt.Errorf("store %s: %w", name, err)
		}
	}
	keep, err := s.start(ctx, tx, own)
	if err != nil {
		return nil, err
	}
	var old []string
	for _, name := range stored {
		if !keep[name] {
			old = append(old, name)
		}
	}
	for some := range slices.Chunk(old, 500) {
		args := make([]any, len(some))
		for i, name := range some {
			args[i] = name
		}
		query := `DELETE FROM weft_rollout_files WHERE name IN (?` + strings.Repeat(", ?", len(some)-1) + `)`
		if _, err := tx.ExecContext(ctx, sqldb.Query(s.postgres, query), args...); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	names := slices.DeleteFunc(stored, func(name string) bool { return !keep[name] })
	return append(names, own...), nil
}

func (s store) insert(ctx context.Context, tx *sql.Tx, build *assets.Build, name string) error {
	file, err := build.ReadFile(name)
	if err != nil {
		return err
	}
	if size := max(len(file.Raw), len(file.Gzip)); size > maxFile {
		return fmt.Errorf("the file has %d bytes, and the limit is %d", size, maxFile)
	}
	// Drivers can take a nil slice for an empty value, and an empty one for NULL.
	if file.Raw == nil {
		file.Raw = []byte{}
	}
	var gzip any
	if file.Gzip != nil {
		gzip = file.Gzip
	}
	_, err = tx.ExecContext(ctx, sqldb.Query(s.postgres, `INSERT INTO weft_rollout_files (name, raw, gzip) VALUES (?, ?, ?)`),
		name, file.Raw, gzip)
	return err
}

// start notes that a build with these files started now, forgets the builds
// that are too old, and returns the files of the others.
func (s store) start(ctx context.Context, tx *sql.Tx, own []string) (map[string]bool, error) {
	list, err := json.Marshal(own)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(list)
	id := hex.EncodeToString(sum[:])
	var last, now int64
	if err := tx.QueryRowContext(ctx, sqldb.Query(s.postgres, `SELECT COALESCE(MAX(started_at), 0), NOW FROM weft_rollout_builds`)).Scan(&last, &now); err != nil {
		return nil, err
	}
	// Later than every other start, even within a millisecond or after the clock
	// was set back.
	now = max(now, last+1)
	_, err = tx.ExecContext(ctx, sqldb.Query(s.postgres, `INSERT INTO weft_rollout_builds (id, files, started_at) VALUES (?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET started_at = excluded.started_at`), id, string(list), now)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, files FROM weft_rollout_builds ORDER BY started_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keep := make(map[string]bool)
	var old []string
	for n := 0; rows.Next(); n++ {
		var id, list string
		if err := rows.Scan(&id, &list); err != nil {
			return nil, err
		}
		if n >= keepBuilds {
			old = append(old, id)
			continue
		}
		var names []string
		if err := json.Unmarshal([]byte(list), &names); err != nil {
			return nil, fmt.Errorf("the files of build %s: %w", id, err)
		}
		for _, name := range names {
			keep[name] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for _, id := range old {
		if _, err := tx.ExecContext(ctx, sqldb.Query(s.postgres, `DELETE FROM weft_rollout_builds WHERE id = ?`), id); err != nil {
			return nil, err
		}
	}
	return keep, nil
}

func (s store) list(ctx context.Context) ([]string, error) { return queryNames(ctx, s.db) }

func (s store) read(ctx context.Context, name string) (*assets.File, error) {
	var file assets.File
	err := s.db.QueryRowContext(ctx, sqldb.Query(s.postgres, `SELECT raw, gzip FROM weft_rollout_files WHERE name = ?`), name).
		Scan(&file.Raw, &file.Gzip)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &file, nil
}

func queryNames(ctx context.Context, db interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM weft_rollout_files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}
