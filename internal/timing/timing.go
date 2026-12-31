// Package timing records how long the parts of a request take. It lets the route
// and query packages share a recorder without importing each other.
package timing

import (
	"cmp"
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxSpans  = 128  // different parts in one request
	maxHeader = 4096 // bytes; proxies refuse a response with very large headers
)

// ContextKey is the key of the *Recorder in a context.
type ContextKey struct{}

// A Span is one part of a request, or all parts with the same name and detail.
type Span struct {
	Name     string
	Detail   string
	Start    time.Duration
	Duration time.Duration
	Count    int
}

// Label describes the span in a few words.
func (s Span) Label() string {
	label := s.Name
	if s.Detail != "" {
		label += " " + s.Detail
	}
	if s.Count > 1 {
		label = strconv.Itoa(s.Count) + "x " + label
	}
	return label
}

// A Recorder collects the spans of one request. A nil Recorder does nothing.
// Parts that run at the same time can use it.
type Recorder struct {
	start time.Time
	last  atomic.Int64 // what elapsed returned last
	mu    sync.Mutex
	spans []Span
	done  bool
}

// New returns a Recorder for a request that starts now.
func New() *Recorder {
	return &Recorder{start: time.Now(), spans: make([]Span, 0, 8)}
}

// FromContext returns the Recorder of ctx, or nil.
func FromContext(ctx context.Context) *Recorder {
	r, _ := ctx.Value(ContextKey{}).(*Recorder)
	return r
}

// elapsed returns the time since the start. Each call returns a later time than
// the one before, also if the clock did not move: on Windows it moves in steps of
// about half a millisecond, and the order of the parts would be lost.
func (r *Recorder) elapsed() time.Duration {
	now := int64(time.Since(r.start))
	for {
		last := r.last.Load()
		now = max(now, last+1)
		if r.last.CompareAndSwap(last, now) {
			return time.Duration(now)
		}
	}
}

// Now returns the time at which a part starts, for Add. No two calls return the
// same time. It does not look at the clock without a Recorder.
func (r *Recorder) Now() time.Time {
	if r == nil {
		return time.Time{}
	}
	return r.start.Add(r.elapsed())
}

// Add records a part that started at the given time and ends now.
func (r *Recorder) Add(name, detail string, started time.Time) {
	if r == nil {
		return
	}
	begin := started.Sub(r.start)
	took := max(0, r.elapsed()-begin)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return
	}
	for i := range r.spans {
		if s := &r.spans[i]; s.Detail == detail && s.Name == name {
			s.Start = min(s.Start, begin)
			s.Duration += took
			s.Count++
			return
		}
	}
	if len(r.spans) < maxSpans {
		r.spans = append(r.spans, Span{name, detail, begin, took, 1})
	}
}

// Finish returns the parts in the order in which they started. Parts that end
// later are left out.
func (r *Recorder) Finish() (start time.Time, took time.Duration, spans []Span) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	sortByStart(r.spans)
	return r.start, r.elapsed(), r.spans
}

func sortByStart(spans []Span) {
	slices.SortStableFunc(spans, func(a, b Span) int { return cmp.Compare(a.Start, b.Start) })
}

// Header returns the parts that have ended as a Server-Timing header. The total
// comes first, so that it is there when the header has no room for all parts.
func (r *Recorder) Header() string {
	r.mu.Lock()
	spans := slices.Clone(r.spans)
	r.mu.Unlock()
	sortByStart(spans)
	out := appendMetric(nil, "total", "", r.elapsed())
	var metric []byte
	for _, s := range spans {
		name, label := s.Name, s.Label()
		if !isToken(name) {
			name = "app"
		}
		if label == name {
			label = ""
		}
		metric = appendMetric(metric[:0], name, label, s.Duration)
		if len(out)+len(", ")+len(metric) > maxHeader {
			break
		}
		out = append(append(out, ", "...), metric...)
	}
	return string(out)
}

func appendMetric(b []byte, name, desc string, took time.Duration) []byte {
	b = append(b, name...)
	if desc != "" {
		b = append(b, `;desc="`...)
		for _, c := range []byte(desc) {
			if c < ' ' || c > '~' {
				continue // not allowed in a header
			}
			if c == '"' || c == '\\' {
				b = append(b, '\\')
			}
			b = append(b, c)
		}
		b = append(b, '"')
	}
	b = append(b, ";dur="...)
	return strconv.AppendFloat(b, float64(took)/float64(time.Millisecond), 'f', 2, 64)
}

// isToken reports whether s can be the name of a metric.
func isToken(s string) bool {
	return s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.") == ""
}

// Caller returns the place of a call, such as "app/page.weft:12". A skip of 0 is
// the function that calls Caller.
func Caller(skip int) string {
	_, file, line, _ := runtime.Caller(skip + 1)
	return Place(file, line)
}

// Place shortens the name of a file to its last folder.
func Place(file string, line int) string {
	return filepath.Base(filepath.Dir(file)) + "/" + filepath.Base(file) + ":" + strconv.Itoa(line)
}
