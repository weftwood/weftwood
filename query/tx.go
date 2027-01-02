package query

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"strings"
	"time"
)

// Tx runs fn in a transaction and commits it if fn returns nil. If fn returns
// an error or panics, Tx rolls the transaction back; a panic continues after
// the rollback. The error of fn is returned as is, so callers can compare it
// with errors.Is.
func Tx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	if db == nil {
		return errors.New("query: db must not be nil")
	}
	if fn == nil {
		return errors.New("query: fn must not be nil")
	}
	return runTx(ctx, db, nil, fn)
}

const defaultTxAttempts = 5

// TxOptions configures TxRetry. The zero value is usable.
type TxOptions struct {
	// Isolation is the transaction isolation level. Zero uses the database's
	// default.
	Isolation sql.IsolationLevel

	// ReadOnly marks the transaction as read-only.
	ReadOnly bool

	// MaxAttempts is how many times fn may run before TxRetry returns the
	// transient error. Zero uses 5. A negative value is an error.
	MaxAttempts int
}

// TxRetry runs fn in a transaction and retries on transient serialization,
// deadlock and SQLite busy/locked errors. Because fn can run more than once,
// do not put side effects that cannot be rolled back inside it, such as
// sending email or calling live.Changed.
func TxRetry(ctx context.Context, db *sql.DB, opts *TxOptions, fn func(tx *sql.Tx) error) error {
	if db == nil {
		return errors.New("query: db must not be nil")
	}
	if fn == nil {
		return errors.New("query: fn must not be nil")
	}
	if opts == nil {
		opts = &TxOptions{}
	}
	if opts.MaxAttempts < 0 {
		return errors.New("query: MaxAttempts must not be negative")
	}
	maxAttempts := opts.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = defaultTxAttempts
	}
	sqlOpts := &sql.TxOptions{Isolation: opts.Isolation, ReadOnly: opts.ReadOnly}
	for attempt := range maxAttempts {
		err := runTx(ctx, db, sqlOpts, fn)
		if err == nil {
			return nil
		}
		if attempt+1 == maxAttempts || ctx.Err() != nil || !isRetryableTxError(err) {
			return err
		}
		base := 10 * time.Millisecond << min(attempt, 6)
		wait := base + time.Duration(rand.Int64N(int64(base/2)+1))
		if err := txSleep(ctx, wait); err != nil {
			return err
		}
	}
	// Unreachable: the loop returns on the last attempt.
	return nil
}

// runTx runs fn in one transaction. It returns before TxRetry waits or begins
// the next transaction, so the rollback of one attempt never overlaps the
// begin of the next.
func runTx(ctx context.Context, db *sql.DB, sqlOpts *sql.TxOptions, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, sqlOpts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

var txSleep = sleepContext

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// isRetryableTxError reports whether err is a transient error worth retrying:
// a PostgreSQL serialization failure or deadlock, or a SQLite busy or locked
// error.
func isRetryableTxError(err error) bool {
	if err == nil {
		return false
	}
	var pg interface{ SQLState() string }
	if errors.As(err, &pg) {
		state := pg.SQLState()
		return state == "40001" || state == "40P01"
	}
	var coded interface {
		error
		Code() int
	}
	if errors.As(err, &coded) {
		primary := coded.Code() & 0xff
		if primary == 5 || primary == 6 { // SQLITE_BUSY, SQLITE_LOCKED
			msg := strings.ToLower(coded.Error())
			return strings.Contains(msg, "lock") || strings.Contains(msg, "busy")
		}
	}
	return false
}
