package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Dialect selects the SQL for a database.
type Dialect int

const (
	Postgres Dialect = iota + 1 // PostgreSQL 14 or later
	SQLite                      // SQLite 3.35 or later
)

// Times are Unix milliseconds from the database's clock, so servers with
// different clocks agree. run_at has two meanings: when a waiting job may
// start, and when a running job's lease ends. A job whose worker died thus
// becomes available again without any cleanup.
const schema = `CREATE TABLE IF NOT EXISTS weft_jobs (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	args TEXT NOT NULL,
	unique_key TEXT,
	attempt INTEGER NOT NULL DEFAULT 0,
	run_at BIGINT NOT NULL,
	created_at BIGINT NOT NULL,
	token TEXT,
	last_error TEXT,
	dead_at BIGINT
);
CREATE INDEX IF NOT EXISTS weft_jobs_run_at ON weft_jobs (run_at) WHERE dead_at IS NULL;
CREATE INDEX IF NOT EXISTS weft_jobs_dead_at ON weft_jobs (dead_at) WHERE dead_at IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS weft_jobs_unique ON weft_jobs (kind, unique_key) WHERE unique_key IS NOT NULL AND dead_at IS NULL;
CREATE TABLE IF NOT EXISTS weft_job_schedules (
	kind TEXT PRIMARY KEY,
	next_at BIGINT NOT NULL
);
`

// Schema returns the SQL that Migrate runs, for use with a migration tool. It
// is the same for every dialect.
func Schema() string { return schema }

// Migrate creates the queue's tables if they do not exist. It is safe to call
// at every start, from several processes at once.
func (q *Queue) Migrate(ctx context.Context) error {
	if err := q.migrate(ctx); err != nil {
		return fmt.Errorf("jobs: migrate: %w", err)
	}
	return nil
}

func (q *Queue) migrate(ctx context.Context) error {
	if q.opts.Dialect == SQLite {
		// Without a transaction, each statement waits its turn for the write
		// lock. A transaction that reads first would fail instead.
		return createTables(ctx, q.db)
	}
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// CREATE ... IF NOT EXISTS can still collide when run concurrently.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(8387231004512)"); err != nil {
		return err
	}
	if err := createTables(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func createTables(ctx context.Context, db execer) error {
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

// sql expands NOW to the database's clock and numbers ? for PostgreSQL.
func (d Dialect) sql(query string) string {
	if d != Postgres {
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

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (q *Queue) exec(ctx context.Context, db execer, query string, args ...any) (int64, error) {
	result, err := db.ExecContext(ctx, q.opts.Dialect.sql(query), args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (q *Queue) insert(ctx context.Context, db execer, kind string, args []byte, o enqueueOptions) (string, error) {
	id := newID()
	when, values := "NOW", []any{id, kind, string(args), sql.NullString{String: o.unique, Valid: o.unique != ""}}
	if !o.at.IsZero() {
		when = "?"
		values = append(values, o.at.UnixMilli())
	} else if o.delay > 0 {
		when = "NOW + ?"
		values = append(values, o.delay.Milliseconds())
	}
	n, err := q.exec(ctx, db, `INSERT INTO weft_jobs (id, kind, args, unique_key, run_at, created_at)
		VALUES (?, ?, ?, ?, `+when+`, NOW) ON CONFLICT DO NOTHING`, values...)
	if err != nil || n == 0 {
		return "", err
	}
	return id, nil
}

type claimed struct {
	id, kind, args, token string
	attempt               int
	created               int64
}

// claim takes up to limit due jobs of the kinds this process handles. It
// sorts by run_at alone, so that an index can return the first rows without
// reading the whole backlog.
func (q *Queue) claim(ctx context.Context, limit int) ([]claimed, error) {
	if len(q.kinds) == 0 {
		return nil, nil
	}
	token := newID()
	args := []any{token, q.lease.Milliseconds()}
	for _, kind := range q.kinds {
		args = append(args, kind)
	}
	args = append(args, limit)
	in, lock := "id IN (", ")"
	if q.opts.Dialect == Postgres {
		// ARRAY makes PostgreSQL evaluate the limited query exactly once.
		in, lock = "id = ANY(ARRAY(", " FOR UPDATE SKIP LOCKED))"
	}
	rows, err := q.db.QueryContext(ctx, q.opts.Dialect.sql(`UPDATE weft_jobs
		SET attempt = attempt + 1, token = ?, run_at = NOW + ?
		WHERE `+in+`SELECT id FROM weft_jobs WHERE dead_at IS NULL AND run_at <= NOW
			AND kind IN (?`+strings.Repeat(", ?", len(q.kinds)-1)+`)
			ORDER BY run_at LIMIT ?`+lock+`
		RETURNING id, kind, args, attempt, created_at`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []claimed
	for rows.Next() {
		c := claimed{token: token}
		if err := rows.Scan(&c.id, &c.kind, &c.args, &c.attempt, &c.created); err != nil {
			return nil, err
		}
		jobs = append(jobs, c)
	}
	return jobs, rows.Err()
}

// Every later write names the token, so a worker that lost its lease cannot
// change a job that another worker has taken over.
const owned = ` WHERE id = ? AND token = ? AND dead_at IS NULL`

func (q *Queue) extend(ctx context.Context, c claimed) (bool, error) {
	n, err := q.exec(ctx, q.db, `UPDATE weft_jobs SET run_at = NOW + ?`+owned, q.lease.Milliseconds(), c.id, c.token)
	return n > 0, err
}

func (q *Queue) complete(ctx context.Context, c claimed) error {
	_, err := q.exec(ctx, q.db, `DELETE FROM weft_jobs`+owned, c.id, c.token)
	return err
}

func (q *Queue) retryLater(ctx context.Context, c claimed, wait time.Duration, cause error) error {
	_, err := q.exec(ctx, q.db, `UPDATE weft_jobs SET run_at = NOW + ?, token = NULL, last_error = ?`+owned,
		max(wait, 0).Milliseconds(), errorText(cause), c.id, c.token)
	return err
}

func (q *Queue) bury(ctx context.Context, c claimed, cause error) error {
	_, err := q.exec(ctx, q.db, `UPDATE weft_jobs SET dead_at = NOW, token = NULL, last_error = ?`+owned,
		errorText(cause), c.id, c.token)
	return err
}

// release gives a job back unfinished. The attempt does not count.
func (q *Queue) release(ctx context.Context, c claimed) error {
	_, err := q.exec(ctx, q.db, `UPDATE weft_jobs SET run_at = NOW, attempt = attempt - 1, token = NULL`+owned, c.id, c.token)
	return err
}

const maxErrorText = 2000

// errorText makes an error storable: PostgreSQL rejects NUL and invalid UTF-8.
func errorText(err error) string {
	text := err.Error()
	if len(text) > maxErrorText {
		text = text[:maxErrorText]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", "")
}

// DeadJob is a job that will not run again by itself.
type DeadJob struct {
	ID, Kind, Args, LastError string
	Attempts                  int
	Created, Died             time.Time
}

// Dead lists up to limit dead jobs, latest first.
func (q *Queue) Dead(ctx context.Context, limit int) ([]DeadJob, error) {
	rows, err := q.db.QueryContext(ctx, q.opts.Dialect.sql(`SELECT id, kind, args, COALESCE(last_error, ''), attempt, created_at, dead_at
		FROM weft_jobs WHERE dead_at IS NOT NULL ORDER BY dead_at DESC, id LIMIT ?`), limit)
	if err != nil {
		return nil, fmt.Errorf("jobs: dead: %w", err)
	}
	defer rows.Close()
	var dead []DeadJob
	for rows.Next() {
		var j DeadJob
		var created, died int64
		if err := rows.Scan(&j.ID, &j.Kind, &j.Args, &j.LastError, &j.Attempts, &created, &died); err != nil {
			return nil, fmt.Errorf("jobs: dead: %w", err)
		}
		j.Created, j.Died = time.UnixMilli(created), time.UnixMilli(died)
		dead = append(dead, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("jobs: dead: %w", err)
	}
	return dead, nil
}

// ErrNotDead is returned by Revive and Discard for an ID that is not dead.
var ErrNotDead = errors.New("jobs: no dead job with this ID")

// Revive makes a dead job run again now, with all its attempts. It fails if a
// job with the same Unique key is waiting or running.
func (q *Queue) Revive(ctx context.Context, id string) error {
	n, err := q.exec(ctx, q.db, `UPDATE weft_jobs SET dead_at = NULL, attempt = 0, run_at = NOW WHERE id = ? AND dead_at IS NOT NULL`, id)
	if err != nil {
		return fmt.Errorf("jobs: revive: %w", err)
	}
	if n == 0 {
		return ErrNotDead
	}
	q.Wake()
	return nil
}

// Discard deletes a dead job.
func (q *Queue) Discard(ctx context.Context, id string) error {
	n, err := q.exec(ctx, q.db, `DELETE FROM weft_jobs WHERE id = ? AND dead_at IS NOT NULL`, id)
	if err != nil {
		return fmt.Errorf("jobs: discard: %w", err)
	}
	if n == 0 {
		return ErrNotDead
	}
	return nil
}

// Stats counts jobs by state.
type Stats struct {
	Due     int // could start now
	Waiting int // will start later, including retries
	Running int
	Dead    int
	// Lag is how long the oldest due job has been waiting. An alert on it
	// finds stopped or overloaded workers.
	Lag time.Duration
}

// Stats reads the state of the whole queue.
func (q *Queue) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	var lag int64
	err := q.db.QueryRowContext(ctx, q.opts.Dialect.sql(`SELECT
		COALESCE(SUM(CASE WHEN dead_at IS NULL AND run_at <= t THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN dead_at IS NULL AND run_at > t AND token IS NULL THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN dead_at IS NULL AND run_at > t AND token IS NOT NULL THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN dead_at IS NOT NULL THEN 1 ELSE 0 END), 0),
		COALESCE(MAX(CASE WHEN dead_at IS NULL AND run_at <= t THEN t - run_at END), 0)
		FROM weft_jobs CROSS JOIN (SELECT NOW AS t) AS clock`)).Scan(&s.Due, &s.Waiting, &s.Running, &s.Dead, &lag)
	if err != nil {
		return Stats{}, fmt.Errorf("jobs: stats: %w", err)
	}
	s.Lag = time.Duration(lag) * time.Millisecond
	return s, nil
}
