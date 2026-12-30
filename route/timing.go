package route

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/weftwood/weftwood/internal/timing"
)

// slowRequest is how long a request can take before weft dev mentions it.
const slowRequest = 200 * time.Millisecond

// Trace says how long the parts of a request took. See Options.OnTrace.
type Trace struct {
	Pattern  string // such as "/books/{id}"; empty if no page matched
	Status   int
	Start    time.Time
	Duration time.Duration
	Spans    []Span // in the order in which they started
}

// Span is one part of a request. Parts can contain others, such as the queries
// of a loader, and can run at the same time as others, as with Go.
type Span struct {
	// Name is "layout", "load" (a page), "action", "call" (a server function),
	// "handler" (a route.weft file), "query", "late" (see Go), "render" or
	// "gzip", or the name given to Time.
	Name string
	// Detail tells parts with the same name apart: the place in the code for a
	// query or a late value, and a number for a layout, from the outside in. It
	// never has SQL or arguments.
	Detail string
	// Start is the time since the start of the request.
	Start time.Duration
	// Duration is the sum for a part that ran more than once.
	Duration time.Duration
	// Count is how often the part ran. A query with a high count is often one
	// that a loop runs for each row of another query.
	Count int
}

// SendTiming adds a Server-Timing header to the response, which browsers show in
// their developer tools. The header has times and names of source files, so call
// SendTiming only for people who may see them, such as administrators. No shared
// cache stores the response.
//
// Without Options.OnTrace, the times start at this call.
func SendTiming(r *http.Request) {
	s := stateFromRequest(r)
	if s == nil {
		return
	}
	s.trace.CompareAndSwap(nil, timing.New())
	s.sendTiming.Store(true)
}

// Time measures a part of a request, such as a call to a payment provider, until
// the function it returns is called:
//
//	defer route.Time(ctx, "payment")()
//
// The context is that of the request or the one Go passes on. Without OnTrace or
// SendTiming, Time does nothing.
func Time(ctx context.Context, name string) (stop func()) {
	rec := timing.FromContext(ctx)
	if rec == nil {
		return func() {}
	}
	started := time.Now()
	return func() { rec.Add(name, "", started) }
}

func (req *request) startTrace(pattern string) {
	req.pattern = pattern
	if req.rt.dev || req.rt.opts.OnTrace != nil {
		req.state.trace.Store(timing.New())
	}
}

// sending is called when the headers of the response are complete.
func (req *request) sending(h http.Header, status int) {
	req.status = status
	send := req.state.sendTiming.Load()
	if !send && !req.rt.dev {
		return
	}
	if send && isSharedCacheControl(h["Cache-Control"], false) {
		h["Cache-Control"] = privateNoCacheHeader
	}
	h.Add("Server-Timing", req.state.trace.Load().Header())
}

func (req *request) finishTrace() {
	rec := req.state.trace.Load()
	if rec == nil || req.traced || req.rt.opts.OnTrace == nil && !req.rt.dev {
		return
	}
	req.traced = true
	start, took, spans := rec.Finish()
	if req.rt.dev && took >= slowRequest {
		fmt.Fprintln(os.Stderr, slowLine(req.r, took, spans))
	}
	if req.rt.opts.OnTrace != nil {
		t := Trace{req.pattern, req.status, start, took, make([]Span, len(spans))}
		for i, s := range spans {
			t.Spans[i] = Span(s)
		}
		req.rt.opts.OnTrace(req.r, t)
	}
}

// slowLine names the three parts that took longest.
func slowLine(r *http.Request, took time.Duration, spans []timing.Span) string {
	slices.SortStableFunc(spans, func(a, b timing.Span) int { return cmp.Compare(b.Duration, a.Duration) })
	var parts []string
	for _, s := range spans[:min(3, len(spans))] {
		parts = append(parts, fmt.Sprintf("%s %d ms", s.Label(), s.Duration.Milliseconds()))
	}
	return fmt.Sprintf("slow: %s %s took %d ms (%s)", r.Method, r.URL.Path, took.Milliseconds(), strings.Join(parts, ", "))
}
