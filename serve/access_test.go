package serve

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

const accessMsg = "http request"

// record is one slog.Record captured by recordHandler.
type record struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// recordHandler is a thread-safe slog.Handler that records every record with
// its level, message, and attributes as strings. It can also mirror records
// through a JSON handler so tests can check the formatted output.
type recordHandler struct {
	mu      sync.Mutex
	records []record
	json    []byte
	jsonH   *slog.JSONHandler
}

func newRecordHandler() *recordHandler {
	h := &recordHandler{}
	h.jsonH = slog.NewJSONHandler(jsonSink{h}, nil)
	return h
}

type jsonSink struct{ h *recordHandler }

func (s jsonSink) Write(p []byte) (int, error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.json = append(s.h.json, p...)
	return len(p), nil
}

func (h *recordHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordHandler) Handle(_ context.Context, r slog.Record) error {
	rec := record{level: r.Level, msg: r.Message, attrs: make(map[string]string)}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, rec)
	jsonH := h.jsonH
	h.mu.Unlock()
	if jsonH != nil {
		_ = jsonH.Handle(context.Background(), r)
	}
	return nil
}

func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordHandler) WithGroup(string) slog.Handler      { return h }

// access returns the recorded "http request" records in order.
func (h *recordHandler) access() []record {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []record
	for _, rec := range h.records {
		if rec.msg == accessMsg {
			out = append(out, rec)
		}
	}
	return out
}

func (h *recordHandler) jsonText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.json)
}

// awaitAccess waits until n "http request" records are in the handler.
func awaitAccess(t *testing.T, h *recordHandler, n int) []record {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if recs := h.access(); len(recs) >= n {
			return recs
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d %q records, got %d", n, accessMsg, len(h.access()))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func isHexID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// checkAccessRecord verifies the standard access log fields on rec and
// returns the request_id.
func checkAccessRecord(t *testing.T, rec record, method, path string, status int, bytes int64, level slog.Level) string {
	t.Helper()
	if rec.msg != accessMsg {
		t.Errorf("msg = %q, want %q", rec.msg, accessMsg)
	}
	if rec.level != level {
		t.Errorf("level = %v, want %v", rec.level, level)
	}
	if got := rec.attrs["method"]; got != method {
		t.Errorf("method = %q, want %q", got, method)
	}
	if got := rec.attrs["path"]; got != path {
		t.Errorf("path = %q, want %q", got, path)
	}
	if got := rec.attrs["status"]; got != fmt.Sprint(status) {
		t.Errorf("status = %q, want %d", got, status)
	}
	if got := rec.attrs["bytes"]; got != fmt.Sprint(bytes) {
		t.Errorf("bytes = %q, want %d", got, bytes)
	}
	dur, err := time.ParseDuration(rec.attrs["duration"])
	if err != nil || dur < 0 {
		t.Errorf("duration = %q (err %v), want >= 0", rec.attrs["duration"], err)
	}
	if got := rec.attrs["remote"]; got != "127.0.0.1" {
		t.Errorf("remote = %q, want 127.0.0.1", got)
	}
	id := rec.attrs["request_id"]
	if !isHexID(id) {
		t.Errorf("request_id = %q, want 32 hex chars", id)
	}
	return id
}

func TestAccessLogBasicsAndLevels(t *testing.T) {
	h := newRecordHandler()
	ids := make(chan string, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		ids <- RequestID(r.Context())
		_, _ = w.Write([]byte("hi"))
	})
	mux.HandleFunc("/nocontent", func(w http.ResponseWriter, r *http.Request) {
		ids <- RequestID(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/notfound", func(w http.ResponseWriter, r *http.Request) {
		ids <- RequestID(r.Context())
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) {
		ids <- RequestID(r.Context())
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {
		ids <- RequestID(r.Context())
	})
	s := start(t, mux.ServeHTTP, Options{
		AccessLog: true, LivePath: "/livez", ReadyPath: "/readyz", Logger: slog.New(h),
	})

	// Health probes answer 200 but must not log access records.
	for _, path := range []string{"/livez", "/readyz"} {
		res, err := http.Get(s.url + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || string(body) != "ok\n" {
			t.Errorf("%s = %d %q, want 200 %q", path, res.StatusCode, body, "ok\n")
		}
	}
	if recs := h.access(); len(recs) != 0 {
		t.Errorf("probes produced %d %q records, want 0", len(recs), accessMsg)
	}

	tests := []struct {
		path   string
		status int
		bytes  int64
		level  slog.Level
	}{
		{"/ok", 200, 2, slog.LevelInfo},
		{"/nocontent", 204, 0, slog.LevelInfo},
		{"/notfound", 404, 0, slog.LevelWarn},
		{"/boom", 500, 0, slog.LevelError},
		{"/empty", 200, 0, slog.LevelInfo},
	}
	for i, tc := range tests {
		res, err := http.Get(s.url + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Errorf("%s status = %d, want %d", tc.path, res.StatusCode, tc.status)
		}
		wantBody := ""
		if tc.path == "/ok" {
			wantBody = "hi"
		}
		if string(body) != wantBody {
			t.Errorf("%s body = %q, want %q", tc.path, body, wantBody)
		}
		ctxID := <-ids
		recs := awaitAccess(t, h, i+1)
		if len(recs) != i+1 {
			t.Fatalf("%s: got %d %q records, want %d", tc.path, len(recs), accessMsg, i+1)
		}
		recID := checkAccessRecord(t, recs[i], "GET", tc.path, tc.status, tc.bytes, tc.level)
		if !isHexID(recID) {
			t.Errorf("%s request_id = %q, want 32 hex chars", tc.path, recID)
		}
		if ctxID != recID {
			t.Errorf("%s handler RequestID = %q, logged %q", tc.path, ctxID, recID)
		}
		if got := res.Header.Get("X-Request-Id"); got != recID {
			t.Errorf("%s X-Request-Id = %q, logged %q", tc.path, got, recID)
		}
	}

	if RequestID(context.Background()) != "" {
		t.Error(`RequestID(context.Background()) != ""`)
	}
}

func TestAccessLogStripsQueryTokens(t *testing.T) {
	h := newRecordHandler()
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}, Options{AccessLog: true, Logger: slog.New(h)})

	const secret = "SUPER_SECRET_TOKEN"
	res, err := http.Get(s.url + "/reset-password?token=" + secret + "&email=a@b.com")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	recs := awaitAccess(t, h, 1)
	rec := recs[0]
	if got := rec.attrs["path"]; got != "/reset-password" {
		t.Errorf("path = %q, want %q", got, "/reset-password")
	}
	for key, val := range rec.attrs {
		if strings.Contains(val, secret) || strings.Contains(val, "token=") {
			t.Errorf("attribute %s=%q leaks the query string", key, val)
		}
	}
	for key, val := range rec.attrs {
		if key != "msg" && key != "method" && key != "path" && key != "status" &&
			key != "bytes" && key != "duration" && key != "request_id" && key != "remote" {
			t.Errorf("unexpected attribute %s=%q", key, val)
		}
	}
	if out := h.jsonText(); strings.Contains(out, secret) || strings.Contains(out, "token=") {
		t.Errorf("formatted JSON output leaks the query string: %s", out)
	}
}

func TestAccessLogRequestIDTrust(t *testing.T) {
	t.Run("untrusted_header_ignored", func(t *testing.T) {
		h := newRecordHandler()
		ids := make(chan string, 1)
		s := start(t, func(w http.ResponseWriter, r *http.Request) {
			ids <- RequestID(r.Context())
			_, _ = w.Write([]byte("ok"))
		}, Options{AccessLog: true, Logger: slog.New(h)})
		req, err := http.NewRequest("GET", s.url+"/x", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Request-Id", "client-spoofed-123")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		headerID := res.Header.Get("X-Request-Id")
		res.Body.Close()
		ctxID := <-ids
		rec := awaitAccess(t, h, 1)[0]
		loggedID := rec.attrs["request_id"]
		if ctxID == "client-spoofed-123" || headerID == "client-spoofed-123" || loggedID == "client-spoofed-123" {
			t.Error("the spoofed X-Request-Id was accepted")
		}
		if !isHexID(ctxID) || !isHexID(headerID) || !isHexID(loggedID) {
			t.Errorf("ids = handler %q, header %q, logged %q, want 32 hex chars", ctxID, headerID, loggedID)
		}
		if ctxID != headerID || ctxID != loggedID {
			t.Errorf("ids differ: handler %q, header %q, logged %q", ctxID, headerID, loggedID)
		}
	})

	t.Run("trusted_valid", func(t *testing.T) {
		h := newRecordHandler()
		ids := make(chan string, 1)
		const want = "req-abc_123:45.6"
		s := start(t, func(w http.ResponseWriter, r *http.Request) {
			ids <- RequestID(r.Context())
			_, _ = w.Write([]byte("ok"))
		}, Options{AccessLog: true, TrustRequestID: true, Logger: slog.New(h)})
		req, err := http.NewRequest("GET", s.url+"/x", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Request-Id", want)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		headerID := res.Header.Get("X-Request-Id")
		res.Body.Close()
		ctxID := <-ids
		loggedID := awaitAccess(t, h, 1)[0].attrs["request_id"]
		if ctxID != want || headerID != want || loggedID != want {
			t.Errorf("valid trusted id %q not kept: handler %q, header %q, logged %q", want, ctxID, headerID, loggedID)
		}
	})

	// Invalid headers go through newRequestHandler directly with httptest,
	// because the Go HTTP client and server reject some of them on the wire.
	t.Run("trusted_invalid", func(t *testing.T) {
		bad := []string{
			"bad id with space",
			"bad\r\nid",
			"bad\x00id",
			strings.Repeat("a", 129),
			"bad/slash",
		}
		for _, id := range bad {
			h := newRecordHandler()
			ids := make(chan string, 1)
			next := newRequestHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ids <- RequestID(r.Context())
				_, _ = w.Write([]byte("ok"))
			}), Options{AccessLog: true, TrustRequestID: true}, slog.New(h))
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "http://example.com/x", nil)
			r.Header.Set("X-Request-Id", id)
			next.ServeHTTP(w, r)
			ctxID := <-ids
			loggedID := awaitAccess(t, h, 1)[0].attrs["request_id"]
			headerID := w.Header().Get("X-Request-Id")
			if ctxID == id || headerID == id || loggedID == id {
				t.Errorf("invalid id %q was accepted", id)
			}
			if !isHexID(ctxID) || ctxID != headerID || ctxID != loggedID {
				t.Errorf("invalid id %q: handler %q, header %q, logged %q, want one fresh 32-char hex id",
					id, ctxID, headerID, loggedID)
			}
		}
	})
}

func TestAccessLogEarlyHints103(t *testing.T) {
	h := newRecordHandler()
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Link", "</app.css>; rel=preload; as=style")
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("hello"))
	}, Options{AccessLog: true, Logger: slog.New(h)})

	got1xx := make(chan textproto.MIMEHeader, 1)
	trace := &httptrace.ClientTrace{
		Got1xxResponse: func(code int, header textproto.MIMEHeader) error {
			if code == http.StatusEarlyHints {
				got1xx <- header
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), trace),
		"GET", s.url+"/hints", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()

	select {
	case hdr := <-got1xx:
		if hdr.Get("Link") != "</app.css>; rel=preload; as=style" {
			t.Errorf("103 Link = %q", hdr.Get("Link"))
		}
		if got := hdr.Get("X-Request-Id"); got != "" {
			t.Errorf("103 leaked X-Request-Id %q", got)
		}
		if len(hdr) != 1 {
			t.Errorf("103 headers = %v, want only Link", hdr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client never saw the 103 response")
	}
	if res.StatusCode != http.StatusCreated {
		t.Errorf("final status = %d, want 201", res.StatusCode)
	}
	if !isHexID(res.Header.Get("X-Request-Id")) {
		t.Errorf("final X-Request-Id = %q, want 32 hex chars", res.Header.Get("X-Request-Id"))
	}
	if string(body) != "hello" {
		t.Errorf("body = %q, want %q", body, "hello")
	}
	recs := awaitAccess(t, h, 1)
	if len(recs) != 1 {
		t.Fatalf("got %d %q records, want 1", len(recs), accessMsg)
	}
	rec := recs[0]
	checkAccessRecord(t, rec, "GET", "/hints", 201, 5, slog.LevelInfo)
	if rec.attrs["request_id"] != res.Header.Get("X-Request-Id") {
		t.Errorf("logged request_id %q != header %q", rec.attrs["request_id"], res.Header.Get("X-Request-Id"))
	}
}

func TestAccessLogStreamingFlushAndReadFrom(t *testing.T) {
	t.Run("flush", func(t *testing.T) {
		h := newRecordHandler()
		release := make(chan struct{})
		s := start(t, func(w http.ResponseWriter, r *http.Request) {
			rc := http.NewResponseController(w)
			if err := rc.Flush(); err != nil { // exercises FlushError/Unwrap + implicit 200
				t.Errorf("Flush: %v", err)
			}
			_, _ = w.Write([]byte("chunk-1;"))
			_ = rc.Flush()
			select {
			case <-release:
			case <-time.After(5 * time.Second):
				t.Error("client never read the first chunk")
			}
			_, _ = w.Write([]byte("chunk-2"))
		}, Options{AccessLog: true, Logger: slog.New(h)})

		res, err := http.Get(s.url + "/stream")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		br := bufio.NewReader(res.Body)
		line, err := br.ReadString(';')
		if err != nil {
			t.Fatal(err)
		}
		if line != "chunk-1;" {
			t.Errorf("first chunk = %q, want %q", line, "chunk-1;")
		}
		// The handler is still blocked; let it finish and read the rest.
		close(release)
		rest, err := io.ReadAll(br)
		if err != nil {
			t.Fatal(err)
		}
		if string(rest) != "chunk-2" {
			t.Errorf("rest = %q, want %q", rest, "chunk-2")
		}
		rec := awaitAccess(t, h, 1)[0]
		checkAccessRecord(t, rec, "GET", "/stream", 200, int64(len("chunk-1;chunk-2")), slog.LevelInfo)
	})

	t.Run("readfrom", func(t *testing.T) {
		h := newRecordHandler()
		s := start(t, func(w http.ResponseWriter, r *http.Request) {
			n, err := io.Copy(w, strings.NewReader("streamed-body"))
			if err != nil {
				t.Errorf("Copy: %v", err)
			}
			if n != 13 {
				t.Errorf("Copy = %d bytes", n)
			}
		}, Options{AccessLog: true, Logger: slog.New(h)})
		res, err := http.Get(s.url + "/rf")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != "streamed-body" {
			t.Errorf("body = %q", body)
		}
		rec := awaitAccess(t, h, 1)[0]
		checkAccessRecord(t, rec, "GET", "/rf", 200, 13, slog.LevelInfo)
	})
}

func TestAccessLogHijack(t *testing.T) {
	h := newRecordHandler()
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("Hijack: %v", err)
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\n\r\n")
		_ = rw.Flush()
	}, Options{AccessLog: true, Logger: slog.New(h)})

	conn, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(conn, "GET /upgrade HTTP/1.1\r\nHost: x\r\n\r\n")
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, &http.Request{Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Errorf("status = %d, want 101", res.StatusCode)
	}
	rec := awaitAccess(t, h, 1)[0]
	checkAccessRecord(t, rec, "GET", "/upgrade", 101, 0, slog.LevelInfo)
}

func TestAccessLogPanic(t *testing.T) {
	t.Run("before_headers", func(t *testing.T) {
		h := newRecordHandler()
		s := start(t, func(w http.ResponseWriter, r *http.Request) {
			panic(errors.New("boom"))
		}, Options{AccessLog: true, Logger: slog.New(h)})
		if res, err := http.Get(s.url + "/panic"); err == nil {
			res.Body.Close()
		}
		recs := awaitAccess(t, h, 1)
		if len(recs) != 1 {
			t.Fatalf("got %d %q records, want 1", len(recs), accessMsg)
		}
		rec := recs[0]
		if rec.level != slog.LevelError {
			t.Errorf("level = %v, want %v", rec.level, slog.LevelError)
		}
		if rec.attrs["status"] != "500" || rec.attrs["bytes"] != "0" || rec.attrs["panicked"] != "true" {
			t.Errorf("record = %+v, want status 500, bytes 0, panicked true", rec.attrs)
		}
		if !isHexID(rec.attrs["request_id"]) {
			t.Errorf("request_id = %q, want 32 hex chars", rec.attrs["request_id"])
		}
	})

	t.Run("after_partial_write", func(t *testing.T) {
		h := newRecordHandler()
		s := start(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("partial"))
			panic(errors.New("boom"))
		}, Options{AccessLog: true, Logger: slog.New(h)})
		if res, err := http.Get(s.url + "/panic"); err == nil {
			res.Body.Close()
		}
		rec := awaitAccess(t, h, 1)[0]
		if rec.level != slog.LevelError || rec.attrs["status"] != "200" || rec.attrs["bytes"] != "7" || rec.attrs["panicked"] != "true" {
			t.Errorf("record = %+v, want an error with status 200, bytes 7, panicked true", rec)
		}
	})
}

// http.ErrAbortHandler breaks a connection on purpose, which is not a crash.
func TestAccessLogAbort(t *testing.T) {
	for _, tc := range []struct {
		name, body, status string
	}{
		{"before_headers", "", "0"},
		{"after_partial_write", "partial", "200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newRecordHandler()
			s := start(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.body != "" {
					_, _ = io.WriteString(w, tc.body)
					_ = http.NewResponseController(w).Flush()
				}
				panic(http.ErrAbortHandler)
			}, Options{AccessLog: true, Logger: slog.New(h)})
			res, err := http.Get(s.url + "/abort")
			if err == nil {
				_, err = io.ReadAll(res.Body)
				res.Body.Close()
			}
			if err == nil {
				t.Error("the connection was not broken")
			}
			rec := awaitAccess(t, h, 1)[0]
			if _, panicked := rec.attrs["panicked"]; panicked || rec.level != slog.LevelInfo || rec.attrs["aborted"] != "true" ||
				rec.attrs["status"] != tc.status || rec.attrs["bytes"] != fmt.Sprint(len(tc.body)) {
				t.Errorf("record = %+v", rec)
			}
			if out := h.jsonText(); strings.Contains(out, "panic") {
				t.Errorf("looks like a crash: %s", out)
			}
		})
	}
}

func TestPanicKeepsStack(t *testing.T) {
	h := newRecordHandler()
	s := start(t, func(http.ResponseWriter, *http.Request) { crashHere() }, Options{AccessLog: true, Logger: slog.New(h)})
	if res, err := http.Get(s.url); err == nil {
		res.Body.Close()
	}
	awaitAccess(t, h, 1)
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(h.jsonText(), "crashHere"); {
		if time.Now().After(deadline) {
			t.Fatalf("no stack of the handler in %s", h.jsonText())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

//go:noinline
func crashHere() { panic("boom") }

func TestAccessLogDisabledDefault(t *testing.T) {
	h := newRecordHandler()
	ids := make(chan string, 1)
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		ids <- RequestID(r.Context())
		_, _ = w.Write([]byte("ok"))
	}, Options{Logger: slog.New(h)}) // AccessLog defaults to false

	res, err := http.Get(s.url + "/x")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	ctxID := <-ids
	if ctxID != "" {
		t.Errorf("RequestID = %q, want none", ctxID)
	}
	if got := res.Header.Get("X-Request-Id"); got != "" {
		t.Errorf("X-Request-Id = %q, want none when access log is off", got)
	}
	time.Sleep(100 * time.Millisecond) // give a stray record time to appear
	if recs := h.access(); len(recs) != 0 {
		t.Errorf("got %d %q records, want 0", len(recs), accessMsg)
	}
}

func TestTrustRequestIDWithoutLog(t *testing.T) {
	h := newRecordHandler()
	next := newRequestHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, RequestID(r.Context()))
	}), Options{TrustRequestID: true}, slog.New(h))
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/x", nil)
	r.Header.Set("X-Request-Id", "req-1")
	next.ServeHTTP(w, r)
	if got := w.Body.String(); got != "req-1" || len(h.access()) != 0 {
		t.Errorf("ID %q, %d records", got, len(h.access()))
	}
}
