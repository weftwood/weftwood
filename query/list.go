package query

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/internal/timing"
)

// ListSQL has the parts of the SQL of a List.
type ListSQL struct {
	// Select is the query up to its WHERE. For a query with GROUP BY or UNION,
	// select from a subquery.
	Select string
	// Where is a condition for every row, such as "user_id = $1". It can be empty.
	Where string
	// Order names the orders that people can choose. An order is a column or
	// expression, or several with commas, without ASC and DESC.
	Order map[string]string
	// Key is a column with another value in every row, such as "id". Each order ends
	// with it, so rows that are otherwise equal cannot move to another page.
	Key string
}

// List is a query with optional filters, a choice of orders, and pages. Check
// covers it with every filter and order.
type List[T any] struct {
	sql       string
	and       string // starts the first filter
	fromIdx   int    // byte offset of the top-level FROM in parts.Select, or -1
	keyPrefix string // parts.Select[:fromIdx] + "\n, " + parts.Key + "\n AS _weft_key "
	params    int
	orders    map[string][2]string // up and down; "" is the Key alone
	at        string
}

// NewList declares a list, usually in a package variable. The rows are values of T,
// as for a Query. The arguments in the SQL are $1, $2 and so on.
//
// It panics if parts has no Key, or a UNION outside a subquery, to which a filter
// would apply only in part.
//
//go:noinline
func NewList[T any](parts ListSQL) *List[T] {
	l := &List[T]{sql: parts.Select, and: "\nWHERE (", orders: make(map[string][2]string)}
	if parts.Where != "" {
		// The new line ends a comment.
		l.sql, l.and = l.sql+l.and+parts.Where+"\n)", "\nAND ("
	}
	l.params = dollars(l.sql)
	// A Key that is only comments or spaces is no Key.
	keyBlank := strings.TrimSpace(skipped.ReplaceAllStringFunc(parts.Key, func(s string) string {
		if s[0] == '\'' || s[0] == '"' {
			return s
		}
		return " "
	})) == ""
	l.fromIdx = findSelectFrom(parts.Select)
	if l.fromIdx >= 0 {
		l.keyPrefix = parts.Select[:l.fromIdx] + "\n, " + parts.Key + "\n AS _weft_key "
	}
	all := ""
	for _, name := range slices.Sorted(maps.Keys(parts.Order)) {
		up, down := order(parts.Order[name] + "\n," + parts.Key)
		l.orders[name] = [2]string{up, down}
		all += up + ", "
	}
	up, down := order(parts.Key)
	l.orders[""] = [2]string{up, down}

	// One query with every order finds the mistakes in all of them.
	l.at = declare(l.sql+"\nORDER BY "+all+up+window(l.params), func(columns []string) error {
		_, err := bind[T](columns)
		return err
	})
	if keyBlank {
		panic("query: the list at " + l.at + " needs a Key")
	}
	for word := range outside(parts.Select) {
		if slices.Contains([]string{"UNION", "INTERSECT", "EXCEPT"}, strings.ToUpper(word)) {
			panic("query: the list at " + l.at + " has " + word + " outside a subquery")
		}
	}
	return l
}

// Filter is a condition that a ListQuery can have.
type Filter[T any] struct {
	list   *List[T]
	text   []string // around the arguments
	args   []int    // from 1
	params int
}

// Filter declares a condition, usually in a package variable. Its own arguments
// start at $1. Check covers it.
//
//go:noinline
func (l *List[T]) Filter(condition string) Filter[T] {
	f := Filter[T]{list: l, params: dollars(condition)}
	end := 0
	for _, m := range argument.FindAllStringSubmatchIndex(condition, -1) {
		if m[2] >= 0 { // not a string or comment
			n, _ := strconv.Atoi(condition[m[2]:m[3]])
			f.text, f.args = append(f.text, condition[end:m[0]]), append(f.args, n)
			end = m[1]
		}
	}
	f.text = append(f.text, condition[end:])
	declare(count(l.sql+l.and+f.after(l.params)), nil)
	return f
}

// after returns the condition for a query that has n arguments already.
func (f Filter[T]) after(n int) string {
	var b strings.Builder
	for i, arg := range f.args {
		b.WriteString(f.text[i])
		b.WriteByte('$')
		b.WriteString(strconv.Itoa(n + arg))
	}
	b.WriteString(f.text[len(f.args)])
	b.WriteString("\n)")
	return b.String()
}

// fromToken finds the words, commas, parentheses, dots, strings, quoted names
// and comments of SQL.
var fromToken = regexp.MustCompile(skipped.String() + `|[(),.]|\w+`)

// findSelectFrom returns the byte offset of the top-level FROM of a SELECT, or -1
// if there is none. It skips strings, quoted names, comments and parentheses, and
// does not take a FROM that is a column name after a dot, the FROM of IS
// [NOT] DISTINCT FROM, or one that follows DISTINCT, where the FROM is part of
// something else.
func findSelectFrom(sql string) int {
	depth := 0
	prev := ""
	for _, m := range fromToken.FindAllStringIndex(sql, -1) {
		s := sql[m[0]:m[1]]
		switch s[0] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				prev = ")"
			}
		case '\'', '"':
			// A string or a quoted name is a value, not a keyword.
			if depth == 0 {
				prev = s
			}
		case '-', '/':
			// A comment goes completely and leaves prev alone.
		default:
			if depth == 0 {
				if strings.EqualFold(s, "FROM") && prev != "." && !strings.EqualFold(prev, "DISTINCT") {
					return m[0]
				}
				prev = s
			}
		}
	}
	return -1
}

// ListAction is a statement (such as an UPDATE or DELETE) that acts on the
// rows matched by a ListQuery. Check covers it.
type ListAction[T any] struct {
	list   *List[T]
	parts  []string // literal SQL segments around placeholders
	tokens []int    // > 0: argument number ($1..$M); rowsToken: $ROWS
	params int
	at     string
}

const rowsToken = -1

// Action declares a statement, usually in a package variable, that acts on the
// rows matched by a query of l. It has its own arguments $1, $2 and so on, which
// follow those of the list and its filters. $ROWS stands for a query that
// selects the Key of the rows of l from the list's own FROM clause, under the
// name _weft_list._weft_key.
//
// It panics if the statement does not have $ROWS, or if the list has no FROM.
//
//go:noinline
func (l *List[T]) Action(statement string) ListAction[T] {
	var a ListAction[T]
	hasRows := false
	end := 0
	for _, m := range actionToken.FindAllStringSubmatchIndex(statement, -1) {
		switch {
		case m[2] >= 0: // $1, $2 and so on
			n, _ := strconv.Atoi(statement[m[2]:m[3]])
			a.params = max(a.params, n)
			a.parts, a.tokens = append(a.parts, statement[end:m[0]]), append(a.tokens, n)
			end = m[1]
		case m[4] >= 0: // $ROWS
			hasRows = true
			a.parts, a.tokens = append(a.parts, statement[end:m[0]]), append(a.tokens, rowsToken)
			end = m[1]
		}
	}
	a.parts = append(a.parts, statement[end:])
	problem := ""
	if !hasRows {
		problem = "needs $ROWS"
	} else if l.fromIdx < 0 {
		problem = "requires a list with FROM"
	}
	if problem != "" {
		var pcs [1]uintptr
		runtime.Callers(2, pcs[:])
		frame, _ := runtime.CallersFrames(pcs[:]).Next()
		panic("query: the action at " + timing.Place(frame.File, frame.Line) + " " + problem)
	}
	a.list = l
	a.at = declare(a.expand(l.sql, l.params), nil, a.rows(l.sql))
	return a
}

// rows returns the query that selects the Key of the rows of the list from the
// list's own FROM clause, under the alias _weft_list, so that a name of the
// statement that acts on the rows cannot take the place of the Key.
func (a ListAction[T]) rows(sql string) string {
	return "SELECT _weft_list._weft_key FROM (\n" + a.list.keyPrefix + sql[a.list.fromIdx:] + "\n) AS _weft_list"
}

// expand returns the statement with $ROWS replaced by the rows of sql with n
// arguments, and its own arguments after those.
func (a ListAction[T]) expand(sql string, n int) string {
	rows := a.rows(sql)
	var b strings.Builder
	for i, arg := range a.tokens {
		b.WriteString(a.parts[i])
		if arg == rowsToken {
			b.WriteString(rows)
		} else {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n + arg))
		}
	}
	b.WriteString(a.parts[len(a.tokens)])
	return b.String()
}

// ListQuery is a List with its arguments, and the filters and order of one request.
type ListQuery[T any] struct {
	list  *List[T]
	sql   string
	and   string
	order string
	args  []any
	err   error
}

// Query returns a query for the rows of l. The arguments are those of Select and
// Where in its SQL.
func (l *List[T]) Query(args ...any) *ListQuery[T] {
	q := &ListQuery[T]{list: l, sql: l.sql, and: l.and, order: l.orders[""][0], args: slices.Clone(args)}
	q.expect(l.params, len(args), "the list")
	return q
}

// Where leaves out the rows for which f does not hold. With several filters, all
// must hold.
func (q *ListQuery[T]) Where(f Filter[T], args ...any) *ListQuery[T] {
	if f.list != q.list {
		q.err = cmp.Or(q.err, errors.New("a filter of another list"))
		return q
	}
	q.expect(f.params, len(args), "a filter")
	q.sql += q.and + f.after(len(q.args))
	q.and = "\nAND ("
	q.args = append(q.args, args...)
	return q
}

// Order sorts the rows by one of the orders of the list, from high to low if desc.
// For a name that the list does not have, it sorts by the Key.
func (q *ListQuery[T]) Order(name string, desc bool) *ListQuery[T] {
	o, ok := q.list.orders[name]
	if !ok {
		o = q.list.orders[""]
	}
	q.order = o[0]
	if desc {
		q.order = o[1]
	}
	return q
}

// All returns every row.
func (q *ListQuery[T]) All(ctx context.Context, db DB) ([]T, error) {
	if q.err != nil {
		return nil, wrap(q.list.at, q.err)
	}
	rows, err := all[T](ctx, db, q.sql+"\nORDER BY "+q.order, q.list.at, q.args)
	return rows, wrap(q.list.at, err)
}

// Count returns how many rows match the query.
func (q *ListQuery[T]) Count(ctx context.Context, db DB) (int, error) {
	if q.err != nil {
		return 0, wrap(q.list.at, q.err)
	}
	n, err := one[int](ctx, db, count(q.sql), q.list.at, q.args)
	return n, wrap(q.list.at, err)
}

// Page returns the rows of one page, and how many rows there are on all pages. The
// first page is 1. A number after the last page gives the last page.
func (q *ListQuery[T]) Page(ctx context.Context, db DB, page, size int) (rows []T, total int, err error) {
	if q.err == nil && size < 1 {
		q.err = fmt.Errorf("a page of %d rows", size)
	}
	if q.err != nil {
		return nil, 0, wrap(q.list.at, q.err)
	}
	total, err = q.Count(ctx, db)
	if err != nil || total == 0 {
		return []T{}, 0, err
	}
	page = max(1, min(page, (total-1)/size+1))
	args := append(slices.Clip(q.args), size, (page-1)*size)
	rows, err = all[T](ctx, db, q.sql+"\nORDER BY "+q.order+window(len(q.args)), q.list.at, args)
	return rows, total, wrap(q.list.at, err)
}

// Run executes action against the rows matched by q and returns the number of
// rows changed.
func (q *ListQuery[T]) Run(ctx context.Context, db DB, action ListAction[T], args ...any) (int64, error) {
	if q.err != nil {
		return 0, wrap(q.list.at, q.err)
	}
	if action.list != q.list {
		return 0, wrap(q.list.at, errors.New("an action of another list"))
	}
	if len(args) != action.params {
		return 0, wrap(action.at, fmt.Errorf("an action takes %d arguments, not %d", action.params, len(args)))
	}
	rec := timing.FromContext(ctx)
	defer rec.Add("query", action.at, rec.Now())
	allArgs := append(slices.Clip(q.args), args...)
	result, err := db.ExecContext(ctx, action.expand(q.sql, len(q.args)), allArgs...)
	if err != nil {
		return 0, wrap(action.at, err)
	}
	n, err := result.RowsAffected()
	return n, wrap(action.at, err)
}

// expect keeps an error for a wrong number of arguments. With one too few, a filter
// would take the place of a condition such as "user_id = $1".
func (q *ListQuery[T]) expect(want, got int, of string) {
	if want != got {
		q.err = cmp.Or(q.err, fmt.Errorf("%s takes %d arguments, not %d", of, want, got))
	}
}

func count(sql string) string { return "SELECT count(*) FROM (\n" + sql + "\n) AS list" }

func window(params int) string { return fmt.Sprintf("\nLIMIT $%d OFFSET $%d", params+1, params+2) }

var (
	argument    = regexp.MustCompile(skipped.String() + `|\$([0-9]+)`)
	actionToken = regexp.MustCompile(skipped.String() + `|\$(?:([0-9]+)|(ROWS)\b)`)
	token       = regexp.MustCompile(skipped.String() + `|[(),]|\w+`)
)

// dollars returns the highest argument in SQL.
func dollars(sql string) (n int) {
	for _, m := range argument.FindAllStringSubmatch(sql, -1) {
		i, _ := strconv.Atoi(m[1])
		n = max(n, i)
	}
	return n
}

// outside yields the words and commas of SQL that are not in parentheses, strings,
// quoted names or comments, with their places.
func outside(sql string) func(func(string, int) bool) {
	return func(yield func(string, int) bool) {
		depth := 0
		for _, m := range token.FindAllStringIndex(sql, -1) {
			switch s := sql[m[0]:m[1]]; s[0] {
			case '(':
				depth++
			case ')':
				depth--
			case '\'', '"', '-', '/':
			default:
				if depth == 0 && !yield(s, m[0]) {
					return
				}
			}
		}
	}
}

// order returns ORDER BY columns from low to high, and from high to low.
func order(columns string) (up, down string) {
	start := 0
	for word, i := range outside(columns) {
		if word == "," {
			column := columns[start:i]
			up, down = up+column+" ASC,", down+column+" DESC,"
			start = i + 1
		}
	}
	return up + columns[start:] + " ASC", down + columns[start:] + " DESC"
}
