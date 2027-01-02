package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestRead(t *testing.T) {
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	list, err := read(fstest.MapFS{
		"migrations/10_c.sql":                file("SELECT 1;"),
		"migrations/0002_b.sql":              file("SELECT 1;\r\n"),
		"migrations/20261227093000_d-e.sql":  file("-- weft:no-transaction\nBEGIN;\nCOMMIT;"),
		"migrations/README.md":               file("x"),
		"migrations/0001_trigger_and_do.sql": file("CREATE TRIGGER t AFTER INSERT ON a BEGIN\n SELECT 1;\nEND;\nDO $$\nBEGIN\n PERFORM 1;\nEND $$;"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range list {
		names = append(names, m.name)
	}
	if got := strings.Join(names, " "); got != "0001_trigger_and_do.sql 0002_b.sql 10_c.sql 20261227093000_d-e.sql" || !list[3].bare || list[0].bare {
		t.Errorf("order: %s", got)
	}
	unix, _ := read(fstest.MapFS{"0002_b.sql": file("SELECT 1;\n")})
	if unix[0].checksum != list[1].checksum {
		t.Error("line ends change the checksum")
	}
	for want, files := range map[string]fstest.MapFS{
		"go:embed pattern":     {"a.txt": file("")},
		"such as 0002":         {"notes.sql": file("SELECT 1;")},
		"is empty":             {"1_a.sql": file(" \n")},
		"have the same number": {"1_a.sql": file("SELECT 1;"), "x/0001_b.sql": file("SELECT 1;")},
		"remove BEGIN and":     {"1_a.sql": file("SELECT 1;\n  COMMIT;")},
		"remove BEGIN":         {"1_a.sql": file("begin transaction;\nSELECT 1;\ncommit;")},
	} {
		if _, err := read(files); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// A clean fake database/sql/driver for Status tests. Each fake driver is
// local to its test; nothing is stored in package globals.

type fakeRows struct {
	vals [][]driver.Value
	pos  int
	err  error // returned by Next after the first row
}

func (r *fakeRows) Columns() []string {
	n := 3
	if len(r.vals) > 0 {
		n = len(r.vals[0])
	}
	cols := make([]string, n)
	for i := range cols {
		cols[i] = "col"
	}
	return cols
}
func (r *fakeRows) Close() error { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.pos > 0 && r.err != nil {
		return r.err
	}
	if r.pos >= len(r.vals) {
		return io.EOF
	}
	copy(dest, r.vals[r.pos])
	r.pos++
	return nil
}

type fakeDriver struct {
	queries []string
	rows    map[string][][]driver.Value // exact query -> rows
	errs    map[string]error            // exact query -> error to return
	rowsErr map[string]error            // exact query -> error returned after first row
}

func (d *fakeDriver) Open(string) (driver.Conn, error) { return nil, errors.New("use the connector") }

type fakeConn struct{ d *fakeDriver }

func (c fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unexpected Prepare") }
func (c fakeConn) Close() error                        { return nil }
func (c fakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("unexpected Begin") }

func (c fakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries = append(c.d.queries, query)
	if err, ok := c.d.errs[query]; ok {
		return nil, err
	}
	vals, ok := c.d.rows[query]
	if !ok {
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
	return &fakeRows{vals: vals, err: c.d.rowsErr[query]}, nil
}

type fakeConnector struct{ d *fakeDriver }

func (fc fakeConnector) Connect(context.Context) (driver.Conn, error) { return fakeConn{fc.d}, nil }
func (fc fakeConnector) Driver() driver.Driver                        { return fc.d }

func openFake(t *testing.T, d *fakeDriver) *sql.DB {
	t.Helper()
	db := sql.OpenDB(fakeConnector{d})
	t.Cleanup(func() { db.Close() })
	return db
}

func names(states []State) []string {
	var out []string
	for _, s := range states {
		out = append(out, s.Name)
	}
	return out
}

func TestStatus(t *testing.T) {
	files := fstest.MapFS{
		"1_a.sql": {Data: []byte("SELECT 1;\n")},
		"2_b.sql": {Data: []byte("SELECT 2;\n")},
		"3_c.sql": {Data: []byte("SELECT 3;\n")},
	}
	list, err := read(files)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const (
		sqliteExists  = "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'weft_migrations'"
		postgresExist = "SELECT CASE WHEN to_regclass('weft_migrations') IS NULL THEN 0 ELSE 1 END"
		selectStates  = "SELECT version, checksum, applied_at FROM weft_migrations"
	)
	wantNames := []string{"1_a.sql", "2_b.sql", "3_c.sql"}
	allPending := func(states []State) {
		for i, s := range states {
			if s.Version != list[i].version || s.Name != wantNames[i] || s.Applied || !s.AppliedAt.IsZero() || s.Changed {
				t.Errorf("migration %d: %+v", i, s)
			}
		}
	}

	t.Run("validation", func(t *testing.T) {
		d := &fakeDriver{}
		db := openFake(t, d)
		if _, err := Status(ctx, nil, SQLite, files); err == nil || err.Error() != "migrate: the database is nil" {
			t.Errorf("nil db: %v", err)
		}
		if _, err := Status(ctx, db, Dialect(0), files); err == nil || err.Error() != "migrate: the dialect must be Postgres or SQLite" {
			t.Errorf("dialect: %v", err)
		}
		if _, err := Status(ctx, db, SQLite, fstest.MapFS{}); err == nil || err.Error() != "migrate: found no .sql files; check the go:embed pattern" {
			t.Errorf("empty files: %v", err)
		}
		if _, err := Status(ctx, db, SQLite, fstest.MapFS{"notes.sql": {Data: []byte("SELECT 1;")}}); err == nil || !strings.Contains(err.Error(), "migrate: notes.sql: name it with a number and words") {
			t.Errorf("bad name: %v", err)
		}
		if len(d.queries) != 0 {
			t.Errorf("validation ran queries: %q", d.queries)
		}
	})

	for _, tc := range []struct {
		name  string
		query string
	}{
		{"sqlite", sqliteExists},
		{"postgres", postgresExist},
	} {
		t.Run("fresh/"+tc.name, func(t *testing.T) {
			d := &fakeDriver{rows: map[string][][]driver.Value{tc.query: {{int64(0)}}}}
			states, err := Status(ctx, openFake(t, d), map[string]Dialect{"sqlite": SQLite, "postgres": Postgres}[tc.name], files)
			if err != nil {
				t.Fatal(err)
			}
			allPending(states)
			if got := strings.Join(names(states), " "); got != strings.Join(wantNames, " ") {
				t.Errorf("names: %s", got)
			}
			if !slices.Equal(d.queries, []string{tc.query}) {
				t.Errorf("queries: %q", d.queries)
			}
			for _, q := range d.queries {
				if strings.Contains(strings.ToUpper(q), "CREATE TABLE") || q == selectStates {
					t.Errorf("Status wrote or read weft_migrations: %q", q)
				}
			}
		})
	}

	t.Run("partially applied", func(t *testing.T) {
		appliedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("local", 6*3600)).UnixMilli()
		d := &fakeDriver{
			rows: map[string][][]driver.Value{
				sqliteExists: {{int64(1)}},
				selectStates: {
					{int64(2), list[1].checksum, appliedAt},
					{int64(1), list[0].checksum, appliedAt},
					{int64(99), "unknown", appliedAt}, // not in files, ignored
				},
			},
		}
		states, err := Status(ctx, openFake(t, d), SQLite, files)
		if err != nil {
			t.Fatal(err)
		}
		if len(states) != 3 {
			t.Fatalf("states: %+v", states)
		}
		want := time.UnixMilli(appliedAt).UTC()
		if !states[0].Applied || !states[0].AppliedAt.Equal(want) || states[0].Changed || states[0].AppliedAt.Location() != time.UTC {
			t.Errorf("first: %+v", states[0])
		}
		if !states[1].Applied || !states[1].AppliedAt.Equal(want) || states[1].Changed {
			t.Errorf("second: %+v", states[1])
		}
		if states[2].Applied || !states[2].AppliedAt.IsZero() || states[2].Changed || states[2].Version != list[2].version || states[2].Name != "3_c.sql" {
			t.Errorf("third: %+v", states[2])
		}
		if got := strings.Join(names(states), " "); got != strings.Join(wantNames, " ") {
			t.Errorf("names: %s", got)
		}
		if !slices.Equal(d.queries, []string{sqliteExists, selectStates}) {
			t.Errorf("queries: %q", d.queries)
		}
	})

	t.Run("changed", func(t *testing.T) {
		d := &fakeDriver{
			rows: map[string][][]driver.Value{
				postgresExist: {{int64(1)}},
				selectStates:  {{int64(1), "a different checksum", 1000}},
			},
		}
		states, err := Status(ctx, openFake(t, d), Postgres, files)
		if err != nil {
			t.Fatal(err)
		}
		if !states[0].Applied || !states[0].Changed || !states[0].AppliedAt.Equal(time.UnixMilli(1000).UTC()) {
			t.Errorf("first: %+v", states[0])
		}
		if states[1].Applied || states[1].Changed || !states[1].AppliedAt.IsZero() {
			t.Errorf("second: %+v", states[1])
		}
	})

	t.Run("query errors", func(t *testing.T) {
		boom := errors.New("boom")
		d := &fakeDriver{errs: map[string]error{sqliteExists: boom}}
		_, err := Status(ctx, openFake(t, d), SQLite, files)
		if !errors.Is(err, boom) || err.Error() != "migrate: boom" {
			t.Errorf("exists error: %v", err)
		}
		d = &fakeDriver{
			rows: map[string][][]driver.Value{postgresExist: {{int64(1)}}},
			errs: map[string]error{selectStates: boom},
		}
		_, err = Status(ctx, openFake(t, d), Postgres, files)
		if !errors.Is(err, boom) || err.Error() != "migrate: boom" {
			t.Errorf("select error: %v", err)
		}
		d = &fakeDriver{rows: map[string][][]driver.Value{sqliteExists: {{int64(1)}}}}
		_, err = Status(ctx, openFake(t, d), SQLite, files)
		if err == nil || !strings.HasPrefix(err.Error(), "migrate: ") {
			t.Errorf("missing rows: %v", err)
		}
		d = &fakeDriver{
			rows: map[string][][]driver.Value{
				sqliteExists: {{int64(1)}},
				selectStates: {{int64(1), list[0].checksum, int64(1000)}},
			},
			rowsErr: map[string]error{selectStates: boom},
		}
		_, err = Status(ctx, openFake(t, d), SQLite, files)
		if !errors.Is(err, boom) || err.Error() != "migrate: boom" || !slices.Equal(d.queries, []string{sqliteExists, selectStates}) {
			t.Errorf("rows error: %v, queries %q", err, d.queries)
		}
	})

	t.Run("empty table", func(t *testing.T) {
		d := &fakeDriver{
			rows: map[string][][]driver.Value{
				sqliteExists: {{int64(1)}},
				selectStates: {},
			},
		}
		states, err := Status(ctx, openFake(t, d), SQLite, files)
		if err != nil {
			t.Fatal(err)
		}
		allPending(states)
	})
}
