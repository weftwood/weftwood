package query

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/internal/timing"
)

type brokenDB struct{}

func (brokenDB) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("broken")
}

func (brokenDB) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, errors.New("broken")
}

var (
	timedQuery   = New[string]("SELECT secret FROM timed")
	timedCommand = NewCommand("DELETE FROM timed")
)

// A query that fails takes time too.
func TestTiming(t *testing.T) {
	rec := timing.New()
	ctx := context.WithValue(t.Context(), timing.ContextKey{}, rec)
	for range 3 {
		_, _ = timedQuery.All(ctx, brokenDB{}, "argument")
	}
	_, _ = timedQuery.One(ctx, brokenDB{})
	for range timedQuery.Each(ctx, brokenDB{}) {
	}
	_, _ = timedCommand.Run(ctx, brokenDB{})
	_, _ = All[string](ctx, brokenDB{}, "SELECT secret")
	_, _ = One[string](ctx, brokenDB{}, "SELECT secret")
	_, _ = timedQuery.All(context.Background(), brokenDB{})

	header := rec.Header()
	_, _, spans := rec.Finish()
	if len(spans) != 4 || spans[0].Count != 5 || spans[0].Detail != timedQuery.at || spans[1].Detail != timedCommand.at {
		t.Fatalf("got %+v", spans)
	}
	for _, s := range spans {
		if s.Name != "query" || !strings.HasPrefix(s.Detail, "query/timing_test.go:") {
			t.Errorf("got %+v", s)
		}
	}
	if strings.Contains(header, "secret") || strings.Contains(header, "argument") {
		t.Errorf("SQL or an argument in %s", header)
	}
}
