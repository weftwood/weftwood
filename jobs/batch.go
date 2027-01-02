package jobs

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
)

// enqueueBatchSize is how many rows go into one INSERT of EnqueueMany. Each
// row uses at most 5 placeholders, so a statement has at most 2,500 parameters,
// safely under SQLite's 32,766 and PostgreSQL's 65,535 limits.
const enqueueBatchSize = 500

// preparedJob is one job with its arguments marshaled and its options applied,
// ready to be written by insertMany.
type preparedJob struct {
	id, args string
	opts     enqueueOptions
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// insertMany stores items of one kind in chunks and returns an ID for each
// item, empty where the database skipped it (Unique). It is a single atomic
// statement for one chunk; the caller decides about the transaction.
func (q *Queue) insertMany(ctx context.Context, db querier, kind string, items []preparedJob) ([]string, error) {
	inserted := make(map[string]bool, len(items))
	ordered := items
	if q.opts.Dialect == Postgres {
		// An insert waits for another transaction that adds the same key. If every batch
		// adds its keys in the same order, no two of them can wait for each other.
		ordered = slices.Clone(items)
		slices.SortStableFunc(ordered, func(a, b preparedJob) int { return strings.Compare(a.opts.unique, b.opts.unique) })
	}
	for chunk := range slices.Chunk(ordered, enqueueBatchSize) {
		query, args := buildInsertManySQL(q.opts.Dialect, kind, chunk)
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := scanInserted(rows, inserted); err != nil {
			return nil, err
		}
	}
	ids := make([]string, len(items))
	for i, item := range items {
		if inserted[item.id] {
			ids[i] = item.id
		}
	}
	return ids, nil
}

func scanInserted(rows *sql.Rows, inserted map[string]bool) error {
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		inserted[id] = true
	}
	return rows.Err()
}

// buildInsertManySQL builds one multi-row INSERT for chunk. The arguments and
// the run_at of each row match the single insert in sql.go.
func buildInsertManySQL(dialect Dialect, kind string, chunk []preparedJob) (string, []any) {
	rows := make([]string, 0, len(chunk))
	args := make([]any, 0, len(chunk)*5)
	for _, item := range chunk {
		when := "NOW"
		values := []any{item.id, kind, item.args, sql.NullString{String: item.opts.unique, Valid: item.opts.unique != ""}}
		if !item.opts.at.IsZero() {
			when = "?"
			values = append(values, item.opts.at.UnixMilli())
		} else if item.opts.delay > 0 {
			when = "NOW + ?"
			values = append(values, item.opts.delay.Milliseconds())
		}
		rows = append(rows, "(?, ?, ?, ?, "+when+", NOW)")
		args = append(args, values...)
	}
	query := `INSERT INTO weft_jobs (id, kind, args, unique_key, run_at, created_at)
		VALUES ` + strings.Join(rows, ", ") + `
		ON CONFLICT DO NOTHING RETURNING id`
	return dialect.sql(query), args
}

// reviveDeadAttempts is how often reviveDead retries after a unique violation,
// which on PostgreSQL means a job with the same Unique key was enqueued at the
// same moment. A retry takes a fresh snapshot where NOT EXISTS sees that job.
const reviveDeadAttempts = 4

// reviveDead makes the dead jobs of one kind run again, skipping any whose
// Unique key has a waiting or running job.
func (q *Queue) reviveDead(ctx context.Context, kind string) (int64, error) {
	const query = `UPDATE weft_jobs SET dead_at = NULL, attempt = 0, run_at = NOW
		WHERE id IN (
			SELECT id FROM (
				SELECT id,
					CASE WHEN unique_key IS NULL THEN 1
						ELSE ROW_NUMBER() OVER (PARTITION BY unique_key ORDER BY dead_at DESC, id DESC)
					END AS rn
				FROM weft_jobs AS d
				WHERE d.kind = ? AND d.dead_at IS NOT NULL
					AND (d.unique_key IS NULL OR NOT EXISTS (
						SELECT 1 FROM weft_jobs AS live
						WHERE live.kind = d.kind AND live.unique_key = d.unique_key AND live.dead_at IS NULL
					))
			) AS pick
			WHERE rn = 1
		) AND dead_at IS NOT NULL`
	var err error
	for attempt := range reviveDeadAttempts {
		var n int64
		n, err = q.exec(ctx, q.db, query, kind)
		if err == nil {
			if n > 0 {
				q.Wake()
			}
			return n, nil
		}
		if isUniqueViolation(err) && attempt+1 < reviveDeadAttempts && ctx.Err() == nil {
			continue
		}
		return 0, err
	}
	return 0, err
}

func isUniqueViolation(err error) bool {
	var pg interface{ SQLState() string }
	return errors.As(err, &pg) && pg.SQLState() == "23505"
}

// discardDead deletes all dead jobs of one kind.
func (q *Queue) discardDead(ctx context.Context, kind string) (int64, error) {
	return q.exec(ctx, q.db, `DELETE FROM weft_jobs WHERE kind = ? AND dead_at IS NOT NULL`, kind)
}
