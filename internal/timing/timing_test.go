package timing

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRecorder(t *testing.T) {
	r := New()
	begin := r.start
	r.Add("load", "", begin.Add(-3*time.Millisecond))
	for range 5 {
		r.Add("query", "app/books.go:19", begin.Add(-2*time.Millisecond))
	}
	r.Add("query", "app/books.go:30", begin)
	r.Add("layout", "1", begin.Add(-4*time.Millisecond))
	_, took, spans := r.Finish()
	var got []string
	for _, s := range spans {
		got = append(got, s.Label())
	}
	if want := "layout 1|load|5x query app/books.go:19|query app/books.go:30"; strings.Join(got, "|") != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if q := spans[2]; q.Duration < 10*time.Millisecond || q.Start > -time.Millisecond || took <= 0 {
		t.Fatalf("five queries of 2 ms: %+v in %v", q, took)
	}
	r.Add("late", "", time.Now())
	if len(r.spans) != 4 {
		t.Fatal("a part was added after the end")
	}
}

func TestHeader(t *testing.T) {
	r := New()
	r.Add("render", "", r.start)
	r.Add("query", "app/books.go:19", r.start.Add(time.Microsecond))
	r.Add("pay \"now\" \\ \r\nX-Evil: 1, é;", "", r.start.Add(2*time.Microsecond))
	h := r.Header()
	for i, want := range []string{"total;dur=", "render;dur=", `query;desc="query app/books.go:19";dur=`, `app;desc="pay \"now\" \\ X-Evil: 1, ;";dur=`} {
		if part := strings.SplitN(h, ", ", 4)[i]; !strings.HasPrefix(part, want) {
			t.Errorf("part %d is %q, want %q", i, part, want)
		}
	}
	if len(r.spans) != 3 || r.done {
		t.Error("Header changed the recorder")
	}
}

func TestLimits(t *testing.T) {
	r := New()
	for i := range 10_000 {
		r.Add("part "+strconv.Itoa(i)+strings.Repeat("x", 100), "", r.start)
	}
	if h := r.Header(); len(r.spans) != maxSpans || len(h) > maxHeader || len(h) < maxHeader/2 || !strings.HasPrefix(h, "total;") {
		t.Fatalf("%d parts, header of %d bytes", len(r.spans), len(h))
	}
}

func TestNoRecorder(t *testing.T) {
	var r *Recorder
	ctx := context.Background()
	if n := testing.AllocsPerRun(100, func() {
		r = FromContext(ctx)
		r.Add("query", "", r.Now())
	}); n != 0 || r != nil || !r.Now().IsZero() {
		t.Fatalf("%v allocations", n)
	}
}

func TestConcurrent(t *testing.T) {
	r := New()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 100 {
				r.Add("query", strconv.Itoa(i%4), r.Now())
				_ = r.Header()
			}
		})
	}
	wg.Wait()
	if _, _, spans := r.Finish(); len(spans) != 4 || spans[0].Count != 200 {
		t.Fatalf("got %+v", spans)
	}
}

func TestPlace(t *testing.T) {
	if got := Caller(0); !strings.HasPrefix(got, "timing/timing_test.go:") {
		t.Fatal(got)
	}
}
