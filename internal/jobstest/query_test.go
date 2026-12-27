package jobstest

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/jobs"
	"github.com/weftwood/weftwood/query"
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
