package jobstest

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/weftwood/weftwood/jobs"
	"github.com/weftwood/weftwood/query"
	"modernc.org/sqlite"
)

type Note struct {
	ID        int64
	Title     string
	UserID    *string
	CreatedAt time.Time
}

type noteCount struct {
	Note
	Tags int
}

const createNotes = `CREATE TABLE notes (id INTEGER PRIMARY KEY, title TEXT NOT NULL CHECK (title <> ''), user_id TEXT, created_at TIMESTAMP NOT NULL);
CREATE TABLE tags (note_id INTEGER NOT NULL REFERENCES notes, name TEXT NOT NULL);`

// The good ones run on both databases, the bad ones fail on both.
var (
	addNote   = query.New[Note]("INSERT INTO notes (id, title, user_id, created_at) VALUES ($1, $2, $3, $4) RETURNING id, title, notes.user_id, created_at")
	allNotes  = query.New[Note]("SELECT * FROM notes ORDER BY id")
	noteByID  = query.New[Note]("SELECT * FROM notes WHERE id = $1")
	noteTags  = query.New[noteCount]("SELECT n.*, (SELECT count(*) FROM tags WHERE note_id = n.id) AS tags FROM notes n ORDER BY n.id LIMIT $1")
	titles    = query.New[string]("SELECT title /* ? */ FROM notes ORDER BY id")
	lastUser  = query.New[*string]("SELECT user_id FROM notes ORDER BY id DESC LIMIT 1")
	rename    = query.New[string]("UPDATE notes SET title = $2 WHERE id = $1 RETURNING title")
	touchAll  = query.New[int64]("UPDATE notes SET title = 'changed' RETURNING id")
	deleteAll = query.NewCommand("DELETE FROM notes")
	addTag    = query.NewCommand("INSERT INTO tags (note_id, name) VALUES ($1, $2)")
)

// Check must report each of these with its line.
var (
	_ = query.New[Note]("SELECT id, title FROM notes")                                                       // BAD no column user_id
	_ = query.New[Note]("SELECT id, title FROM notes LIMIT $1")                                              // BAD no column user_id
	_ = query.New[string]("SELECT titel FROM notes")                                                         // BAD titel
	_ = query.New[Note]("SELECT * FROM note")                                                                // BAD note
	_ = query.New[string]("SELECT id, title FROM notes WHERE id = $1")                                       // BAD returns 2 columns
	_ = query.New[Note]("INSERT INTO notes (id, title, created_at) VALUES ($1, $2, $3) RETURNING id, title") // BAD no column created_at
	_ = query.NewCommand("UPDATE notes SET owner = $1")                                                      // BAD owner
	_ = query.NewCommand("DELETE FROM notes WHERE")                                                          // BAD input
)

//go:embed query_test.go
var querySource string

func TestQueryCheck(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		db := d.open()
		if _, err := db.Exec(createNotes + "INSERT INTO notes VALUES (1, 'a', NULL, '2026-12-27 00:00:00');"); err != nil {
			t.Fatal(err)
		}
		err := query.Check(t.Context(), db)
		if err == nil {
			t.Fatal("no problems")
		}
		got := "\n" + err.Error()
		found := 0
		for i, line := range strings.Split(querySource, "\n") {
			if !strings.Contains(line, "= query.New") || strings.Contains(line, "strings.") {
				continue
			}
			at := fmt.Sprintf("\nquery at jobstest/query_test.go:%d: ", i+1)
			_, problem, reported := strings.Cut(got, at)
			_, want, bad := strings.Cut(line, "// BAD ")
			if reported != bad || !strings.Contains(strings.Split(problem, "\nquery at ")[0], want) {
				t.Errorf("line %d: reported %v, want %v %q:\n%s", i+1, reported, bad, want, problem)
			}
			found++
		}
		if found != 18 {
			t.Errorf("looked at %d queries", found)
		}
		if n := scan[int](t, db, "SELECT count(*) FROM notes WHERE title = 'a'"); n != 1 {
			t.Error("Check changed the data")
		}
	})
}

func TestQuery(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		ctx := t.Context()
		db := d.open()
		if _, err := db.Exec(createNotes); err != nil {
			t.Fatal(err)
		}
		if list, err := allNotes.All(ctx, db); err != nil || list == nil || len(list) != 0 {
			t.Fatalf("empty: %v %v", list, err)
		}
		if _, err := noteByID.One(ctx, db, 1); err != sql.ErrNoRows {
			t.Fatalf("got %v, want sql.ErrNoRows", err)
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		user := "u1"
		for i := 1; i <= 3; i++ {
			who := &user
			if i == 3 {
				who = nil
			}
			n, err := addNote.One(ctx, db, i, fmt.Sprint("note ", i), who, now)
			if err != nil || n.ID != int64(i) || !n.CreatedAt.Equal(now) || (n.UserID == nil) != (i == 3) {
				t.Fatalf("%+v %v", n, err)
			}
		}
		if n, err := addTag.Run(ctx, db, 2, "x"); n != 1 || err != nil {
			t.Fatal(n, err)
		}
		list, err := noteTags.All(ctx, db, 2)
		if err != nil || len(list) != 2 || list[1].Tags != 1 || list[1].Title != "note 2" || *list[0].UserID != "u1" {
			t.Fatalf("%+v %v", list, err)
		}
		if who, err := lastUser.One(ctx, db); who != nil || err != nil {
			t.Fatal(who, err)
		}
		if _, err := allNotes.One(ctx, db); err == nil || !strings.Contains(err.Error(), "more than one row") {
			t.Fatal(err)
		}
		if _, err := query.One[string](ctx, db, "SELECT user_id FROM notes WHERE id = 3"); err == nil || !strings.Contains(err.Error(), "NULL") {
			t.Fatal(err)
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if title, err := rename.One(ctx, tx, 1, "new"); title != "new" || err != nil {
			t.Fatal(title, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}

		// Leaving the loop gives the connection back.
		if ids, err := touchAll.All(ctx, db); len(ids) != 3 || err != nil {
			t.Fatal(ids, err)
		}
		db.SetMaxOpenConns(1)
		for title, err := range titles.Each(ctx, db) {
			if title != "changed" || err != nil {
				t.Fatal(title, err)
			}
			break
		}
		canceled, cancel := context.WithCancel(ctx)
		n := 0
		for _, err := range titles.Each(canceled, db) {
			if n++; n == 1 {
				cancel()
				continue
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		cancel()

		if d.dialect == jobs.SQLite {
			_, err = db.Exec("DELETE FROM tags")
		} else {
			_, err = db.Exec("TRUNCATE tags")
		}
		if err != nil {
			t.Fatal(err)
		}
		if n, err := deleteAll.Run(ctx, db); n != 3 || err != nil {
			t.Fatal(n, err)
		}
	})
}

func TestQueryTx(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		ctx := t.Context()
		db := d.open()
		if _, err := db.Exec(createNotes); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Truncate(time.Millisecond)

		// Commit persists writes.
		if err := query.Tx(ctx, db, func(tx *sql.Tx) error {
			_, err := addNote.One(ctx, tx, 1, "committed", nil, now)
			return err
		}); err != nil {
			t.Fatalf("Tx commit: %v", err)
		}
		if n := scan[int](t, db, "SELECT count(*) FROM notes"); n != 1 {
			t.Fatalf("count after commit = %d, want 1", n)
		}

		// Returned error rolls back and stays unwrapped.
		wantErr := errors.New("abort")
		err := query.Tx(ctx, db, func(tx *sql.Tx) error {
			if _, err := addNote.One(ctx, tx, 2, "rolled back", nil, now); err != nil {
				return err
			}
			return wantErr
		})
		if err != wantErr {
			t.Fatalf("Tx error = %v, want %v", err, wantErr)
		}
		if n := scan[int](t, db, "SELECT count(*) FROM notes"); n != 1 {
			t.Fatalf("count after rollback = %d, want 1", n)
		}

		// Panic rolls back and propagates unchanged.
		gotPanic := func() (p any) {
			defer func() { p = recover() }()
			_ = query.Tx(ctx, db, func(tx *sql.Tx) error {
				if _, err := addNote.One(ctx, tx, 3, "panicked", nil, now); err != nil {
					return err
				}
				panic("tx boom")
			})
			return nil
		}()
		if gotPanic != "tx boom" {
			t.Fatalf("panic = %v, want tx boom", gotPanic)
		}
		if n := scan[int](t, db, "SELECT count(*) FROM notes"); n != 1 {
			t.Fatalf("count after panic = %d, want 1", n)
		}
	})
}

// TestQueryTxRetrySQLiteDrivers verifies that query.TxRetry actually retries
// real modernc.org/sqlite SQLITE_BUSY and SQLITE_BUSY_SNAPSHOT errors under
// live contention, and does not retry real SQLITE_CONSTRAINT errors.
func TestQueryTxRetrySQLiteDrivers(t *testing.T) {
	ctx := t.Context()

	t.Run("deferred snapshot conflict (SQLITE_BUSY_SNAPSHOT)", func(t *testing.T) {
		dsn := "file:" + filepath.Join(t.TempDir(), "snap.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(4)
		if _, err := db.Exec(`CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL); INSERT INTO counter VALUES (1, 0);`); err != nil {
			t.Fatal(err)
		}

		readStarted := make(chan struct{})
		otherCommitted := make(chan struct{})
		var otherErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			<-readStarted
			otherErr = query.Tx(ctx, db, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `UPDATE counter SET n = n + 1 WHERE id = 1`)
				return err
			})
			close(otherCommitted)
		})

		var attempts int
		var sawSQLiteBusy bool
		err = query.TxRetry(ctx, db, &query.TxOptions{MaxAttempts: 5}, func(tx *sql.Tx) error {
			attempts++
			var cur int
			if err := tx.QueryRowContext(ctx, `SELECT n FROM counter WHERE id = 1`).Scan(&cur); err != nil {
				return err
			}
			if attempts == 1 {
				close(readStarted)
				<-otherCommitted
			}
			_, err := tx.ExecContext(ctx, `UPDATE counter SET n = ? WHERE id = 1`, cur+1)
			if err != nil {
				var se *sqlite.Error
				if errors.As(err, &se) && se.Code()&0xff == 5 {
					sawSQLiteBusy = true
				}
			}
			return err
		})
		wg.Wait()
		if otherErr != nil {
			t.Fatalf("concurrent writer: %v", otherErr)
		}
		if err != nil {
			t.Fatalf("TxRetry: %v", err)
		}
		if !sawSQLiteBusy {
			t.Fatal("expected attempt 1 to hit real modernc.org/sqlite SQLITE_BUSY/SQLITE_BUSY_SNAPSHOT")
		}
		if attempts != 2 {
			t.Fatalf("attempts = %d, want 2", attempts)
		}
		if got := scan[int](t, db, `SELECT n FROM counter WHERE id = 1`); got != 2 {
			t.Fatalf("final counter = %d, want 2", got)
		}
	})

	t.Run("immediate begin contention (SQLITE_BUSY)", func(t *testing.T) {
		dsn := "file:" + filepath.Join(t.TempDir(), "imm.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(0)&_txlock=immediate"
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(4)
		if _, err := db.Exec(`CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL); INSERT INTO counter VALUES (1, 0);`); err != nil {
			t.Fatal(err)
		}

		// Hold a write lock for 35ms so the second transaction hits SQLITE_BUSY
		// in BeginTx, then commits on retry.
		locked := make(chan struct{})
		release := make(chan struct{})
		var holderErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			holderErr = query.Tx(ctx, db, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, `UPDATE counter SET n = n + 1 WHERE id = 1`); err != nil {
					return err
				}
				close(locked)
				<-release
				return nil
			})
		})
		<-locked
		// First prove raw Tx fails with real *sqlite.Error SQLITE_BUSY.
		rawErr := query.Tx(ctx, db, func(tx *sql.Tx) error { return nil })
		var se *sqlite.Error
		if !errors.As(rawErr, &se) || se.Code()&0xff != 5 {
			close(release)
			wg.Wait()
			t.Fatalf("raw Tx error = %v, want real *sqlite.Error SQLITE_BUSY (5)", rawErr)
		}

		go func() {
			time.Sleep(35 * time.Millisecond)
			close(release)
		}()
		var fnRuns atomic.Int32
		err = query.TxRetry(ctx, db, &query.TxOptions{MaxAttempts: 5}, func(tx *sql.Tx) error {
			fnRuns.Add(1)
			_, err := tx.ExecContext(ctx, `UPDATE counter SET n = n + 1 WHERE id = 1`)
			return err
		})
		wg.Wait()
		if holderErr != nil {
			t.Fatalf("holder: %v", holderErr)
		}
		if err != nil {
			t.Fatalf("TxRetry under BEGIN IMMEDIATE contention: %v", err)
		}
		if fnRuns.Load() != 1 {
			t.Fatalf("fnRuns = %d, want 1 (retried at BeginTx)", fnRuns.Load())
		}
		if got := scan[int](t, db, `SELECT n FROM counter WHERE id = 1`); got != 2 {
			t.Fatalf("final counter = %d, want 2", got)
		}
	})

	t.Run("sqlite constraint not retried", func(t *testing.T) {
		dsn := "file:" + filepath.Join(t.TempDir(), "unique.db") + "?_pragma=journal_mode(WAL)"
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY); INSERT INTO items VALUES (1);`); err != nil {
			t.Fatal(err)
		}
		attempts := 0
		err = query.TxRetry(ctx, db, &query.TxOptions{MaxAttempts: 5}, func(tx *sql.Tx) error {
			attempts++
			_, err := tx.ExecContext(ctx, `INSERT INTO items VALUES (1)`)
			return err
		})
		var se *sqlite.Error
		if !errors.As(err, &se) || se.Code()&0xff != 19 {
			t.Fatalf("err = %v, want real *sqlite.Error SQLITE_CONSTRAINT (19)", err)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1 (constraint error must not retry)", attempts)
		}
	})

	t.Run("real pgconn.PgError matching", func(t *testing.T) {
		dsn := "file:" + filepath.Join(t.TempDir(), "pgerr.db")
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, tc := range []struct {
			code         string
			wantAttempts int
		}{
			{"40001", 2}, // serialization_failure -> retried
			{"40P01", 2}, // deadlock_detected -> retried
			{"23505", 1}, // unique_violation -> not retried
		} {
			attempts := 0
			err := query.TxRetry(ctx, db, &query.TxOptions{MaxAttempts: 2}, func(tx *sql.Tx) error {
				attempts++
				return &pgconn.PgError{Code: tc.code, Message: "simulated"}
			})
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.SQLState() != tc.code {
				t.Fatalf("SQLSTATE %s: err = %v", tc.code, err)
			}
			if attempts != tc.wantAttempts {
				t.Fatalf("SQLSTATE %s: attempts = %d, want %d", tc.code, attempts, tc.wantAttempts)
			}
		}
	})
}

// Real conflicts between two PostgreSQL transactions.
func TestQueryTxRetryPostgres(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		if d.dialect != jobs.Postgres {
			t.Skip("TestQueryTxRetrySQLiteDrivers has the conflicts of SQLite")
		}
		db := d.open()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		d.exec(db, "CREATE TABLE accounts (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)")

		// both runs fn twice at once, for the accounts (1, 2) and (2, 1). The first
		// attempts meet at the gate. It returns how often fn ran.
		both := func(t *testing.T, opts *query.TxOptions, fn func(tx *sql.Tx, mine, other int, gate func()) error) int32 {
			t.Helper()
			d.exec(db, "DELETE FROM accounts")
			d.exec(db, "INSERT INTO accounts VALUES (1, 1), (2, 1)")
			var runs atomic.Int32
			var wg, arrived sync.WaitGroup
			arrived.Add(2)
			for mine := 1; mine <= 2; mine++ {
				wg.Go(func() {
					meet := sync.OnceFunc(func() { arrived.Done(); arrived.Wait() })
					defer meet()
					if err := query.TxRetry(ctx, db, opts, func(tx *sql.Tx) error {
						runs.Add(1)
						return fn(tx, mine, 3-mine, meet)
					}); err != nil {
						t.Errorf("TxRetry for %d: %v", mine, err)
					}
				})
			}
			wg.Wait()
			return runs.Load()
		}
		add := func(tx *sql.Tx, id, n int) error {
			_, err := tx.ExecContext(ctx, "UPDATE accounts SET n = n + $1 WHERE id = $2", n, id)
			if err != nil {
				return fmt.Errorf("add to %d: %w", id, err)
			}
			return nil
		}

		t.Run("deadlock", func(t *testing.T) {
			runs := both(t, nil, func(tx *sql.Tx, mine, other int, gate func()) error {
				if err := add(tx, mine, 1); err != nil {
					return err
				}
				gate()
				return add(tx, other, 1)
			})
			if sum := scan[int](t, db, "SELECT sum(n) FROM accounts"); runs != 3 || sum != 6 {
				t.Errorf("ran %d times with the sum %d, want 3 and 6", runs, sum)
			}
		})
		t.Run("same row", func(t *testing.T) {
			runs := both(t, &query.TxOptions{Isolation: sql.LevelRepeatableRead}, func(tx *sql.Tx, _, _ int, gate func()) error {
				var n int
				if err := tx.QueryRowContext(ctx, "SELECT n FROM accounts WHERE id = 1").Scan(&n); err != nil {
					return err
				}
				gate()
				return add(tx, 1, n)
			})
			if n := scan[int](t, db, "SELECT n FROM accounts WHERE id = 1"); runs != 3 || n != 4 {
				t.Errorf("ran %d times with the result %d, want 3 and 4", runs, n)
			}
		})
		// Each reads what the other writes, which can fail as late as in Commit.
		t.Run("serializable", func(t *testing.T) {
			runs := both(t, &query.TxOptions{Isolation: sql.LevelSerializable}, func(tx *sql.Tx, mine, _ int, gate func()) error {
				var sum int
				if err := tx.QueryRowContext(ctx, "SELECT sum(n) FROM accounts").Scan(&sum); err != nil {
					return err
				}
				gate()
				return add(tx, mine, sum)
			})
			if sum := scan[int](t, db, "SELECT sum(n) FROM accounts"); runs < 3 || sum != 8 {
				t.Errorf("ran %d times with the sum %d, want 3 and 8", runs, sum)
			}
		})
	})
}
