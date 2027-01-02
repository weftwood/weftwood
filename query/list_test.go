package query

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

	"github.com/weftwood/weftwood/internal/timing"
)

type invoice struct {
	ID       int64
	Customer string
}

var (
	invoices = NewList[invoice](ListSQL{
		Select: `SELECT i.id, c.name AS customer FROM invoices i JOIN customers c ON c.id = i.customer_id`,
		Where:  `i.user_id = $1 OR i.public -- not $7`,
		Order:  map[string]string{"due": "i.due_date", "customer": `coalesce(c.name, 'a,b'), "i"."a,b" -- , x`},
		Key:    "i.id",
	})
	byStatus = invoices.Filter(`i.status = $1`)
	byText   = invoices.Filter(`i.number LIKE $2 OR c.name LIKE $2 OR c.city = $1 AND '$1' <> "$2" /* $3 */ -- $4`)
	byTen    = invoices.Filter(`i.id IN ($1, $10)`)
)

func TestListSQL(t *testing.T) {
	q := invoices.Query(7).Where(byStatus, "open").Where(byText, "Delft", "a%").Order("customer", true)
	if q.err != nil {
		t.Fatal(q.err)
	}
	// Each condition has its own parentheses, so an OR in one cannot undo another.
	want := `SELECT i.id, c.name AS customer FROM invoices i JOIN customers c ON c.id = i.customer_id
WHERE (i.user_id = $1 OR i.public -- not $7
)
AND (i.status = $2
)
AND (i.number LIKE $4 OR c.name LIKE $4 OR c.city = $3 AND '$1' <> "$2" /* $3 */ -- $4
)`
	if q.sql != want {
		t.Errorf("got\n%s\nwant\n%s", q.sql, want)
	}
	if got := fmt.Sprint(q.args); got != "[7 open Delft a%]" {
		t.Errorf("arguments %s", got)
	}
	if want := "coalesce(c.name, 'a,b') DESC, \"i\".\"a,b\" -- , x\n DESC,i.id DESC"; q.order != want {
		t.Errorf("order %q, want %q", q.order, want)
	}
	if got := invoices.Query(7).Order("nope", true).order; got != "i.id DESC" {
		t.Errorf("unknown order %q", got)
	}
	if got := byTen.after(3); got != "i.id IN ($4, $13)\n)" {
		t.Errorf("ten arguments: %s", got)
	}

	plain := NewList[int](ListSQL{Select: "SELECT id FROM invoices", Key: "id"})
	if got := plain.Query().Where(plain.Filter("paid")).Where(plain.Filter("id > $1"), 3).sql; got != "SELECT id FROM invoices\nWHERE (paid\n)\nAND (id > $1\n)" {
		t.Errorf("without Where: %s", got)
	}
}

func TestListMistakes(t *testing.T) {
	other := NewList[invoice](ListSQL{Select: "SELECT 1", Key: "id"})
	for want, q := range map[string]*ListQuery[invoice]{
		"the list takes 1 arguments, not 0": invoices.Query().Where(byStatus, "open"),
		"the list takes 1 arguments, not 2": invoices.Query(1, 2),
		"a filter takes 1 arguments, not 0": invoices.Query(1).Where(byStatus),
		"a filter of another list":          invoices.Query(1).Where(other.Filter("true")),
	} {
		_, err := q.All(t.Context(), nil)
		_, _, err2 := q.Page(t.Context(), nil, 1, 10)
		_, err3 := q.Count(t.Context(), nil)
		for _, err := range []error{err, err2, err3} {
			if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "query at query/list_test.go:") {
				t.Errorf("got %v, want %s", err, want)
			}
		}
	}
	if _, _, err := invoices.Query(1).Page(t.Context(), nil, 1, 0); err == nil {
		t.Error("a page of 0 rows")
	}
	for want, parts := range map[string]ListSQL{
		"needs a Key":                  {Select: "SELECT 1 AS id"},
		"has union outside a subquery": {Select: "SELECT id FROM a union SELECT id FROM b", Key: "id"},
		"":                             {Select: "WITH x AS (SELECT 1 UNION SELECT 2) SELECT 'UNION' AS id, \"except\" FROM x -- INTERSECT", Key: "id"},
	} {
		func() {
			defer func() {
				if got := fmt.Sprint(recover()); (want != "" || got != "<nil>") && (want == "" || !strings.Contains(got, want)) {
					t.Errorf("%s: %s", parts.Select, got)
				}
			}()
			NewList[invoice](parts)
		}()
	}
}

// Nothing that people send gets into the SQL.
func FuzzListQuery(f *testing.F) {
	f.Add("due", false, "open", "acme")
	f.Add("'; DROP TABLE invoices; --", true, "' OR 1=1 --", "$1")
	clean := func(name string, desc bool) (string, string) {
		q := invoices.Query(0).Where(byStatus, "").Where(byText, "", "").Order(name, desc)
		return q.sql, q.order
	}
	f.Fuzz(func(t *testing.T, name string, desc bool, status, text string) {
		q := invoices.Query(1).Where(byStatus, status).Where(byText, text, text).Order(name, desc)
		if name != "due" && name != "customer" {
			name = ""
		}
		if sql, order := clean(name, desc); q.err != nil || q.sql != sql || q.order != order {
			t.Errorf("%v\n%s\nORDER BY %s", q.err, q.sql, q.order)
		}
	})
}

func TestListTiming(t *testing.T) {
	rec := timing.New()
	ctx := context.WithValue(t.Context(), timing.ContextKey{}, rec)
	invoices.Query("secret").Page(ctx, brokenDB{}, 1, 10)
	invoices.Query("secret").All(ctx, brokenDB{})
	invoices.Query("secret").Count(ctx, brokenDB{})
	if _, _, spans := rec.Finish(); len(spans) != 1 || spans[0].Count != 3 || !strings.HasPrefix(spans[0].Detail, "query/list_test.go:") {
		t.Errorf("spans %+v", spans)
	}
}

func BenchmarkListQuery(b *testing.B) {
	for b.Loop() {
		q := invoices.Query(1).Where(byStatus, "open").Where(byText, "Delft", "a%").Order("due", true)
		_, _ = count(q.sql), q.sql+"\nORDER BY "+q.order+window(len(q.args))
	}
}

// The same by hand, without a check of its columns.
func BenchmarkListByHand(b *testing.B) {
	for b.Loop() {
		where, args := []string{"(i.user_id = $1 OR i.public)"}, []any{1}
		arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
		where = append(where, "i.status = "+arg("open"))
		city, text := arg("Delft"), arg("a%")
		where = append(where, fmt.Sprintf("(i.number LIKE %s OR c.name LIKE %s OR c.city = %s)", text, text, city))
		from := "FROM invoices i JOIN customers c ON c.id = i.customer_id WHERE " + strings.Join(where, " AND ")
		_ = "SELECT count(*) " + from
		_ = fmt.Sprintf("SELECT i.id, c.name AS customer %s ORDER BY i.due_date DESC, i.id DESC LIMIT %s OFFSET %s", from, arg(10), arg(0))
	}
}

// A driver that answers every query with a single count row, so that a ListQuery
// can get real *sql.Rows.
type stubDriver struct{}

func (stubDriver) Open(string) (driver.Conn, error) { return stubConn{}, nil }

type stubConn struct {
	count int64
}

func (stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (stubConn) Close() error                        { return nil }
func (stubConn) Begin() (driver.Tx, error)           { return nil, errors.New("no transaction") }

// QueryContext answers a query without preparing it.
func (c stubConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	return &stubRows{count: c.count}, nil
}

type stubRows struct {
	count int64
	done  bool
}

func (r *stubRows) Columns() []string { return []string{"count"} }
func (r *stubRows) Close() error      { return nil }
func (r *stubRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.count
	return nil
}

// countDB records the queries and arguments it is given.
type countDB struct {
	raw     *sql.DB
	queries []string
	args    [][]any
	err     error
}

func newCountDB(t *testing.T, n int64) *countDB {
	t.Helper()
	raw := sql.OpenDB(stubConnector{count: n})
	t.Cleanup(func() { _ = raw.Close() })
	return &countDB{raw: raw}
}

func (c *countDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c.queries = append(c.queries, query)
	c.args = append(c.args, args)
	if c.err != nil {
		return nil, c.err
	}
	return c.raw.QueryContext(ctx, query)
}

func (c *countDB) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, errors.New("not a command")
}

// stubConnector gives the stub driver as a connector.
type stubConnector struct {
	count int64
}

func (c stubConnector) Connect(context.Context) (driver.Conn, error) {
	return stubConn{count: c.count}, nil
}
func (stubConnector) Driver() driver.Driver { return stubDriver{} }

func TestListCount(t *testing.T) {
	plain := NewList[int](ListSQL{Select: "SELECT id FROM invoices", Key: "id"})
	for _, tc := range []struct {
		q    *ListQuery[int]
		want int
	}{
		{plain.Query(), 0},
		{plain.Query().Order("id", true), 42},
		{plain.Query().Where(plain.Filter("paid")).Where(plain.Filter("id > $1"), 3), 42},
	} {
		sqlBefore, argsBefore := tc.q.sql, fmt.Sprint(tc.q.args)
		db := newCountDB(t, int64(tc.want))
		n, err := tc.q.Count(t.Context(), db)
		if err != nil || n != tc.want {
			t.Fatalf("got %d, %v, want %d", n, err, tc.want)
		}
		if len(db.queries) != 1 || db.queries[0] != count(tc.q.sql) {
			t.Errorf("got %q, want %q", db.queries, count(tc.q.sql))
		}
		if len(db.args) != 1 || !slices.Equal(db.args[0], tc.q.args) {
			t.Errorf("arguments %v, want %v", db.args, tc.q.args)
		}
		if sqlAfter, argsAfter := tc.q.sql, fmt.Sprint(tc.q.args); sqlAfter != sqlBefore || argsAfter != argsBefore {
			t.Errorf("the query changed: %q %s, was %q %s", sqlAfter, argsAfter, sqlBefore, argsBefore)
		}
	}

	broken := &countDB{err: errors.New("broken")}
	if _, err := plain.Query().Count(t.Context(), broken); err == nil ||
		!strings.HasPrefix(err.Error(), "query at query/list_test.go:") || !strings.Contains(err.Error(), "broken") {
		t.Errorf("got %v", err)
	}
}

type recordingDB struct {
	err     error
	queries []string
	args    [][]any
	n       int64
}

func (d *recordingDB) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("no queries here")
}

func (d *recordingDB) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	d.queries, d.args = append(d.queries, query), append(d.args, slices.Clip(args))
	if d.err != nil {
		return nil, d.err
	}
	return recordedResult{d.n}, nil
}

type recordedResult struct{ n int64 }

func (r recordedResult) LastInsertId() (int64, error) { return 0, nil }
func (r recordedResult) RowsAffected() (int64, error) { return r.n, nil }

func TestFindSelectFrom(t *testing.T) {
	if got := findSelectFrom("SELECT 1"); got != -1 {
		t.Errorf("SELECT 1: %d, want -1", got)
	}
	for _, tc := range []struct{ sql, want string }{
		{`SELECT i.id, c.name FROM invoices i`, "FROM invoices i"},
		{`SELECT i.id AS invoice_id, c.name FROM invoices i JOIN customers c ON c.id = i.customer_id`, "FROM invoices i JOIN customers"},
		{`SELECT c.name FROM invoices i JOIN customers c ON c.id = i.customer_id`, "FROM invoices i JOIN customers"},
		{`SELECT (SELECT count(*) FROM items) AS n, i.id FROM invoices i`, "FROM invoices i"},
		{`WITH cte AS (SELECT id FROM t) SELECT c.name FROM cte c`, "FROM cte c"},
		// The FROM of IS DISTINCT FROM is not the start of the query.
		{`SELECT a IS DISTINCT /* c */ FROM b, i.id FROM invoices i`, "FROM invoices i"},
		{`SELECT a IS NOT DISTINCT FROM b FROM invoices i`, "FROM invoices i"},
		// DISTINCT does not take the next FROM, and neither does a string or
		// quoted name before it.
		{`SELECT DISTINCT (a) FROM invoices i`, "FROM invoices i"},
		{`SELECT DISTINCT "id" FROM invoices i`, "FROM invoices i"},
		{`SELECT DISTINCT 'x' FROM invoices i`, "FROM invoices i"},
		// A FROM after a dot is a column name, and comments do not change prev.
		{"SELECT a.from, a . /* c */ from, \"from\", 'FROM' -- FROM fake\n FROM invoices i", "FROM invoices i"},
		{`SELECT(i.id)FROM invoices i`, "FROM invoices i"},
	} {
		want := strings.Index(tc.sql, tc.want)
		if want < 0 {
			t.Fatalf("test %q does not contain %q", tc.sql, tc.want)
		}
		if got := findSelectFrom(tc.sql); got != want {
			t.Errorf("findSelectFrom(%q) = %d, want %d", tc.sql, got, want)
		}
	}
}

func TestListActionSQL(t *testing.T) {
	list := NewList[invoice](ListSQL{Select: "SELECT id FROM invoices", Where: "user_id = $1", Key: "i.id"})
	if want := strings.Index(list.sql, "FROM invoices"); list.fromIdx != want {
		t.Errorf("fromIdx %d, want %d", list.fromIdx, want)
	}
	if want := "SELECT id \n, i.id\n AS _weft_key "; list.keyPrefix != want {
		t.Errorf("keyPrefix %q, want %q", list.keyPrefix, want)
	}
	rows := "SELECT _weft_list._weft_key FROM (\nSELECT id \n, i.id\n AS _weft_key FROM invoices\nWHERE (user_id = $1\n)\n) AS _weft_list"
	action := list.Action(`UPDATE invoices SET status = $2, user_id = $1, n = $1 WHERE status = '$ROWS' AND t = "$ROWS" /* $ROWS */ AND x = $ROWS_EXTRA AND public = $ROWS -- $ROWS
`)
	// $ROWS stays as it is in strings, quoted names and comments.
	want := "UPDATE invoices SET status = $3, user_id = $2, n = $2 WHERE status = '$ROWS' AND t = \"$ROWS\" /* $ROWS */ AND x = $ROWS_EXTRA AND public = " + rows + " -- $ROWS\n"
	if got := action.expand(list.sql, 1); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if action.params != 2 {
		t.Errorf("params %d", action.params)
	}

	plain := NewList[int](ListSQL{Select: "SELECT id FROM invoices", Key: "id"})
	del := plain.Action("DELETE FROM invoices WHERE id IN ($ROWS) -- keep\n OR parent_id IN ($ROWS)")
	if del.params != 0 {
		t.Errorf("params %d", del.params)
	}
	plainRows := "SELECT _weft_list._weft_key FROM (\nSELECT id \n, id\n AS _weft_key FROM invoices\n) AS _weft_list"
	want = "DELETE FROM invoices WHERE id IN (" + plainRows + ") -- keep\n OR parent_id IN (" + plainRows + ")"
	if got := del.expand("SELECT id FROM invoices", 0); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	// A list that renames its Key still projects the Key from its own FROM.
	renamed := NewList[invoice](ListSQL{
		Select: `SELECT i.id AS invoice_id, c.name FROM invoices i JOIN customers c ON c.id = i.customer_id`,
		Key:    "i.id",
	})
	renamedRows := "SELECT _weft_list._weft_key FROM (\nSELECT i.id AS invoice_id, c.name \n, i.id\n AS _weft_key FROM invoices i JOIN customers c ON c.id = i.customer_id\n) AS _weft_list"
	if got, want := renamed.Action(`DELETE FROM invoices WHERE id IN ($ROWS)`).expand(renamed.sql, 0), "DELETE FROM invoices WHERE id IN ("+renamedRows+")"; got != want {
		t.Errorf("renamed key: got\n%s\nwant\n%s", got, want)
	}

	// A list that selects another table's id still projects the Key.
	wrong := NewList[invoice](ListSQL{
		Select: `SELECT c.id, c.name FROM invoices i JOIN customers c ON c.id = i.customer_id`,
		Key:    "i.id",
	})
	wrongWant := "DELETE FROM invoices WHERE id IN (SELECT _weft_list._weft_key FROM (\nSELECT c.id, c.name \n, i.id\n AS _weft_key FROM invoices i JOIN customers c ON c.id = i.customer_id\n) AS _weft_list)"
	if got := wrong.Action(`DELETE FROM invoices WHERE id IN ($ROWS)`).expand(wrong.sql, 0); got != wrongWant {
		t.Errorf("another id: got\n%s\nwant\n%s", got, wrongWant)
	}

	// A comment in the Key ends at the new line of the keyPrefix.
	comment := NewList[invoice](ListSQL{Select: "SELECT id FROM invoices", Key: "i.id -- pk"})
	commentWant := "DELETE FROM invoices WHERE id IN (SELECT _weft_list._weft_key FROM (\nSELECT id \n, i.id -- pk\n AS _weft_key FROM invoices\n) AS _weft_list)"
	if got := comment.Action(`DELETE FROM invoices WHERE id IN ($ROWS)`).expand(comment.sql, 0); got != commentWant {
		t.Errorf("comment in Key: got\n%s\nwant\n%s", got, commentWant)
	}

	// Run passes the expanded SQL and the combined arguments, and leaves q alone.
	db := &recordingDB{n: 3}
	q := list.Query(7).Where(list.Filter("status = $1"), "open")
	if q.err != nil {
		t.Fatal(q.err)
	}
	arch := list.Action(`UPDATE invoices SET archived = $1 WHERE $ROWS`)
	for _, arg := range []any{"yes", "no"} {
		n, err := q.Run(t.Context(), db, arch, arg)
		if err != nil || n != 3 {
			t.Fatalf("%v, %v", n, err)
		}
	}
	if len(db.queries) != 2 {
		t.Fatalf("queries %q", db.queries)
	}
	from := strings.Index(q.sql, "FROM invoices")
	rowsQ := "SELECT _weft_list._weft_key FROM (\n" + list.keyPrefix + q.sql[from:] + "\n) AS _weft_list"
	if want := "UPDATE invoices SET archived = $3 WHERE " + rowsQ; db.queries[0] != want {
		t.Errorf("got\n%s\nwant\n%s", db.queries[0], want)
	}
	for i, args := range db.args {
		if want := fmt.Sprint([]any{7, "open", "yes"}); i == 0 && fmt.Sprint(args) != want {
			t.Errorf("arguments %s, want %s", args, want)
		}
		if want := fmt.Sprint([]any{7, "open", "no"}); i == 1 && fmt.Sprint(args) != want {
			t.Errorf("arguments %s, want %s", args, want)
		}
	}
	if got := fmt.Sprint(q.args); got != "[7 open]" {
		t.Errorf("q.args %s", got)
	}

	bad := &recordingDB{err: errors.New("boom")}
	if _, err := q.Run(t.Context(), bad, arch, "yes"); err == nil || !strings.Contains(err.Error(), "boom") || !strings.HasPrefix(err.Error(), "query at "+arch.at+":") {
		t.Errorf("got %v, want at %s", err, arch.at)
	}
}

func TestListActionMistakes(t *testing.T) {
	list := NewList[invoice](ListSQL{Select: "SELECT id FROM invoices", Where: "user_id = $1", Key: "i.id"})
	one := list.Action(`UPDATE invoices SET n = $1 WHERE id IN ($ROWS)`)
	other := NewList[invoice](ListSQL{Select: "SELECT id FROM invoices", Key: "id"}).Action(`DELETE FROM invoices WHERE id IN ($ROWS)`)
	q := list.Query(7)
	if _, err := q.Run(t.Context(), nil, other); err == nil || !strings.Contains(err.Error(), "an action of another list") || !strings.HasPrefix(err.Error(), "query at "+list.at+":") {
		t.Errorf("another list: %v", err)
	}
	if _, err := q.Run(t.Context(), nil, ListAction[invoice]{}); err == nil || !strings.Contains(err.Error(), "an action of another list") || !strings.HasPrefix(err.Error(), "query at "+list.at+":") {
		t.Errorf("zero action: %v", err)
	}
	for _, args := range [][]any{{}, {"a", "b"}} {
		want := fmt.Sprint("an action takes 1 arguments, not ", len(args))
		_, err := q.Run(t.Context(), nil, one, args...)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "query at "+one.at+":") {
			t.Errorf("got %v, want %s at %s", err, want, one.at)
		}
	}
	// A wrong action or wrong number of arguments does not poison q.
	db := &recordingDB{n: 1}
	if n, err := q.Run(t.Context(), db, one, "x"); err != nil || n != 1 {
		t.Errorf("%v, %v", n, err)
	}
	// An error of the query comes first, and its place is that of the list.
	badQ := list.Query().Where(list.Filter("status = $1"))
	if _, err := badQ.Run(t.Context(), nil, one, "x"); err == nil || !strings.Contains(err.Error(), "the list takes 1 arguments, not 0") || !strings.HasPrefix(err.Error(), "query at "+list.at+":") {
		t.Errorf("got %v", err)
	}
	for _, statement := range []string{
		`UPDATE invoices SET n = 1`,
		`UPDATE invoices SET n = '$ROWS'`,
		`UPDATE invoices SET n = "$ROWS"`,
		`UPDATE invoices SET n = 1 -- $ROWS`,
		"UPDATE invoices SET n = 1 /* $ROWS */",
		`UPDATE invoices SET n = $ROWS_EXTRA`,
	} {
		func() {
			defer func() {
				got := fmt.Sprint(recover())
				if !strings.Contains(got, "needs $ROWS") || !strings.Contains(got, "query/list_test.go:") {
					t.Errorf("%s: %s", statement, got)
				}
			}()
			list.Action(statement)
		}()
	}
	// A list without a top-level FROM has no place to project its Key.
	noFrom := NewList[invoice](ListSQL{Select: "SELECT 1", Key: "id"})
	func() {
		defer func() {
			got := fmt.Sprint(recover())
			if !strings.Contains(got, "requires a list with FROM") || !strings.Contains(got, "query/list_test.go:") {
				t.Errorf("no FROM: %s", got)
			}
		}()
		noFrom.Action(`DELETE FROM invoices WHERE id IN ($ROWS)`)
	}()
}

func TestListActionTiming(t *testing.T) {
	list := NewList[invoice](ListSQL{Select: "SELECT id FROM invoices", Where: "user_id = $1", Key: "i.id"})
	action := list.Action(`UPDATE invoices SET n = $1 WHERE id = $ROWS`)
	rec := timing.New()
	ctx := context.WithValue(t.Context(), timing.ContextKey{}, rec)
	if _, err := list.Query(7).Run(ctx, brokenDB{}, action, "x"); err == nil {
		t.Error("no error from a broken database")
	}
	_, _, spans := rec.Finish()
	if len(spans) != 1 || spans[0].Name != "query" || spans[0].Count != 1 || spans[0].Detail != action.at || !strings.HasPrefix(spans[0].Detail, "query/list_test.go:") {
		t.Errorf("spans %+v, action at %s", spans, action.at)
	}
}

// Nothing that people send gets into the SQL of an action.
func FuzzListAction(f *testing.F) {
	f.Add(int64(7), "open", "Delft", "a%")
	f.Add(int64(0), "'; DROP TABLE invoices; --", "' OR 1=1 --", "$ROWS $1")
	action := invoices.Action(`UPDATE invoices SET customer = $1 WHERE id IN ($ROWS) AND n = $2`)
	cleanQ := invoices.Query(0).Where(byStatus, "").Where(byText, "", "")
	cleanSQL := action.expand(cleanQ.sql, len(cleanQ.args))
	f.Fuzz(func(t *testing.T, user int64, status, text, note string) {
		q := invoices.Query(user).Where(byStatus, status).Where(byText, text, text)
		if q.err != nil {
			t.Fatal(q.err)
		}
		db := &recordingDB{n: 1}
		if _, err := q.Run(t.Context(), db, action, note, status); err != nil {
			t.Fatal(err)
		}
		if db.queries[0] != cleanSQL {
			t.Errorf("got\n%s\nwant\n%s", db.queries[0], cleanSQL)
		}
	})
}
