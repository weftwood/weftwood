package ratelimit

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/weftwood/weftwood/internal/sqldb"
)

// Dialect selects the SQL for a database.
type Dialect int

const (
	Postgres Dialect = iota + 1 // PostgreSQL 14 or later
	SQLite                      // SQLite 3.35 or later
)

// Times are Unix milliseconds from the database's clock, so servers with
// different clocks agree. Keys are hashes: the table holds no emails or IP
// addresses in plain text.
const schema = `CREATE TABLE IF NOT EXISTS weft_rate_limits (
	key TEXT PRIMARY KEY,
	count INTEGER NOT NULL,
	end_at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS weft_rate_limits_end_at ON weft_rate_limits (end_at);
`

// Schema returns the SQL that Migrate runs, for use with a migration tool. It
// is the same for every dialect.
func Schema() string { return schema }

// Store keeps counts in a database, so that all servers share them.
type Store struct {
	db       *sql.DB
	postgres bool
	cleaned  atomic.Int64
}

// New returns a Store in db. Call Migrate once before using it.
func New(db *sql.DB, dialect Dialect) (*Store, error) {
	if db == nil {
		return nil, errors.New("ratelimit: the database is nil")
	}
	if dialect != Postgres && dialect != SQLite {
		return nil, errors.New("ratelimit: the dialect must be Postgres or SQLite")
	}
	return &Store{db: db, postgres: dialect == Postgres}, nil
}

// Migrate creates the table if it does not exist. It is safe to call at every
// start, from several processes at once.
func (s *Store) Migrate(ctx context.Context) error {
	if err := sqldb.Migrate(ctx, s.db, s.postgres, schema, sqldb.RateLimitLock); err != nil {
		return fmt.Errorf("ratelimit: migrate: %w", err)
	}
	return nil
}

// Limiter returns a Limiter that allows max events per key in each window.
// Limiters with the same name share their counts, on every server.
func (s *Store) Limiter(name string, max int, window time.Duration) Limiter {
	check(max, window)
	return &shared{store: s, name: name, max: max, window: window}
}

type shared struct {
	store  *Store
	name   string
	max    int
	window time.Duration
}

func (l *shared) key(key string) string {
	sum := sha256.Sum256([]byte(l.name + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

func (l *shared) Take(ctx context.Context, key string) (time.Duration, error) {
	l.store.clean(ctx)
	// One statement, so that events on several servers cannot miss each other.
	var count, left int64
	err := l.store.db.QueryRowContext(ctx, sqldb.Query(l.store.postgres, `INSERT INTO weft_rate_limits (key, count, end_at)
		VALUES (?, 1, NOW + ?)
		ON CONFLICT (key) DO UPDATE SET
			count = CASE WHEN weft_rate_limits.end_at <= NOW THEN 1 ELSE weft_rate_limits.count + 1 END,
			end_at = CASE WHEN weft_rate_limits.end_at <= NOW THEN excluded.end_at ELSE weft_rate_limits.end_at END
		RETURNING count, end_at - NOW`), l.key(key), l.window.Milliseconds()).Scan(&count, &left)
	if err != nil {
		return 0, fmt.Errorf("ratelimit: %w", err)
	}
	if count <= int64(l.max) {
		return 0, nil
	}
	return time.Duration(max(left, 1)) * time.Millisecond, nil
}

func (l *shared) Reset(ctx context.Context, key string) error {
	if _, err := l.store.db.ExecContext(ctx, sqldb.Query(l.store.postgres, `DELETE FROM weft_rate_limits WHERE key = ?`), l.key(key)); err != nil {
		return fmt.Errorf("ratelimit: %w", err)
	}
	return nil
}

// clean deletes ended windows, once a minute in each process. A failure leaves
// them for the next time.
func (s *Store) clean(ctx context.Context) {
	now, last := time.Now().Unix(), s.cleaned.Load()
	if now-last < 60 || !s.cleaned.CompareAndSwap(last, now) {
		return
	}
	query := `DELETE FROM weft_rate_limits WHERE end_at <= NOW`
	if s.postgres {
		// Skip rows in use, or two servers cleaning at once could deadlock.
		query = `DELETE FROM weft_rate_limits WHERE key IN (SELECT key FROM weft_rate_limits WHERE end_at <= NOW FOR UPDATE SKIP LOCKED)`
	}
	_, _ = s.db.ExecContext(ctx, sqldb.Query(s.postgres, query))
}
