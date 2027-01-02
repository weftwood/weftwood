package query

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// txPGError is an error with a PostgreSQL SQLSTATE, like a pq or pgx error.
type txPGError struct{ state string }

func (e txPGError) Error() string    { return "postgres: " + e.state }
func (e txPGError) SQLState() string { return e.state }

// txCodeError is an error with a numeric code, like a modernc.org/sqlite or
// gRPC error.
type txCodeError struct {
	code int
	msg  string
}

func (e txCodeError) Error() string { return e.msg }
func (e txCodeError) Code() int     { return e.code }

// txNotFound is an error that has Code() int returning 5 but is not a SQLite
// busy error, a false positive the retry logic must not retry.
type txNotFound struct{}

func (txNotFound) Error() string { return "not found" }
func (txNotFound) Code() int     { return 5 }

// txFakeState records what a test database saw.
type txFakeState struct {
	mu         sync.Mutex
	events     []string
	opts       driver.TxOptions
	beginErr   error
	commitHook func() error
}

func (s *txFakeState) add(event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
}

func (s *txFakeState) eventList() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}

func (s *txFakeState) setOpts(opts driver.TxOptions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opts = opts
}

func (s *txFakeState) optsSeen() driver.TxOptions {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opts
}

type txFakeDriver struct{}

func (txFakeDriver) Open(name string) (driver.Conn, error) {
	txFakeMu.Lock()
	defer txFakeMu.Unlock()
	state, ok := txFakeStates[name]
	if !ok {
		return nil, fmt.Errorf("query: no fake state %q", name)
	}
	return &txFakeConn{state: state}, nil
}

type txFakeConn struct{ state *txFakeState }

func (c *txFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("query: fake driver has no statements")
}
func (c *txFakeConn) Close() error { return nil }
func (c *txFakeConn) Begin() (driver.Tx, error) {
	return c.begin(driver.TxOptions{})
}
func (c *txFakeConn) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.begin(opts)
}

func (c *txFakeConn) begin(opts driver.TxOptions) (driver.Tx, error) {
	c.state.add("begin")
	c.state.setOpts(opts)
	if c.state.beginErr != nil {
		return nil, c.state.beginErr
	}
	return &txFakeTx{state: c.state}, nil
}

type txFakeTx struct{ state *txFakeState }

func (t *txFakeTx) Commit() error {
	t.state.add("commit")
	if t.state.commitHook != nil {
		return t.state.commitHook()
	}
	return nil
}

func (t *txFakeTx) Rollback() error {
	t.state.add("rollback")
	return nil
}

// The fake driver is registered once under a unique name. Each test opens its
// database with a unique data source name, so states never mix.
var txFakeRegister sync.Once

var (
	txFakeMu     sync.Mutex
	txFakeStates = map[string]*txFakeState{}
	txFakeSeq    int
)

func openTxFake(t *testing.T) (*sql.DB, *txFakeState) {
	t.Helper()
	txFakeRegister.Do(func() { sql.Register("query-tx-fake", txFakeDriver{}) })
	txFakeMu.Lock()
	txFakeSeq++
	name := fmt.Sprintf("txfake-%d", txFakeSeq)
	state := &txFakeState{}
	txFakeStates[name] = state
	txFakeMu.Unlock()
	t.Cleanup(func() {
		txFakeMu.Lock()
		defer txFakeMu.Unlock()
		delete(txFakeStates, name)
	})
	db, err := sql.Open("query-tx-fake", name)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, state
}

// stubTxSleep replaces txSleep with a stub that records the wait durations
// and returns at once, so tests do not really sleep.
func stubTxSleep(t *testing.T) func() []time.Duration {
	t.Helper()
	var mu sync.Mutex
	var waits []time.Duration
	old := txSleep
	txSleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return nil
	}
	t.Cleanup(func() { txSleep = old })
	return func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(waits)
	}
}

func requireEvents(t *testing.T, state *txFakeState, want ...string) {
	t.Helper()
	got := state.eventList()
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func retryableErrors() []error {
	return []error{
		txPGError{"40001"}, // serialization failure
		txPGError{"40P01"}, // deadlock
		txCodeError{5, "database is locked (5) (SQLITE_BUSY)"},
		txCodeError{517, "database is locked (517) (SQLITE_BUSY_SNAPSHOT)"},
		txCodeError{6, "database is locked (6) (SQLITE_LOCKED)"},
	}
}

func TestTxCommit(t *testing.T) {
	db, state := openTxFake(t)
	err := Tx(context.Background(), db, func(tx *sql.Tx) error { return nil })
	if err != nil {
		t.Fatalf("Tx = %v, want nil", err)
	}
	requireEvents(t, state, "begin", "commit")
}

func TestTxRollbackOnError(t *testing.T) {
	db, state := openTxFake(t)
	sentinel := errors.New("domain error")
	err := Tx(context.Background(), db, func(tx *sql.Tx) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("Tx = %v, want %v unwrapped", err, sentinel)
	}
	if err != sentinel {
		t.Fatalf("Tx wrapped the error: %v", err)
	}
	requireEvents(t, state, "begin", "rollback")
}

func TestTxPanicRollsBackAndRepanics(t *testing.T) {
	db, state := openTxFake(t)
	got := func() (p any) {
		defer func() { p = recover() }()
		_ = Tx(context.Background(), db, func(tx *sql.Tx) error { panic("boom") })
		return nil
	}()
	if got != "boom" {
		t.Fatalf("panic = %v, want boom", got)
	}
	requireEvents(t, state, "begin", "rollback")
}

func TestTxNilArgs(t *testing.T) {
	ctx := context.Background()
	fn := func(tx *sql.Tx) error { return nil }
	if err := Tx(ctx, nil, fn); err == nil || err.Error() != "query: db must not be nil" {
		t.Fatalf("Tx(nil db) = %v", err)
	}
	db, _ := openTxFake(t)
	if err := Tx(ctx, db, nil); err == nil || err.Error() != "query: fn must not be nil" {
		t.Fatalf("Tx(nil fn) = %v", err)
	}
}

func TestTxBeginError(t *testing.T) {
	db, state := openTxFake(t)
	state.beginErr = errors.New("begin failed")
	err := Tx(context.Background(), db, func(tx *sql.Tx) error { return nil })
	if err == nil || err.Error() != "begin failed" {
		t.Fatalf("Tx = %v, want the BeginTx error", err)
	}
	requireEvents(t, state, "begin")
}

func TestTxCommitError(t *testing.T) {
	db, state := openTxFake(t)
	commitErr := errors.New("commit failed")
	state.commitHook = func() error { return commitErr }
	err := Tx(context.Background(), db, func(tx *sql.Tx) error { return nil })
	if !errors.Is(err, commitErr) {
		t.Fatalf("Tx = %v, want the Commit error", err)
	}
	requireEvents(t, state, "begin", "commit")
}

func TestTxRetryNilArgs(t *testing.T) {
	ctx := context.Background()
	fn := func(tx *sql.Tx) error { return nil }
	if err := TxRetry(ctx, nil, nil, fn); err == nil || err.Error() != "query: db must not be nil" {
		t.Fatalf("TxRetry(nil db) = %v", err)
	}
	db, _ := openTxFake(t)
	if err := TxRetry(ctx, db, nil, nil); err == nil || err.Error() != "query: fn must not be nil" {
		t.Fatalf("TxRetry(nil fn) = %v", err)
	}
	if err := TxRetry(ctx, db, &TxOptions{MaxAttempts: -1}, fn); err == nil || err.Error() != "query: MaxAttempts must not be negative" {
		t.Fatalf("TxRetry(negative MaxAttempts) = %v", err)
	}
}

func TestTxRetryOptionsReachBeginTx(t *testing.T) {
	db, state := openTxFake(t)
	opts := &TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true}
	err := TxRetry(context.Background(), db, opts, func(tx *sql.Tx) error { return nil })
	if err != nil {
		t.Fatalf("TxRetry = %v", err)
	}
	want := driver.TxOptions{Isolation: driver.IsolationLevel(sql.LevelSerializable), ReadOnly: true}
	if got := state.optsSeen(); got != want {
		t.Fatalf("BeginTx options = %+v, want %+v", got, want)
	}
}

func TestTxRetryNilOptsUsesDefaults(t *testing.T) {
	db, state := openTxFake(t)
	waits := stubTxSleep(t)
	err := txCodeError{5, "database is locked (5) (SQLITE_BUSY)"}
	attempts := 0
	fnErr := TxRetry(context.Background(), db, nil, func(tx *sql.Tx) error {
		attempts++
		return err
	})
	if !errors.Is(fnErr, err) {
		t.Fatalf("TxRetry = %v, want %v", fnErr, err)
	}
	if attempts != defaultTxAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, defaultTxAttempts)
	}
	if got := waits(); len(got) != defaultTxAttempts-1 {
		t.Fatalf("waits = %d, want %d", len(got), defaultTxAttempts-1)
	}
	requireEvents(t, state, "begin", "rollback", "begin", "rollback", "begin", "rollback", "begin", "rollback", "begin", "rollback")
}

func TestTxRetryRetriesTransientErrorsInFn(t *testing.T) {
	for _, err := range retryableErrors() {
		t.Run(err.Error(), func(t *testing.T) {
			db, _ := openTxFake(t)
			stubTxSleep(t)
			attempts := 0
			got := TxRetry(context.Background(), db, &TxOptions{MaxAttempts: 3}, func(tx *sql.Tx) error {
				attempts++
				return err
			})
			if !errors.Is(got, err) {
				t.Fatalf("TxRetry = %v, want %v", got, err)
			}
			if attempts != 3 {
				t.Fatalf("attempts = %d, want 3", attempts)
			}
		})
	}
}

func TestTxRetryRetriesWrappedErrorInFn(t *testing.T) {
	db, _ := openTxFake(t)
	stubTxSleep(t)
	inner := txPGError{"40001"}
	wrapped := fmt.Errorf("query at foo.go:1: %w", inner)
	attempts := 0
	got := TxRetry(context.Background(), db, nil, func(tx *sql.Tx) error {
		attempts++
		return wrapped
	})
	if !errors.Is(got, inner) {
		t.Fatalf("TxRetry = %v, want it to match %v", got, inner)
	}
	if attempts != defaultTxAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, defaultTxAttempts)
	}
}

func TestTxRetryRetriesBeginError(t *testing.T) {
	db, state := openTxFake(t)
	stubTxSleep(t)
	beginErr := txCodeError{5, "database is locked (5) (SQLITE_BUSY)"}
	state.beginErr = beginErr
	got := TxRetry(context.Background(), db, nil, func(tx *sql.Tx) error {
		return nil
	})
	if !errors.Is(got, beginErr) {
		t.Fatalf("TxRetry = %v, want %v", got, beginErr)
	}
	requireEvents(t, state, "begin", "begin", "begin", "begin", "begin")
}

func TestTxRetryRetriesCommitError(t *testing.T) {
	db, state := openTxFake(t)
	stubTxSleep(t)
	commitErr := txPGError{"40001"}
	commits := 0
	state.commitHook = func() error {
		commits++
		if commits == 1 {
			return commitErr
		}
		return nil
	}
	attempts := 0
	got := TxRetry(context.Background(), db, nil, func(tx *sql.Tx) error {
		attempts++
		return nil
	})
	if got != nil {
		t.Fatalf("TxRetry = %v, want nil", got)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
	requireEvents(t, state, "begin", "commit", "begin", "commit")
}

func TestTxRetryRollsBackBeforeNextBegin(t *testing.T) {
	db, state := openTxFake(t)
	stubTxSleep(t)
	err := txCodeError{5, "database is locked (5) (SQLITE_BUSY)"}
	attempts := 0
	got := TxRetry(context.Background(), db, nil, func(tx *sql.Tx) error {
		attempts++
		if attempts == 1 {
			return err
		}
		return nil
	})
	if got != nil {
		t.Fatalf("TxRetry = %v, want nil", got)
	}
	requireEvents(t, state, "begin", "rollback", "begin", "commit")
}

func TestTxRetryStopsAfterMaxAttempts(t *testing.T) {
	for _, tc := range []struct {
		maxAttempts int
		wantSleeps  int
	}{
		{1, 0},
		{3, 2},
		{0, defaultTxAttempts - 1}, // 0 means default 5
	} {
		t.Run(fmt.Sprint(tc.maxAttempts), func(t *testing.T) {
			db, _ := openTxFake(t)
			waits := stubTxSleep(t)
			err := txCodeError{5, "database is locked (5) (SQLITE_BUSY)"}
			attempts := 0
			got := TxRetry(context.Background(), db, &TxOptions{MaxAttempts: tc.maxAttempts}, func(tx *sql.Tx) error {
				attempts++
				return err
			})
			if !errors.Is(got, err) {
				t.Fatalf("TxRetry = %v, want the last error %v", got, err)
			}
			wantAttempts := tc.maxAttempts
			if wantAttempts == 0 {
				wantAttempts = defaultTxAttempts
			}
			if attempts != wantAttempts {
				t.Fatalf("attempts = %d, want %d", attempts, wantAttempts)
			}
			if got := waits(); len(got) != tc.wantSleeps {
				t.Fatalf("waits = %d, want %d", len(got), tc.wantSleeps)
			}
		})
	}
}

func TestTxRetryDoesNotRetry(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"unique violation", txPGError{"23505"}},
		{"invalid text representation", txPGError{"22P02"}},
		{"sqlite constraint", txCodeError{19, "constraint failed"}},
		{"unrelated code error", txNotFound{}},
		{"plain locked error", errors.New("database is locked")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, state := openTxFake(t)
			waits := stubTxSleep(t)
			attempts := 0
			got := TxRetry(context.Background(), db, nil, func(tx *sql.Tx) error {
				attempts++
				return tt.err
			})
			if !errors.Is(got, tt.err) {
				t.Fatalf("TxRetry = %v, want %v", got, tt.err)
			}
			if attempts != 1 {
				t.Fatalf("attempts = %d, want 1", attempts)
			}
			if n := len(waits()); n != 0 {
				t.Fatalf("waits = %d, want 0", n)
			}
			requireEvents(t, state, "begin", "rollback")
		})
	}
}

func TestTxRetryPanicsPropagate(t *testing.T) {
	db, state := openTxFake(t)
	stubTxSleep(t)
	attempts := 0
	got := func() (p any) {
		defer func() { p = recover() }()
		_ = TxRetry(context.Background(), db, nil, func(tx *sql.Tx) error {
			attempts++
			panic("boom")
		})
		return nil
	}()
	if got != "boom" {
		t.Fatalf("panic = %v, want boom", got)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
	requireEvents(t, state, "begin", "rollback")
}

func TestTxRetryCanceledContext(t *testing.T) {
	db, state := openTxFake(t)
	waits := stubTxSleep(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := txCodeError{5, "database is locked (5) (SQLITE_BUSY)"}
	attempts := 0
	got := TxRetry(ctx, db, nil, func(tx *sql.Tx) error {
		attempts++
		cancel() // context is canceled before the retry decision
		return err
	})
	if !errors.Is(got, err) {
		t.Fatalf("TxRetry = %v, want %v without another attempt", got, err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
	if n := len(waits()); n != 0 {
		t.Fatalf("waits = %d, want 0", n)
	}
	// After a cancel, database/sql may roll back in the background.
	for end := time.Now().Add(5 * time.Second); len(state.eventList()) < 2 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	requireEvents(t, state, "begin", "rollback")
}

func TestTxRetryCanceledDuringBackoff(t *testing.T) {
	db, _ := openTxFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := txCodeError{5, "database is locked (5) (SQLITE_BUSY)"}
	attempts := 0
	old := txSleep
	txSleep = func(ctx context.Context, d time.Duration) error {
		cancel()
		return sleepContext(ctx, d)
	}
	t.Cleanup(func() { txSleep = old })
	got := TxRetry(ctx, db, nil, func(tx *sql.Tx) error {
		attempts++
		return err
	})
	if !errors.Is(got, context.Canceled) {
		t.Fatalf("TxRetry = %v, want %v", got, context.Canceled)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}

func TestSleepContext(t *testing.T) {
	if err := sleepContext(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("sleepContext = %v, want nil", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("sleepContext = %v, want %v", err, context.Canceled)
	}
}

func TestTxRetryBackoffGrows(t *testing.T) {
	db, _ := openTxFake(t)
	waits := stubTxSleep(t)
	err := txCodeError{5, "database is locked (5) (SQLITE_BUSY)"}
	_ = TxRetry(context.Background(), db, &TxOptions{MaxAttempts: 5}, func(tx *sql.Tx) error {
		return err
	})
	got := waits()
	if len(got) != 4 {
		t.Fatalf("waits = %v, want 4", got)
	}
	for i, want := range [][2]time.Duration{
		{10 * time.Millisecond, 15 * time.Millisecond},
		{20 * time.Millisecond, 30 * time.Millisecond},
		{40 * time.Millisecond, 60 * time.Millisecond},
		{80 * time.Millisecond, 120 * time.Millisecond},
	} {
		if got[i] < want[0] || got[i] > want[1] {
			t.Fatalf("wait %d = %v, want in [%v, %v]", i, got[i], want[0], want[1])
		}
	}
}
