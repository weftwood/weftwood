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
