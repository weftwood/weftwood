package route

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/weftwood/weftwood/internal/address"
)

var queryTypes sync.Map // reflect.Type to []address.Field

func queryFields(t reflect.Type) []address.Field {
	if fields, ok := queryTypes.Load(t); ok {
		return fields.([]address.Field)
	}
	if t.Kind() != reflect.Struct {
		panic(fmt.Sprintf("route: the query %s is not a struct", t))
	}
	fields := make([]address.Field, t.NumField())
	for i := range fields {
		var err error
		f := t.Field(i)
		if fields[i], err = address.NewField(f.Name, f.Type.String(), f.Tag); err == nil && !f.IsExported() {
			err = fmt.Errorf("it is not exported")
		}
		if err != nil {
			panic(fmt.Sprintf("route: field %s of the query %s: %v", f.Name, t, err))
		}
	}
	queryTypes.Store(t, fields)
	return fields
}

// ReadQuery reads the values in the address of r into the fields of Q, a struct as
// for the third argument of a page's load function. A value that is missing, or that
// the field cannot have, becomes the default, because people edit and keep addresses.
//
// A page gets its Query without this. It is for other code that takes the same
// address, such as an export in a route.weft file: route.ReadQuery[InvoicesQuery](r).
func ReadQuery[Q any](r *http.Request) Q {
	var q Q
	v := reflect.ValueOf(&q).Elem()
	fields := queryFields(v.Type())
	values := r.URL.Query()
	for i, f := range fields {
		if list, ok := v.Field(i).Addr().Interface().(*[]string); ok {
			for _, text := range values[f.Key] {
				if text = f.Clean(text); text != "" {
					*list = append(*list, text)
				}
			}
			continue
		}
		text := f.Clean(values.Get(f.Key))
		if text == "" {
			text = f.Default
		}
		if text == "" {
			continue
		}
		// Clean returns only what these can read.
		switch p := v.Field(i).Addr().Interface().(type) {
		case *string:
			*p = text
		case *bool:
			*p = true
		case *int:
			*p, _ = strconv.Atoi(text)
		case *int64:
			*p, _ = strconv.ParseInt(text, 10, 64)
		case *float64:
			*p, _ = strconv.ParseFloat(text, 64)
		case *time.Time:
			*p, _ = time.Parse(time.DateOnly, text)
		}
	}
	return q
}

// eachQueryValue calls yield with the values that differ from the defaults.
func eachQueryValue(q any, yield func(key, value string)) {
	v := reflect.ValueOf(q)
	for i, f := range queryFields(v.Type()) {
		var text string
		switch x := v.Field(i).Interface().(type) {
		case []string:
			for _, text := range x {
				if text = f.Clean(text); text != "" {
					yield(f.Key, text)
				}
			}
			continue
		case string:
			text = x
		case bool:
			text = strconv.FormatBool(x)
		case int:
			text = strconv.Itoa(x)
		case int64:
			text = strconv.FormatInt(x, 10)
		case float64:
			text = strconv.FormatFloat(x, 'g', -1, 64)
		case time.Time:
			text = x.Format(time.DateOnly)
		}
		if text = f.Clean(text); text != "" && text != f.Default {
			yield(f.Key, text)
		}
	}
}

// QueryValues returns the values of a page's Query that differ from the defaults,
// for code that takes url.Values, such as the Pagination of the UI kit.
func QueryValues(query any) url.Values {
	values := make(url.Values)
	eachQueryValue(query, values.Add)
	return values
}

// QueryLink adds the values of a page's Query that differ from the defaults to path.
// Generated links such as Path.InvoicesWith use it.
func QueryLink(path string, query any) string {
	if path == "" {
		return "" // a missing parameter
	}
	var b strings.Builder
	b.WriteString(path)
	sep := byte('?')
	eachQueryValue(query, func(key, value string) {
		b.WriteByte(sep)
		b.WriteString(url.QueryEscape(key))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(value))
		sep = '&'
	})
	return b.String()
}
