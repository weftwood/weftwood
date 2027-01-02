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
	busy = perUser.Filter("notes >= $1")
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
			if !strings.Contains(line, "= query.NewList") && !strings.Contains(line, ".Filter(") || strings.Contains(line, "strings.") {
				continue
			}
			_, problem, reported := strings.Cut(got, fmt.Sprintf("\nquery at jobstest/list_test.go:%d: ", i+1))
			_, want, bad := strings.Cut(line, "// BAD ")
			if reported != bad || !strings.Contains(strings.Split(problem, "\nquery at ")[0], want) {
				t.Errorf("line %d: reported %v, want %q\n%s", i+1, reported, want, problem)
			}
			found++
		}
		if found != 14 {
			t.Errorf("found %d lists and filters, want 14", found)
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
