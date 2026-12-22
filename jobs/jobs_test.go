package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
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
		"empty name":     func() { NewKind[int]("", KindOptions{}) },
		"bad name":       func() { NewKind[int]("a b", KindOptions{}) },
		"two handlers":   func() { kind.Handle(q, run) },
		"two schedules":  func() { kind.Schedule(q, Every(time.Hour), 1) },
		"late handler":   func() { kind.Handle(started, run) },
		"late schedule":  func() { kind.Schedule(started, Every(time.Hour), 1) },
		"start twice":    func() { started.Start() },
		"tiny interval":  func() { Every(time.Millisecond) },
		"bad daily time": func() { Daily(24, 0, time.UTC) },
		"no time zone":   func() { Daily(1, 0, nil) },
		"unmarshalable":  func() { NewKind[func()]("f", KindOptions{}).Schedule(&Queue{}, Every(time.Hour), nil) },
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
