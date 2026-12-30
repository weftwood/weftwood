package route

import (
	"context"
	"maps"
	"net/http"
	"net/textproto"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/weftwood/weftwood/internal/timing"
)

type reqStateKey struct{}

type stateSnapshot struct {
	stage       int
	cookieLen   int
	header      http.Header
	headerSaved bool
	values      map[any]any
	valuesSaved bool
}

type reqState struct {
	context.Context
	r           *http.Request
	mu          sync.Mutex
	header      http.Header
	cookies     []string
	values      map[any]any
	snaps       []stateSnapshot
	late        atomic.Pointer[lateCollector]
	trace       atomic.Pointer[timing.Recorder]
	sendTiming  atomic.Bool
	liveConn    *liveConn
	stage       int32
	errorStatus int32
	inLayout    bool
	begun       bool // the headers have been written
	formMessage func(*http.Request, FormProblem) string
}

func (s *reqState) Value(key any) any {
	if key == (reqStateKey{}) {
		return s
	}
	if key == (timing.ContextKey{}) {
		return s.trace.Load()
	}
	return s.Context.Value(key)
}

func withState(r *http.Request) (*http.Request, *reqState) {
	s := &reqState{Context: r.Context()}
	s.r = r.WithContext(s)
	return s.r, s
}

func stateFromRequest(r *http.Request) *reqState {
	if r == nil {
		return nil
	}
	s, _ := r.Context().Value(reqStateKey{}).(*reqState)
	return s
}

func (s *reqState) beginStage() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stage++
	return int(s.stage)
}

func (s *reqState) setInLayout(v bool) {
	s.mu.Lock()
	s.inLayout = v
	s.mu.Unlock()
}

func (s *reqState) acquireLate() (*lateCollector, int, bool) {
	s.mu.Lock()
	c := s.late.Load()
	if c == nil {
		ctx := s.Context
		if rec := s.trace.Load(); rec != nil {
			ctx = context.WithValue(ctx, timing.ContextKey{}, rec)
		}
		c = newLateCollector(ctx)
		s.late.Store(c)
	}
	stage, inLayout := int(s.stage), s.inLayout
	s.mu.Unlock()
	return c, stage, inLayout
}

func (s *reqState) getLate() *lateCollector {
	return s.late.Load()
}

func (s *reqState) cancelFromStage(stageID int) {
	if c := s.getLate(); c != nil {
		c.cancelFromStage(stageID)
	}
}

func (s *reqState) cancelAllLate() {
	if c := s.getLate(); c != nil {
		c.cancelAll()
	}
}

func (s *reqState) hasCustomETagValue() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(headerValues(s.header, etagHeader)) > 0
}

// headerValues returns the values of a header with a canonical name, however the
// key is written: Header(r)["ETag"] skips the canonical form that Set gives it.
func headerValues(h http.Header, name string) []string {
	if vals, ok := h[name]; ok {
		return vals
	}
	for key, vals := range h {
		if textproto.CanonicalMIMEHeaderKey(key) == name {
			return vals
		}
	}
	return nil
}

func (s *reqState) hasSharedCacheControl() bool {
	s.mu.Lock()
	vals := headerValues(s.header, "Cache-Control")
	hasCookie := len(s.cookies) > 0 || len(headerValues(s.header, "Set-Cookie")) > 0
	s.mu.Unlock()
	return isSharedCacheControl(vals, hasCookie)
}

func (s *reqState) ensureSnapshotLocked() *stateSnapshot {
	if n := len(s.snaps); n > 0 && s.snaps[n-1].stage == int(s.stage) {
		return &s.snaps[n-1]
	}
	s.snaps = append(s.snaps, stateSnapshot{
		stage:     int(s.stage),
		cookieLen: len(s.cookies),
	})
	return &s.snaps[len(s.snaps)-1]
}

// rollbackTo discards all headers, cookies, and Key values written by stageID
// and any subsequent stages, preserving everything written by earlier stages.
func (s *reqState) rollbackTo(stageID int) {
	s.mu.Lock()
	idx := -1
	for i := range s.snaps {
		if s.snaps[i].stage >= stageID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		cookieLen := s.snaps[idx].cookieLen
		clear(s.cookies[cookieLen:])
		s.cookies = s.cookies[:cookieLen]

		for j := idx; j < len(s.snaps); j++ {
			if s.snaps[j].headerSaved {
				s.header = s.snaps[j].header
				break
			}
		}
		for j := idx; j < len(s.snaps); j++ {
			if s.snaps[j].valuesSaved {
				s.values = s.snaps[j].values
				break
			}
		}
		clear(s.snaps[idx:])
		s.snaps = s.snaps[:idx]
	}
	if stageID > 0 && stageID-1 < int(s.stage) {
		s.stage = int32(stageID - 1)
	}
	c := s.late.Load()
	s.mu.Unlock()
	c.cancelFromStage(stageID)
}

func (s *reqState) setErrorStatus(status int) {
	s.mu.Lock()
	s.errorStatus = int32(status)
	s.mu.Unlock()
}

func (s *reqState) apply(w http.ResponseWriter) {
	s.applyHeaders(w)
	applyCacheControl(w.Header(), noStoreHeader)
}

func (s *reqState) applyHeaders(w http.ResponseWriter) (customETag []string, hasCustomETag bool) {
	if s == nil {
		return nil, false
	}
	sendFlash(w.Header(), s.r)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.begun = true
	if len(s.header) == 0 && len(s.cookies) == 0 {
		return nil, false
	}
	dst := w.Header()
	for k, vals := range s.header {
		ck := textproto.CanonicalMIMEHeaderKey(k)
		switch ck {
		case "Content-Type", "Content-Length", "Location":
			continue
		case "Set-Cookie":
			dst[ck] = append(dst[ck], vals...)
		case etagHeader:
			cloned := slices.Clone(vals)
			dst[ck] = cloned
			customETag = cloned
			hasCustomETag = true
		default:
			dst[ck] = slices.Clone(vals)
		}
	}
	for _, c := range s.cookies {
		dst.Add("Set-Cookie", c)
	}
	return customETag, hasCustomETag
}

// Header returns the response header map accumulated for the current routed
// request. Changes made by a stage are kept when that stage completes or
// returns a control error (Redirect, NotFound, or Status), and discarded if
// that stage fails with an unexpected error or panic. Router-owned headers
// (Content-Type, Content-Length, Location) always win over values set here.
//
// Calling Header on a nil request or a request not handled by the router
// returns a fresh, discarded header map without panicking.
func Header(r *http.Request) http.Header {
	s := stateFromRequest(r)
	if s == nil {
		return make(http.Header)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.ensureSnapshotLocked()
	if !snap.headerSaved {
		snap.headerSaved = true
		snap.header = s.header.Clone()
	}
	if s.header == nil {
		s.header = make(http.Header)
	}
	return s.header
}

// SetCookie appends a Set-Cookie header to the current routed request.
// Cookies follow the same commit and rollback rules as Header. Calling
// SetCookie on a nil request, with a nil cookie, or on a request not handled
// by the router is a safe no-op.
func SetCookie(r *http.Request, cookie *http.Cookie) {
	if cookie == nil {
		return
	}
	s := stateFromRequest(r)
	if s == nil {
		return
	}
	v := cookie.String()
	if v == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureSnapshotLocked()
	s.cookies = append(s.cookies, v)
}

// ErrorStatus returns the HTTP status code being rendered inside a NotFound or
// Error boundary, or 0 outside a status boundary or for non-routed requests.
func ErrorStatus(r *http.Request) int {
	s := stateFromRequest(r)
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return int(s.errorStatus)
}

var nextKeyID atomic.Uint64

// Key identifies a typed per-request value shared from layouts to pages,
// actions, and status boundaries. Create distinct keys with NewKey.
type Key[T any] struct {
	id uint64
}

type zeroKey[T any] struct{}

// NewKey returns a unique typed key for per-request values.
func NewKey[T any]() Key[T] {
	return Key[T]{id: nextKeyID.Add(1)}
}

func (k Key[T]) mapKey() any {
	if k.id != 0 {
		return k.id
	}
	return zeroKey[T]{}
}

// Set stores v for the current routed request so descendant loaders, actions,
// and boundaries can read it with Get. Values follow the same commit and
// rollback rules as Header. Calling Set on a nil or non-routed request is a
// safe no-op.
func (k Key[T]) Set(r *http.Request, v T) {
	s := stateFromRequest(r)
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.ensureSnapshotLocked()
	if !snap.valuesSaved {
		snap.valuesSaved = true
		snap.values = maps.Clone(s.values)
	}
	if s.values == nil {
		s.values = make(map[any]any)
	}
	s.values[k.mapKey()] = v
}

// Get retrieves the value stored under k for the current routed request.
func (k Key[T]) Get(r *http.Request) (T, bool) {
	var zero T
	s := stateFromRequest(r)
	if s == nil {
		return zero, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		return zero, false
	}
	raw, ok := s.values[k.mapKey()]
	if !ok {
		return zero, false
	}
	if raw == nil {
		return zero, true
	}
	v, ok := raw.(T)
	return v, ok
}
