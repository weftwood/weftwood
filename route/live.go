package route

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/weftwood/weftwood/internal/timing"
	"github.com/weftwood/weftwood/serve"
)

// liveHeader is on the requests of the live module. Its value lists the live
// blocks on the page, each as "id:hash". Another site cannot send it: a header
// of its own needs permission from this one.
const liveHeader = "Weft-Live"

// liveParam keeps caches from answering such a request with the page. Its value
// is "stream", or "once" to end the answer after what has changed until now.
const liveParam = "weft-live"

// Package-level hooks so tests can exercise the timing without long sleeps.
var (
	// Browsers take a connection without a sign of life for 50 seconds as lost.
	// Proxies close one after 60 or 100.
	liveHeartbeat = 20 * time.Second
	// A new connection runs the layouts again, so this is how long someone who
	// has signed out, or may no longer see the page, can still get changes.
	liveLifetime = 5 * time.Minute
	// Changes that follow each other faster than this are shown together.
	liveGap         = 100 * time.Millisecond
	liveLoadTimeout = 30 * time.Second
	liveRetry       = time.Second
)

var liveOpen, liveClose = []byte("<!--w:v:"), []byte("<!--/w:v:")

const liveWriteTimeout = 20 * time.Second

// LiveSource loads the data of live blocks and tells the pages that show it when
// it has changed. Make one with NewLive.
type LiveSource[K comparable, T any] struct {
	name string
	load func(context.Context, K) (T, error)

	mu     sync.Mutex
	topics map[K]*liveTopic[T]
}

// NewLive returns a source of live data. Declare it once, as a variable of the
// package:
//
//	var Bids = route.NewLive("bids", func(ctx context.Context, auction string) (Bid, error) {
//		return store.HighestBid(ctx, auction)
//	})
//
// The name tells sources apart and must stay the same between versions of the app.
//
// After a change, load runs once for each key, however many pages show it. It
// gets everything that the data depends on in the key, and its context holds no
// values of a request. So data for one person needs that person in the key.
func NewLive[K comparable, T any](name string, load func(context.Context, K) (T, error)) *LiveSource[K, T] {
	if load == nil {
		panic("route: NewLive needs a function")
	}
	s := &LiveSource[K, T]{name: name, load: load, topics: make(map[K]*liveTopic[T])}
	relay.Lock()
	defer relay.Unlock()
	// Tests make many sources that nothing uses for long.
	kept := slices.DeleteFunc(relay.sources[name], func(old liveRelay) bool { return !old.used() })
	source := weak.Make(s)
	relay.sources[name] = append(kept, liveRelay{
		used: func() bool { return source.Value() != nil },
		changed: func(data string) error {
			var key K
			if err := json.Unmarshal([]byte(data), &key); err != nil {
				return err
			}
			if s := source.Value(); s != nil {
				s.changed(key)
			}
			return nil
		},
	})
	return s
}

// liveRelay passes changes in other processes on to a source.
type liveRelay struct {
	used    func() bool
	changed func(key string) error
}

// relay tells the other processes of the app about changes.
var relay = struct {
	sync.RWMutex
	process string
	send    func(message string)
	sources map[string][]liveRelay
}{process: rand.Text(), sources: make(map[string][]liveRelay)}

// RelayLive has send called with a short message for every change that this
// process tells a LiveSource about. An app that runs in several processes passes
// it to the others, which call LiveChanged with it, for example with NOTIFY and
// LISTEN in PostgreSQL. Changed returns after send does.
//
// Call it once, before the server starts. The keys of all sources must then be
// values that encoding/json can encode and decode.
func RelayLive(send func(message string)) {
	relay.Lock()
	defer relay.Unlock()
	relay.send = send
}

// LiveChanged updates the pages of this process after a change in another one. It
// takes a message from RelayLive, and ignores those that this process has sent.
func LiveChanged(message string) error {
	process, rest, _ := strings.Cut(message, " ")
	name, key, ok := strings.Cut(rest, " ")
	if !ok {
		return errors.New("route: LiveChanged needs a message from RelayLive")
	}
	relay.RLock()
	defer relay.RUnlock()
	if process == relay.process {
		return nil
	}
	name, err := url.QueryUnescape(name)
	if err != nil {
		return fmt.Errorf("route: LiveChanged: %w", err)
	}
	for _, source := range relay.sources[name] { // none while a new version is being rolled out
		if err := source.changed(key); err != nil {
			return fmt.Errorf("route: LiveChanged: the key of %q: %w", name, err)
		}
	}
	return nil
}

// Live is a value from a LiveSource. A live block in markup shows it and keeps it
// up to date.
type Live[T any] struct {
	value T
	name  string
	conn  *liveConn
	topic *liveTopic[T] // nil when the response is an ordinary page
	seq   int
}

// Value returns the value at the time of the request.
func (l Live[T]) Value() T { return l.value }

type liveTopic[T any] struct {
	mu       sync.Mutex
	watchers map[*liveConn]struct{}
	value    T
	err      error // of the last load
	seq      int   // counts the loads
	good     int   // the seq of value
	changed  bool
	loading  bool
}

// Get loads the value for a page. Call it in load, or in a function started with
// Go.
func (s *LiveSource[K, T]) Get(r *http.Request, key K) (Live[T], error) {
	l := Live[T]{name: s.name + "\x00" + fmt.Sprintf("%#v", key)}
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	if state := stateFromRequest(r); state != nil {
		l.conn = state.live()
		if l.conn.wake != nil {
			// Before loading, so that no change falls between the two.
			l.topic, l.seq = s.watch(key, l.conn)
		}
	}
	var err error
	l.value, err = s.fetch(ctx, key)
	return l, err
}

// plainContext hides the values of a request, except its timing.
type plainContext struct{ context.Context }

func (c plainContext) Value(key any) any {
	if key == (timing.ContextKey{}) {
		return c.Context.Value(key)
	}
	return nil
}

func (s *LiveSource[K, T]) fetch(ctx context.Context, key K) (value T, err error) {
	return s.load(plainContext{ctx}, key)
}

func (s *LiveSource[K, T]) watch(key K, c *liveConn) (*liveTopic[T], int) {
	if key != key { // NaN, which a map never finds again
		return nil, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.topics[key]
	if t == nil {
		t = &liveTopic[T]{watchers: make(map[*liveConn]struct{})}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.watchers[c]; !ok && c.onClose(func() { s.leave(key, t, c) }) {
		t.watchers[c] = struct{}{}
		s.topics[key] = t
	}
	return t, t.seq
}

func (s *LiveSource[K, T]) leave(key K, t *liveTopic[T], c *liveConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.watchers, c)
	if len(t.watchers) == 0 && s.topics[key] == t {
		delete(s.topics, key)
	}
}

// Changed updates the pages that show the value of a key. Call it after every
// change of the data, once the change can be read: after a transaction has been
// committed, not in it. It returns at once, and costs next to nothing when no
// page shows the value.
func (s *LiveSource[K, T]) Changed(key K) {
	s.changed(key)
	relay.RLock()
	send, process := relay.send, relay.process
	relay.RUnlock()
	if send != nil {
		data, err := json.Marshal(key)
		if err != nil {
			panic(fmt.Sprintf("route: the key of the live source %q: %v", s.name, err))
		}
		send(process + " " + url.QueryEscape(s.name) + " " + string(data))
	}
}

func (s *LiveSource[K, T]) changed(key K) {
	s.mu.Lock()
	t := s.topics[key]
	s.mu.Unlock()
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.changed = true
	if !t.loading {
		t.loading = true
		go s.reload(key, t)
	}
}

// reload loads the value until it is newer than the last change.
func (s *LiveSource[K, T]) reload(key K, t *liveTopic[T]) {
	retry := liveRetry
	for {
		t.mu.Lock()
		if !t.changed || len(t.watchers) == 0 {
			t.loading = false
			t.mu.Unlock()
			return
		}
		t.changed = false
		t.mu.Unlock()

		value, err := s.safeFetch(key)

		t.mu.Lock()
		t.err = err
		t.seq++
		if err == nil {
			t.value, t.good = value, t.seq
		}
		var report func(error)
		for c := range t.watchers {
			report = c.report
			select {
			case c.wake <- struct{}{}:
			default: // It has yet to look at an earlier change, and will see this one.
			}
		}
		wait := liveGap
		if err != nil && !isControlError(err) {
			t.changed = true
			wait, retry = retry, min(2*retry, 30*time.Second)
		} else {
			retry = liveRetry
		}
		t.mu.Unlock()
		if err != nil && report != nil && !isControlError(err) {
			report(err) // once, though every page waits for this value
		}
		time.Sleep(wait)
	}
}

func (s *LiveSource[K, T]) safeFetch(key K) (value T, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = &PanicError{where: "live", Value: value, Stack: debug.Stack()}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), liveLoadTimeout)
	defer cancel()
	return s.fetch(ctx, key)
}

// LiveValue returns the newest value of l, for the code of a live block.
func LiveValue[T any](l Live[T]) T {
	if l.topic != nil {
		l.topic.mu.Lock()
		defer l.topic.mu.Unlock()
		if l.topic.good > l.seq {
			return l.topic.value
		}
	}
	return l.value
}

// gone returns the error of a load since Get that asks for another page, as
// NotFound does once the thing on the page has been deleted.
func (l Live[T]) gone() error {
	if l.topic == nil {
		return nil
	}
	l.topic.mu.Lock()
	defer l.topic.mu.Unlock()
	if err := l.topic.err; err != nil && l.topic.seq > l.seq && isControlError(err) {
		return err
	}
	return nil
}

// liveConn is the part of a request that has to do with live blocks. An ordinary
// page only marks its blocks. The answer to a live request has the same page
// rendered, but keeps the blocks, and sends those that change.
type liveConn struct {
	wake chan struct{} // nil for an ordinary page

	mu     sync.Mutex
	closed bool
	leave  []func()
	report func(error)

	// Request-goroutine-only state.
	blocks []*liveBlock
	seen   map[string]int
	open   bool // a block is being rendered
	late   lateScope
}

// lateScope names the await block that is being rendered. The late sections of a
// page are rendered as they get ready, and for a live request in order, so the ID
// of a live block counts only those of the same section.
type lateScope struct {
	name   string
	awaits int // in it so far
}

// next names the await block that comes now.
func (c *liveConn) next() string {
	c.late.awaits++
	return c.late.name + strconv.Itoa(c.late.awaits) + "."
}

// in makes a part of an await block render in a scope of its own, also when that
// is after the rest of the page.
func (c *liveConn) in(name string, part func(io.Writer) error) func(io.Writer) error {
	if part == nil {
		return nil
	}
	open := c.open
	return func(w io.Writer) error {
		outer, outerOpen := c.late, c.open
		c.late, c.open = lateScope{name: name}, open
		defer func() { c.late, c.open = outer, outerOpen }()
		return part(w)
	}
}

type liveBlock struct {
	id, hash string
	render   func(io.Writer) error
}

// live returns the live blocks of a request.
func (s *reqState) live() *liveConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.liveConn == nil {
		s.liveConn = &liveConn{}
	}
	return s.liveConn
}

// restartLive forgets the blocks of a page that will not be sent.
func (s *reqState) restartLive() {
	s.mu.Lock()
	c := s.liveConn
	s.mu.Unlock()
	if c != nil {
		c.blocks, c.seen, c.open, c.late = nil, nil, false, lateScope{}
	}
}

func (c *liveConn) onClose(fn func()) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed { // by the end of the request that a goroutine of its own outlived
		return false
	}
	c.leave = append(c.leave, fn)
	return true
}

func (c *liveConn) close() {
	c.mu.Lock()
	c.closed = true
	leave := c.leave
	c.leave = nil
	c.mu.Unlock()
	for _, fn := range leave {
		fn()
	}
}

// LiveBlock renders a live block of a compiled .weft component. The place tells
// apart the blocks that show the same value.
func LiveBlock[T any](w io.Writer, l Live[T], place string, body func(io.Writer) error) error {
	c := l.conn
	if c == nil || c.open {
		// Inside another block, whose content is replaced as a whole.
		if err := l.gone(); err != nil {
			return err
		}
		return body(w)
	}
	sum := sha256.Sum256([]byte(place + "\x00" + c.late.name + "\x00" + l.name))
	id := hex.EncodeToString(sum[:6])
	if c.seen == nil {
		c.seen = make(map[string]int)
	}
	c.seen[id]++
	if n := c.seen[id]; n > 1 {
		id += "-" + strconv.Itoa(n)
	}
	block := &liveBlock{id: id, render: func(w io.Writer) error {
		if err := l.gone(); err != nil {
			return err
		}
		c.open = true
		defer func() { c.open = false }()
		return body(w)
	}}
	if c.wake != nil {
		c.blocks = append(c.blocks, block)
	}
	if _, err := io.WriteString(w, string(liveOpen)+id+"-->"); err != nil {
		return err
	}
	// The hash goes after the content, which is then written only once.
	if buf, ok := w.(*bytes.Buffer); ok {
		start := buf.Len()
		if err := block.render(w); err != nil {
			return err
		}
		block.hash = liveHash(buf.Bytes()[start:])
	} else {
		var buf bytes.Buffer
		if err := block.render(&buf); err != nil {
			return err
		}
		block.hash = liveHash(buf.Bytes())
		if _, err := w.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, string(liveClose)+id+":"+block.hash+"-->")
	return err
}

func liveHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func isLiveRequest(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get(liveHeader) != ""
}

// hasLiveAddress reports whether a request without the header is to the address
// of a live request. A cache must not keep the page for it.
func hasLiveAddress(r *http.Request) bool {
	return strings.Contains(r.URL.RawQuery, liveParam+"=")
}

// withoutLiveParam returns the request as the page got it, since the page may
// show its own address.
func withoutLiveParam(r *http.Request) (_ *http.Request, once bool) {
	var kept []string
	for part := range strings.SplitSeq(r.URL.RawQuery, "&") {
		if value, ok := strings.CutPrefix(part, liveParam+"="); ok {
			once = value == "once"
		} else if part != "" {
			kept = append(kept, part)
		}
	}
	u := *r.URL
	u.RawQuery = strings.Join(kept, "&")
	r = r.WithContext(r.Context())
	r.URL, r.RequestURI = &u, u.RequestURI()
	return r, once
}

// serveLive answers with the live blocks of a page: first those that differ from
// what the browser has, and then each one that changes. It renders the page as a
// reload would, so its layouts decide who may see it.
func (rt *router) serveLive(w http.ResponseWriter, r *http.Request, endpoint *Endpoint, unmatched bool) {
	has := make(map[string]string)
	for part := range strings.SplitSeq(r.Header.Get(liveHeader), ",") {
		if id, hash, ok := strings.Cut(strings.TrimSpace(part), ":"); ok {
			has[id] = hash
		}
	}
	r, once := withoutLiveParam(r)

	var req request
	rb := buffers.Get().(*renderBuf)
	req.init(rt, r, rb)
	req.noStream = true
	pattern := endpoint.Pattern
	if unmatched {
		pattern = ""
	}
	req.startTrace(pattern)
	defer func() {
		req.finishLate()
		req.finishTrace()
	}()
	c := req.state.live()
	c.wake = make(chan struct{}, 1)
	c.report = func(err error) { rt.reportError(req.r, http.StatusInternalServerError, err) }
	defer c.close()

	status := http.StatusOK
	if unmatched {
		status = http.StatusNotFound
	} else if err := req.attempt(endpoint.Layouts, endpoint.Page); err != nil {
		var target redirect
		if errors.As(err, &target) && isControlError(err) {
			status = http.StatusNoContent // The browser stays where it is.
		} else {
			status = rt.handleError(&req, w, err)
		}
	}
	if status >= 400 {
		status = rt.renderStatus(&req, endpoint, status)
	}
	if status != http.StatusOK && status != http.StatusUnprocessableEntity {
		req.hasCurrent = false
	}
	req.buf, req.document.buf = nil, nil // Blocks have a buffer of their own.
	releaseBuffer(rb)

	h := w.Header()
	req.state.applyHeaders(w)
	h.Del(etagHeader)
	h.Del("Vary")
	h["Cache-Control"] = []string{"private, no-cache, no-store, no-transform"}
	if status >= 500 {
		req.sending(h, status)
		w.WriteHeader(status) // The browser tries again.
		return
	}
	if len(c.blocks) == 0 || status == http.StatusNoContent {
		req.sending(h, http.StatusNoContent)
		w.WriteHeader(http.StatusNoContent) // Nothing to wait for.
		return
	}
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("X-Accel-Buffering", "no")
	req.sending(h, http.StatusOK)
	req.finishTrace() // The connection stays open for minutes.

	rc := http.NewResponseController(w)
	send := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
		if _, err := w.Write(b); err != nil {
			return false
		}
		if err := rc.Flush(); err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}

	// The first bytes tell the browser that nothing on the way holds them back.
	var out bytes.Buffer
	out.WriteString(":\n\n")
	for _, b := range c.blocks {
		if has[b.id] != b.hash {
			b.hash = "" // so that the next look sends it
		}
	}
	if !rt.writeChanges(&req, c, &out) || !send(out.Bytes()) || once {
		return
	}

	beat := time.NewTicker(liveHeartbeat)
	defer beat.Stop()
	// Not all at the same time.
	end := time.NewTimer(liveLifetime + mathrand.N(liveLifetime/5))
	defer end.Stop()
	draining := serve.Draining(r.Context())
	for {
		out.Reset()
		select {
		case <-c.wake:
			more := rt.writeChanges(&req, c, &out)
			if out.Len() > 0 && !send(out.Bytes()) || !more {
				return
			}
		case <-beat.C:
			if !send([]byte(":\n\n")) {
				return
			}
		case <-end.C:
			return
		case <-draining:
			return
		case <-r.Context().Done():
			return
		}
	}
}

// writeChanges renders the blocks and writes those that are not as before. It
// returns false when the browser has to ask again, since there may be another
// page now.
func (rt *router) writeChanges(req *request, c *liveConn, out *bytes.Buffer) bool {
	var html bytes.Buffer
	for _, b := range c.blocks {
		html.Reset()
		if err := renderLiveSafe(b, &html); err != nil {
			if isControlError(err) {
				return false
			}
			// The page keeps what it shows.
			rt.reportError(req.r, http.StatusInternalServerError, err)
			continue
		}
		hash := liveHash(html.Bytes())
		if hash == b.hash {
			continue
		}
		b.hash = hash
		if req.hasCurrent {
			req.markCurrent(&html)
		}
		out.WriteString("data: ")
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		_ = enc.Encode([3]string{b.id, hash, html.String()}) // ends the line
		out.WriteByte('\n')
	}
	return true
}

func renderLiveSafe(b *liveBlock, w io.Writer) (err error) {
	defer func() {
		if value := recover(); value != nil {
			if value == http.ErrAbortHandler {
				panic(value)
			}
			err = &PanicError{where: "component", Value: value, Stack: debug.Stack()}
		}
	}()
	return b.render(w)
}
