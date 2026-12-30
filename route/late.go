package route

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/weftwood/weftwood/internal/timing"
)

const (
	lateGraceDefault   = 20 * time.Millisecond
	streamWriteDefault = 2 * time.Minute
)

// Package-level hooks so tests can exercise timeouts without long sleeps.
var (
	lateGrace          = lateGraceDefault
	streamWriteTimeout = streamWriteDefault
)

// Later holds the result of asynchronous work started by Go.
// The zero value renders the failed block of an await.
type Later[T any] struct {
	box *lateBox[T]
}

type lateBox[T any] struct {
	node lateNode
	val  T
}

type lateNode struct {
	collector *lateCollector
	done      chan struct{}
	stageCtx  context.Context
	err       error
	reported  bool
}

func (n *lateNode) isDone() bool {
	select {
	case <-n.done:
		return true
	default:
		return false
	}
}

type pendingSlot struct {
	id         string
	node       *lateNode
	body       func(io.Writer) error
	failed     func(io.Writer) error
	start, end int
}

type lateCollector struct {
	origCtx context.Context
	wake    chan struct{}

	mu      sync.Mutex
	wg      sync.WaitGroup
	closed  bool
	cancels map[int]context.CancelFunc
	ctxs    map[int]context.Context
	layout  []*lateNode

	// Request-goroutine-only state during rendering, splicing, and streaming.
	rt         *router
	r          *http.Request
	activeBuf  *bytes.Buffer
	collecting bool
	blocking   bool
	prefix     string
	seq        int
	pending    []pendingSlot
}

func newLateCollector(origCtx context.Context) *lateCollector {
	return &lateCollector{
		origCtx: origCtx,
		wake:    make(chan struct{}, 1),
	}
}

func (c *lateCollector) stageContextLocked(stageID int) context.Context {
	if ctx := c.ctxs[stageID]; ctx != nil {
		return ctx
	}
	if c.ctxs == nil {
		c.ctxs = make(map[int]context.Context)
		c.cancels = make(map[int]context.CancelFunc)
	}
	ctx, cancel := context.WithCancel(c.origCtx)
	c.ctxs[stageID] = ctx
	c.cancels[stageID] = cancel
	return ctx
}

func (c *lateCollector) cancelFromStage(stageID int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	for id, cancel := range c.cancels {
		if id >= stageID {
			cancel()
			delete(c.cancels, id)
			delete(c.ctxs, id)
		}
	}
	c.mu.Unlock()
}

func (c *lateCollector) cancelAll() {
	if c == nil {
		return
	}
	c.mu.Lock()
	for id, cancel := range c.cancels {
		cancel()
		delete(c.cancels, id)
		delete(c.ctxs, id)
	}
	c.mu.Unlock()
}

func (c *lateCollector) finish() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	for id, cancel := range c.cancels {
		cancel()
		delete(c.cancels, id)
		delete(c.ctxs, id)
	}
	c.mu.Unlock()
	c.wg.Wait()
}

func (c *lateCollector) waitLayout() {
	if c == nil {
		return
	}
	c.mu.Lock()
	nodes := append([]*lateNode(nil), c.layout...)
	c.mu.Unlock()
	for _, n := range nodes {
		<-n.done
	}
}

// wait blocks until late work settles or the timer fires. It returns false when
// the client is gone. After an app's own deadline it keeps waiting, because the
// late functions then return and their failed blocks are shown.
func (c *lateCollector) wait(timer <-chan time.Time) bool {
	done := c.origCtx.Done()
	if c.origCtx.Err() == context.DeadlineExceeded {
		done = nil
	}
	select {
	case <-c.wake:
	case <-timer:
	case <-done:
		return c.origCtx.Err() != context.Canceled
	}
	return true
}

func (c *lateCollector) nextID() string {
	if c.prefix == "" {
		var b [4]byte
		_, _ = rand.Read(b[:])
		c.prefix = hex.EncodeToString(b[:])
	}
	c.seq++
	return "w:" + c.prefix + "-" + strconv.Itoa(c.seq) + "-"
}

func (c *lateCollector) reportFailure(n *lateNode) {
	if n.reported || n.err == nil {
		return
	}
	n.reported = true
	if c.rt == nil || c.r == nil {
		return
	}
	// A client that left or a stage the router cancelled is not a server error.
	// A deadline set by the app is.
	if errors.Is(n.err, context.Canceled) && n.stageCtx.Err() == context.Canceled {
		return
	}
	c.rt.reportError(c.r, http.StatusInternalServerError, n.err)
}

// Go starts fn in a goroutine and returns a Later handle to await in markup.
// The context passed to fn is derived from the request context without access
// to response headers or cookies, and is cancelled when the request ends or
// becomes a redirect or error page.
func Go[T any](r *http.Request, fn func(context.Context) (T, error)) Later[T] {
	box := &lateBox[T]{
		node: lateNode{done: make(chan struct{})},
	}
	s := stateFromRequest(r)
	if s == nil {
		ctx := context.Background()
		if r != nil {
			ctx = r.Context()
		}
		box.node.stageCtx = ctx
		go runLate(box, ctx, fn, nil, nil, "")
		return Later[T]{box: box}
	}
	rec, at := s.trace.Load(), ""
	if rec != nil {
		at = timing.Caller(1)
	}
	c, stageID, fromLayout := s.acquireLate()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		box.node.err = context.Canceled
		close(box.node.done)
		return Later[T]{box: box}
	}
	ctx := c.stageContextLocked(stageID)
	box.node.collector = c
	box.node.stageCtx = ctx
	if fromLayout {
		c.layout = append(c.layout, &box.node)
	}
	c.wg.Add(1)
	c.mu.Unlock()
	go runLate(box, ctx, fn, c, rec, at)
	return Later[T]{box: box}
}

func runLate[T any](box *lateBox[T], ctx context.Context, fn func(context.Context) (T, error), c *lateCollector, rec *timing.Recorder, at string) {
	started := rec.Now()
	defer func() {
		if value := recover(); value != nil {
			box.node.err = &PanicError{where: "late", Value: value, Stack: debug.Stack()}
		}
		rec.Add("late", at, started)
		close(box.node.done)
		if c != nil {
			select {
			case c.wake <- struct{}{}:
			default:
			}
			c.wg.Done()
		}
	}()
	if fn == nil {
		box.node.err = errors.New("route.Go: nil function")
		return
	}
	val, err := fn(ctx)
	if err != nil {
		box.node.err = err
		return
	}
	box.val = val
}

// Await renders a Later value inside a compiled .weft component.
func Await[T any](w io.Writer, l Later[T], body, pending, failed func(io.Writer) error) error {
	if l.box == nil {
		if failed != nil {
			return failed(w)
		}
		return nil
	}
	n := &l.box.node
	c := n.collector
	if c == nil {
		<-n.done
		if n.err != nil {
			if failed != nil {
				return failed(w)
			}
			return nil
		}
		return body(w)
	}
	live := c.r.Context().Value(reqStateKey{}).(*reqState).live()
	name := live.next()
	body, pending, failed = live.in(name, body), live.in(name+"p", pending), live.in(name, failed)
	if n.isDone() {
		if n.err != nil {
			c.reportFailure(n)
			if failed != nil {
				return failed(w)
			}
			return nil
		}
		return body(w)
	}
	if c.blocking || !c.collecting || w != c.activeBuf {
		<-n.done
		if n.err != nil {
			c.reportFailure(n)
			if failed != nil {
				return failed(w)
			}
			return nil
		}
		return body(w)
	}
	id := c.nextID()
	// Register before rendering pending, so that slots stay in document order
	// when pending contains an await of its own.
	index := len(c.pending)
	c.pending = append(c.pending, pendingSlot{
		id:     id,
		node:   n,
		body:   body,
		failed: failed,
		start:  c.activeBuf.Len(),
	})
	if _, err := io.WriteString(w, "<?start name=\""+id+"\">"); err != nil {
		return err
	}
	if pending != nil {
		if err := pending(w); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, "<?end name=\""+id+"\">"); err != nil {
		return err
	}
	c.pending[index].end = c.activeBuf.Len()
	return nil
}

// AwaitValue reads the settled value of l inside an Await body callback.
// Outside a settled Later, it returns the zero value of T.
func AwaitValue[T any](l Later[T]) T {
	var zero T
	if l.box == nil {
		return zero
	}
	select {
	case <-l.box.node.done:
		if l.box.node.err != nil {
			return zero
		}
		return l.box.val
	default:
		return zero
	}
}

func (req *request) finishLate() {
	if c := req.state.getLate(); c != nil {
		c.finish()
	}
}

func (req *request) canStream(w http.ResponseWriter, c *lateCollector, status int) bool {
	if status != http.StatusOK || req.r.Method != http.MethodGet {
		return false
	}
	if req.r.URL.Query().Get("weft-late") == "wait" {
		return false
	}
	// Nothing before the end of the head may change after this.
	if end := req.document.headEnd; end < 0 || c.pending[0].start < end || !canFlush(w) {
		return false
	}
	if _, ok := waitRefreshURL(req.r.URL); !ok {
		return false
	}
	if req.state.hasCustomETagValue() || req.state.hasSharedCacheControl() {
		return false
	}
	return true
}

func canFlush(w http.ResponseWriter) bool {
	for {
		if sw, ok := w.(*secureResponseWriter); ok {
			w = sw.ResponseWriter
			continue
		}
		switch t := w.(type) {
		case interface{ FlushError() error }:
			return true
		case http.Flusher:
			return true
		case interface{ Unwrap() http.ResponseWriter }:
			w = t.Unwrap()
		default:
			return false
		}
	}
}

func waitRefreshURL(u *url.URL) (string, bool) {
	if u == nil || (u.Scheme == "" && u.Host != "") {
		return "", false
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") ||
		strings.ContainsAny(u.Path, "\\\r\n'\"") || strings.ContainsAny(path, "\\\r\n'\"") {
		return "", false
	}
	q := u.Query()
	q.Set("weft-late", "wait")
	return path + "?" + q.Encode(), true
}

func (rt *router) writeOrStream(req *request, w http.ResponseWriter, endpoint *Endpoint, status int) {
	c := req.state.getLate()
	if c == nil || len(c.pending) == 0 {
		req.write(w, status)
		return
	}
	if !req.canStream(w, c, status) {
		if err := req.spliceSlots(c, false); err != nil {
			status = rt.handleError(req, w, err)
			if status == 0 {
				return
			}
			status = rt.renderStatus(req, endpoint, status)
		}
		req.write(w, status)
		return
	}

	// Wait up to lateGrace for all pending values so fast pages produce a
	// normal buffered response with ETag, 304, and Content-Length.
	deadline := time.Now().Add(lateGrace)
	for len(c.pending) > 0 {
		if allSlotsSettled(c.pending) {
			if err := req.spliceSlots(c, true); err != nil {
				status = rt.handleError(req, w, err)
				if status == 0 {
					return
				}
				status = rt.renderStatus(req, endpoint, status)
				req.write(w, status)
				return
			}
			continue
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		if !c.wait(time.After(rem)) {
			return
		}
	}

	// Splice any slots that settled during the grace period before streaming.
	if anySlotSettled(c.pending) {
		if err := req.spliceSlots(c, true); err != nil {
			status = rt.handleError(req, w, err)
			if status == 0 {
				return
			}
			status = rt.renderStatus(req, endpoint, status)
			req.write(w, status)
			return
		}
	}

	if len(c.pending) == 0 {
		req.write(w, status)
		return
	}
	if req.r.Header.Get("Weft-Nav") == "prefetch" {
		// Holding a prefetch open would make the click wait for the slow parts.
		// Without a page to keep, the click makes its own request and streams.
		w.Header()["Cache-Control"] = noStoreHeader
		req.sending(w.Header(), http.StatusNoContent)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	req.stream(w, c)
}

func allSlotsSettled(slots []pendingSlot) bool {
	for i := range slots {
		if !slots[i].node.isDone() {
			return false
		}
	}
	return true
}

func anySlotSettled(slots []pendingSlot) bool {
	for i := range slots {
		if slots[i].node.isDone() {
			return true
		}
	}
	return false
}

func (req *request) spliceSlots(c *lateCollector, onlySettled bool) error {
	slots := c.pending
	c.pending = nil

	orig := req.buf.Bytes()
	var out bytes.Buffer
	out.Grow(len(orig))
	var remaining []pendingSlot
	pos := 0

	for _, slot := range slots {
		if slot.start < pos {
			continue // inside the pending markup of a slot already handled
		}
		if onlySettled && !slot.node.isDone() {
			out.Write(orig[pos:slot.start])
			newStart := out.Len()
			out.Write(orig[slot.start:slot.end])
			slot.start, slot.end = newStart, out.Len()
			remaining = append(remaining, slot)
			pos = slot.end
			continue
		}
		if !slot.node.isDone() {
			<-slot.node.done
		}
		out.Write(orig[pos:slot.start])
		c.activeBuf = &out
		c.collecting = onlySettled
		c.blocking = !onlySettled
		if err := renderSlotSafe(c, slot, &out); err != nil {
			return err
		}
		if len(c.pending) > 0 {
			remaining = append(remaining, c.pending...)
			c.pending = nil
		}
		pos = slot.end
	}
	out.Write(orig[pos:])
	req.buf.Reset()
	_, _ = req.buf.Write(out.Bytes())
	c.pending = remaining
	return nil
}

func renderSlotSafe(c *lateCollector, slot pendingSlot, w io.Writer) (err error) {
	defer func() {
		if value := recover(); value != nil {
			if value == http.ErrAbortHandler {
				panic(value)
			}
			err = &PanicError{where: "component", Value: value, Stack: debug.Stack()}
		}
	}()
	if slot.node.err != nil {
		c.reportFailure(slot.node)
		if slot.failed != nil {
			return slot.failed(w)
		}
		return nil
	}
	return slot.body(w)
}

// Safari shows nothing, and runs no module scripts, until a loading page has more
// than 200 characters of text. This text takes no space, so a short shell appears
// at once. The late module removes it. The element also ends the shell.
var shellEnd = `<weft-late shell><svg aria-hidden="true" display="block" width="0" height="0"><text>` +
	strings.Repeat("\u200b", 256) + `</text></svg></weft-late>`

var streamGzipWriters = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return zw
}}

func (req *request) stream(w http.ResponseWriter, c *lateCollector) {
	refreshURL, ok := waitRefreshURL(req.r.URL)
	if !ok {
		return
	}
	var headInject strings.Builder
	headInject.WriteString(`<noscript><meta http-equiv="refresh" content="0;url=`)
	headInject.WriteString(html.EscapeString(refreshURL))
	headInject.WriteString(`"></noscript>`)
	if req.document.opts != nil && req.document.opts.Assets != nil {
		_, preloads, scripts := req.document.opts.Assets.Resolve(nil, []string{LateEntry})
		head := req.buf.Bytes()[:req.document.headEnd]
		for _, url := range preloads {
			if url = html.EscapeString(url); !bytes.Contains(head, []byte(url)) {
				headInject.WriteString(`<link rel="modulepreload" href="` + url + `">`)
			}
		}
		for _, url := range scripts {
			headInject.WriteString(`<script type="module" async src="` + html.EscapeString(url) + `"></script>`)
		}
	}

	req.state.applyHeaders(w)
	header := w.Header()
	req.showFlash(header)
	applyCacheControl(header, privateNoCacheHeader)
	header.Del(etagHeader)
	header.Del("Content-Length")
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("X-Accel-Buffering", "no")
	header.Set("Weft-Late", "1")

	gzipped := req.negotiateStreamGzip(header)
	if gzipped {
		header.Set("Content-Encoding", "gzip")
	}

	rc := http.NewResponseController(w)
	var out io.Writer = w
	var zw *gzip.Writer
	if gzipped {
		zw = streamGzipWriters.Get().(*gzip.Writer)
		zw.Reset(w)
		out = zw
		defer func() {
			zw.Reset(io.Discard)
			streamGzipWriters.Put(zw)
		}()
	}

	if req.hasCurrent {
		req.markCurrent(req.buf)
	}
	b := req.buf.Bytes()
	headEnd := req.document.headEnd
	bodyClose := lastClosingBody(b)
	if bodyClose < headEnd {
		bodyClose = -1
	}
	var tail []byte

	writeAndFlush := func(fn func() error) error {
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		if err := fn(); err != nil {
			return err
		}
		if zw != nil {
			if err := zw.Flush(); err != nil {
				return err
			}
		}
		if err := rc.Flush(); err != nil {
			return err
		}
		// Clear the deadline while waiting for legitimately slow sections.
		_ = rc.SetWriteDeadline(time.Time{})
		return nil
	}

	if err := writeAndFlush(func() error {
		req.sending(w.Header(), http.StatusOK)
		w.WriteHeader(http.StatusOK)
		if _, err := out.Write(b[:headEnd]); err != nil {
			return err
		}
		if _, err := io.WriteString(out, headInject.String()); err != nil {
			return err
		}
		if bodyClose >= 0 {
			if _, err := out.Write(b[headEnd:bodyClose]); err != nil {
				return err
			}
			tail = b[bodyClose:]
		} else {
			if _, err := out.Write(b[headEnd:]); err != nil {
				return err
			}
		}
		_, err := io.WriteString(out, shellEnd)
		return err
	}); err != nil {
		return
	}

	var chunk bytes.Buffer
	c.activeBuf = &chunk
	c.collecting = true
	c.blocking = false

	for len(c.pending) > 0 {
		idx := -1
		for i := range c.pending {
			if c.pending[i].node.isDone() {
				idx = i
				break
			}
		}
		if idx < 0 {
			if !c.wait(nil) {
				return
			}
			continue
		}
		slot := c.pending[idx]
		c.pending = append(c.pending[:idx], c.pending[idx+1:]...)

		chunk.Reset()
		mark := `<weft-late for="` + slot.id + `"></weft-late>`
		chunk.WriteString(mark + `<template for="` + slot.id + `">`)
		contentStart := chunk.Len()
		prevPending := len(c.pending)
		if err := renderSlotSafe(c, slot, &chunk); err != nil {
			if c.rt != nil && c.r != nil && c.origCtx.Err() == nil {
				c.rt.reportError(c.r, http.StatusInternalServerError, err)
			}
			chunk.Truncate(contentStart)
			c.pending = c.pending[:prevPending]
			if slot.failed != nil {
				if ferr := renderFailedSafe(slot.failed, &chunk); ferr != nil {
					if c.rt != nil && c.r != nil && c.origCtx.Err() == nil {
						c.rt.reportError(c.r, http.StatusInternalServerError, ferr)
					}
					chunk.Truncate(contentStart)
					c.pending = c.pending[:prevPending]
				}
			}
		}
		chunk.WriteString(`</template>` + mark)
		if req.hasCurrent {
			req.markCurrent(&chunk)
		}

		if err := writeAndFlush(func() error {
			_, err := out.Write(chunk.Bytes())
			return err
		}); err != nil {
			return
		}
	}

	_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
	if len(tail) > 0 {
		if _, err := out.Write(tail); err != nil {
			return
		}
	}
	if zw != nil {
		if err := zw.Close(); err != nil {
			return
		}
	}
	_ = rc.Flush()
	_ = rc.SetWriteDeadline(time.Time{})
}

func renderFailedSafe(fn func(io.Writer) error, w io.Writer) (err error) {
	defer func() {
		if value := recover(); value != nil {
			if value == http.ErrAbortHandler {
				panic(value)
			}
			err = &PanicError{where: "component", Value: value, Stack: debug.Stack()}
		}
	}()
	return fn(w)
}

func lastClosingBody(b []byte) int {
	const target = "</body>"
	n := len(target)
	for i := len(b) - n; i >= 0; i-- {
		if b[i] == '<' && b[i+1] == '/' && b[i+6] == '>' &&
			(b[i+2] == 'b' || b[i+2] == 'B') &&
			(b[i+3] == 'o' || b[i+3] == 'O') &&
			(b[i+4] == 'd' || b[i+4] == 'D') &&
			(b[i+5] == 'y' || b[i+5] == 'Y') {
			return i
		}
	}
	return -1
}
