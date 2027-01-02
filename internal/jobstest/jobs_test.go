package jobstest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/weftwood/weftwood/jobs"
)

// database is one empty database that several handles can open, like several
// processes would.
type database struct {
	t       *testing.T
	driver  string
	dsn     string
	dialect jobs.Dialect
}

func each(t *testing.T, test func(t *testing.T, d database)) {
	t.Parallel()
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		dsn := "file:" + filepath.Join(t.TempDir(), "test.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)"
		run(t, database{t, "sqlite", dsn, jobs.SQLite}, test)
	})
	t.Run("postgres", func(t *testing.T) {
		base := os.Getenv("WEFT_TEST_POSTGRES")
		if base == "" {
			t.Skip("set WEFT_TEST_POSTGRES to test PostgreSQL")
		}
		t.Parallel()
		admin, err := sql.Open("pgx", base)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Close() })
		schema := "t" + strings.ToLower(rand.Text())
		if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE") })
		u, err := url.Parse(base)
		if err != nil {
			t.Fatal(err)
		}
		query := u.Query()
		query.Set("search_path", schema)
		query.Set("application_name", schema)
		u.RawQuery = query.Encode()
		run(t, database{t, "pgx", u.String(), jobs.Postgres}, test)
	})
}

func run(t *testing.T, d database, test func(t *testing.T, d database)) {
	q, _ := d.queue(jobs.Options{})
	if err := q.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	test(t, d)
}

func (d database) open() *sql.DB {
	d.t.Helper()
	db, err := sql.Open(d.driver, d.dsn)
	if err != nil {
		d.t.Fatal(err)
	}
	db.SetMaxOpenConns(8)
	d.t.Cleanup(func() { db.Close() })
	return db
}

func (d database) queue(opts jobs.Options) (*jobs.Queue, *sql.DB) {
	d.t.Helper()
	db := d.open()
	opts.Dialect = d.dialect
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.PollInterval == 0 {
		opts.PollInterval = 20 * time.Millisecond
	}
	q, err := jobs.New(db, opts)
	if err != nil {
		d.t.Fatal(err)
	}
	return q, db
}

func (d database) exec(db *sql.DB, query string) {
	d.t.Helper()
	if _, err := db.Exec(query); err != nil {
		d.t.Fatal(err)
	}
}

func stats(t *testing.T, q *jobs.Queue) jobs.Stats {
	t.Helper()
	s, err := q.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func eventually(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

func stop(t *testing.T, q *jobs.Queue) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := q.Stop(ctx); err != nil {
		t.Errorf("Stop: %v", err)
	}
}

type welcome struct {
	User string
	N    int
}

func must(t *testing.T) func(string, error) string {
	return func(id string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
}

func TestTypedJobs(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, _ := d.queue(jobs.Options{})
		kind := jobs.NewKind[welcome]("welcome", jobs.KindOptions{MaxAttempts: 7})
		want := welcome{"Zoë \x00 '; DROP TABLE weft_jobs; -- 🎉", 42}
		var got welcome
		var job jobs.Job
		kind.Handle(q, func(ctx context.Context, args welcome) error {
			got = args
			job, _ = jobs.Current(ctx)
			return nil
		})
		id := must(t)(kind.Enqueue(t.Context(), q, want))
		if err := q.RunDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("args = %+v", got)
		}
		if job.ID != id || job.Kind != "welcome" || job.Attempt != 1 || job.MaxAttempts != 7 || time.Since(job.Created).Abs() > time.Minute {
			t.Errorf("job = %+v", job)
		}
		if s := stats(t, q); s != (jobs.Stats{}) {
			t.Errorf("a finished job left %+v", s)
		}
	})
}

func TestTransactions(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, db := d.queue(jobs.Options{})
		kind := jobs.NewKind[int]("n", jobs.KindOptions{})
		var ran []int
		kind.Handle(q, func(_ context.Context, n int) error { ran = append(ran, n); return nil })
		d.exec(db, "CREATE TABLE users (id INTEGER)")
		for n, commit := range []bool{true, false} {
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec("INSERT INTO users VALUES (1)"); err != nil {
				t.Fatal(err)
			}
			must(t)(kind.Enqueue(t.Context(), q.In(tx), n))
			if commit {
				err = tx.Commit()
			} else {
				err = tx.Rollback()
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := q.RunDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(ran) != "[0]" {
			t.Errorf("ran %v, want only the committed job", ran)
		}
	})
}

func TestRetriesAndDeadJobs(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		var logs bytes.Buffer
		q, _ := d.queue(jobs.Options{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
		now := func(int) time.Duration { return 0 }
		opts := jobs.KindOptions{MaxAttempts: 3, Backoff: now}
		flaky, broken := jobs.NewKind[string]("flaky", opts), jobs.NewKind[string]("broken", opts)
		refused, panics := jobs.NewKind[string]("refused", opts), jobs.NewKind[string]("panics", opts)
		calls := map[string]int{}
		flaky.Handle(q, func(ctx context.Context, _ string) error {
			if calls["flaky"]++; calls["flaky"] < 3 {
				return errors.New("try again")
			}
			return nil
		})
		fixed := false
		broken.Handle(q, func(context.Context, string) error {
			calls["broken"]++
			if fixed {
				return nil
			}
			return errors.New("bad \x00 bytes \xff")
		})
		refused.Handle(q, func(context.Context, string) error {
			calls["refused"]++
			return fmt.Errorf("send: %w", jobs.Permanent(errors.New("no such mailbox")))
		})
		panics.Handle(q, func(context.Context, string) error { calls["panics"]++; panic("boom") })
		for _, k := range []jobs.Kind[string]{flaky, broken, refused, panics} {
			must(t)(k.Enqueue(t.Context(), q, "secret-argument"))
		}
		if err := q.RunDue(t.Context()); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Errorf("RunDue = %v", err)
		}
		if got := fmt.Sprint(calls); got != "map[broken:3 flaky:3 panics:3 refused:1]" {
			t.Errorf("calls = %s", got)
		}
		dead, err := q.Dead(t.Context(), 10)
		if err != nil || len(dead) != 3 {
			t.Fatalf("dead = %+v, %v", dead, err)
		}
		byKind := map[string]jobs.DeadJob{}
		for _, j := range dead {
			byKind[j.Kind] = j
		}
		if j := byKind["refused"]; j.Attempts != 1 || j.LastError != "send: no such mailbox" || j.Args != `"secret-argument"` {
			t.Errorf("refused = %+v", j)
		}
		if j := byKind["broken"]; j.Attempts != 3 || j.LastError != "bad  bytes " {
			t.Errorf("broken = %+v", j)
		}
		if j := byKind["panics"]; !strings.HasPrefix(j.LastError, "panic: boom") || !strings.Contains(j.LastError, "jobs_test.go") {
			t.Errorf("panic error = %q", j.LastError)
		}
		if strings.Contains(logs.String(), "secret-argument") {
			t.Error("arguments were logged")
		}

		fixed = true
		if err := q.Revive(t.Context(), byKind["broken"].ID); err != nil {
			t.Fatal(err)
		}
		if err := q.RunDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := q.Discard(t.Context(), byKind["refused"].ID); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{byKind["broken"].ID, byKind["refused"].ID, "nope"} {
			if err := q.Revive(t.Context(), id); !errors.Is(err, jobs.ErrNotDead) {
				t.Errorf("Revive(%s) = %v", id, err)
			}
			if err := q.Discard(t.Context(), id); !errors.Is(err, jobs.ErrNotDead) {
				t.Errorf("Discard(%s) = %v", id, err)
			}
		}
		if s := stats(t, q); s.Dead != 1 || s.Due+s.Waiting+s.Running != 0 {
			t.Errorf("stats = %+v", s)
		}
	})
}

func TestUnique(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, _ := d.queue(jobs.Options{})
		kind := jobs.NewKind[int]("sync", jobs.KindOptions{})
		other := jobs.NewKind[int]("other", jobs.KindOptions{})
		var stored atomic.Int32
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Go(func() {
				id, err := kind.Enqueue(t.Context(), q, i, jobs.Unique("account-1"))
				if err != nil {
					t.Error(err)
				}
				if id != "" {
					stored.Add(1)
				}
			})
		}
		wg.Wait()
		if stored.Load() != 1 {
			t.Fatalf("stored %d jobs with one key", stored.Load())
		}
		if must(t)(kind.Enqueue(t.Context(), q, 1, jobs.Unique("account-2"))) == "" ||
			must(t)(other.Enqueue(t.Context(), q, 1, jobs.Unique("account-1"))) == "" {
			t.Error("the key is shared between keys or kinds")
		}
		kind.Handle(q, func(ctx context.Context, _ int) error {
			if id := must(t)(kind.Enqueue(ctx, q, 1, jobs.Unique("account-1"))); id != "" {
				if job, _ := jobs.Current(ctx); job.ID != id {
					return nil // account-2 may run after account-1 finished
				}
				t.Error("stored a duplicate of a running job")
			}
			return nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if err := q.RunDue(ctx); err != nil {
			t.Fatal(err)
		}
		if must(t)(kind.Enqueue(t.Context(), q, 1, jobs.Unique("account-1"))) == "" {
			t.Error("the key is still taken after its job finished")
		}
	})
}

func TestDelaysAndUnhandledKinds(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, _ := d.queue(jobs.Options{})
		kind, unhandled := jobs.NewKind[string]("k", jobs.KindOptions{}), jobs.NewKind[string]("new-version", jobs.KindOptions{})
		var ran []string
		kind.Handle(q, func(_ context.Context, s string) error { ran = append(ran, s); return nil })
		must(t)(kind.Enqueue(t.Context(), q, "later", jobs.After(time.Hour)))
		must(t)(kind.Enqueue(t.Context(), q, "soon", jobs.After(2*time.Second))) // a slow machine needs a second for the first run
		must(t)(kind.Enqueue(t.Context(), q, "date", jobs.At(time.Now().Add(time.Hour))))
		must(t)(kind.Enqueue(t.Context(), q, "past", jobs.At(time.Now().Add(-time.Hour))))
		must(t)(unhandled.Enqueue(t.Context(), q, "x"))
		if err := q.RunDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(ran) != "[past]" {
			t.Errorf("ran %v too early", ran)
		}
		time.Sleep(2050 * time.Millisecond)
		if err := q.RunDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(ran) != "[past soon]" {
			t.Errorf("ran %v", ran)
		}
		if s := stats(t, q); s.Due != 1 || s.Waiting != 2 || s.Lag < 300*time.Millisecond || s.Lag > time.Minute {
			t.Errorf("stats = %+v, want the unhandled job due and two waiting", s)
		}
	})
}

// Several processes must share a queue without running anything twice.
func TestManyWorkers(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		const total = 1500
		kind := jobs.NewKind[int]("count", jobs.KindOptions{})
		producer, db := d.queue(jobs.Options{})
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for i := range total {
			must(t)(kind.Enqueue(t.Context(), producer.In(tx), i))
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		var runs [total]atomic.Int32
		var done atomic.Int32
		var active, most atomic.Int32
		begin := time.Now()
		for range 4 {
			q, _ := d.queue(jobs.Options{Workers: 5})
			kind.Handle(q, func(_ context.Context, i int) error {
				most.Store(max(most.Load(), active.Add(1)))
				defer active.Add(-1)
				runs[i].Add(1)
				done.Add(1)
				return nil
			})
			q.Start()
			defer stop(t, q)
		}
		eventually(t, "all jobs", 60*time.Second, func() bool { return done.Load() >= total && stats(t, producer) == (jobs.Stats{}) })
		t.Logf("%d jobs in %v, at most %d at once", total, time.Since(begin).Round(time.Millisecond), most.Load())
		for i := range runs {
			if n := runs[i].Load(); n != 1 {
				t.Errorf("job %d ran %d times", i, n)
			}
		}
		if most.Load() > 20 {
			t.Errorf("%d jobs at once, limit 20", most.Load())
		}
	})
}

func TestStopWaitsAndReleases(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, _ := d.queue(jobs.Options{})
		kind := jobs.NewKind[string]("slow", jobs.KindOptions{})
		started, finished := make(chan struct{}, 1), atomic.Bool{}
		kind.Handle(q, func(ctx context.Context, _ string) error {
			started <- struct{}{}
			time.Sleep(200 * time.Millisecond)
			finished.Store(true)
			return ctx.Err()
		})
		q.Start()
		must(t)(kind.Enqueue(t.Context(), q, ""))
		<-started
		stop(t, q)
		if !finished.Load() || stats(t, q) != (jobs.Stats{}) {
			t.Errorf("Stop did not wait for the job: %+v", stats(t, q))
		}

		// Out of time: the job goes back without losing an attempt.
		q2, _ := d.queue(jobs.Options{})
		kind.Handle(q2, func(ctx context.Context, _ string) error {
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
		q2.Start()
		must(t)(kind.Enqueue(t.Context(), q2, ""))
		<-started
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if err := q2.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Stop = %v", err)
		}
		q3, _ := d.queue(jobs.Options{})
		attempt := 0
		kind.Handle(q3, func(ctx context.Context, _ string) error {
			job, _ := jobs.Current(ctx)
			attempt = job.Attempt
			return nil
		})
		if err := q3.RunDue(t.Context()); err != nil || attempt != 1 {
			t.Errorf("after an interrupted run: attempt %d, %v", attempt, err)
		}
	})
}

func TestTimeout(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, _ := d.queue(jobs.Options{})
		kind := jobs.NewKind[int]("hang", jobs.KindOptions{Timeout: 50 * time.Millisecond, MaxAttempts: 1})
		kind.Handle(q, func(ctx context.Context, _ int) error { <-ctx.Done(); return ctx.Err() })
		must(t)(kind.Enqueue(t.Context(), q, 1))
		if err := q.RunDue(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v", err)
		}
		if s := stats(t, q); s.Dead != 1 {
			t.Errorf("stats = %+v", s)
		}
	})
}

func TestSchedule(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		var ran atomic.Int32
		quick := jobs.NewKind[string]("tick", jobs.KindOptions{})
		slow := jobs.NewKind[string]("slow-tick", jobs.KindOptions{})
		release := make(chan struct{})
		var slowRuns atomic.Int32
		var db *sql.DB
		var q *jobs.Queue
		for range 4 {
			q, db = d.queue(jobs.Options{})
			quick.Handle(q, func(_ context.Context, s string) error {
				if s != "args" {
					t.Errorf("args = %q", s)
				}
				ran.Add(1)
				return nil
			})
			slow.Handle(q, func(context.Context, string) error { slowRuns.Add(1); <-release; return nil })
			quick.Schedule(q, jobs.Every(time.Second), "args")
			slow.Schedule(q, jobs.Every(time.Second), "")
			q.Start()
			defer stop(t, q)
		}
		defer close(release)
		time.Sleep(4500 * time.Millisecond)
		if n := ran.Load(); n < 3 || n > 5 {
			t.Errorf("4 processes ran a one-second schedule %d times in 4.5s", n)
		}
		if n := slowRuns.Load(); n != 1 {
			t.Errorf("a schedule started %d jobs while the first was running", n)
		}
		// Hours of missed times are made up once.
		before := ran.Load()
		d.exec(db, "UPDATE weft_job_schedules SET next_at = 1000 WHERE kind = 'tick'")
		time.Sleep(300 * time.Millisecond)
		if n := ran.Load() - before; n < 1 || n > 2 {
			t.Errorf("missed times ran %d jobs", n)
		}
	})
}

// TestKilledWorker kills a process with SIGKILL while it runs a job.
func TestKilledWorker(t *testing.T) {
	kind := jobs.NewKind[int]("victim", jobs.KindOptions{MaxAttempts: 2})
	if driver := os.Getenv("WEFT_JOBS_CHILD"); driver != "" {
		db, err := sql.Open(driver, os.Getenv("WEFT_JOBS_DSN"))
		if err != nil {
			panic(err)
		}
		dialect := jobs.SQLite
		if driver == "pgx" {
			dialect = jobs.Postgres
		}
		q, err := jobs.New(db, jobs.Options{Dialect: dialect})
		if err != nil {
			panic(err)
		}
		kind.Handle(q, func(context.Context, int) error { fmt.Println("running"); select {} })
		q.Start()
		select {}
	}
	each(t, func(t *testing.T, d database) {
		q, db := d.queue(jobs.Options{})
		attempt := 0
		kind.Handle(q, func(ctx context.Context, _ int) error {
			job, _ := jobs.Current(ctx)
			attempt = job.Attempt
			return nil
		})
		kill := func() {
			t.Helper()
			cmd := exec.Command(os.Args[0], "-test.run=^TestKilledWorker$")
			cmd.Env = append(os.Environ(), "WEFT_JOBS_CHILD="+d.driver, "WEFT_JOBS_DSN="+d.dsn)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			line, _ := bufio.NewReader(out).ReadString('\n')
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			if line != "running\n" {
				t.Fatalf("child said %q", line)
			}
		}
		must(t)(kind.Enqueue(t.Context(), q, 1))
		kill()
		if err := q.RunDue(t.Context()); err != nil || attempt != 0 {
			t.Fatalf("the lease did not protect the job: attempt %d, %v", attempt, err)
		}
		if s := stats(t, q); s.Running != 1 {
			t.Errorf("stats = %+v", s)
		}
		expire := func() { d.exec(db, "UPDATE weft_jobs SET run_at = 0 WHERE token IS NOT NULL") }
		expire()
		if err := q.RunDue(t.Context()); err != nil || attempt != 2 {
			t.Errorf("after the lease: attempt %d, %v", attempt, err)
		}

		// A job that takes its process down every time must not loop forever.
		attempt = 0
		must(t)(kind.Enqueue(t.Context(), q, 1))
		kill()
		expire()
		kill()
		expire()
		if err := q.RunDue(t.Context()); err == nil || attempt != 0 {
			t.Errorf("ran again: attempt %d, %v", attempt, err)
		}
		if dead, err := q.Dead(t.Context(), 1); err != nil || len(dead) != 1 || !strings.Contains(dead[0].LastError, "stopped during") {
			t.Errorf("dead = %+v, %v", dead, err)
		}
	})
}

// TestLease waits for real heartbeats, which come every 15 seconds.
func TestLease(t *testing.T) {
	if testing.Short() {
		t.Skip("takes 35 seconds")
	}
	each(t, func(t *testing.T, d database) {
		q, db := d.queue(jobs.Options{})
		kind := jobs.NewKind[int]("long", jobs.KindOptions{})
		cause := make(chan error, 1)
		kind.Handle(q, func(ctx context.Context, _ int) error {
			<-ctx.Done()
			cause <- context.Cause(ctx)
			return ctx.Err()
		})
		must(t)(kind.Enqueue(t.Context(), q, 1))
		q.Start()
		defer stop(t, q)
		lease := func() (at int64) {
			if err := db.QueryRow("SELECT COALESCE(MAX(run_at), 0) FROM weft_jobs WHERE token IS NOT NULL").Scan(&at); err != nil {
				t.Fatal(err)
			}
			return at
		}
		eventually(t, "the job starts", 5*time.Second, func() bool { return lease() > 0 })
		first := lease()
		eventually(t, "the lease grows", 20*time.Second, func() bool { return lease() >= first+10_000 })
		// Another worker takes over.
		d.exec(db, "UPDATE weft_jobs SET token = 'thief', attempt = 9")
		select {
		case err := <-cause:
			if err == nil || !strings.Contains(err.Error(), "took over") {
				t.Errorf("cause = %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the first worker kept running")
		}
		time.Sleep(200 * time.Millisecond)
		var token string
		var attempt int
		if err := db.QueryRow("SELECT token, attempt FROM weft_jobs").Scan(&token, &attempt); err != nil || token != "thief" || attempt != 9 {
			t.Errorf("the loser changed the job: %q, %d, %v", token, attempt, err)
		}
	})
}

// Every server of an app calls Migrate when it starts.
func TestMigrateConcurrently(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		_, db := d.queue(jobs.Options{})
		var queues []*jobs.Queue
		for range 10 {
			q, _ := d.queue(jobs.Options{})
			queues = append(queues, q)
		}
		for range 10 {
			d.exec(db, "DROP TABLE weft_jobs")
			d.exec(db, "DROP TABLE weft_job_schedules")
			var wg sync.WaitGroup
			for _, q := range queues {
				wg.Go(func() {
					if err := q.Migrate(t.Context()); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			stats(t, queues[0])
		}
	})
}

func TestPurge(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, db := d.queue(jobs.Options{KeepDead: time.Hour})
		kind := jobs.NewKind[int]("k", jobs.KindOptions{MaxAttempts: 1})
		kind.Handle(q, func(context.Context, int) error { return errors.New("no") })
		old := must(t)(kind.Enqueue(t.Context(), q, 1))
		must(t)(kind.Enqueue(t.Context(), q, 2))
		_ = q.RunDue(t.Context())
		d.exec(db, "UPDATE weft_jobs SET dead_at = dead_at - 7200000 WHERE id = '"+old+"'")
		q.Start()
		defer stop(t, q)
		eventually(t, "purge", 5*time.Second, func() bool { return stats(t, q).Dead == 1 })
	})
}

// TestDroppedConnections cuts every database connection again and again.
func TestDroppedConnections(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		if d.dialect != jobs.Postgres {
			t.Skip("only a server can drop connections")
		}
		const total = 400
		kind := jobs.NewKind[int]("count", jobs.KindOptions{})
		producer, db := d.queue(jobs.Options{})
		for i := range total {
			must(t)(kind.Enqueue(t.Context(), producer, i))
		}
		admin, err := sql.Open("pgx", os.Getenv("WEFT_TEST_POSTGRES"))
		if err != nil {
			t.Fatal(err)
		}
		defer admin.Close()
		u, _ := url.Parse(d.dsn)
		name := u.Query().Get("application_name")
		var runs [total]atomic.Int32
		for range 3 {
			q, _ := d.queue(jobs.Options{Workers: 4})
			kind.Handle(q, func(_ context.Context, i int) error {
				time.Sleep(5 * time.Millisecond)
				runs[i].Add(1)
				return nil
			})
			q.Start()
			defer stop(t, q)
		}
		cuts := 0
		eventually(t, "all jobs", 60*time.Second, func() bool {
			if cuts < 20 {
				cuts++
				if _, err := admin.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = $1", name); err != nil {
					t.Fatal(err)
				}
				time.Sleep(30 * time.Millisecond)
				return false
			}
			// A claim whose answer was lost waits for its lease; end it early.
			_, _ = db.Exec("UPDATE weft_jobs SET run_at = 0 WHERE token IS NOT NULL")
			time.Sleep(100 * time.Millisecond)
			s, err := producer.Stats(context.Background())
			return err == nil && s == (jobs.Stats{})
		})
		repeats := 0
		for i := range runs {
			if n := runs[i].Load(); n == 0 {
				t.Errorf("job %d was lost", i)
			} else {
				repeats += int(n) - 1
			}
		}
		t.Logf("%d jobs survived %d cuts; %d repeated runs", total, cuts, repeats)
	})
}

// BenchmarkBacklog runs one job at a time while many others are due or
// waiting. The time must not grow with the backlog.
func BenchmarkBacklog(b *testing.B) {
	for _, backlog := range []int{10_000, 100_000} {
		for _, dialect := range []string{"sqlite", "pgx"} {
			b.Run(fmt.Sprintf("%s/%d", dialect, backlog), func(b *testing.B) {
				db, kindOf := benchmarkDB(b, dialect)
				q, err := jobs.New(db, jobs.Options{Dialect: kindOf, Logger: slog.New(slog.DiscardHandler)})
				if err != nil {
					b.Fatal(err)
				}
				if err := q.Migrate(b.Context()); err != nil {
					b.Fatal(err)
				}
				insert := `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
					INSERT INTO weft_jobs (id, kind, args, run_at, created_at) SELECT '%s' || i, 'k', '1', %s, 0 FROM n`
				for prefix, runAt := range map[string]string{"due": "1000 + i", "later": "9000000000000 + i"} {
					if _, err := db.Exec(fmt.Sprintf(insert, backlog, prefix, runAt)); err != nil {
						b.Fatal(err)
					}
				}
				// Autovacuum does this within about a minute.
				if _, err := db.Exec("ANALYZE weft_jobs"); err != nil {
					b.Fatal(err)
				}
				kind := jobs.NewKind[int]("k", jobs.KindOptions{})
				ctx, cancel := context.WithCancel(b.Context())
				n := 0
				kind.Handle(q, func(context.Context, int) error {
					if n++; n == b.N {
						cancel()
					}
					return nil
				})
				b.ResetTimer()
				_ = q.RunDue(ctx)
				b.StopTimer()
				if n != b.N {
					b.Fatalf("ran %d of %d jobs; use a smaller -benchtime", n, b.N)
				}
				b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "jobs/s")
			})
		}
	}
}

func benchmarkDB(b *testing.B, driver string) (*sql.DB, jobs.Dialect) {
	dsn, dialect := "file:"+filepath.Join(b.TempDir(), "bench.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)", jobs.SQLite
	if driver == "pgx" {
		if dsn, dialect = os.Getenv("WEFT_TEST_POSTGRES"), jobs.Postgres; dsn == "" {
			b.Skip("set WEFT_TEST_POSTGRES")
		}
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	if driver == "pgx" {
		drop := func() { _, _ = db.Exec("DROP TABLE IF EXISTS weft_jobs, weft_job_schedules") }
		drop()
		b.Cleanup(drop)
	}
	return db, dialect
}

func TestKindConcurrencyCap(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		// Use a long PollInterval so any failure to Wake on capped-job finish
		// fails the timing check instead of hiding behind fast polling.
		q, _ := d.queue(jobs.Options{Workers: 6, PollInterval: 5 * time.Second})
		heavy := jobs.NewKind[int]("heavy", jobs.KindOptions{Concurrency: 2})
		fast := jobs.NewKind[int]("fast", jobs.KindOptions{})

		var active, maxActive, heavyDone, fastDone atomic.Int32
		gate := make(chan struct{})
		twoIn := make(chan struct{})
		var once sync.Once

		heavy.Handle(q, func(_ context.Context, _ int) error {
			cur := active.Add(1)
			for {
				old := maxActive.Load()
				if cur <= old || maxActive.CompareAndSwap(old, cur) {
					break
				}
			}
			if cur == 2 {
				once.Do(func() { close(twoIn) })
			}
			<-gate
			time.Sleep(15 * time.Millisecond)
			active.Add(-1)
			heavyDone.Add(1)
			return nil
		})
		fast.Handle(q, func(_ context.Context, _ int) error {
			fastDone.Add(1)
			return nil
		})

		enqueue := must(t)
		for i := range 8 {
			enqueue(heavy.Enqueue(t.Context(), q, i))
		}
		for i := range 6 {
			enqueue(fast.Enqueue(t.Context(), q, i))
		}

		q.Start()
		defer stop(t, q)

		// First 2 heavy jobs enter the gate; all 6 fast jobs must complete
		// without waiting for heavy jobs (zero starvation).
		select {
		case <-twoIn:
		case <-time.After(5 * time.Second):
			t.Fatal("2 heavy jobs did not start")
		}
		eventually(t, "all fast jobs finish while heavy is saturated", 3*time.Second, func() bool {
			return fastDone.Load() == 6
		})
		if got := active.Load(); got != 2 {
			t.Fatalf("active heavy = %d while gated, want 2", got)
		}

		// Release the gate: remaining 6 heavy jobs must drain rapidly via Wake()
		// even though PollInterval is 5s, never exceeding Concurrency=2.
		released := time.Now()
		close(gate)
		eventually(t, "all heavy jobs finish", 3*time.Second, func() bool {
			return heavyDone.Load() == 8
		})
		if elapsed := time.Since(released); elapsed >= 3*time.Second {
			t.Fatalf("heavy jobs stalled for %v (PollInterval=5s)", elapsed)
		}
		if got := maxActive.Load(); got != 2 {
			t.Fatalf("max concurrent heavy = %d, want 2", got)
		}
	})
}

func TestCancelAndCancelUnique(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, db := d.queue(jobs.Options{Workers: 2})
		kindA := jobs.NewKind[string]("alpha", jobs.KindOptions{MaxAttempts: 1})
		kindB := jobs.NewKind[string]("beta", jobs.KindOptions{MaxAttempts: 1})

		enqueue := must(t)
		id1 := enqueue(kindA.Enqueue(t.Context(), q, "one", jobs.After(time.Hour)))
		_ = enqueue(kindA.Enqueue(t.Context(), q, "u-alpha", jobs.After(time.Hour), jobs.Unique("shared-key")))
		_ = enqueue(kindB.Enqueue(t.Context(), q, "u-beta", jobs.After(time.Hour), jobs.Unique("shared-key")))

		// Cancel by ID removes waiting job once, then returns false.
		ok, err := q.Cancel(t.Context(), id1)
		if err != nil || !ok {
			t.Fatalf("Cancel(%s) = %v, %v; want true, nil", id1, ok, err)
		}
		ok, err = q.Cancel(t.Context(), id1)
		if err != nil || ok {
			t.Fatalf("second Cancel(%s) = %v, %v; want false, nil", id1, ok, err)
		}
		ok, err = q.Cancel(t.Context(), "missing-id")
		if err != nil || ok {
			t.Fatalf("Cancel(missing) = %v, %v; want false, nil", ok, err)
		}

		// Transactional CancelUnique rolled back leaves the job waiting.
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		ok, err = kindA.CancelUnique(t.Context(), q.In(tx), "shared-key")
		if err != nil || !ok {
			tx.Rollback()
			t.Fatalf("tx CancelUnique = %v, %v", ok, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		if s := stats(t, q); s.Waiting != 2 {
			t.Fatalf("after rollback: waiting = %d, want 2", s.Waiting)
		}

		// Transactional CancelUnique committed removes only kindA's job, leaves
		// kindB's job with the same unique key untouched, and frees the key for reuse.
		tx, err = db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		ok, err = kindA.CancelUnique(t.Context(), q.In(tx), "shared-key")
		if err != nil || !ok {
			tx.Rollback()
			t.Fatalf("tx2 CancelUnique = %v, %v", ok, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if s := stats(t, q); s.Waiting != 1 {
			t.Fatalf("after commit: waiting = %d, want 1 (kindB only)", s.Waiting)
		}
		if newID := enqueue(kindA.Enqueue(t.Context(), q, "re-added", jobs.After(time.Hour), jobs.Unique("shared-key"))); newID == "" {
			t.Fatal("re-enqueue after CancelUnique was unexpectedly skipped")
		}
		// Clean up remaining delayed jobs before testing running & dead states.
		if ok, err := kindA.CancelUnique(t.Context(), q, "shared-key"); err != nil || !ok {
			t.Fatalf("cleanup kindA: %v, %v", ok, err)
		}
		if ok, err := kindB.CancelUnique(t.Context(), q, "shared-key"); err != nil || !ok {
			t.Fatalf("cleanup kindB: %v, %v", ok, err)
		}

		// A dead job cannot be canceled (use Discard for dead jobs).
		kindA.Handle(q, func(_ context.Context, msg string) error {
			if msg == "die" {
				return jobs.Permanent(errors.New("fatal"))
			}
			return nil
		})
		deadID := enqueue(kindA.Enqueue(t.Context(), q, "die"))
		if err := q.RunDue(t.Context()); err == nil {
			t.Fatal("RunDue did not return permanent error")
		}
		if ok, err := q.Cancel(t.Context(), deadID); err != nil || ok {
			t.Fatalf("Cancel(dead) = %v, %v; want false, nil", ok, err)
		}
		if dead, err := q.Dead(t.Context(), 10); err != nil || len(dead) != 1 || dead[0].ID != deadID {
			t.Fatalf("dead = %+v, %v", dead, err)
		}

		// A currently running job cannot be canceled by ID or by Unique key.
		entered, release := make(chan struct{}), make(chan struct{})
		kindB.Handle(q, func(_ context.Context, _ string) error {
			close(entered)
			<-release
			return nil
		})
		liveID := enqueue(kindB.Enqueue(t.Context(), q, "live", jobs.Unique("running-key")))
		q.Start()
		defer stop(t, q)
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("running job did not start")
		}
		if ok, err := q.Cancel(t.Context(), liveID); err != nil || ok {
			t.Fatalf("Cancel(running) = %v, %v; want false, nil", ok, err)
		}
		if ok, err := kindB.CancelUnique(t.Context(), q, "running-key"); err != nil || ok {
			t.Fatalf("CancelUnique(running) = %v, %v; want false, nil", ok, err)
		}
		close(release)
		eventually(t, "running job finishes", 3*time.Second, func() bool {
			return stats(t, q).Running == 0
		})
	})
}

func TestEnqueueMany(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		ctx := t.Context()
		q, db := d.queue(jobs.Options{Workers: 2})
		kind := jobs.NewKind[int]("bulk", jobs.KindOptions{MaxAttempts: 1})

		var mu sync.Mutex
		ran := map[int]int{}
		var failKey atomic.Int32
		failKey.Store(-1)
		kind.Handle(q, func(_ context.Context, n int) error {
			if int32(n) == failKey.Load() {
				return jobs.Permanent(errors.New("dead"))
			}
			mu.Lock()
			ran[n]++
			mu.Unlock()
			return nil
		})

		enqueue := must(t)
		// Existing live unique job blocks an incoming duplicate.
		_ = enqueue(kind.Enqueue(ctx, q, -100, jobs.After(time.Hour), jobs.Unique("already-live")))
		// Existing dead unique job must NOT block a new job.
		failKey.Store(-200)
		_ = enqueue(kind.Enqueue(ctx, q, -200, jobs.Unique("was-dead")))
		_ = q.RunDue(ctx)
		failKey.Store(-1)

		// Build 1,200 items (3 chunks: 500 + 500 + 200) mixing immediate, delayed,
		// intra-chunk duplicates, cross-chunk duplicates, live conflict, and dead-key reuse.
		const total = 1200
		items := make([]jobs.Item[int], total)
		for i := range total {
			items[i] = jobs.Item[int]{Args: i}
		}
		items[5].Options = []jobs.Option{jobs.Unique("dup-across")}
		items[600].Options = []jobs.Option{jobs.Unique("dup-across")} // skipped (chunk 2)
		items[10].Options = []jobs.Option{jobs.Unique("dup-in-chunk")}
		items[20].Options = []jobs.Option{jobs.Unique("dup-in-chunk")} // skipped (same chunk)
		items[30].Options = []jobs.Option{jobs.Unique("already-live")} // skipped (existing live)
		items[40].Options = []jobs.Option{jobs.Unique("was-dead")}     // inserted (existing is dead)
		items[50].Options = []jobs.Option{jobs.After(time.Hour)}       // delayed
		items[51].Options = []jobs.Option{jobs.At(time.Now().Add(time.Hour))}

		ids, err := kind.EnqueueMany(ctx, q, items)
		if err != nil {
			t.Fatalf("EnqueueMany: %v", err)
		}
		if len(ids) != total {
			t.Fatalf("len(ids) = %d, want %d", len(ids), total)
		}
		skipped := map[int]bool{20: true, 30: true, 600: true}
		for i, id := range ids {
			if skipped[i] && id != "" {
				t.Errorf("ids[%d] = %q, want empty (Unique duplicate)", i, id)
			}
			if !skipped[i] && id == "" {
				t.Errorf("ids[%d] is empty, want inserted ID", i)
			}
		}

		// Run all due jobs and check exact payload set.
		if err := q.RunDue(ctx); err != nil {
			t.Fatalf("RunDue: %v", err)
		}
		wantRan := total - len(skipped) - 2 // minus 3 skipped and 2 delayed
		if len(ran) != wantRan {
			t.Fatalf("ran %d distinct jobs, want %d", len(ran), wantRan)
		}
		for _, notDue := range []int{20, 30, 50, 51, 600} {
			if ran[notDue] != 0 {
				t.Errorf("job %d ran %d times, want 0", notDue, ran[notDue])
			}
		}
		for _, mustRun := range []int{0, 5, 10, 40, 499, 500, 999, 1000, 1199} {
			if ran[mustRun] != 1 {
				t.Errorf("job %d ran %d times, want 1", mustRun, ran[mustRun])
			}
		}

		// Transactional EnqueueMany: rollback leaves 0 rows, commit persists all rows.
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		txItems := []jobs.Item[int]{{Args: 5001}, {Args: 5002}}
		if txIDs, err := kind.EnqueueMany(ctx, q.In(tx), txItems); err != nil || len(txIDs) != 2 || txIDs[0] == "" || txIDs[1] == "" {
			tx.Rollback()
			t.Fatalf("tx EnqueueMany rollback: %v, %v", txIDs, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		if err := q.RunDue(ctx); err != nil {
			t.Fatal(err)
		}
		if ran[5001] != 0 || ran[5002] != 0 {
			t.Fatalf("rolled-back batch ran: %d %d", ran[5001], ran[5002])
		}

		tx, err = db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := kind.EnqueueMany(ctx, q.In(tx), txItems); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := q.RunDue(ctx); err != nil {
			t.Fatal(err)
		}
		if ran[5001] != 1 || ran[5002] != 1 {
			t.Fatalf("committed batch ran: %d %d", ran[5001], ran[5002])
		}
	})
}

func TestReviveDeadAndDiscardDead(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		ctx := t.Context()
		q, _ := d.queue(jobs.Options{Workers: 2})
		kindA := jobs.NewKind[string]("alpha", jobs.KindOptions{MaxAttempts: 1})
		kindB := jobs.NewKind[string]("beta", jobs.KindOptions{MaxAttempts: 1})

		var failMode atomic.Bool
		failMode.Store(true)
		var mu sync.Mutex
		var ranA []string
		var attemptsA []int
		enteredRun := make(chan struct{})
		releaseRun := make(chan struct{})

		kindA.Handle(q, func(ctx context.Context, msg string) error {
			if msg == "running-live" {
				close(enteredRun)
				<-releaseRun
				return nil
			}
			if failMode.Load() {
				return jobs.Permanent(errors.New("fatal: " + msg))
			}
			job, _ := jobs.Current(ctx)
			mu.Lock()
			ranA = append(ranA, msg)
			attemptsA = append(attemptsA, job.Attempt)
			mu.Unlock()
			return nil
		})
		kindB.Handle(q, func(_ context.Context, msg string) error {
			if failMode.Load() {
				return jobs.Permanent(errors.New("fatal b: " + msg))
			}
			return nil
		})

		enqueue := must(t)
		killNow := func(k jobs.Kind[string], msg string, opts ...jobs.Option) {
			t.Helper()
			_ = enqueue(k.Enqueue(ctx, q, msg, opts...))
			_ = q.RunDue(ctx)
		}

		// 3 dead kindA jobs without unique keys -> all 3 must revive.
		killNow(kindA, "plain-1")
		killNow(kindA, "plain-2")
		killNow(kindA, "plain-3")

		// 3 dead kindA jobs sharing Unique("dup") at increasing death times -> only "dup-newest" revives.
		killNow(kindA, "dup-oldest", jobs.Unique("dup"))
		time.Sleep(5 * time.Millisecond)
		killNow(kindA, "dup-middle", jobs.Unique("dup"))
		time.Sleep(5 * time.Millisecond)
		killNow(kindA, "dup-newest", jobs.Unique("dup"))

		// 2 dead kindA jobs sharing Unique("live-wait") + 1 waiting live job -> both dead stay dead.
		killNow(kindA, "wait-dead-1", jobs.Unique("live-wait"))
		killNow(kindA, "wait-dead-2", jobs.Unique("live-wait"))
		_ = enqueue(kindA.Enqueue(ctx, q, "waiting-live", jobs.After(time.Hour), jobs.Unique("live-wait")))

		// 1 dead kindA job with Unique("live-run") + 1 currently running job -> dead stays dead.
		killNow(kindA, "run-dead-1", jobs.Unique("live-run"))

		// 1 dead kindA job with Unique("cross-kind") + 1 waiting live kindB job -> kindA revives!
		killNow(kindA, "cross-kind-ok", jobs.Unique("cross-kind"))
		_ = enqueue(kindB.Enqueue(ctx, q, "b-live", jobs.After(time.Hour), jobs.Unique("cross-kind")))

		// 2 dead kindB jobs -> untouched by kindA.ReviveDead and kindA.DiscardDead.
		killNow(kindB, "b-dead-1")
		killNow(kindB, "b-dead-2")

		// Start the running kindA job with Unique("live-run").
		_ = enqueue(kindA.Enqueue(ctx, q, "running-live", jobs.Unique("live-run")))
		q.Start()
		select {
		case <-enteredRun:
		case <-time.After(5 * time.Second):
			t.Fatal("running-live did not start")
		}

		// Switch handler to succeed and revive dead kindA jobs while running-live holds "live-run".
		failMode.Store(false)
		revived, err := kindA.ReviveDead(ctx, q)
		if err != nil {
			close(releaseRun)
			stop(t, q)
			t.Fatalf("ReviveDead: %v", err)
		}
		// Expected revived: 3 plain + 1 dup-newest + 1 cross-kind-ok = 5.
		if revived != 5 {
			close(releaseRun)
			stop(t, q)
			t.Fatalf("revived = %d, want 5", revived)
		}

		// Wait for all 5 revived jobs to run, then let running-live finish.
		eventually(t, "all 5 revived jobs run", 5*time.Second, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(ranA) == 5
		})
		close(releaseRun)
		stop(t, q)

		slices.Sort(ranA)
		wantRan := []string{"cross-kind-ok", "dup-newest", "plain-1", "plain-2", "plain-3"}
		if !slices.Equal(ranA, wantRan) {
			t.Fatalf("ranA = %v, want %v", ranA, wantRan)
		}
		for i, a := range attemptsA {
			if a != 1 {
				t.Errorf("revived job %d ran with attempt %d, want 1", i, a)
			}
		}

		// Remaining dead jobs: kindA has 2 older "dup" + 2 "live-wait" + 1 "live-run" = 5; kindB has 2.
		// DiscardDead on kindA removes only kindA's 5 remaining dead jobs.
		discarded, err := kindA.DiscardDead(ctx, q)
		if err != nil {
			t.Fatalf("DiscardDead: %v", err)
		}
		if discarded != 5 {
			t.Fatalf("discarded = %d, want 5", discarded)
		}
		// Second DiscardDead / ReviveDead on kindA are zero-count no-ops.
		if n, err := kindA.DiscardDead(ctx, q); err != nil || n != 0 {
			t.Fatalf("second DiscardDead = %d, %v; want 0, nil", n, err)
		}
		if n, err := kindA.ReviveDead(ctx, q); err != nil || n != 0 {
			t.Fatalf("second ReviveDead = %d, %v; want 0, nil", n, err)
		}

		// kindB's 2 dead jobs and both waiting live jobs (kindA live-wait + kindB cross-kind) remain intact.
		s := stats(t, q)
		if s.Dead != 2 {
			t.Fatalf("remaining dead = %d, want 2 (kindB only)", s.Dead)
		}
		if s.Waiting != 2 {
			t.Fatalf("remaining waiting = %d, want 2", s.Waiting)
		}
		dead, err := q.Dead(ctx, 10)
		if err != nil || len(dead) != 2 || dead[0].Kind != "beta" || dead[1].Kind != "beta" {
			t.Fatalf("remaining dead jobs = %+v, %v", dead, err)
		}
	})
}

// Servers that add the same batch at once, each in its own order.
func TestEnqueueManyAtOnce(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		q, _ := d.queue(jobs.Options{})
		kind := jobs.NewKind[int]("report", jobs.KindOptions{})
		const total, servers = 1100, 4
		var added atomic.Int32
		var wg sync.WaitGroup
		for server := range servers {
			items := make([]jobs.Item[int], total)
			for i := range items {
				items[i] = jobs.Item[int]{Args: i, Options: []jobs.Option{jobs.Unique(fmt.Sprint("report:", i))}}
			}
			if server%2 == 1 {
				slices.Reverse(items)
			}
			wg.Go(func() {
				ids, err := kind.EnqueueMany(t.Context(), q, items)
				if err != nil {
					t.Error(err)
				}
				for _, id := range ids {
					if id != "" {
						added.Add(1)
					}
				}
			})
		}
		wg.Wait()
		if s := stats(t, q); added.Load() != total || s.Due != total {
			t.Errorf("%d IDs and %d due jobs, want %d", added.Load(), s.Due, total)
		}
	})
}

// On PostgreSQL, ReviveDead can meet a job with the same key that is not committed yet.
func TestReviveDeadDuringEnqueue(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		if d.dialect != jobs.Postgres {
			t.Skip("SQLite has one writer at a time")
		}
		q, db := d.queue(jobs.Options{})
		kind := jobs.NewKind[string]("n", jobs.KindOptions{MaxAttempts: 1})
		kind.Handle(q, func(context.Context, string) error { return errors.New("no") })
		enqueue := must(t)
		enqueue(kind.Enqueue(t.Context(), q, "plain"))
		enqueue(kind.Enqueue(t.Context(), q, "old", jobs.Unique("key")))
		_ = q.RunDue(t.Context())
		if s := stats(t, q); s.Dead != 2 {
			t.Fatalf("%d dead jobs, want 2", s.Dead)
		}

		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		enqueue(kind.Enqueue(t.Context(), q.In(tx), "new", jobs.Unique("key")))
		type result struct {
			n   int64
			err error
		}
		done := make(chan result, 1)
		go func() {
			n, err := kind.ReviveDead(t.Context(), q)
			done <- result{n, err}
		}()
		eventually(t, "ReviveDead waits for the new job", 10*time.Second, func() bool {
			return scan[int](t, db, "SELECT COUNT(*) FROM pg_stat_activity WHERE application_name = current_schema() AND wait_event_type = 'Lock'") == 1
		})
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if got := <-done; got.err != nil || got.n != 1 {
			t.Errorf("ReviveDead = %d, %v, want 1", got.n, got.err)
		}
		if s := stats(t, q); s.Dead != 1 || s.Due != 2 {
			t.Errorf("stats = %+v, want 1 dead and 2 due", s)
		}
	})
}
