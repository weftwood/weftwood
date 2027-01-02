package jobstest

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/weftwood/weftwood/jobs"
	"github.com/weftwood/weftwood/migrate"
)

func sqlFiles(pairs ...string) fstest.MapFS {
	files := fstest.MapFS{}
	for i := 0; i < len(pairs); i += 2 {
		files["migrations/"+pairs[i]] = &fstest.MapFile{Data: []byte(pairs[i+1])}
	}
	return files
}

func (d database) migrateDialect() migrate.Dialect {
	if d.dialect == jobs.Postgres {
		return migrate.Postgres
	}
	return migrate.SQLite
}

func scan[T any](t *testing.T, db *sql.DB, query string) T {
	t.Helper()
	var v T
	if err := db.QueryRow(query).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func TestMigrate(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		dialect := d.migrateDialect()
		db := d.open()
		up := func(files fstest.MapFS, want string, wantErr string) {
			t.Helper()
			applied, err := migrate.Up(t.Context(), db, dialect, files)
			if got := strings.Join(applied, " "); got != want {
				t.Fatalf("ran %q, want %q (%v)", got, want, err)
			}
			if wantErr == "" && err != nil || wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)) {
				t.Fatalf("error %v, want %q", err, wantErr)
			}
		}
		notes := "CREATE TABLE notes (id INTEGER PRIMARY KEY, title TEXT NOT NULL);\nINSERT INTO notes VALUES (1, 'a; b');\n"
		first := sqlFiles("0001_notes.sql", notes)
		up(first, "0001_notes.sql", "")
		up(first, "", "")

		// A file that fails halfway leaves nothing, and runs once it is fixed.
		broken := sqlFiles("0001_notes.sql", notes, "0002_tags.sql", "CREATE TABLE tags (id INTEGER);\nINSERT INTO missing VALUES (1);",
			"0003_later.sql", "CREATE TABLE later (id INTEGER);")
		up(broken, "", "0002_tags.sql: ")
		if _, err := db.Exec("SELECT * FROM tags"); err == nil {
			t.Fatal("the failed file left a table")
		}
		broken["migrations/0002_tags.sql"].Data = []byte("CREATE TABLE tags (id INTEGER);\n")
		up(broken, "0002_tags.sql 0003_later.sql", "")

		// A changed file stops everything, also new files.
		broken["migrations/0001_notes.sql"].Data = []byte(notes + "-- edited")
		broken["migrations/0004_new.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE new_one (id INTEGER);")}
		up(broken, "", "0001_notes.sql changed after it ran")
		// An older version of the app knows fewer files.
		up(first, "", "")
		if n := scan[int](t, db, "SELECT count(*) FROM weft_migrations"); n != 3 {
			t.Fatalf("%d records, want 3", n)
		}

		// A file from a branch that was merged later.
		up(sqlFiles("0001_notes.sql", notes, "0002_tags.sql", "CREATE TABLE tags (id INTEGER);\n", "0003_later.sql", "CREATE TABLE later (id INTEGER);",
			"0005_e.sql", "CREATE TABLE e (id INTEGER);"), "0005_e.sql", "")
		up(sqlFiles("0004_d.sql", "CREATE TABLE d (id INTEGER);", "0005_e.sql", "CREATE TABLE e (id INTEGER);"), "0004_d.sql", "")

		// The connection goes back to the pool in a normal state.
		if _, err := db.Exec("INSERT INTO notes VALUES (2, 'after')"); err != nil {
			t.Fatal(err)
		}
		if n := scan[int](t, d.open(), "SELECT count(*) FROM notes"); n != 2 {
			t.Fatalf("another connection sees %d notes, want 2", n)
		}
	})
}

func TestMigrateAtOnce(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		// Every file fails if it runs twice.
		files := sqlFiles("0001_a.sql", "CREATE TABLE a (n INTEGER);\nINSERT INTO a VALUES (1);")
		for i := 2; i <= 10; i++ {
			files[fmt.Sprintf("%04d_t.sql", i)] = &fstest.MapFile{Data: fmt.Appendf(nil, "CREATE TABLE t%d (n INTEGER);\nUPDATE a SET n = n + 1;", i)}
		}
		if d.dialect == jobs.Postgres {
			// Waiting servers must not block this one: it waits for their snapshots.
			files["0011_index.sql"] = &fstest.MapFile{Data: []byte("-- weft:no-transaction\nCREATE INDEX CONCURRENTLY a_n ON a (n);")}
		}
		var ran atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			db := d.open()
			wg.Go(func() {
				applied, err := migrate.Up(t.Context(), db, d.migrateDialect(), files)
				if err != nil {
					t.Error(err)
				}
				ran.Add(int32(len(applied)))
			})
		}
		wg.Wait()
		if int(ran.Load()) != len(files) {
			t.Errorf("ran %d files, want %d", ran.Load(), len(files))
		}
		if n := scan[int](t, d.open(), "SELECT n FROM a"); n != 10 {
			t.Errorf("n = %d, want 10", n)
		}
	})
}

func TestMigrateCanceled(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		slow := "SELECT pg_sleep(30);"
		if d.dialect == jobs.SQLite {
			slow = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000000000) SELECT count(*) FROM n;"
		}
		db := d.open()
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, err := migrate.Up(ctx, db, d.migrateDialect(), sqlFiles("1_slow.sql", "CREATE TABLE half (id INTEGER);\n"+slow)); err == nil {
			t.Fatal("no error")
		}
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("stopping took %v", took)
		}
		// The lock is free and the half-done file left nothing.
		ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := migrate.Up(ctx, db, d.migrateDialect(), sqlFiles("1_slow.sql", "CREATE TABLE half (id INTEGER);")); err != nil {
			t.Fatal(err)
		}
	})
}

// A file made by pg_dump changes the settings of its connection.
func TestMigrateSettings(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		if d.dialect != jobs.Postgres {
			t.Skip("PostgreSQL only")
		}
		db := d.open()
		db.SetMaxOpenConns(1)
		files := sqlFiles("1_dump.sql", "CREATE TABLE dumped (id INTEGER);\nSELECT pg_catalog.set_config('search_path', '', false);\nSET lock_timeout = '7s';",
			"2_next.sql", "ALTER TABLE dumped ADD COLUMN name TEXT;")
		if _, err := migrate.Up(t.Context(), db, migrate.Postgres, files); err != nil {
			t.Fatal(err)
		}
		if n := scan[int](t, db, "SELECT count(name) FROM dumped"); n != 0 {
			t.Fatal(n)
		}
		if got := scan[string](t, db, "SHOW lock_timeout"); got != "0" {
			t.Errorf("the app got a connection with lock_timeout %s", got)
		}
	})
}

func TestMigrateWithoutTransaction(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		if d.dialect != jobs.SQLite {
			t.Skip("SQLite only; TestMigrateAtOnce covers PostgreSQL")
		}
		db := d.open()
		db.SetMaxOpenConns(1)
		up := func(text string) error {
			_, err := migrate.Up(t.Context(), db, migrate.SQLite, sqlFiles("1_a.sql", "CREATE TABLE a (id INTEGER PRIMARY KEY);\nINSERT INTO a VALUES (1);",
				"2_b.sql", "CREATE TABLE b (a INTEGER REFERENCES a ON DELETE CASCADE);\nINSERT INTO b VALUES (1);", "3_rebuild.sql", "-- weft:no-transaction\n"+text))
			return err
		}
		rebuild := "PRAGMA foreign_keys = OFF;\nBEGIN;\nCREATE TABLE new (id INTEGER PRIMARY KEY, x TEXT);\nINSERT INTO new SELECT id, 'x' FROM a;\nDROP TABLE a;\nALTER TABLE new RENAME TO a;\n"
		// Both leave a transaction open, which the app must not get.
		for _, text := range []string{rebuild + "INSERT INTO missing VALUES (1);\nCOMMIT;", rebuild} {
			if err := up(text); err == nil {
				t.Fatal("no error")
			}
			if _, err := db.Exec("SELECT x FROM a"); err == nil {
				t.Fatal("the failed file changed the table")
			}
			if _, err := db.Exec("BEGIN; COMMIT"); err != nil {
				t.Fatal(err)
			}
		}
		if err := up(rebuild + "COMMIT;\nPRAGMA foreign_keys = ON;"); err != nil {
			t.Fatal(err)
		}
		if got := scan[string](t, db, "SELECT x || (SELECT count(*) FROM b) || (SELECT count(*) FROM weft_migrations) FROM a"); got != "x13" {
			t.Errorf("got %s, want x13", got)
		}
	})
}

func TestMigrateStatus(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		dialect := d.migrateDialect()
		db := d.open()
		notes := "CREATE TABLE notes (id INTEGER PRIMARY KEY, title TEXT NOT NULL);\n"
		tags := "CREATE TABLE tags (id INTEGER PRIMARY KEY);\n"
		files := sqlFiles("0001_notes.sql", notes, "0002_tags.sql", tags)

		// Before Up, Status reports every file as pending and does not create weft_migrations.
		states, err := migrate.Status(t.Context(), db, dialect, files)
		if err != nil {
			t.Fatal(err)
		}
		if len(states) != 2 || states[0].Applied || states[1].Applied || states[0].Changed || states[1].Changed ||
			states[0].Name != "0001_notes.sql" || states[1].Name != "0002_tags.sql" {
			t.Fatalf("before Up: %+v", states)
		}
		if _, err := db.Exec("SELECT * FROM weft_migrations"); err == nil {
			t.Fatal("Status created weft_migrations")
		}

		// After applying 0001 only, Status reports 0001 applied and 0002 pending.
		if _, err := migrate.Up(t.Context(), db, dialect, sqlFiles("0001_notes.sql", notes)); err != nil {
			t.Fatal(err)
		}
		states, err = migrate.Status(t.Context(), db, dialect, files)
		if err != nil {
			t.Fatal(err)
		}
		if len(states) != 2 || !states[0].Applied || states[0].AppliedAt.IsZero() || states[0].Changed ||
			states[1].Applied || !states[1].AppliedAt.IsZero() || states[1].Changed {
			t.Fatalf("after partial Up: %+v", states)
		}

		// Modifying an applied file sets Changed without failing Status.
		edited := sqlFiles("0001_notes.sql", notes+"-- changed\n", "0002_tags.sql", tags)
		states, err = migrate.Status(t.Context(), db, dialect, edited)
		if err != nil {
			t.Fatal(err)
		}
		if !states[0].Applied || !states[0].Changed || states[1].Applied || states[1].Changed {
			t.Fatalf("after edit: %+v", states)
		}

		// An older file set ignores newer versions already in weft_migrations.
		if _, err := migrate.Up(t.Context(), db, dialect, files); err != nil {
			t.Fatal(err)
		}
		states, err = migrate.Status(t.Context(), db, dialect, sqlFiles("0001_notes.sql", notes))
		if err != nil {
			t.Fatal(err)
		}
		if len(states) != 1 || !states[0].Applied || states[0].Changed {
			t.Fatalf("older files: %+v", states)
		}
	})
}
