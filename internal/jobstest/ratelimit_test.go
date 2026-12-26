package jobstest

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weftwood/weftwood/jobs"
	"github.com/weftwood/weftwood/ratelimit"
)

func (d database) limits() *ratelimit.Store {
	d.t.Helper()
	dialect := ratelimit.SQLite
	if d.dialect == jobs.Postgres {
		dialect = ratelimit.Postgres
	}
	s, err := ratelimit.New(d.open(), dialect)
	if err != nil {
		d.t.Fatal(err)
	}
	return s
}

func TestRateLimit(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		// Two stores stand for two servers that start at once.
		one, two := d.limits(), d.limits()
		var wg sync.WaitGroup
		for _, s := range []*ratelimit.Store{one, two, one, two} {
			wg.Go(func() {
				if err := s.Migrate(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()

		// 100 events at once across both.
		a, b := one.Limiter("login", 5, time.Hour), two.Limiter("login", 5, time.Hour)
		var allowed atomic.Int32
		for i := range 100 {
			wg.Go(func() {
				wait, err := []ratelimit.Limiter{a, b}[i%2].Take(t.Context(), "ann")
				if err != nil {
					t.Error(err)
				}
				if wait == 0 {
					allowed.Add(1)
				} else if wait < 59*time.Minute || wait > time.Hour {
					t.Errorf("wait = %v, want about 1h", wait)
				}
			})
		}
		wg.Wait()
		if n := allowed.Load(); n != 5 {
			t.Fatalf("%d of 100 events allowed, want 5", n)
		}

		take := func(l ratelimit.Limiter, key string, want bool) {
			t.Helper()
			wait, err := l.Take(t.Context(), key)
			if err != nil {
				t.Fatal(err)
			}
			if (wait == 0) != want {
				t.Fatalf("Take(%q) waits %v, want allowed = %v", key, wait, want)
			}
		}
		take(a, "bob", true)
		take(one.Limiter("email", 5, time.Hour), "ann", true)
		if err := b.Reset(t.Context(), "ann"); err != nil {
			t.Fatal(err)
		}
		take(a, "ann", true)

		// A new window starts once the old one ends, even while events are refused.
		short := one.Limiter("short", 1, 300*time.Millisecond)
		take(short, "ann", true)
		take(short, "ann", false)
		eventually(t, "a new window", 5*time.Second, func() bool {
			wait, err := short.Take(t.Context(), "ann")
			return err == nil && wait == 0
		})

		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := a.Take(canceled, "ann"); err == nil {
			t.Error("Take ignored a canceled context")
		}
	})
}

// TestRateLimitCleans checks that ended windows are deleted, by several servers
// at once and while their keys are in use.
func TestRateLimitCleans(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		db := d.open()
		if err := d.limits().Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		d.exec(db, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 5000)
			INSERT INTO weft_rate_limits (key, count, end_at) SELECT 'old' || i, 1, 1000 FROM n`)
		d.exec(db, `INSERT INTO weft_rate_limits (key, count, end_at) VALUES ('active', 1, 9000000000000)`)
		var wg sync.WaitGroup
		for range 8 {
			// Every store cleans on its first event.
			l := d.limits().Limiter("login", 100, time.Hour)
			wg.Go(func() {
				if _, err := l.Take(t.Context(), "ann"); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		var rows int
		if err := db.QueryRow(`SELECT COUNT(*) FROM weft_rate_limits`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 2 {
			t.Fatalf("%d rows left, want the active one and the new one", rows)
		}
	})
}
