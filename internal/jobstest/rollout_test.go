package jobstest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/weftwood/weftwood/assets"
	gallery "github.com/weftwood/weftwood/examples/ui-gallery/webassets"
	"github.com/weftwood/weftwood/jobs"
	"github.com/weftwood/weftwood/migrate"
	"github.com/weftwood/weftwood/rollout"
)

// watched is a database whose queries a test can count, delay or fail.
type watched struct {
	driver.Connector
	hook func(ctx context.Context, query string) error
}

type watchedConn struct {
	driver.Conn
	hook func(ctx context.Context, query string) error
}

func (w watched) Connect(ctx context.Context) (driver.Conn, error) {
	if err := w.hook(ctx, "connect"); err != nil {
		return nil, err
	}
	conn, err := w.Connector.Connect(ctx)
	return watchedConn{conn, w.hook}, err
}

func (c watchedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

func (c watchedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.hook(ctx, query); err != nil {
		return nil, err
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func (c watchedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.hook(ctx, query); err != nil {
		return nil, err
	}
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func (c watchedConn) CheckNamedValue(v *driver.NamedValue) error {
	if checker, ok := c.Conn.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(v)
	}
	return driver.ErrSkip
}

type dsnConnector struct {
	driver driver.Driver
	dsn    string
}

func (c dsnConnector) Connect(context.Context) (driver.Conn, error) { return c.driver.Open(c.dsn) }
func (c dsnConnector) Driver() driver.Driver                        { return c.driver }

func (d database) watch(hook func(ctx context.Context, query string) error) *sql.DB {
	db := sql.OpenDB(watched{dsnConnector{d.open().Driver(), d.dsn}, hook})
	db.SetMaxOpenConns(8)
	d.t.Cleanup(func() { db.Close() })
	return db
}

func (d database) share(db *sql.DB, b *assets.Build) error {
	dialect := rollout.SQLite
	if d.dialect == jobs.Postgres {
		dialect = rollout.Postgres
	}
	return rollout.Share(d.t.Context(), db, dialect, b)
}

// buildOf makes a build from names and contents. Names that end in ".js" have
// a gzip version too.
func buildOf(files map[string]string) *assets.Build {
	tree := fstest.MapFS{"manifest.json": {Data: []byte("{}")}}
	for name, data := range files {
		dir, file := "", name
		if rest, ok := strings.CutPrefix(name, "retained/"); ok {
			dir, file = "retained/", rest
		}
		tree[dir+"raw/"+file] = &fstest.MapFile{Data: []byte(data)}
		if strings.HasSuffix(name, ".js") {
			tree[dir+"gzip/"+file] = &fstest.MapFile{Data: []byte("zip of " + data)}
		}
	}
	return assets.FromFS(tree)
}

// expect asks for a file with and without gzip.
func expect(t *testing.T, b *assets.Build, name string, code int, data string) {
	t.Helper()
	for _, encoding := range []string{"gzip", "identity"} {
		r := httptest.NewRequest("GET", "/assets/"+name, nil)
		r.Header.Set("Accept-Encoding", encoding)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		body, coding := data, ""
		if encoding == "gzip" && strings.HasSuffix(name, ".js") {
			body, coding = "zip of "+data, "gzip"
		}
		if w.Code != code || code == 200 && (w.Body.String() != body || w.Header().Get("Content-Encoding") != coding) {
			t.Errorf("%s %s: got %d %.60q %v, want %d", name, encoding, w.Code, w.Body, w.Header(), code)
		}
	}
}

func (d database) count(table string) (n int) {
	d.t.Helper()
	if err := d.open().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

func TestRolloutManyServersStartAtOnce(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		one := map[string]string{
			"main-1.js": "one", "both-0.js": "both", "chunks/a-1.js": "chunk", "image-1.png": "\x89PNG\x00\xff\r\n",
			"font-1.woff2": "\x00\x01\x02", "empty-1.css": "", "retained/main-0.js": "zero",
		}
		two := map[string]string{"main-2.js": "two", "both-0.js": "both", "a-2.css": "css"}
		for i := range 20 {
			one[fmt.Sprintf("x%d-1.js", i)] = strings.Repeat("1", i*100)
			two[fmt.Sprintf("x%d-2.js", 20-i)] = strings.Repeat("2", i*100)
		}
		builds := make([]*assets.Build, 50)
		var wg sync.WaitGroup
		for i := range builds {
			builds[i] = buildOf([]map[string]string{one, two}[i%2])
			db := d.open()
			// A server with one connection must not wait for itself.
			db.SetMaxOpenConns(1)
			wg.Go(func() {
				if err := d.share(db, builds[i]); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		for _, b := range builds {
			for _, files := range []map[string]string{one, two} {
				for name, data := range files {
					wg.Go(func() { expect(t, b, strings.TrimPrefix(name, "retained/"), 200, data) })
				}
			}
			wg.Wait()
		}
		if files, n := d.count("weft_rollout_files"), d.count("weft_rollout_builds"); files != len(one)+len(two)-1 || n != 2 {
			t.Errorf("%d files and %d builds", files, n)
		}
	})
}

func TestRolloutKeepsFiveBuilds(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		db := d.open()
		files := func(i int) map[string]string {
			m := map[string]string{"common.js": "common", fmt.Sprintf("own-%d.js", i): fmt.Sprint(i)}
			if i <= 2 {
				m["early.css"] = "first and second"
			}
			return m
		}
		start := func(i int) *assets.Build {
			t.Helper()
			b := buildOf(files(i))
			if err := d.share(db, b); err != nil {
				t.Fatal(err)
			}
			return b
		}
		// check asks a server that has no files of its own, and is not stored.
		check := func(has ...int) {
			t.Helper()
			var want []string
			for _, i := range has {
				for name := range files(i) {
					want = append(want, name)
				}
			}
			slices.Sort(want)
			rows, err := db.Query(`SELECT name FROM weft_rollout_files`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var got []string
			for rows.Next() {
				var name string
				if err := rows.Scan(&name); err != nil {
					t.Fatal(err)
				}
				got = append(got, name)
			}
			slices.Sort(got)
			if !slices.Equal(got, slices.Compact(want)) {
				t.Errorf("the files are %q, want %q", got, slices.Compact(want))
			}
		}
		for i := 1; i <= 5; i++ {
			start(i)
		}
		start(5) // the second server of a build is not another build
		check(1, 2, 3, 4, 5)
		six := start(6)
		check(2, 3, 4, 5, 6)
		expect(t, six, "own-1.js", 404, "")
		expect(t, six, "own-2.js", 200, "2")
		expect(t, six, "early.css", 200, "first and second")

		// A rollback makes the first build recent again.
		start(1)
		check(3, 4, 5, 6, 1)
		expect(t, six, "own-1.js", 200, "1")
		start(3) // now 4 is the oldest
		// The clock of the database was ahead for a while.
		d.exec(db, `UPDATE weft_rollout_builds SET started_at = started_at + 1000000000`)
		start(7)
		check(5, 6, 1, 3, 7)
	})
}

func TestRolloutStoresAllOrNothing(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		good := buildOf(map[string]string{"good.js": "good"})
		if err := d.share(d.open(), good); err != nil {
			t.Fatal(err)
		}
		large := buildOf(map[string]string{"a.js": "a", "video-1.mp4": strings.Repeat("x", 32<<20+1)})
		if err := d.share(d.open(), large); err == nil || !strings.Contains(err.Error(), "video-1.mp4") || !strings.Contains(err.Error(), "33554432") {
			t.Errorf("the error for a large file is %v", err)
		}
		// Fail at every statement in turn.
		for failAt := 1; ; failAt++ {
			n, failed := 0, false
			var returned atomic.Bool
			b := buildOf(map[string]string{"a.js": "a", "b.js": "b", "c.css": "c"})
			err := d.share(d.watch(func(_ context.Context, query string) error {
				if query == "connect" || returned.Load() {
					return nil
				}
				if n++; n == failAt {
					failed = true
					return errors.New("cut off")
				}
				return nil
			}), b)
			returned.Store(true)
			if err == nil && !failed {
				expect(t, b, "good.js", 200, "good")
				if failAt < 8 {
					t.Errorf("Share ran only %d statements", failAt-1)
				}
				break
			}
			if err == nil && failAt == 1 {
				// The look for the tables failed, so Share created them. Start again.
				d.exec(d.open(), `DELETE FROM weft_rollout_files WHERE name <> 'good.js'`)
				d.exec(d.open(), `DELETE FROM weft_rollout_builds WHERE files <> '["good.js"]'`)
				continue
			}
			if err == nil || !strings.Contains(err.Error(), "cut off") {
				t.Fatalf("statement %d: %v", failAt, err)
			}
			if files, builds := d.count("weft_rollout_files"), d.count("weft_rollout_builds"); files != 1 || builds != 1 {
				t.Fatalf("statement %d: %d files and %d builds", failAt, files, builds)
			}
			expect(t, b, "a.js", 200, "a")
			expect(t, b, "good.js", 404, "")
		}
		// The largest file that fits.
		largest := strings.Repeat("y", 32<<20)
		if err := d.share(d.open(), buildOf(map[string]string{"largest.mp4": largest})); err != nil {
			t.Fatal(err)
		}
		next := buildOf(nil)
		if err := d.share(d.open(), next); err != nil {
			t.Fatal(err)
		}
		expect(t, next, "largest.mp4", 200, largest)
	})
}

// With a migration tool, the app may not have the permission to create tables.
func TestRolloutSchema(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		for statement := range strings.SplitSeq(rollout.Schema(), ";\n") {
			if statement != "" {
				d.exec(d.open(), statement)
			}
		}
		db := d.watch(func(_ context.Context, query string) error {
			if strings.HasPrefix(query, "CREATE") {
				return errors.New("permission denied")
			}
			return nil
		})
		if err := d.share(db, buildOf(map[string]string{"a.js": "a"})); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRolloutDatabaseGoesDown(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		old := buildOf(map[string]string{"old.js": "old"})
		var down, slow atomic.Bool
		down.Store(true)
		var queries atomic.Int32
		db := d.watch(func(ctx context.Context, query string) error {
			queries.Add(1)
			if slow.Load() {
				<-ctx.Done()
				return ctx.Err()
			}
			if down.Load() {
				return errors.New("connection refused")
			}
			return nil
		})
		if err := d.share(db, old); err == nil {
			t.Fatal("no error from a database that is down")
		}
		queries.Store(0)
		expect(t, old, "old.js", 200, "old")
		expect(t, old, "new.js", 404, "") // the hook is not set
		if n := queries.Load(); n != 0 {
			t.Errorf("%d queries", n)
		}

		down.Store(false)
		if err := d.share(db, old); err != nil {
			t.Fatal(err)
		}
		if err := d.share(d.open(), buildOf(map[string]string{"new.js": "new", "newer.js": "newer"})); err != nil {
			t.Fatal(err)
		}
		down.Store(true)
		expect(t, old, "new.js", 503, "")
		expect(t, old, "old.js", 200, "old")
		down.Store(false)
		expect(t, old, "new.js", 200, "new")
		slow.Store(true)
		expect(t, old, "new.js", 200, "new") // in memory
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		w := httptest.NewRecorder()
		old.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/assets/newer.js", nil))
		if waited := time.Since(start); w.Code != 503 || waited > time.Second {
			t.Errorf("a canceled request got %d after %v", w.Code, waited)
		}
		slow.Store(false)
		eventually(t, "the next file", 10*time.Second, func() bool {
			w := httptest.NewRecorder()
			old.ServeHTTP(w, httptest.NewRequest("GET", "/assets/newer.js", nil))
			return w.Code == 200
		})
	})
}

func TestRolloutUnderLoad(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		var lists, reads, others atomic.Int32
		db := d.watch(func(_ context.Context, query string) error {
			switch {
			case query == "connect":
			case strings.HasPrefix(query, "SELECT name"):
				lists.Add(1)
			case strings.HasPrefix(query, "SELECT raw"):
				reads.Add(1)
			default:
				others.Add(1)
			}
			return nil
		})
		old := buildOf(map[string]string{"own.js": "own"})
		if err := d.share(d.open(), buildOf(map[string]string{"first.js": "first"})); err != nil {
			t.Fatal(err)
		}
		if err := d.share(db, old); err != nil {
			t.Fatal(err)
		}
		lists.Store(0)
		others.Store(0)
		next := map[string]string{}
		for i := range 20 {
			next[fmt.Sprintf("next-%d.js", i)] = strings.Repeat(fmt.Sprint(i), 1000)
		}
		start := time.Now()
		var shared atomic.Bool
		var wg sync.WaitGroup
		wg.Go(func() {
			if err := d.share(d.open(), buildOf(next)); err != nil {
				t.Error(err)
			}
			shared.Store(true)
		})
		for i := range 200 {
			wg.Go(func() {
				for j := 0; time.Since(start) < 1500*time.Millisecond; j++ {
					expect(t, old, "own.js", 200, "own")
					expect(t, old, "first.js", 200, "first")
					expect(t, old, fmt.Sprintf("made-up-%d-%d.js", i, j), 404, "")
					if shared.Load() {
						name := fmt.Sprintf("next-%d.js", (i+j)%20)
						expect(t, old, name, 200, next[name])
					}
				}
			})
		}
		wg.Wait()
		for name, data := range next {
			expect(t, old, name, 200, data)
		}
		if most := int32(time.Since(start)/time.Second) + 1; lists.Load() > most || reads.Load() != 21 || others.Load() != 0 {
			t.Errorf("%d reads of the list (at most %d), %d of files (want 21), %d other queries", lists.Load(), most, reads.Load(), others.Load())
		}
	})
}

func TestRolloutInvalidNames(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		var queries atomic.Int32
		b := buildOf(nil)
		if err := d.share(d.watch(func(context.Context, string) error { queries.Add(1); return nil }), b); err != nil {
			t.Fatal(err)
		}
		queries.Store(0)
		for _, name := range []string{"", "..", "../a.js", "%2e%2e/a.js", "a%2fb.js", "a%00.js", "%ff.js", strings.Repeat("a", 10_000)} {
			expect(t, b, name, 404, "")
		}
		if n := queries.Load(); n != 0 {
			t.Errorf("%d queries", n)
		}
		// These are valid names. They reach no query either, only the list.
		expect(t, b, "'%20OR%201=1--", 404, "")
		expect(t, b, "'--.js", 404, "")
	})
}

// deployed returns the build of a deploy that changed every file of b: each hash
// in a name is another one.
func deployed(tb testing.TB, b fs.FS) *assets.Build {
	tb.Helper()
	tree := fstest.MapFS{}
	var hashes []string
	err := fs.WalkDir(b, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(name, ".go") || strings.HasPrefix(name, "gzip/") {
			return err
		}
		data, err := fs.ReadFile(b, name)
		tree[name] = &fstest.MapFile{Data: data}
		if strings.HasPrefix(name, "raw/") {
			hash := name[strings.LastIndex(name, "-")+1 : strings.LastIndex(name, ".")]
			hashes = append(hashes, hash, "NEXT"+hash[4:])
		}
		return err
	})
	if err != nil {
		tb.Fatal(err)
	}
	rename := strings.NewReplacer(hashes...)
	next := fstest.MapFS{}
	for name, file := range tree {
		next[rename.Replace(name)] = &fstest.MapFile{Data: []byte(rename.Replace(string(file.Data)))}
	}
	return assets.FromFS(next)
}

// BenchmarkRollout measures the files of the UI gallery, the example with the
// most bytes.
func BenchmarkRollout(b *testing.B) {
	for _, name := range []string{"sqlite", "pgx"} {
		b.Run(name, func(b *testing.B) {
			db, kind := benchmarkDB(b, name)
			dialect := rollout.SQLite
			if kind == jobs.Postgres {
				dialect = rollout.Postgres
				b.Cleanup(func() { _, _ = db.Exec("DROP TABLE IF EXISTS weft_rollout_files, weft_rollout_builds") })
			}
			share := func(build *assets.Build) {
				if err := rollout.Share(b.Context(), db, dialect, build); err != nil {
					b.Fatal(err)
				}
			}
			share(gallery.Build)
			drop := func() {
				for _, table := range []string{"weft_rollout_files", "weft_rollout_builds"} {
					if _, err := db.Exec(`DELETE FROM ` + table); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.Run("first start", func(b *testing.B) {
				for b.Loop() {
					b.StopTimer()
					drop()
					b.StartTimer()
					share(gallery.Build)
				}
			})
			b.Run("next start", func(b *testing.B) {
				for b.Loop() {
					share(gallery.Build)
				}
			})
			names, err := gallery.Build.Files()
			if err != nil {
				b.Fatal(err)
			}
			request := func(build *assets.Build, name string) {
				w := httptest.NewRecorder()
				r := httptest.NewRequest("GET", "/assets/"+name, nil)
				r.Header.Set("Accept-Encoding", "gzip")
				build.ServeHTTP(w, r)
				if w.Code != 200 || w.Body.Len() == 0 {
					b.Fatal(w.Code)
				}
			}
			b.Run("file from the database", func(b *testing.B) {
				for i := 0; b.Loop(); i++ {
					b.StopTimer()
					other := buildOf(nil) // nothing in memory
					share(other)
					b.StartTimer()
					request(other, names[i%len(names)])
				}
			})
			other := buildOf(nil)
			share(other)
			b.Run("file from memory", func(b *testing.B) {
				for i := 0; b.Loop(); i++ {
					request(other, names[i%len(names)])
				}
			})
			b.Run("own file", func(b *testing.B) {
				for i := 0; b.Loop(); i++ {
					request(gallery.Build, names[i%len(names)])
				}
			})
		})
	}
}

// TestRolloutDuringMigration starts a server while another one runs a long migration.
func TestRolloutDuringMigration(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		if d.dialect != jobs.Postgres {
			t.Skip("SQLite has no such locks")
		}
		// The migration waits for this lock, until the new server has started.
		gate, err := d.open().Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		const key = "hashtext(current_schema())"
		if _, err := gate.ExecContext(t.Context(), "SELECT pg_advisory_lock("+key+")"); err != nil {
			t.Fatal(err)
		}
		migrated := make(chan error, 1)
		go func() {
			_, err := migrate.Up(t.Context(), d.open(), d.migrateDialect(), sqlFiles("0001_slow.sql",
				"-- weft:no-transaction\nSELECT pg_advisory_lock("+key+")"))
			migrated <- err
		}()
		db := d.open()
		eventually(t, "the migration", 30*time.Second, func() bool {
			return scan[int](t, db, "SELECT COUNT(*) FROM pg_stat_activity WHERE application_name = current_schema() AND wait_event = 'advisory'") == 1
		})
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		if err := rollout.Share(ctx, db, rollout.Postgres, buildOf(map[string]string{"app.js": "1"})); err != nil {
			t.Errorf("a server cannot start during a migration: %v", err)
		}
		if _, err := gate.ExecContext(t.Context(), "SELECT pg_advisory_unlock("+key+")"); err != nil {
			t.Fatal(err)
		}
		if err := <-migrated; err != nil {
			t.Error(err)
		}
	})
}
