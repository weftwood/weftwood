package route

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
)

// handlerRouter serves one route.weft file at /file, under a layout that sends
// people without a session to /login.
func handlerRouter(opts Options, handlers map[string]Handler) http.Handler {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	text := func(s string) Stage {
		return Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := fmt.Fprintf(w, s, ErrorStatus(r))
				return err
			}}, nil
		}}
	}
	guard := Stage{ID: "guard", Prepare: func(r *http.Request, d *Document) (View, error) {
		Header(r).Set("X-Layout", "yes")
		if _, err := r.Cookie("session"); err != nil {
			return View{}, Redirect("/login", http.StatusSeeOther)
		}
		SetCookie(r, &http.Cookie{Name: "session", Value: "renewed"})
		return View{Render: func(w io.Writer, children render.Children) error {
			_, _ = io.WriteString(w, "<main>")
			err := children(w)
			_, _ = io.WriteString(w, "</main>")
			return err
		}}, nil
	}}
	return New(opts, []Endpoint{{
		Pattern:  "/file",
		Handlers: handlers,
		Layouts:  []Stage{guard},
		NotFound: Boundary{Stage: text("missing %d"), Layouts: 1},
		Error:    Boundary{Stage: text("failed %d"), Layouts: 1},
	}}, Endpoint{})
}

func handlerRequest(method, target string, body io.Reader, headers ...string) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.AddCookie(&http.Cookie{Name: "session", Value: "old"})
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	return r
}

func TestHandlerGuard(t *testing.T) {
	ran := false
	h := handlerRouter(Options{}, map[string]Handler{"GET": func(w http.ResponseWriter, r *http.Request) error {
		ran = true
		_, err := io.WriteString(w, "secret")
		return err
	}})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/file", nil))
	if ran || w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("signed out: ran %v, %d %v %q", ran, w.Code, w.Header(), w.Body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, handlerRequest("GET", "/file", nil))
	if !ran || w.Code != http.StatusOK || w.Body.String() != "secret" {
		t.Fatalf("signed in: ran %v, %d %q", ran, w.Code, w.Body)
	}
	if got := w.Header(); got.Get("X-Layout") != "yes" || got.Get("Set-Cookie") != "session=renewed" || got.Get("Cache-Control") != PrivateNoCache {
		t.Errorf("headers of the layout and the router: %v", got)
	}
}

func TestHandlerMethods(t *testing.T) {
	calls := 0
	h := handlerRouter(Options{}, map[string]Handler{
		"GET":    func(w http.ResponseWriter, r *http.Request) error { calls++; return JSON(w, 200, "x") },
		"DELETE": func(w http.ResponseWriter, r *http.Request) error { calls++; return nil },
	})
	for _, tc := range []struct {
		method string
		status int
		allow  string
		calls  int
	}{
		{"GET", 200, "", 1},
		{"HEAD", 200, "", 1},
		{"DELETE", 204, "", 1},
		{"POST", 405, "GET, HEAD, DELETE, OPTIONS", 0},
		{"OPTIONS", 204, "GET, HEAD, DELETE, OPTIONS", 0},
	} {
		calls = 0
		w := httptest.NewRecorder()
		h.ServeHTTP(w, handlerRequest(tc.method, "/file", nil))
		if w.Code != tc.status || w.Header().Get("Allow") != tc.allow || calls != tc.calls {
			t.Errorf("%s: %d, Allow %q, %d calls", tc.method, w.Code, w.Header().Get("Allow"), calls)
		}
		if tc.method != "GET" && tc.method != "HEAD" && w.Header().Get("Cache-Control") != NoStore {
			t.Errorf("%s: Cache-Control %q", tc.method, w.Header().Get("Cache-Control"))
		}
		if tc.method != "GET" && w.Body.Len() != 0 {
			t.Errorf("%s: body %q", tc.method, w.Body)
		}
	}
}

// A link to a download must run its handler once, although enhanced navigation
// prefetches links and fetches pages.
func TestHandlerNavigation(t *testing.T) {
	ran := 0
	h := handlerRouter(Options{Navigation: true}, map[string]Handler{
		"GET":  func(http.ResponseWriter, *http.Request) error { ran++; return nil },
		"POST": func(http.ResponseWriter, *http.Request) error { ran++; return Redirect("https://pay.example/x", 303) },
	})
	for _, nav := range []string{"1", "prefetch"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, handlerRequest("GET", "/file?a=1&b=%2F", nil, "Weft-Nav", nav))
		if ran != 0 || w.Code != 204 || w.Header().Get("Weft-Redirect") != "/file?a=1&b=%2F" || w.Header().Get("Cache-Control") != NoStore {
			t.Errorf("%s: ran %d, %d %v", nav, ran, w.Code, w.Header())
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, handlerRequest("POST", "/file", nil, "Weft-Nav", "1"))
	if ran != 1 || w.Code != 204 || w.Header().Get("Weft-Redirect") != "https://pay.example/x" {
		t.Errorf("POST: ran %d, %d %v", ran, w.Code, w.Header())
	}
}

func TestHandlerErrors(t *testing.T) {
	const browser = "text/html,application/xhtml+xml,*/*;q=0.8"
	for _, tc := range []struct {
		name     string
		run      Handler
		status   int
		page     string // for a browser
		text     string // for a program
		reported bool
		kept     bool // cookies and headers of the handler
	}{
		{"not found", func(http.ResponseWriter, *http.Request) error { return fmt.Errorf("no note: %w", NotFound()) },
			404, "<main>missing 404</main>", "Not Found\n", false, true},
		{"status", func(http.ResponseWriter, *http.Request) error { return Status(403) }, 403, "<main>failed 403</main>", "Forbidden\n", false, true},
		{"error", func(http.ResponseWriter, *http.Request) error { return errors.New("db password") },
			500, "<main>failed 500</main>", "Internal Server Error\n", true, false},
		{"panic", func(http.ResponseWriter, *http.Request) error { panic("db password") },
			500, "<main>failed 500</main>", "Internal Server Error\n", true, false},
		{"JSON", func(w http.ResponseWriter, _ *http.Request) error { return JSON(w, 200, func() {}) },
			500, "<main>failed 500</main>", "Internal Server Error\n", true, false},
	} {
		for _, accept := range []string{browser, "*/*"} {
			var reported error
			h := handlerRouter(Options{OnError: func(_ *http.Request, _ int, err error) { reported = err }}, map[string]Handler{
				"GET": func(w http.ResponseWriter, r *http.Request) error {
					w.Header().Set("Content-Type", "text/csv")
					w.Header().Set("Content-Disposition", "attachment")
					w.Header().Set("Content-Length", "1000")
					SetCookie(r, &http.Cookie{Name: "mine", Value: "1"})
					return tc.run(w, r)
				},
			})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, handlerRequest("GET", "/file", nil, "Accept", accept))
			want, kind := tc.text, "text/plain; charset=utf-8"
			if accept == browser {
				want, kind = tc.page, "text/html; charset=utf-8"
			}
			got := w.Header()
			// The marks of layouts are only there with enhanced navigation.
			if w.Code != tc.status || w.Body.String() != want || got.Get("Content-Type") != kind {
				t.Errorf("%s, %s: %d %q %q", tc.name, accept, w.Code, got.Get("Content-Type"), w.Body)
			}
			if got.Get("Content-Disposition") != "" || got.Get("Content-Length") == "1000" || got.Get("Cache-Control") != NoStore || got.Get("X-Layout") != "yes" || got.Get("Vary") != "Accept" {
				t.Errorf("%s, %s: headers %v", tc.name, accept, got)
			}
			if kept := strings.Contains(strings.Join(got["Set-Cookie"], " "), "mine=1"); kept != tc.kept {
				t.Errorf("%s, %s: cookies %v", tc.name, accept, got["Set-Cookie"])
			}
			if (reported != nil) != tc.reported {
				t.Errorf("%s, %s: reported %v", tc.name, accept, reported)
			}
		}
	}
}

// Someone who downloads a file must see that it broke off.
func TestHandlerFailsHalfway(t *testing.T) {
	reported := make(chan error, 2)
	h := handlerRouter(Options{OnError: func(_ *http.Request, _ int, err error) { reported <- err }}, map[string]Handler{
		"GET": func(w http.ResponseWriter, r *http.Request) error {
			_, _ = io.WriteString(w, "id,name\n1,Ada\n")
			_ = http.NewResponseController(w).Flush()
			return errors.New("the database went away")
		},
	})
	srv := httptest.NewServer(SecureHeaders(h, SecureHeadersOptions{}))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/file", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: "x"})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err == nil {
		t.Errorf("the client read %q without an error", body)
	}
	if err := <-reported; !strings.Contains(err.Error(), "went away") || len(reported) != 0 {
		t.Errorf("reported %v and %d more", err, len(reported))
	}
}

func TestHandlerHeaders(t *testing.T) {
	h := handlerRouter(Options{}, map[string]Handler{"GET": func(w http.ResponseWriter, r *http.Request) error {
		CacheControl(r, Public(time.Hour, 0))
		Header(r).Set("X-Layout", "changed")
		w.Header().Set("X-Layout", "mine")
		w.Header().Add("Set-Cookie", "b=2")
		w.Header().Del("X-Outer")
		w.WriteHeader(http.StatusCreated)
		w.WriteHeader(http.StatusTeapot)
		_, err := io.WriteString(w, "ok")
		return err
	}})
	w := httptest.NewRecorder()
	w.Header().Set("X-Outer", "1")
	h.ServeHTTP(w, handlerRequest("GET", "/file", nil))
	got := w.Header()
	if w.Code != http.StatusCreated || got.Get("X-Layout") != "mine" || got.Get("X-Outer") != "" {
		t.Errorf("%d %v", w.Code, got)
	}
	// Both cookies are there, so no shared cache may keep the answer.
	if len(got["Set-Cookie"]) != 2 || got.Get("Cache-Control") != "private, max-age=3600" {
		t.Errorf("cookies %q, Cache-Control %q", got["Set-Cookie"], got.Get("Cache-Control"))
	}
}

func TestJSON(t *testing.T) {
	type row struct{ Name string }
	rows := make([]row, 500)
	for i := range rows {
		rows[i].Name = "<b>row</b>"
	}
	h := handlerRouter(Options{}, map[string]Handler{
		"GET":  func(w http.ResponseWriter, r *http.Request) error { return JSON(w, http.StatusOK, rows) },
		"POST": func(w http.ResponseWriter, r *http.Request) error { return JSON(w, http.StatusCreated, rows[0]) },
		"PUT": func(w http.ResponseWriter, r *http.Request) error {
			w.Header().Set("Content-Type", "application/problem+json")
			return JSON(w, http.StatusConflict, rows[0])
		},
	})
	get := func(headers ...string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, handlerRequest("GET", "/file", nil, headers...))
		return w
	}
	plain := get()
	var got []row
	if err := json.Unmarshal(plain.Body.Bytes(), &got); err != nil || len(got) != 500 || got[0] != rows[0] {
		t.Fatalf("%v, %d rows", err, len(got))
	}
	if strings.Contains(plain.Body.String(), "<b>") {
		t.Error("markup is not escaped")
	}
	etag := plain.Header().Get("ETag")
	if etag == "" || plain.Header().Get("Content-Type") != "application/json" || plain.Header().Get("Set-Cookie") == "" {
		t.Errorf("headers %v", plain.Header())
	}
	if w := get("If-None-Match", etag); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("If-None-Match: %d, %d bytes", w.Code, w.Body.Len())
	}
	zipped := get("Accept-Encoding", "gzip")
	if zipped.Header().Get("Content-Encoding") != "gzip" || zipped.Body.Len() > plain.Body.Len()/10 {
		t.Fatalf("gzip: %v, %d bytes", zipped.Header(), zipped.Body.Len())
	}
	zr, err := gzip.NewReader(zipped.Body)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(zr); err != nil || !bytes.Equal(body, plain.Body.Bytes()) {
		t.Errorf("gzip body differs: %v", err)
	}
	for method, want := range map[string]string{"POST": "201 application/json", "PUT": "409 application/problem+json"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, handlerRequest(method, "/file", nil))
		if got := fmt.Sprint(w.Code, " ", w.Header().Get("Content-Type")); got != want || w.Header().Get("Cache-Control") != NoStore {
			t.Errorf("%s: %s, %v", method, got, w.Header())
		}
	}

	// It also works with any other http.ResponseWriter.
	w := httptest.NewRecorder()
	if err := JSON(w, http.StatusAccepted, 1); err != nil || w.Code != http.StatusAccepted || w.Body.String() != "1\n" || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("%v %d %q %v", err, w.Code, w.Body, w.Header())
	}
}

func TestReadJSON(t *testing.T) {
	var got struct{ Name string }
	h := handlerRouter(Options{MaxFormBytes: 100}, map[string]Handler{
		"POST": func(w http.ResponseWriter, r *http.Request) error { return ReadJSON(r, &got) },
		"PUT": func(w http.ResponseWriter, r *http.Request) error {
			MaxBody(r, 1000)
			return ReadJSON(r, &got)
		},
		"PATCH": func(w http.ResponseWriter, r *http.Request) error { return ReadJSON(r, got) },
	})
	long := `{"name":"` + strings.Repeat("a", 200) + `"}`
	for _, tc := range []struct {
		method, media, body string
		status              int
	}{
		{"POST", "application/json", `{"name":"Ada","more":1}`, 204},
		{"POST", "application/json; charset=utf-8", " {\"name\":\"Ada\"}\n", 204},
		{"POST", "application/vnd.api+json", `{"name":"Ada"}`, 204},
		{"POST", "text/plain", `{"name":"Ada"}`, 415},
		{"POST", "", `{"name":"Ada"}`, 415},
		{"POST", "application/json", ``, 400},
		{"POST", "application/json", `{"name":1}`, 400},
		{"POST", "application/json", `{"name":"Ada"} {"name":"Eve"}`, 400},
		{"POST", "application/json", `{"name":"Ada"} x`, 400},
		{"POST", "application/json", long, 413},
		{"PUT", "application/json", long, 204},
		{"PATCH", "application/json", `{"name":"Ada"}`, 500}, // a mistake in the handler
	} {
		got.Name = ""
		w := httptest.NewRecorder()
		h.ServeHTTP(w, handlerRequest(tc.method, "/file", strings.NewReader(tc.body), "Content-Type", tc.media))
		if w.Code != tc.status || (tc.status == 204) != (got.Name != "") && tc.status != 400 {
			t.Errorf("%s %s %.40q: %d, name %q", tc.method, tc.media, tc.body, w.Code, got.Name)
		}
	}
}

// Files keep what net/http does for them, through the wrappers of the framework.
func TestHandlerFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.bin")
	content := bytes.Repeat([]byte("0123456789"), 100_000)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	h := handlerRouter(Options{}, map[string]Handler{"GET": func(w http.ResponseWriter, r *http.Request) error {
		http.ServeFile(w, r, path)
		return nil
	}})
	from := &readerFrom{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from.ResponseWriter = w
		SecureHeaders(h, SecureHeadersOptions{}).ServeHTTP(from, r)
	}))
	defer srv.Close()
	get := func(headers ...string) (*http.Response, []byte) {
		r := handlerRequest("GET", srv.URL+"/file", nil, headers...)
		r.RequestURI = ""
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, body
	}
	res, body := get()
	if res.StatusCode != 200 || !bytes.Equal(body, content) || res.ContentLength != int64(len(content)) || !from.used {
		t.Errorf("%d, %d bytes, length %d, sent by the system: %v", res.StatusCode, len(body), res.ContentLength, from.used)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Cache-Control") != PrivateNoCache || res.Header.Get("X-Layout") != "yes" {
		t.Errorf("headers %v", res.Header)
	}
	if res, body := get("Range", "bytes=10-14"); res.StatusCode != 206 || string(body) != "01234" {
		t.Errorf("range: %d %q", res.StatusCode, body)
	}
	if again, _ := get("If-Modified-Since", res.Header.Get("Last-Modified")); again.StatusCode != 304 {
		t.Errorf("If-Modified-Since: %d", again.StatusCode)
	}
}

type readerFrom struct {
	http.ResponseWriter
	used bool
}

func (w *readerFrom) ReadFrom(src io.Reader) (int64, error) {
	w.used = true
	return io.Copy(w.ResponseWriter, src)
}

func TestHandlerStreamAndHijack(t *testing.T) {
	stopped := make(chan struct{})
	h := handlerRouter(Options{}, map[string]Handler{
		"GET": func(w http.ResponseWriter, r *http.Request) error {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: 1\n\n")
			if err := http.NewResponseController(w).Flush(); err != nil {
				return err
			}
			<-r.Context().Done()
			close(stopped)
			return r.Context().Err()
		},
		"POST": func(w http.ResponseWriter, r *http.Request) error {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return err
			}
			defer conn.Close()
			_, err = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nhi")
			return err
		},
	})
	srv := httptest.NewServer(SecureHeaders(h, SecureHeadersOptions{}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := handlerRequest("GET", srv.URL+"/file", nil).WithContext(ctx)
	r.RequestURI = ""
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if line, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || line != "data: 1\n" || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("%q, %v, %v", line, err, res.Header)
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("the handler did not learn that the client left")
	}

	r = handlerRequest("POST", srv.URL+"/file", nil)
	r.RequestURI = ""
	res, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); string(body) != "hi" {
		t.Errorf("hijacked: %q", body)
	}
}

// Work that a layout starts for its page is of no use to a handler.
func TestHandlerStopsLateWork(t *testing.T) {
	stopped := make(chan struct{})
	h := New(Options{}, []Endpoint{{
		Pattern: "/file",
		Layouts: []Stage{{Prepare: func(r *http.Request, _ *Document) (View, error) {
			Go(r, func(ctx context.Context) (int, error) {
				<-ctx.Done()
				close(stopped)
				return 0, ctx.Err()
			})
			return View{}, nil
		}}},
		Handlers: map[string]Handler{"GET": func(w http.ResponseWriter, r *http.Request) error {
			select {
			case <-stopped:
				return nil
			case <-time.After(5 * time.Second):
				return errors.New("still running")
			}
		}},
	}}, Endpoint{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/file", nil))
	if w.Code != http.StatusNoContent {
		t.Errorf("%d %q", w.Code, w.Body)
	}
}
