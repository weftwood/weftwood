package jobs

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The tests below use a small in-memory driver, registered once as
// "jobs-batch-fake". Each test opens a database with a unique name that maps
// to its own state, so tests never share fake data.

type fakeState struct {
	mu         sync.Mutex
	begins     int
	commits    int
	rollbacks  int
	queryCalls []fakeCall
	execCalls  []fakeCall
	queryFn    func(call int, query string, args []any) (driver.Rows, error)
	execFn     func(call int, query string, args []any) (driver.Result, error)
}

type fakeCall struct {
	query string
	args  []any
}

func (s *fakeState) addBegin()    { s.mu.Lock(); s.begins++; s.mu.Unlock() }
func (s *fakeState) addCommit()   { s.mu.Lock(); s.commits++; s.mu.Unlock() }
func (s *fakeState) addRollback() { s.mu.Lock(); s.rollbacks++; s.mu.Unlock() }
func (s *fakeState) addQuery(q string, args []any) {
	s.mu.Lock()
	s.queryCalls = append(s.queryCalls, fakeCall{q, args})
	s.mu.Unlock()
}
func (s *fakeState) addExec(q string, args []any) {
	s.mu.Lock()
	s.execCalls = append(s.execCalls, fakeCall{q, args})
	s.mu.Unlock()
}

func (s *fakeState) counts() (begins, commits, rollbacks int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.begins, s.commits, s.rollbacks
}

func (s *fakeState) queries() []fakeCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.queryCalls)
}

func (s *fakeState) execs() []fakeCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.execCalls)
}

type fakeDriver struct{}

func (fakeDriver) Open(name string) (driver.Conn, error) {
	fakeRegistryMu.Lock()
	defer fakeRegistryMu.Unlock()
	state, ok := fakeRegistry[name]
	if !ok {
		return nil, fmt.Errorf("jobs: no fake state registered as %q", name)
	}
	return &fakeConn{state}, nil
}

type fakeConn struct{ state *fakeState }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *fakeConn) Close() error                        { return nil }

func (c *fakeConn) Begin() (driver.Tx, error) {
	c.state.addBegin()
	return fakeTx{c.state}, nil
}

func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.state.addBegin()
	return fakeTx{c.state}, nil
}

func (c *fakeConn) QueryContext(_ context.Context, query string, named []driver.NamedValue) (driver.Rows, error) {
	args := make([]any, len(named))
	for i, v := range named {
		args[i] = v.Value
	}
	c.state.addQuery(query, args)
	if c.state.queryFn != nil {
		return c.state.queryFn(len(c.state.queryCalls)-1, query, args)
	}
	return &fakeRows{}, nil
}

func (c *fakeConn) ExecContext(_ context.Context, query string, named []driver.NamedValue) (driver.Result, error) {
	args := make([]any, len(named))
	for i, v := range named {
		args[i] = v.Value
	}
	c.state.addExec(query, args)
	if c.state.execFn != nil {
		return c.state.execFn(len(c.state.execCalls)-1, query, args)
	}
	return fakeResult{}, nil
}

type fakeTx struct{ state *fakeState }

func (t fakeTx) Commit() error   { t.state.addCommit(); return nil }
func (t fakeTx) Rollback() error { t.state.addRollback(); return nil }

type fakeResult struct{}

func (fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (fakeResult) RowsAffected() (int64, error) { return 0, nil }

type fakeRows struct {
	cols []string
	data [][]driver.Value
	pos  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.pos])
	r.pos++
	return nil
}

func idRows(ids ...string) *fakeRows {
	rows := &fakeRows{cols: []string{"id"}}
	for _, id := range ids {
		rows.data = append(rows.data, []driver.Value{id})
	}
	return rows
}

var postgresPlaceholderRe = regexp.MustCompile(`\$\d+`)

var (
	fakeRegisterOnce sync.Once
	fakeRegistryMu   sync.Mutex
	fakeRegistry     = map[string]*fakeState{}
	fakeSeq          atomic.Int64
)

// newFakeDB returns a *sql.DB on the fake driver backed by state.
func newFakeDB(t *testing.T, state *fakeState) *sql.DB {
	t.Helper()
	fakeRegisterOnce.Do(func() { sql.Register("jobs-batch-fake", fakeDriver{}) })
	name := fmt.Sprintf("fake-%d", fakeSeq.Add(1))
	fakeRegistryMu.Lock()
	fakeRegistry[name] = state
	fakeRegistryMu.Unlock()
	t.Cleanup(func() {
		fakeRegistryMu.Lock()
		delete(fakeRegistry, name)
		fakeRegistryMu.Unlock()
	})
	db, err := sql.Open("jobs-batch-fake", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newBatchQueue(t *testing.T, dialect Dialect, state *fakeState) (*Queue, *sql.DB) {
	t.Helper()
	db := newFakeDB(t, state)
	q, err := New(db, Options{Dialect: dialect, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return q, db
}

var batchKind = NewKind[any]("batch.test", KindOptions{})

// wakeCount reports how many Wake signals the queue holds. The queue never
// runs in these tests, so Wake only fills its buffered channel.
func wakeCount(q *Queue) int { return len(q.wake) }

func batchItems(n int) []Item[any] {
	items := make([]Item[any], n)
	for i := range items {
		items[i] = Item[any]{Args: i}
	}
	return items
}

func TestEnqueueManyEmpty(t *testing.T) {
	// A nil Enqueuer proves that an empty batch never touches it.
	ids, err := batchKind.EnqueueMany(context.Background(), nil, nil)
	if ids != nil || err != nil {
		t.Errorf("nil items = %v, %v; want nil, nil", ids, err)
	}

	state := &fakeState{queryFn: func(int, string, []any) (driver.Rows, error) {
		t.Error("query ran for an empty batch")
		return nil, nil
	}}
	q, _ := newBatchQueue(t, SQLite, state)
	ids, err = batchKind.EnqueueMany(context.Background(), q, []Item[any]{})
	if ids != nil || err != nil {
		t.Errorf("empty items = %v, %v; want nil, nil", ids, err)
	}
	if got := len(state.queries()); got != 0 {
		t.Errorf("%d queries; want 0", got)
	}
	if got := wakeCount(q); got != 0 {
		t.Errorf("%d wakes; want 0", got)
	}
}

func TestEnqueueManyMarshalFails(t *testing.T) {
	state := &fakeState{
		queryFn: func(int, string, []any) (driver.Rows, error) {
			t.Error("query ran although an item cannot be marshaled")
			return nil, nil
		},
	}
	q, _ := newBatchQueue(t, SQLite, state)
	items := []Item[any]{{Args: 1}, {Args: func() {}}, {Args: 2}}
	ids, err := batchKind.EnqueueMany(context.Background(), q, items)
	if ids != nil {
		t.Errorf("ids = %v; want nil", ids)
	}
	if err == nil || !strings.Contains(err.Error(), "jobs: enqueue batch.test:") {
		t.Fatalf("err = %v; want a jobs: enqueue batch.test: error", err)
	}
	if got := len(state.queries()); got != 0 {
		t.Errorf("%d queries; want 0", got)
	}
}

func TestBuildInsertManySQL(t *testing.T) {
	at := time.UnixMilli(1700000000123)
	chunk := []preparedJob{
		{id: "id-a", args: `{"n":1}`},
		{id: "id-b", args: `{"n":2}`, opts: enqueueOptions{at: at}},
		{id: "id-c", args: `{"n":3}`, opts: enqueueOptions{delay: 2 * time.Minute}},
		{id: "id-d", args: `{"n":4}`, opts: enqueueOptions{unique: "k"}},
	}
	const kind = "batch.test"
	wantArgs := []any{
		"id-a", kind, `{"n":1}`, sql.NullString{},
		"id-b", kind, `{"n":2}`, sql.NullString{}, at.UnixMilli(),
		"id-c", kind, `{"n":3}`, sql.NullString{}, int64(120000),
		"id-d", kind, `{"n":4}`, sql.NullString{String: "k", Valid: true},
	}
	for _, d := range []Dialect{Postgres, SQLite} {
		name := map[Dialect]string{Postgres: "postgres", SQLite: "sqlite"}[d]
		t.Run(name, func(t *testing.T) {
			query, args := buildInsertManySQL(d, kind, chunk)
			if !slices.Equal(args, wantArgs) {
				t.Errorf("args = %#v;\nwant %#v", args, wantArgs)
			}
			if strings.Contains(query, "NOW") {
				t.Errorf("query still contains NOW:\n%s", query)
			}
			if !strings.Contains(query, "ON CONFLICT DO NOTHING RETURNING id") {
				t.Errorf("query lacks RETURNING clause:\n%s", query)
			}
			switch d {
			case Postgres:
				if strings.Contains(query, "?") {
					t.Errorf("postgres query still has ?:\n%s", query)
				}
				want := make(map[string]int)
				for i := range 18 {
					want[fmt.Sprintf("$%d", i+1)] = 1
				}
				for _, ph := range postgresPlaceholderRe.FindAllString(query, -1) {
					want[ph]--
				}
				for ph, n := range want {
					if n != 0 {
						t.Errorf("%s appears the wrong number of times; want 1\n%s", ph, query)
					}
				}
			case SQLite:
				if n := strings.Count(query, "?"); n != 18 {
					t.Errorf("query has %d ?; want 18\n%s", n, query)
				}
			}
		})
	}
}

// idsFromInsertArgs returns the id of each row of an insert with width
// arguments per row (4 immediate, 5 with At or After).
func idsFromInsertArgs(args []any, width int) []string {
	var ids []string
	for i := 0; i < len(args); i += width {
		ids = append(ids, args[i].(string))
	}
	return ids
}

func TestEnqueueManySingleStatement(t *testing.T) {
	state := &fakeState{}
	// The query function returns two of the three ids, so one is skipped.
	state.queryFn = func(_ int, _ string, args []any) (driver.Rows, error) {
		ids := idsFromInsertArgs(args, 4)
		return idRows(ids[0], ids[2]), nil // ids[1] is skipped
	}
	q, _ := newBatchQueue(t, SQLite, state)
	items := batchItems(3)
	got, err := batchKind.EnqueueMany(context.Background(), q, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[1] != "" || got[0] == "" || got[2] == "" {
		t.Errorf("ids = %v; want three ids with the middle one empty", got)
	}
	calls := state.queries()
	if len(calls) != 1 {
		t.Fatalf("%d queries; want 1", len(calls))
	}
	begins, commits, rollbacks := state.counts()
	if begins != 0 || commits != 0 || rollbacks != 0 {
		t.Errorf("begins=%d commits=%d rollbacks=%d; want 0 0 0", begins, commits, rollbacks)
	}
	if wakeCount(q) != 1 {
		t.Errorf("%d wakes; want 1", wakeCount(q))
	}
}

func TestEnqueueManyChunksInTransaction(t *testing.T) {
	state := &fakeState{queryFn: func(_ int, _ string, args []any) (driver.Rows, error) {
		return idRows(idsFromInsertArgs(args, 4)...), nil
	}}
	q, _ := newBatchQueue(t, SQLite, state)
	items := batchItems(1200)
	got, err := batchKind.EnqueueMany(context.Background(), q, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1200 {
		t.Fatalf("got %d ids; want 1200", len(got))
	}
	for i, id := range got {
		if id == "" {
			t.Fatalf("id %d is empty", i)
		}
	}
	calls := state.queries()
	if len(calls) != 3 {
		t.Fatalf("%d queries; want 3 chunks", len(calls))
	}
	for i, want := range []int{500, 500, 200} {
		if n := len(calls[i].args) / 4; n != want {
			t.Errorf("chunk %d has %d rows; want %d", i, n, want)
		}
	}
	begins, commits, rollbacks := state.counts()
	if begins != 1 || commits != 1 || rollbacks != 0 {
		t.Errorf("begins=%d commits=%d rollbacks=%d; want 1 1 0", begins, commits, rollbacks)
	}
	if wakeCount(q) != 1 {
		t.Errorf("%d wakes; want 1", wakeCount(q))
	}
}

func TestEnqueueManyChunksRollback(t *testing.T) {
	wantErr := errors.New("chunk failed")
	state := &fakeState{queryFn: func(call int, _ string, args []any) (driver.Rows, error) {
		if call == 1 {
			return nil, wantErr
		}
		return idRows(idsFromInsertArgs(args, 4)...), nil
	}}
	q, _ := newBatchQueue(t, SQLite, state)
	ids, err := batchKind.EnqueueMany(context.Background(), q, batchItems(1200))
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v; want %v", err, wantErr)
	}
	if ids != nil {
		t.Errorf("ids = %v; want nil", ids)
	}
	begins, commits, rollbacks := state.counts()
	if begins != 1 || commits != 0 || rollbacks != 1 {
		t.Errorf("begins=%d commits=%d rollbacks=%d; want 1 0 1", begins, commits, rollbacks)
	}
	if wakeCount(q) != 0 {
		t.Errorf("%d wakes; want 0", wakeCount(q))
	}
}

func TestEnqueueManyInTransaction(t *testing.T) {
	state := &fakeState{queryFn: func(_ int, _ string, args []any) (driver.Rows, error) {
		return idRows(idsFromInsertArgs(args, 4)...), nil
	}}
	q, db := newBatchQueue(t, SQLite, state)
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	begins, commits, _ := state.counts()
	got, err := batchKind.EnqueueMany(context.Background(), q.In(tx), batchItems(1200))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1200 {
		t.Fatalf("got %d ids; want 1200", len(got))
	}
	if n := len(state.queries()); n != 3 {
		t.Errorf("%d queries; want 3 chunks", n)
	}
	if nowBegins, nowCommits, _ := state.counts(); nowBegins != begins || nowCommits != commits {
		t.Errorf("EnqueueMany began %d and committed %d transactions; want none nested", nowBegins-begins, nowCommits-commits)
	}
	if wakeCount(q) != 0 {
		t.Errorf("%d wakes; want 0", wakeCount(q))
	}
	tx.Rollback()
}

func TestEnqueueManyNoWake(t *testing.T) {
	t.Run("all skipped by unique", func(t *testing.T) {
		state := &fakeState{queryFn: func(int, string, []any) (driver.Rows, error) {
			return idRows(), nil // nothing inserted
		}}
		q, _ := newBatchQueue(t, SQLite, state)
		got, err := batchKind.EnqueueMany(context.Background(), q, batchItems(3))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []string{"", "", ""}) {
			t.Errorf("ids = %v; want all empty", got)
		}
		if wakeCount(q) != 0 {
			t.Errorf("%d wakes; want 0", wakeCount(q))
		}
	})
	t.Run("all delayed", func(t *testing.T) {
		state := &fakeState{queryFn: func(_ int, _ string, args []any) (driver.Rows, error) {
			return idRows(idsFromInsertArgs(args, 5)...), nil
		}}
		q, _ := newBatchQueue(t, SQLite, state)
		items := []Item[any]{
			{Args: 1, Options: []Option{At(time.Now().Add(time.Hour))}},
			{Args: 2, Options: []Option{After(time.Hour)}},
		}
		got, err := batchKind.EnqueueMany(context.Background(), q, items)
		if err != nil {
			t.Fatal(err)
		}
		if got[0] == "" || got[1] == "" {
			t.Errorf("ids = %v; want both inserted", got)
		}
		if wakeCount(q) != 0 {
			t.Errorf("%d wakes; want 0", wakeCount(q))
		}
	})
}

// fakePGError is a driver error with a SQL state, like a PostgreSQL one.
type fakePGError struct{ state string }

func (e fakePGError) Error() string    { return "fake pg error " + e.state }
func (e fakePGError) SQLState() string { return e.state }

func TestReviveDead(t *testing.T) {
	t.Run("first attempt", func(t *testing.T) {
		state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
			return countResult(2), nil
		}}
		q, _ := newBatchQueue(t, Postgres, state)
		n, err := batchKind.ReviveDead(context.Background(), q)
		if err != nil || n != 2 {
			t.Fatalf("reviveDead = %d, %v; want 2, nil", n, err)
		}
		execs := state.execs()
		if len(execs) != 1 {
			t.Fatalf("%d execs; want 1", len(execs))
		}
		if !strings.Contains(execs[0].query, "UPDATE weft_jobs SET dead_at = NULL") ||
			!strings.Contains(execs[0].query, "ROW_NUMBER() OVER") {
			t.Errorf("query is not the revive-dead update:\n%s", execs[0].query)
		}
		if len(execs[0].args) != 1 || execs[0].args[0] != "batch.test" {
			t.Errorf("args = %v; want [batch.test]", execs[0].args)
		}
		if wakeCount(q) != 1 {
			t.Errorf("%d wakes; want 1", wakeCount(q))
		}
	})
	t.Run("nothing dead does not wake", func(t *testing.T) {
		state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
			return countResult(0), nil
		}}
		q, _ := newBatchQueue(t, SQLite, state)
		n, err := batchKind.ReviveDead(context.Background(), q)
		if err != nil || n != 0 {
			t.Fatalf("reviveDead = %d, %v; want 0, nil", n, err)
		}
		if wakeCount(q) != 0 {
			t.Errorf("%d wakes; want 0", wakeCount(q))
		}
	})
	t.Run("retries unique violation", func(t *testing.T) {
		state := &fakeState{execFn: func(call int, _ string, _ []any) (driver.Result, error) {
			if call < 2 {
				return nil, fakePGError{"23505"}
			}
			return countResult(4), nil
		}}
		q, _ := newBatchQueue(t, Postgres, state)
		n, err := batchKind.ReviveDead(context.Background(), q)
		if err != nil || n != 4 {
			t.Fatalf("reviveDead = %d, %v; want 4, nil", n, err)
		}
		if got := len(state.execs()); got != 3 {
			t.Errorf("%d execs; want 3", got)
		}
		if wakeCount(q) != 1 {
			t.Errorf("%d wakes; want 1", wakeCount(q))
		}
	})
	t.Run("stops after attempts", func(t *testing.T) {
		state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
			return nil, fakePGError{"23505"}
		}}
		q, _ := newBatchQueue(t, Postgres, state)
		_, err := batchKind.ReviveDead(context.Background(), q)
		var pg interface{ SQLState() string }
		if !errors.As(err, &pg) || pg.SQLState() != "23505" {
			t.Fatalf("err = %v; want a 23505 error", err)
		}
		if !strings.Contains(err.Error(), "jobs: revive dead batch.test:") {
			t.Errorf("err = %v; want a jobs: revive dead batch.test: error", err)
		}
		if got := len(state.execs()); got != reviveDeadAttempts {
			t.Errorf("%d execs; want %d", got, reviveDeadAttempts)
		}
		if wakeCount(q) != 0 {
			t.Errorf("%d wakes; want 0", wakeCount(q))
		}
	})
	t.Run("does not retry other errors", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"serialization failure", fakePGError{"40001"}},
			{"generic", errors.New("boom")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
					return nil, tc.err
				}}
				q, _ := newBatchQueue(t, Postgres, state)
				_, err := batchKind.ReviveDead(context.Background(), q)
				if !errors.Is(err, tc.err) {
					t.Fatalf("err = %v; want it to wrap %v", err, tc.err)
				}
				if !strings.Contains(err.Error(), "jobs: revive dead batch.test:") {
					t.Errorf("err = %v; want a jobs: revive dead batch.test: error", err)
				}
				if got := len(state.execs()); got != 1 {
					t.Errorf("%d execs; want 1", got)
				}
			})
		}
	})
	t.Run("does not retry with canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
			cancel() // cancel after the first attempt returned a 23505
			return nil, fakePGError{"23505"}
		}}
		q, _ := newBatchQueue(t, Postgres, state)
		_, err := batchKind.ReviveDead(ctx, q)
		if err == nil || !strings.Contains(err.Error(), "jobs: revive dead batch.test:") {
			t.Fatalf("err = %v; want a jobs: revive dead batch.test: error", err)
		}
		if got := len(state.execs()); got != 1 {
			t.Errorf("%d execs; want 1", got)
		}
	})
}

func TestDiscardDead(t *testing.T) {
	t.Run("deletes", func(t *testing.T) {
		state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
			return countResult(3), nil
		}}
		q, _ := newBatchQueue(t, SQLite, state)
		n, err := batchKind.DiscardDead(context.Background(), q)
		if err != nil || n != 3 {
			t.Fatalf("discardDead = %d, %v; want 3, nil", n, err)
		}
		execs := state.execs()
		if len(execs) != 1 {
			t.Fatalf("%d execs; want 1", len(execs))
		}
		if !strings.Contains(execs[0].query, "DELETE FROM weft_jobs WHERE kind = ? AND dead_at IS NOT NULL") {
			t.Errorf("query is not the discard-dead delete:\n%s", execs[0].query)
		}
		if len(execs[0].args) != 1 || execs[0].args[0] != "batch.test" {
			t.Errorf("args = %v; want [batch.test]", execs[0].args)
		}
		if wakeCount(q) != 0 {
			t.Errorf("%d wakes; want 0", wakeCount(q))
		}
	})
	t.Run("zero", func(t *testing.T) {
		state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
			return countResult(0), nil
		}}
		q, _ := newBatchQueue(t, SQLite, state)
		n, err := batchKind.DiscardDead(context.Background(), q)
		if err != nil || n != 0 {
			t.Fatalf("discardDead = %d, %v; want 0, nil", n, err)
		}
	})
	t.Run("error is wrapped", func(t *testing.T) {
		wantErr := errors.New("boom")
		state := &fakeState{execFn: func(int, string, []any) (driver.Result, error) {
			return nil, wantErr
		}}
		q, _ := newBatchQueue(t, SQLite, state)
		_, err := batchKind.DiscardDead(context.Background(), q)
		if !errors.Is(err, wantErr) || !strings.Contains(err.Error(), "jobs: discard dead batch.test:") {
			t.Fatalf("err = %v; want a jobs: discard dead batch.test: error wrapping %v", err, wantErr)
		}
	})
}

type countResultFn int64

func (n countResultFn) LastInsertId() (int64, error) { return 0, nil }
func (n countResultFn) RowsAffected() (int64, error) { return int64(n), nil }

func countResult(n int64) driver.Result { return countResultFn(n) }
