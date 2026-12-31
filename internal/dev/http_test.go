package dev

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestInjectHTML(t *testing.T) {
	for _, tc := range []struct {
		name, method, media, encoding, body, want string
		status                                    int
		stream                                    bool
	}{
		{"head", "GET", "text/html; charset=utf-8", "", "<head>x</head>text", "<head>x" + devScript + "</head>text", 200, false},
		{"case and whitespace", "GET", "text/html", "", "<html><HEAD></HEAD >done", "<html><HEAD>" + devScript + "</HEAD >done", 200, false},
		{"comments and raw text", "GET", "text/html", "", `<head><!-- </head> --><title></head></title><meta content="</head>"></head>`,
			`<head><!-- </head> --><title></head></title><meta content="</head>">` + devScript + "</head>", 200, false},
		{"no head", "GET", "text/html", "", "<p>hi</p>", "<p>hi</p>" + devScript, 200, false},
		{"chunked", "GET", "text/html", "", "<head></head><p>hi</p>", "<head>" + devScript + "</head><p>hi</p>", 200, true},
		{"HEAD", "HEAD", "text/html", "", "", "", 200, false},
		{"non-HTML", "GET", "application/json", "", `"</head>"`, `"</head>"`, 200, false},
		{"not modified", "GET", "text/html", "", "", "", 304, false},
		{"partial", "GET", "text/html", "", "<p>part", "<p>part", 206, false},
		{"compressed", "GET", "text/html", "gzip", "binary", "binary", 200, false},
		{"large head", "GET", "text/html", "", strings.Repeat(" ", sniffLimit+64), strings.Repeat(" ", sniffLimit+64), 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := htmlResponse(tc.method, tc.media, tc.status, tc.body, tc.stream)
			res.Header.Set("Content-Encoding", tc.encoding)
			if err := injectHTML(res, ""); err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			if err != nil || string(body) != tc.want {
				t.Fatalf("unexpected response: len %d, want %d, err %v", len(body), len(tc.want), err)
			}
			if tc.stream {
				if res.ContentLength != -1 || res.Header.Get("Content-Length") != "" {
					t.Fatal("streaming response acquired a content length")
				}
			} else if res.ContentLength != int64(len(tc.want)) ||
				res.Header.Get("Content-Length") != strconv.Itoa(len(tc.want)) {
				t.Fatalf("incorrect Content-Length: %d / %q", res.ContentLength, res.Header.Get("Content-Length"))
			}
			if (res.Header.Get("ETag") == "") != (tc.body != tc.want) {
				t.Fatalf("unexpected ETag: %q", res.Header.Get("ETag"))
			}
		})
	}
}

func htmlResponse(method, media string, status int, body string, stream bool) *http.Response {
	res := &http.Response{
		Request: httptest.NewRequest(method, "/", nil), StatusCode: status,
		Header: http.Header{"Content-Type": {media}}, Body: io.NopCloser(strings.NewReader(body)),
		ContentLength: -1,
	}
	res.Header.Set("ETag", `"original"`)
	if !stream {
		res.ContentLength = int64(len(body))
		res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	return res
}

func TestInjectHTMLStreamsAfterHead(t *testing.T) {
	read, write := io.Pipe()
	defer read.Close()
	defer write.Close()
	res := htmlResponse("GET", "text/html", 200, "", true)
	res.Body = read
	go func() {
		io.WriteString(write, "<HEAD></HE")
		io.WriteString(write, "AD><body>first")
	}()
	injected := make(chan error, 1)
	go func() { injected <- injectHTML(res, "session-1") }()
	select {
	case err := <-injected:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("proxy buffered HTML past the closing head")
	}
	want := `<HEAD><meta name="weft-dev-revision" content="session-1">` + devScript + "</HEAD><body>first"
	got := make([]byte, len(want))
	if _, err := io.ReadFull(res.Body, got); err != nil || string(got) != want {
		t.Fatalf("streaming prefix = %s, %v", got, err)
	}
	go func() {
		io.WriteString(write, "second</body>")
		write.Close()
	}()
	if rest, err := io.ReadAll(res.Body); err != nil || string(rest) != "second</body>" {
		t.Fatalf("streaming rest = %s, %v", rest, err)
	}
}

// A request that finds the app gone waits for the next one, also in the moment
// before weft dev knows that the app has ended.
func TestRetryAfterRefusedConnection(t *testing.T) {
	addr, err := childAddr()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", addr)
	if err == nil {
		conn.Close()
		t.Fatalf("something listens on %s", addr)
	}
	if !retryable(&child{exited: make(chan struct{})}, err) {
		t.Errorf("%v is not tried again", err)
	}
}

func TestDevHost(t *testing.T) {
	h := devHandler{port: "4321", hosts: map[string]bool{"preview.local": true}}
	for host, want := range map[string]bool{
		"localhost:4321": true, "LOCALHOST:4321": true, "127.0.0.1:4321": true, "[::1]:4321": true,
		"Preview.local:4321": true, "preview.local:80": false, "localhost:3000": false,
		"127.0.0.1": false, "evil.test:4321": false, "localhost.evil.test:4321": false,
		"localhost.:4321": false, "127.1:4321": false, "0.0.0.0:4321": false,
		"localhost@evil.test:4321": false, "[::ffff:127.0.0.1]:4321": false, "": false,
	} {
		if got := h.allowedHost(host); got != want {
			t.Errorf("Host %q: allowed = %t, want %t", host, got, want)
		}
	}
	for _, path := range []string{"/", "/__weft/dev.js", "/__weft/events"} {
		req := httptest.NewRequest("GET", "http://evil.test:4321"+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("rebound Host reached %s, status %d", path, w.Code)
		}
	}
}

func TestSSEFramingAndReplay(t *testing.T) {
	e := newEvents()
	rev := e.revision()
	e.update("css", []cssPair{{"/assets/old.css", "/assets/new.css"}})
	e.setFailure(buildFailure("GEN", errors.New("weft gen failed"), "page.weft:10:23: WEFT0003: <img>\nevent: reload"))
	server := httptest.NewServer(http.HandlerFunc(e.serve))
	defer server.Close()
	req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Last-Event-ID", rev)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("SSE response headers: %v", res.Header)
	}
	reader := bufio.NewReader(res.Body)
	frame := func() string {
		t.Helper()
		var s strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			s.WriteString(line)
			if line == "\n" {
				return s.String()
			}
		}
	}
	id := e.revision()
	if got, want := frame(), fmt.Sprintf("id: %s\nevent: css\ndata: [{\"from\":\"/assets/old.css\",\"to\":\"/assets/new.css\"}]\n\n", id); got != want {
		t.Fatalf("CSS SSE frame = %q, want %q", got, want)
	}
	if got := frame(); !strings.HasPrefix(got, "id: "+id+"\nevent: error\ndata: ") ||
		strings.Count(got, "\n") != 4 || !strings.Contains(got, `"code":"WEFT0003","file":"page.weft","line":10,"col":23`) ||
		!strings.Contains(got, `\nevent: reload`) {
		t.Fatalf("error SSE frame = %q", got)
	}
	e.clearFailure()
	if got, want := frame(), "id: "+id+"\nevent: ok\ndata: null\n\n"; got != want {
		t.Fatalf("OK SSE frame = %q, want %q", got, want)
	}
	fresh := newEvents()
	if events, id, _ := fresh.since(rev); len(events) != 1 || events[0].kind != "ok" || id != "" {
		t.Fatalf("restart announced before readiness: %v, %q", events, id)
	}
	fresh.update("reload", nil)
	if events, _, _ := fresh.since(rev); len(events) != 2 || events[0].kind != "reload" {
		t.Fatalf("restart did not announce reload: %v", events)
	}
}
