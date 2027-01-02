// Package sqldb holds what the packages that store data in the application's
// PostgreSQL or SQLite database share.
package sqldb

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// The PostgreSQL advisory locks. A migration can wait for every transaction of the
// database while it holds its lock, so one that waits for the same lock is a deadlock.
const (
	JobsLock = 8387231004512 + iota
	RateLimitLock
	MigrateLock
	RolloutLock
)

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Migrate runs the CREATE ... IF NOT EXISTS statements of schema, which end in
// ";\n". Processes may run it at once. lock is one of the locks above.
func Migrate(ctx context.Context, db *sql.DB, postgres bool, schema string, lock int64) error {
	if !postgres {
		// Without a transaction, each statement waits its turn for the write
		// lock. A transaction that reads first would fail instead.
		return create(ctx, db, schema)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// CREATE ... IF NOT EXISTS can still collide when run concurrently.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock("+strconv.FormatInt(lock, 10)+")"); err != nil {
		return err
	}
	if err := create(ctx, tx, schema); err != nil {
		return err
	}
	return tx.Commit()
}

func create(ctx context.Context, db execer, schema string) error {
	for statement := range strings.SplitSeq(schema, ";\n") {
		if statement == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// Query expands NOW to the database's clock in Unix milliseconds, and numbers ?
// for PostgreSQL.
func Query(postgres bool, query string) string {
	if !postgres {
		return strings.ReplaceAll(query, "NOW", "CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)")
	}
	// Unlike clock_timestamp, this is constant within a statement, which lets
	// PostgreSQL compare it with an index.
	query = strings.ReplaceAll(query, "NOW", "CAST(EXTRACT(EPOCH FROM statement_timestamp()) * 1000 AS BIGINT)")
	var b strings.Builder
	n := 0
	for part := range strings.SplitSeq(query, "?") {
		if n > 0 {
			b.WriteString("$" + strconv.Itoa(n))
		}
		b.WriteString(part)
		n++
	}
	return b.String()
}
