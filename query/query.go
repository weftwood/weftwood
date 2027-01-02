// Package query loads the rows of SQL queries into Go values, and checks every
// query of an app against its database in one test. It works with any
// database/sql driver.
package query

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"runtime"
	"sync"

	"github.com/weftwood/weftwood/internal/timing"
)

// DB is a *sql.DB, *sql.Tx or *sql.Conn.
type DB interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Query is a query whose rows are values of T. T is a struct, or for a query of
// one column any type that database/sql can scan, such as string or *time.Time.
//
// The fields of a struct are matched with columns by name: CreatedAt is
// created_at and UserID is user_id. The tag `db:"name"` gives another name, and
// `db:"-"` leaves the field out. The fields of an embedded struct count as
// fields of the struct. A column without a field is an error, and so is a field
// without a column.
type Query[T any] struct {
	sql string
	at  string
}

// New declares a query, usually in a package variable. Check covers it.
//
//go:noinline
func New[T any](query string) Query[T] {
	at := declare(query, func(columns []string) error {
		_, err := bind[T](columns)
		return err
	})
	return Query[T]{query, at}
}

// All returns every row. Without rows, the slice is empty.
func (q Query[T]) All(ctx context.Context, db DB, args ...any) ([]T, error) {
	list, err := all[T](ctx, db, q.sql, q.at, args)
	return list, wrap(q.at, err)
}

// One returns the only row, sql.ErrNoRows if there is none, or another error if
// there are several.
func (q Query[T]) One(ctx context.Context, db DB, args ...any) (T, error) {
	v, err := one[T](ctx, db, q.sql, q.at, args)
	return v, wrap(q.at, err)
}

// Each reads rows one at a time, for results too large to keep in memory. An
// error ends the loop. In a transaction, some drivers can't run another query
// before the loop is over.
func (q Query[T]) Each(ctx context.Context, db DB, args ...any) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		for v, err := range each[T](ctx, db, q.sql, q.at, args) {
			if !yield(v, wrap(q.at, err)) {
				return
			}
		}
	}
}

// Command is a statement without rows.
type Command struct {
	sql string
	at  string
}

// NewCommand declares a statement without rows, usually in a package variable.
// Check covers it.
//
//go:noinline
func NewCommand(query string) Command {
	return Command{query, declare(query, nil)}
}

// Run runs the command and returns the number of rows it changed.
func (c Command) Run(ctx context.Context, db DB, args ...any) (int64, error) {
	rec := timing.FromContext(ctx)
	defer rec.Add("query", c.at, rec.Now())
	result, err := db.ExecContext(ctx, c.sql, args...)
	if err != nil {
		return 0, wrap(c.at, err)
	}
	n, err := result.RowsAffected()
	return n, wrap(c.at, err)
}

// All is Query.All for SQL that is put together while the app runs. Check does
// not cover it. Never put input from a request into the SQL; pass it in args.
func All[T any](ctx context.Context, db DB, query string, args ...any) ([]T, error) {
	return all[T](ctx, db, query, caller(ctx), args)
}

func all[T any](ctx context.Context, db DB, query, at string, args []any) ([]T, error) {
	list := []T{}
	for v, err := range each[T](ctx, db, query, at, args) {
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, nil
}

// One is Query.One for SQL that is put together while the app runs. See All.
func One[T any](ctx context.Context, db DB, query string, args ...any) (T, error) {
	return one[T](ctx, db, query, caller(ctx), args)
}

func one[T any](ctx context.Context, db DB, query, at string, args []any) (T, error) {
	var first, zero T
	n := 0
	for v, err := range each[T](ctx, db, query, at, args) {
		if err != nil {
			return zero, err
		}
		if n++; n > 1 {
			return zero, errors.New("more than one row; add a condition or LIMIT 1")
		}
		first = v
	}
	if n == 0 {
		return zero, sql.ErrNoRows
	}
	return first, nil
}

// caller returns the place of the call to All or One if the request is timed.
func caller(ctx context.Context) string {
	if timing.FromContext(ctx) == nil {
		return ""
	}
	return timing.Caller(2)
}

func each[T any](ctx context.Context, db DB, query, at string, args []any) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		rec := timing.FromContext(ctx)
		defer rec.Add("query", at, rec.Now())
		var zero T
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			yield(zero, err)
			return
		}
		defer rows.Close()
		columns, err := rows.Columns()
		if err != nil {
			yield(zero, err)
			return
		}
		targets, err := bind[T](columns)
		if err != nil {
			yield(zero, err)
			return
		}
		for rows.Next() {
			var v T
			if err := rows.Scan(targets(&v)...); err != nil {
				yield(zero, err)
				return
			}
			if !yield(v, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(zero, err)
		}
	}
}

func wrap(at string, err error) error {
	// People compare with sql.ErrNoRows, so it stays as it is.
	if err == nil || err == sql.ErrNoRows {
		return err
	}
	return fmt.Errorf("query at %s: %w", at, err)
}

type declaration struct {
	order int
	sql   string
	at    string
	bind  func(columns []string) error // nil for a command
	parts []string                     // of sql, which Check covers alone as well
}

var (
	mu       sync.RWMutex
	declared = make(map[uintptr]declaration) // by the place in the program
)

func declare(query string, bind func([]string) error, parts ...string) (at string) {
	// The compiler can inline a call in a package variable without a trace, so
	// New and NewCommand are not inlined.
	var pcs [1]uintptr
	runtime.Callers(3, pcs[:])
	mu.RLock()
	d, ok := declared[pcs[0]]
	mu.RUnlock()
	if ok {
		return d.at
	}
	frame, _ := runtime.CallersFrames(pcs[:]).Next()
	at = timing.Place(frame.File, frame.Line)
	mu.Lock()
	defer mu.Unlock()
	declared[pcs[0]] = declaration{len(declared), query, at, bind, parts}
	return at
}
