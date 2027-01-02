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
