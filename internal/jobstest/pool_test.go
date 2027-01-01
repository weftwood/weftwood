package jobstest

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/weftwood/weftwood/jobs"
	"github.com/weftwood/weftwood/migrate"
	"github.com/weftwood/weftwood/query"
	"github.com/weftwood/weftwood/ratelimit"
	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/rollout"
	"github.com/weftwood/weftwood/route"
)

// The guides open SQLite with a limit for connections. With one, code that holds a
// connection and asks for a second can wait forever. None of our packages may do so.
func TestFewConnections(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		const people = 20
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		db := d.open()
		db.SetMaxOpenConns(2)
		if _, err := db.ExecContext(ctx, createNotes); err != nil {
			t.Fatal(err)
		}
		together := func(name string, do func(i int) error) {
			t.Helper()
			var wg sync.WaitGroup
			for i := range people {
				wg.Go(func() {
					if err := do(i); err != nil {
						t.Errorf("%s: %v", name, err)
					}
				})
			}
			wg.Wait()
		}

		migrations, limits, rollouts := migrate.SQLite, ratelimit.SQLite, rollout.SQLite
		if d.dialect == jobs.Postgres {
			migrations, limits, rollouts = migrate.Postgres, ratelimit.Postgres, rollout.Postgres
		}
		together("migrate", func(int) error {
			_, err := migrate.Up(ctx, db, migrations, fstest.MapFS{"0001_pool.sql": {Data: []byte("CREATE TABLE pool (id INTEGER)")}})
			return err
		})
		together("query", func(i int) error {
			if _, err := query.All[Note](ctx, db, "INSERT INTO notes (id, title, created_at) VALUES ($1, 'A', $2) RETURNING *", i, time.Now()); err != nil {
				return err
			}
			if _, err := query.One[int](ctx, db, "SELECT count(*) FROM notes"); err != nil {
				return err
			}
			for _, err := range allNotes.Each(ctx, db) {
				if err != nil {
					return err
				}
				break // gives the connection back
			}
			_, _, err := notes.Query(0).Page(ctx, db, 1, 5)
			return err
		})

		store, err := ratelimit.New(db, limits)
		if err == nil {
			err = store.Migrate(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		limiter := store.Limiter("login", 5, time.Hour)
		together("ratelimit", func(i int) error {
			if _, err := limiter.Take(ctx, fmt.Sprint(i%3)); err != nil {
				return err
			}
			return limiter.Reset(ctx, fmt.Sprint(i%3))
		})
		together("rollout", func(i int) error {
			return rollout.Share(ctx, db, rollouts, buildOf(map[string]string{fmt.Sprintf("main-%d.js", i): "code"}))
		})

		// A transaction that adds a job, in 20 requests, while 10 workers run them.
		q, err := jobs.New(db, jobs.Options{Dialect: d.dialect, PollInterval: 20 * time.Millisecond})
		if err == nil {
			err = q.Migrate(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		var ran atomic.Int32
		kind := jobs.NewKind[int]("count", jobs.KindOptions{})
		kind.Handle(q, func(ctx context.Context, _ int) error {
			_, err := query.One[int](ctx, db, "SELECT count(*) FROM notes")
			ran.Add(1)
			return err
		})
		q.Start()
		together("jobs", func(i int) error {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if _, err := kind.Enqueue(ctx, q.In(tx), i); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			q.Wake()
			_, err = q.Stats(ctx)
			return err
		})
		eventually(t, "all jobs ran", 20*time.Second, func() bool { return ran.Load() == people })
		if err := q.Stop(ctx); err != nil {
			t.Error(err)
		}

		// Three loaders of one page at once.
		page := route.New(route.Options{}, []route.Endpoint{{Pattern: "/{$}", Page: route.Stage{Prepare: func(r *http.Request, _ *route.Document) (route.View, error) {
			var parts [3]route.Later[int]
			for i := range parts {
				parts[i] = route.Go(r, func(ctx context.Context) (int, error) {
					return query.One[int](ctx, db, "SELECT count(*) FROM notes")
				})
			}
			return route.View{Render: func(w io.Writer, _ render.Children) error {
				for _, part := range parts {
					err := route.Await(w, part, func(w io.Writer) error {
						_, err := fmt.Fprint(w, "<p>", route.AwaitValue(part), "</p>")
						return err
					}, nil, nil)
					if err != nil {
						return err
					}
				}
				return nil
			}}, nil
		}}}}, route.Endpoint{})
		together("route.Go", func(int) error {
			w := httptest.NewRecorder()
			page.ServeHTTP(w, httptest.NewRequest("GET", "/", nil).WithContext(ctx))
			if got := w.Body.String(); w.Code != 200 || got != "<p>20</p><p>20</p><p>20</p>" {
				return fmt.Errorf("status %d: %s", w.Code, got)
			}
			return nil
		})
	})
}
