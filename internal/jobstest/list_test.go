package jobstest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/query"
)

type userNotes struct {
	UserID *string
	Notes  int
}

type renamedNote struct {
	NoteID int64
	Title  string
}

type joinedNote struct {
	ID    int64
	Title string
}

// The good ones run on both databases, the bad ones fail on both.
var (
	notes = query.NewList[Note](query.ListSQL{
		Select: "SELECT * FROM notes",
		Where:  "id > $1 OR id = -1 -- $9",
		Order:  map[string]string{"title": "title", "created": "created_at, lower(title)"},
		Key:    "id",
	})
	ofUser   = notes.Filter("user_id = $1")
	withText = notes.Filter("lower(title) LIKE $2 OR user_id = $2 OR title = $1 -- $3")
	ofNobody = notes.Filter("user_id IS NULL")
	perUser  = query.NewList[userNotes](query.ListSQL{
		Select: "SELECT user_id, notes FROM (SELECT user_id, count(*) AS notes FROM notes WHERE id > $1 GROUP BY user_id) AS users",
		Order:  map[string]string{"notes": "notes"},
		Key:    "user_id",
	})
	busy        = perUser.Filter("notes >= $1")
	renameNotes = notes.Action("UPDATE notes SET title = $1 WHERE id IN ($ROWS)")
	deleteNotes = notes.Action("DELETE FROM notes WHERE id IN ($ROWS)")
	aliased     = query.NewList[Note](query.ListSQL{
		Select: "SELECT n.id, n.title, n.user_id, n.created_at FROM notes n",
		Where:  "n.id > $1",
		Key:    "n.id",
	})
	aliasedUser   = aliased.Filter("n.user_id = $1")
	renameAliased = aliased.Action("UPDATE notes SET title = $1 WHERE id IN ($ROWS)")
	renamedList   = query.NewList[renamedNote](query.ListSQL{
		Select: "SELECT n.id AS note_id, n.title FROM notes n",
		Where:  "n.user_id = $1",
		Key:    "n.id",
	})
	deleteRenamed = renamedList.Action("DELETE FROM notes WHERE id IN ($ROWS)")
	titleOnlyList = query.NewList[string](query.ListSQL{
		Select: "SELECT n.title FROM notes n",
		Where:  "n.user_id = $1",
		Key:    "n.id",
	})
	deleteTitleOnly = titleOnlyList.Action("DELETE FROM notes WHERE id IN ($ROWS)")
	joinedList      = query.NewList[joinedNote](query.ListSQL{
		Select: "SELECT c.id, n.title FROM notes n JOIN notes c ON c.title = n.title AND c.id <> n.id",
		Where:  "n.user_id = $1",
		Key:    "n.id",
	})
	deleteJoined = joinedList.Action("DELETE FROM notes WHERE id IN ($ROWS)")
	aliasKeyList = query.NewList[renamedNote](query.ListSQL{
		Select: "SELECT n.id AS note_id, n.title FROM notes n",
		Where:  "n.user_id = $1",
		Key:    "note_id",
	})
)

// Check must report each of these with its line.
var (
	_ = query.NewList[Note](query.ListSQL{Select: "SELECT id, title FROM notes", Key: "id"})                                               // BAD no column user_id
	_ = query.NewList[Note](query.ListSQL{Select: "SELECT * FROM notes", Order: map[string]string{"a": "title", "b": "titel"}, Key: "id"}) // BAD titel
	_ = query.NewList[Note](query.ListSQL{Select: "SELECT * FROM notes", Order: map[string]string{"a": "title DESC"}, Key: "id"})          // BAD ASC
	_ = query.NewList[Note](query.ListSQL{Select: "SELECT * FROM notes", Key: "nid"})                                                      // BAD nid
	_ = query.NewList[Note](query.ListSQL{Select: "SELECT * FROM notes WHERE id > $1", Where: "id > $1", Key: "id"})                       // BAD WHERE
	_ = notes.Filter("owner = $1")                                                                                                         // BAD owner
	_ = query.NewList[Note](query.ListSQL{Select: "SELECT * FROM notes WHERE id > 0", Key: "id"}).Filter("id > 1")                         // BAD WHERE
	_ = notes.Filter("id > 1) OR (")                                                                                                       // BAD )
	_ = notes.Action("UPDATE notes SET titel = $1 WHERE id IN ($ROWS)")                                                                    // BAD titel
	_ = notes.Action("DELETE FROM no_such_table WHERE id IN ($ROWS)")                                                                      // BAD no_such_table
	_ = aliasKeyList.Action("DELETE FROM notes WHERE id IN ($ROWS)")                                                                       // BAD note_id
)

//go:embed list_test.go
var listSource string

func TestListCheck(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		db := d.open()
		if _, err := db.Exec(createNotes); err != nil {
			t.Fatal(err)
		}
		err := query.Check(t.Context(), db)
		if err == nil {
			t.Fatal("no problems")
		}
		got, found := "\n"+err.Error(), 0
		for i, line := range strings.Split(listSource, "\n") {
			if !strings.Contains(line, "= query.NewList") && !strings.Contains(line, ".Filter(") && !strings.Contains(line, ".Action(") || strings.Contains(line, "strings.") {
				continue
			}
			_, problem, reported := strings.Cut(got, fmt.Sprintf("\nquery at jobstest/list_test.go:%d: ", i+1))
			_, want, bad := strings.Cut(line, "// BAD ")
			if reported != bad || !strings.Contains(strings.Split(problem, "\nquery at ")[0], want) {
				t.Errorf("line %d: reported %v, want %q\n%s", i+1, reported, want, problem)
			}
			found++
		}
		if found != 29 {
			t.Errorf("found %d lists, filters and actions, want 29", found)
		}
	})
}

func TestList(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		db := d.open()
		if _, err := db.Exec(createNotes); err != nil {
			t.Fatal(err)
		}
		ann, bob := "ann", "bob"
		day := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
		for id, n := range []struct {
			title string
			user  *string
		}{{"hidden", &ann}, {"same", &ann}, {"same", &bob}, {"same", &ann}, {"Beta", &ann}, {"alpha", nil}} {
			if _, err := addNote.One(t.Context(), db, id, n.title, n.user, day.AddDate(0, 0, id/4)); err != nil {
				t.Fatal(err)
			}
		}
		all := func() *query.ListQuery[Note] { return notes.Query(0) }
		for _, test := range []struct {
			name       string
			q          *query.ListQuery[Note]
			page, size int
			want       string
			total      int
		}{
			{"by the key", all(), 1, 10, "1 2 3 4 5", 5},
			{"an unknown order", all().Order("id; DROP TABLE notes", true), 1, 10, "5 4 3 2 1", 5},
			{"equal rows", all().Order("title", false).Where(withText, "", "same"), 1, 2, "1 2", 3},
			{"equal rows, page 2", all().Order("title", false).Where(withText, "", "same"), 2, 2, "3", 3},
			{"equal rows, down", all().Order("title", true).Where(withText, "", "same"), 1, 2, "3 2", 3},
			{"equal rows, down, page 2", all().Order("title", true).Where(withText, "", "same"), 2, 2, "1", 3},
			{"two columns", all().Order("created", false), 1, 10, "1 2 3 5 4", 5},
			{"two columns, down", all().Order("created", true), 1, 10, "4 5 3 2 1", 5},
			{"after the last page", all(), 99, 2, "5", 5},
			{"before the first page", all(), -1, 2, "1 2", 5},
			{"a full last page", all().Where(ofUser, "ann").Where(ofUser, "ann"), 9, 3, "1 3 4", 3},
			{"arguments out of order", all().Where(withText, "Beta", "alp%"), 1, 10, "4 5", 2},
			{"no argument", all().Where(ofNobody), 1, 10, "5", 1},
			{"OR stays in its filter", all().Where(ofUser, "bob").Where(withText, "Beta", "same"), 1, 10, "2", 1},
			{"no rows", all().Where(ofUser, "ann' OR 'a' = 'a"), 3, 10, "", 0},
		} {
			rows, total, err := test.q.Page(t.Context(), db, test.page, test.size)
			var ids []string
			for _, n := range rows {
				ids = append(ids, fmt.Sprint(n.ID))
			}
			if got := strings.Join(ids, " "); err != nil || got != test.want || total != test.total || rows == nil {
				t.Errorf("%s: rows %q of %d, %v; want %q of %d", test.name, got, total, err, test.want, test.total)
			}
			if n, err := test.q.Count(t.Context(), db); err != nil || n != test.total {
				t.Errorf("%s: Count: %d, %v; want %d", test.name, n, err, test.total)
			}
		}
		if rows, err := all().Where(ofUser, "ann").Order("title", true).All(t.Context(), db); err != nil || len(rows) != 3 {
			t.Errorf("All: %v, %v", rows, err)
		}
		rows, total, err := perUser.Query(0).Where(busy, 2).Page(t.Context(), db, 1, 10)
		if err != nil || total != 1 || len(rows) != 1 || *rows[0].UserID != "ann" || rows[0].Notes != 3 {
			t.Errorf("groups: %v of %d, %v", rows, total, err)
		}
	})
}

func TestListAction(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		db := d.open()
		if _, err := db.Exec(createNotes); err != nil {
			t.Fatal(err)
		}
		ann, bob := "ann", "bob"
		day := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
		for id, n := range []struct {
			title string
			user  *string
		}{{"hidden", &ann}, {"same", &ann}, {"same", &bob}, {"same", &ann}, {"Beta", &ann}, {"alpha", nil}} {
			if _, err := addNote.One(t.Context(), db, id, n.title, n.user, day.AddDate(0, 0, id/4)); err != nil {
				t.Fatal(err)
			}
		}

		// Filtered UPDATE updates only Ann's matching rows with id > 0 (ids 1 and 3).
		n, err := notes.Query(0).Where(ofUser, "ann").Where(withText, "", "same").Run(t.Context(), db, renameNotes, "renamed")
		if err != nil || n != 2 {
			t.Fatalf("renameNotes: n=%d, err=%v", n, err)
		}
		got, err := query.All[Note](t.Context(), db, "SELECT * FROM notes ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, r := range got {
			titles = append(titles, fmt.Sprintf("%d:%s", r.ID, r.Title))
		}
		if s := strings.Join(titles, " "); s != "0:hidden 1:renamed 2:same 3:renamed 4:Beta 5:alpha" {
			t.Fatalf("after renameNotes: %s", s)
		}

		// Table-qualified Key ("n.id") selects the unqualified column from AS list.
		n, err = aliased.Query(0).Where(aliasedUser, "bob").Run(t.Context(), db, renameAliased, "bobs-note")
		if err != nil || n != 1 {
			t.Fatalf("renameAliased: n=%d, err=%v", n, err)
		}

		// Filtered DELETE with zero action arguments.
		n, err = notes.Query(0).Where(ofNobody).Run(t.Context(), db, deleteNotes)
		if err != nil || n != 1 {
			t.Fatalf("deleteNotes: n=%d, err=%v", n, err)
		}
		// Running again matches 0 rows cleanly.
		n, err = notes.Query(0).Where(ofNobody).Run(t.Context(), db, deleteNotes)
		if err != nil || n != 0 {
			t.Fatalf("second deleteNotes: n=%d, err=%v", n, err)
		}

		// SQL injection attempt in a filter argument touches 0 rows.
		n, err = notes.Query(0).Where(ofUser, "ann' OR 1=1 --").Run(t.Context(), db, deleteNotes)
		if err != nil || n != 0 {
			t.Fatalf("injection deleteNotes: n=%d, err=%v", n, err)
		}

		// Wrong action or wrong argument count fails without modifying the database.
		if _, err := notes.Query(0).Run(t.Context(), db, renameAliased, "x"); err == nil || !strings.Contains(err.Error(), "an action of another list") {
			t.Fatalf("wrong list action: %v", err)
		}
		if _, err := notes.Query(0).Run(t.Context(), db, renameNotes); err == nil || !strings.Contains(err.Error(), "an action takes 1 arguments, not 0") {
			t.Fatalf("wrong arg count: %v", err)
		}

		// Works inside a *sql.Tx and rolls back cleanly.
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		n, err = notes.Query(0).Run(t.Context(), tx, deleteNotes)
		if err != nil || n != 4 {
			tx.Rollback()
			t.Fatalf("tx deleteNotes: n=%d, err=%v", n, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		got, err = query.All[Note](t.Context(), db, "SELECT * FROM notes ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		titles = titles[:0]
		for _, r := range got {
			titles = append(titles, fmt.Sprintf("%d:%s", r.ID, r.Title))
		}
		if s := strings.Join(titles, " "); s != "0:hidden 1:renamed 2:bobs-note 3:renamed 4:Beta" {
			t.Fatalf("final rows: %s", s)
		}
	})
}

// TestListActionIsolation checks the three cases where selecting an unqualified
// key from a derived table would either correlate to the outer DELETE table
// (deleting another user's rows) or pick another joined table's id column.
func TestListActionIsolation(t *testing.T) {
	each(t, func(t *testing.T, d database) {
		db := d.open()
		if _, err := db.Exec(createNotes); err != nil {
			t.Fatal(err)
		}
		ann, bob := "ann", "bob"
		day := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
		seed := []struct {
			id    int
			title string
			user  *string
		}{
			{1, "shared", &ann},
			{2, "other", &bob},
			{100, "shared", &bob},
		}
		for _, r := range seed {
			if _, err := addNote.One(t.Context(), db, r.id, r.title, r.user, day); err != nil {
				t.Fatal(err)
			}
		}

		for _, tc := range []struct {
			name string
			run  func(tx query.DB) (int64, error)
		}{
			{
				"renamed key (n.id AS note_id)",
				func(tx query.DB) (int64, error) { return renamedList.Query("ann").Run(t.Context(), tx, deleteRenamed) },
			},
			{
				"key omitted from SELECT",
				func(tx query.DB) (int64, error) {
					return titleOnlyList.Query("ann").Run(t.Context(), tx, deleteTitleOnly)
				},
			},
			{
				"joined table selects c.id with Key n.id",
				func(tx query.DB) (int64, error) { return joinedList.Query("ann").Run(t.Context(), tx, deleteJoined) },
			},
		} {
			tx, err := db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			n, err := tc.run(tx)
			if err != nil || n != 1 {
				tx.Rollback()
				t.Fatalf("%s: deleted %d rows, err=%v; want 1", tc.name, n, err)
			}
			remaining, err := query.All[Note](t.Context(), tx, "SELECT * FROM notes ORDER BY id")
			if err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, r := range remaining {
				ids = append(ids, fmt.Sprintf("%d:%s", r.ID, *r.UserID))
			}
			if got := strings.Join(ids, " "); got != "2:bob 100:bob" {
				t.Fatalf("%s: remaining %q, want %q (other user's rows must stay untouched)", tc.name, got, "2:bob 100:bob")
			}
		}
	})
}
