package query

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"
)

type field struct {
	name   string // in Go, for errors
	column string
	index  []int
}

var (
	structs sync.Map // reflect.Type to []field or error
	scanner = reflect.TypeFor[sql.Scanner]()
	moment  = reflect.TypeFor[time.Time]()
)

func isColumn(t reflect.Type) bool {
	return t.Kind() != reflect.Struct || t == moment || reflect.PointerTo(t).Implements(scanner)
}

// bind matches the columns of a query with T, and returns a function that gives
// the places in a T to scan a row into. The result is reused for each row.
func bind[T any](columns []string) (func(*T) []any, error) {
	t := reflect.TypeFor[T]()
	if t.Kind() == reflect.Pointer && !isColumn(t.Elem()) {
		return nil, fmt.Errorf("use %s instead of %s", t.Elem(), t)
	}
	targets := make([]any, len(columns))
	if isColumn(t) {
		if len(columns) != 1 {
			return nil, fmt.Errorf("the query returns %d columns (%s), but %s takes one", len(columns), strings.Join(columns, ", "), t)
		}
		return func(v *T) []any { targets[0] = v; return targets }, nil
	}
	fields, err := fieldsOf(t)
	if err != nil {
		return nil, err
	}
	indexes := make([][]int, len(columns))
	used := make(map[string]bool, len(columns))
	var problems []error
	for i, column := range columns {
		name := strings.ToLower(column)
		if used[name] {
			problems = append(problems, fmt.Errorf("the query returns column %s twice; rename one with AS", column))
		}
		used[name] = true
		for _, f := range fields {
			if f.column == name {
				indexes[i] = f.index
			}
		}
		if indexes[i] == nil {
			problems = append(problems, fmt.Errorf("column %s has no field in %s", column, t))
		}
	}
	for _, f := range fields {
		if !used[f.column] {
			problems = append(problems, fmt.Errorf("the query has no column %s for field %s of %s", f.column, f.name, t))
		}
	}
	if problems != nil {
		return nil, errors.Join(problems...)
	}
	return func(v *T) []any {
		s := reflect.ValueOf(v).Elem()
		for i, index := range indexes {
			targets[i] = s.FieldByIndex(index).Addr().Interface()
		}
		return targets
	}, nil
}

func fieldsOf(t reflect.Type) ([]field, error) {
	cached, ok := structs.Load(t)
	if !ok {
		fields, err := collect(t, nil, nil)
		if err != nil {
			cached = err
		} else {
			cached = fields
		}
		structs.Store(t, cached)
	}
	if err, ok := cached.(error); ok {
		return nil, err
	}
	return cached.([]field), nil
}

func collect(t reflect.Type, prefix []int, fields []field) ([]field, error) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("db")
		if tag == "-" {
			continue
		}
		index := append(prefix[:len(prefix):len(prefix)], i)
		if f.Anonymous && tag == "" && !isColumn(f.Type) {
			var err error
			if fields, err = collect(f.Type, index, fields); err != nil {
				return nil, err
			}
			continue
		}
		if !f.IsExported() {
			if tag != "" {
				return nil, fmt.Errorf("field %s of %s has a db tag but is not exported", f.Name, t)
			}
			continue
		}
		column := strings.ToLower(tag)
		if tag == "" {
			column = snake(f.Name)
		}
		for _, other := range fields {
			if other.column == column {
				return nil, fmt.Errorf("fields %s and %s of %s are both column %s; name one with a db tag", other.name, f.Name, t, column)
			}
		}
		fields = append(fields, field{f.Name, column, index})
	}
	return fields, nil
}

// snake turns UserID into user_id and HTTPCode into http_code.
func snake(name string) string {
	runes := []rune(name)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) && i > 0 && runes[i-1] != '_' &&
			(!unicode.IsUpper(runes[i-1]) || i+1 < len(runes) && unicode.IsLower(runes[i+1])) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
