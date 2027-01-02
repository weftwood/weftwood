package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Tests that need a database are in internal/jobstest, a separate module that
// keeps the drivers out of this one.

func TestDefaultBackoff(t *testing.T) {
	var total time.Duration
	for attempt := 1; attempt < defaultMaxAttempts; attempt++ {
		want := time.Duration(attempt*attempt*attempt*attempt) * time.Second
		got := defaultBackoff(attempt)
		if got < want || got > want+want/10+1 {
			t.Errorf("attempt %d waits %v, want about %v", attempt, got, want)
		}
		total += want
	}
	if total < 30*time.Hour || total > 40*time.Hour {
		t.Errorf("all attempts span %v; the docs say a day and a half", total)
	}
	if got := defaultBackoff(1 << 40); got <= 0 {
		t.Errorf("backoff overflowed: %v", got)
	}
}

func TestSchedules(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name        string
		s           Schedule
		after, want string
	}{
		{"on the hour", Every(time.Hour), "2026-12-23T10:59:59Z", "2026-12-23T11:00:00Z"},
		{"strictly after", Every(time.Hour), "2026-12-23T11:00:00Z", "2026-12-23T12:00:00Z"},
		{"today", Daily(3, 30, time.UTC), "2026-12-23T03:29:59Z", "2026-12-23T03:30:00Z"},
		{"tomorrow", Daily(3, 30, time.UTC), "2026-12-23T03:30:00Z", "2026-12-24T03:30:00Z"},
		{"year end", Daily(0, 0, time.UTC), "2026-12-31T00:00:00Z", "2027-01-01T00:00:00Z"},
		{"winter time", Daily(3, 0, berlin), "2026-12-23T00:00:00Z", "2026-12-23T02:00:00Z"},
		{"summer time", Daily(3, 0, berlin), "2026-07-01T00:00:00Z", "2026-07-01T01:00:00Z"},
		{"skipped hour", Daily(2, 30, berlin), "2026-03-29T00:00:00Z", "2026-03-29T01:30:00Z"},
		{"after skipped hour", Daily(2, 30, berlin), "2026-03-29T01:30:00Z", "2026-03-30T00:30:00Z"},
		{"repeated hour", Daily(2, 30, berlin), "2026-10-24T12:00:00Z", "2026-10-25T01:30:00Z"},
		{"only once", Daily(2, 30, berlin), "2026-10-25T01:30:00Z", "2026-10-26T01:30:00Z"},
		{"weekly earlier today", Weekly(time.Wednesday, 3, 30, time.UTC), "2026-12-23T03:29:59Z", "2026-12-23T03:30:00Z"},
		{"weekly same day", Weekly(time.Wednesday, 3, 30, time.UTC), "2026-12-23T03:30:00Z", "2026-12-30T03:30:00Z"},
		{"weekly other day", Weekly(time.Monday, 0, 0, time.UTC), "2026-12-23T12:00:00Z", "2026-12-28T00:00:00Z"},
		{"weekly year end", Weekly(time.Sunday, 0, 0, time.UTC), "2026-12-31T12:00:00Z", "2027-01-03T00:00:00Z"},
		{"weekly summer time", Weekly(time.Sunday, 3, 0, berlin), "2026-07-01T00:00:00Z", "2026-07-05T01:00:00Z"},
		{"weekly skipped hour", Weekly(time.Sunday, 2, 30, berlin), "2026-03-28T23:00:00Z", "2026-03-29T01:30:00Z"},
		{"weekly after skipped hour", Weekly(time.Sunday, 2, 30, berlin), "2026-03-29T01:30:00Z", "2026-04-05T00:30:00Z"},
		{"weekly repeated hour", Weekly(time.Sunday, 2, 30, berlin), "2026-10-24T12:00:00Z", "2026-10-25T01:30:00Z"},
		{"weekly repeated hour once", Weekly(time.Sunday, 2, 30, berlin), "2026-10-25T01:30:00Z", "2026-11-01T01:30:00Z"},
		{"monthly earlier today", Monthly(23, 9, 0, time.UTC), "2026-12-23T08:59:59Z", "2026-12-23T09:00:00Z"},
		{"monthly exact match", Monthly(23, 9, 0, time.UTC), "2026-12-23T09:00:00Z", "2027-01-23T09:00:00Z"},
		{"monthly year end", Monthly(23, 9, 0, berlin), "2026-12-23T12:00:00Z", "2027-01-23T08:00:00Z"},
		{"monthly short month", Monthly(31, 9, 0, time.UTC), "2026-01-31T09:00:00Z", "2026-02-28T09:00:00Z"},
		{"monthly short month after", Monthly(31, 9, 0, time.UTC), "2026-02-28T09:00:00Z", "2026-03-31T09:00:00Z"},
		{"monthly long month", Monthly(31, 9, 0, time.UTC), "2026-03-31T09:00:00Z", "2026-04-30T09:00:00Z"},
		{"monthly next long month", Monthly(31, 9, 0, time.UTC), "2026-04-30T09:00:00Z", "2026-05-31T09:00:00Z"},
		{"monthly leap year", Monthly(31, 9, 0, time.UTC), "2028-01-31T09:00:00Z", "2028-02-29T09:00:00Z"},
		{"monthly no february 29", Monthly(29, 2, 30, berlin), "2026-01-30T00:00:00Z", "2026-02-28T01:30:00Z"},
		{"monthly across spring forward", Monthly(29, 2, 30, berlin), "2026-03-29T01:30:00Z", "2026-04-29T00:30:00Z"},
	} {
		if got := tc.s.Next(at(tc.after)); !got.Equal(at(tc.want)) {
			t.Errorf("%s: Next(%s) = %s, want %s", tc.name, tc.after, got.UTC().Format(time.RFC3339), tc.want)
		}
	}
}

func TestDialectSQL(t *testing.T) {
	const query = "UPDATE t SET a = ?, b = NOW + ? WHERE c = ?"
	if got := Postgres.sql(query); !strings.Contains(got, "a = $1,") || !strings.Contains(got, "+ $2 WHERE c = $3") || strings.Contains(got, "NOW") {
		t.Error(got)
	}
	if got := SQLite.sql(query); strings.Count(got, "?") != 3 || strings.Contains(got, "NOW") {
		t.Error(got)
	}
}

func TestErrorText(t *testing.T) {
	got := errorText(errors.New("a\x00b\xff" + strings.Repeat("é", maxErrorText)))
	if !utf8.ValidString(got) || strings.Contains(got, "\x00") || len(got) > maxErrorText || !strings.HasPrefix(got, "abé") {
		t.Errorf("%q", got[:10])
	}
}

func TestPermanent(t *testing.T) {
	err := fmt.Errorf("send: %w", Permanent(io.EOF))
	if !isPermanent(err) || !errors.Is(err, io.EOF) || isPermanent(io.EOF) || Permanent(nil) != nil {
		t.Error("Permanent is not recognized through wrapping")
	}
}

func TestIDsSortByTime(t *testing.T) {
	first := newID()
	time.Sleep(2 * time.Millisecond)
	if second := newID(); len(first) != 32 || first >= second {
		t.Errorf("%s, %s", first, second)
	}
}

func TestMisusePanics(t *testing.T) {
	kind := NewKind[int]("ok", KindOptions{})
	run := func(context.Context, int) error { return nil }
	q := &Queue{handlers: map[string]*handler{}}
	kind.Handle(q, run)
	kind.Schedule(q, Every(time.Hour), 1)
	started := &Queue{started: true}
	for name, f := range map[string]func(){
		"empty name":           func() { NewKind[int]("", KindOptions{}) },
		"bad name":             func() { NewKind[int]("a b", KindOptions{}) },
		"two handlers":         func() { kind.Handle(q, run) },
		"two schedules":        func() { kind.Schedule(q, Every(time.Hour), 1) },
		"late handler":         func() { kind.Handle(started, run) },
		"late schedule":        func() { kind.Schedule(started, Every(time.Hour), 1) },
		"start twice":          func() { started.Start() },
		"tiny interval":        func() { Every(time.Millisecond) },
		"bad daily time":       func() { Daily(24, 0, time.UTC) },
		"no time zone":         func() { Daily(1, 0, nil) },
		"bad weekday":          func() { Weekly(time.Weekday(-1), 1, 0, time.UTC) },
		"bad weekday high":     func() { Weekly(time.Weekday(7), 1, 0, time.UTC) },
		"bad weekly hour":      func() { Weekly(time.Monday, -1, 0, time.UTC) },
		"bad weekly hour2":     func() { Weekly(time.Monday, 24, 0, time.UTC) },
		"bad weekly min":       func() { Weekly(time.Monday, 1, -1, time.UTC) },
		"bad weekly min2":      func() { Weekly(time.Monday, 1, 60, time.UTC) },
		"weekly no zone":       func() { Weekly(time.Monday, 1, 0, nil) },
		"bad monthly day":      func() { Monthly(0, 1, 0, time.UTC) },
		"bad monthly day2":     func() { Monthly(32, 1, 0, time.UTC) },
		"bad monthly hour":     func() { Monthly(1, -1, 0, time.UTC) },
		"bad monthly hour2":    func() { Monthly(1, 24, 0, time.UTC) },
		"bad monthly min":      func() { Monthly(1, 1, -1, time.UTC) },
		"bad monthly min2":     func() { Monthly(1, 1, 60, time.UTC) },
		"monthly no zone":      func() { Monthly(1, 1, 0, nil) },
		"unmarshalable":        func() { NewKind[func()]("f", KindOptions{}).Schedule(&Queue{}, Every(time.Hour), nil) },
		"negative concurrency": func() { NewKind[int]("neg", KindOptions{Concurrency: -1}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s did not panic", name)
				}
			}()
			f()
		}()
	}
	if _, err := New(nil, Options{Dialect: SQLite}); err == nil {
		t.Error("New accepted a nil database")
	}
}

func TestCancelEmptyUniqueKey(t *testing.T) {
	kind := NewKind[int]("notify", KindOptions{})
	ok, err := kind.CancelUnique(t.Context(), nil, "")
	if ok {
		t.Error("CancelUnique with an empty key removed a job")
	}
	if err == nil || !strings.Contains(err.Error(), "jobs: cancel requires a unique key") {
		t.Errorf("CancelUnique error = %v", err)
	}
	if got := NewKind[int]("cap", KindOptions{Concurrency: 2}).opts.Concurrency; got != 2 {
		t.Errorf("Concurrency = %d, want 2", got)
	}
}

func TestClaimPlan(t *testing.T) {
	newQueue := func(specs ...struct {
		kind string
		cap  int
	}) (*Queue, map[string]int) {
		q := &Queue{handlers: map[string]*handler{}, inFlight: map[string]int{}}
		for _, s := range specs {
			var k Kind[int]
			if s.cap > 0 {
				k = NewKind[int](s.kind, KindOptions{Concurrency: s.cap})
			} else {
				k = NewKind[int](s.kind, KindOptions{})
			}
			k.Handle(q, func(context.Context, int) error { return nil })
		}
		return q, q.inFlight
	}
	for _, tc := range []struct {
		name  string
		specs []struct {
			kind string
			cap  int
		}
		inFlight  map[string]int
		free      int
		wantKinds []string
		wantLimit int
	}{
		{
			name: "all unlimited",
			specs: []struct {
				kind string
				cap  int
			}{{"a", 0}, {"b", 0}},
			free:      6,
			wantKinds: []string{"a", "b"},
			wantLimit: 6,
		},
		{
			name: "mixed unlimited and capped idle",
			specs: []struct {
				kind string
				cap  int
			}{{"a", 0}, {"b", 2}},
			inFlight:  map[string]int{"b": 0},
			free:      6,
			wantKinds: []string{"a", "b"},
			wantLimit: 2,
		},
		{
			name: "mixed one in flight",
			specs: []struct {
				kind string
				cap  int
			}{{"a", 0}, {"b", 2}},
			inFlight:  map[string]int{"b": 1},
			free:      6,
			wantKinds: []string{"a", "b"},
			wantLimit: 1,
		},
		{
			name: "capped full excluded",
			specs: []struct {
				kind string
				cap  int
			}{{"a", 0}, {"b", 2}},
			inFlight:  map[string]int{"b": 2},
			free:      6,
			wantKinds: []string{"a"},
			wantLimit: 6,
		},
		{
			name: "only capped full",
			specs: []struct {
				kind string
				cap  int
			}{{"b", 2}},
			inFlight: map[string]int{"b": 2},
			free:     6,
		},
		{
			name: "two capped kinds",
			specs: []struct {
				kind string
				cap  int
			}{{"a", 3}, {"b", 2}},
			inFlight:  map[string]int{"a": 0, "b": 1},
			free:      6,
			wantKinds: []string{"a", "b"},
			wantLimit: 1,
		},
		{
			name: "no free slots",
			specs: []struct {
				kind string
				cap  int
			}{{"a", 0}},
			free: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, inFlight := newQueue(tc.specs...)
			for kind, n := range tc.inFlight {
				inFlight[kind] = n
			}
			kinds, limit := q.claimPlan(tc.free)
			if !slices.Equal(kinds, tc.wantKinds) {
				t.Errorf("kinds = %v, want %v", kinds, tc.wantKinds)
			}
			if limit != tc.wantLimit {
				t.Errorf("limit = %d, want %d", limit, tc.wantLimit)
			}
		})
	}
}
