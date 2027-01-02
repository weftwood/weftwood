package query

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Check tries every query and command that the program declared with New and
// NewCommand, and returns all problems: SQL errors, names of tables and columns
// that do not exist, and columns that do not fit the Go type. It is meant for a
// test, with a PostgreSQL or SQLite database that has the app's tables and no
// rows that matter.
//
// Check runs the queries with empty arguments, in transactions that it rolls
// back. It does not find values that do not fit, such as NULL for a string.
func Check(ctx context.Context, db *sql.DB) error {
	mu.RLock()
	list := make([]declaration, 0, len(declared))
	for _, d := range declared {
		list = append(list, d)
	}
	mu.RUnlock()
	slices.SortFunc(list, func(a, b declaration) int { return a.order - b.order })

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("query: %w", err)
	}
	// PostgreSQL finds the type of NULL from the query. SQLite does not take
	// NULL everywhere, but it takes any type.
	var empty any
	var version string
	if db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&version) == nil {
		empty = 0
	}
	var problems []error
	for _, d := range list {
		if err := d.check(ctx, db, empty); err != nil {
			problems = append(problems, wrap(d.at, err))
		}
	}
	return errors.Join(problems...)
}

var (
	explainable = regexp.MustCompile(`(?i)^[\s(]*(?:SELECT|WITH|VALUES|INSERT|UPDATE|DELETE|MERGE|REPLACE)\b`)
	numbered    = regexp.MustCompile(`[$?]([0-9]+)`)
	returning   = regexp.MustCompile(`(?is)\bRETURNING\s+([\w\s.,]+?)[\s;]*$`)
)

func (d declaration) check(ctx context.Context, db *sql.DB, empty any) error {
	code := bare(d.sql)
	if !explainable.MatchString(code) {
		return nil
	}
	args := make([]any, parameters(code))
	for i := range args {
		args[i] = empty
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// This finds SQL errors without running the query.
	// A part comes first, because names in it can have another meaning inside sql.
	for _, part := range d.parts {
		if _, err := columns(ctx, tx, "EXPLAIN "+part, args[:parameters(bare(part))]); err != nil {
			return err
		}
	}
	if _, err := columns(ctx, tx, "EXPLAIN "+d.sql, args); err != nil {
		return err
	}
	if d.bind == nil {
		return nil
	}
	names, err := columns(ctx, tx, d.sql, args)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		// The query is right, but not with empty arguments: an INSERT breaks
		// constraints. Its columns are then those that the SQL names.
		m := returning.FindStringSubmatch(code)
		if m == nil {
			return nil
		}
		names = nil
		for part := range strings.SplitSeq(m[1], ",") {
			words := strings.FieldsFunc(part, func(r rune) bool { return r == '.' || r <= ' ' })
			if len(words) == 0 {
				return nil
			}
			names = append(names, words[len(words)-1])
		}
	}
	return d.bind(names)
}

func columns(ctx context.Context, tx *sql.Tx, query string, args []any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	rows.Next() // some drivers report errors only now
	return names, rows.Err()
}

// parameters counts the arguments of a query without strings and comments.
func parameters(code string) int {
	n := 0
	for _, m := range numbered.FindAllStringSubmatch(code, -1) {
		i, _ := strconv.Atoi(m[1])
		n = max(n, i)
	}
	if n == 0 {
		n = strings.Count(code, "?")
	}
	return n
}

var skipped = regexp.MustCompile(`(?s)'(?:[^']|'')*'|"(?:[^"]|"")*"|--[^\n]*|/\*.*?\*/`)

// bare replaces strings and quoted names, and removes comments.
func bare(query string) string {
	return skipped.ReplaceAllStringFunc(query, func(s string) string {
		switch s[0] {
		case '\'':
			return "''"
		case '"':
			return `""`
		}
		return " "
	})
}
