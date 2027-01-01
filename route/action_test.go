package route

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/render"
)

func TestActionDispatch(t *testing.T) {
	var calls []string
	layout := wrapper("<main>", "</main>")
	prepare := layout.Prepare
	layout.Prepare = func(r *http.Request, d *Document) (View, error) {
		calls = append(calls, "layout")
		switch r.URL.Query().Get("guard") {
		case "redirect":
			return View{}, Redirect("/sign-in", http.StatusSeeOther)
		case "missing":
			return View{}, NotFound()
		}
		return prepare(r, d)
	}
	type state struct{ public, secret render.FormField }
	public := &render.FormFieldSpec{Name: "title", ID: "title"}
	secret := &render.FormFieldSpec{Name: "password", ID: "password", Secret: true}
	page := Stage{Prepare: func(r *http.Request, d *Document) (View, error) {
		calls = append(calls, "page")
		if s, ok := SubmittedForm[state](r); ok {
			return View{Render: func(w io.Writer, _ render.Children) error {
				fmt.Fprint(w, "<h1>Invalid form</h1><input")
				if err := render.FormControl(w, "input", s.public); err != nil {
					return err
				}
				fmt.Fprint(w, "><input")
				if err := render.FormControl(w, "input", s.secret); err != nil {
					return err
				}
				fmt.Fprint(w, "><p id=\"title-error\">")
				if err := render.Text(w, s.public.Error()); err != nil {
					return err
				}
				_, err := io.WriteString(w, "</p>")
				return err
			}}, nil
		}
		return markup("<h1>Form</h1>").Prepare(r, d)
	}}

	logs := new(logBuffer)
	h := New(Options{Logger: slog.New(slog.NewTextHandler(logs, nil))}, []Endpoint{
		{Pattern: "/plain", Page: markup("Plain")},
		{
			Pattern: "/entries/{id}", Page: page, Layouts: []Stage{layout},
			NotFound: Boundary{Stage: markup("<h1>Missing</h1>"), Layouts: 1},
			Error:    Boundary{Stage: markup("<h1>Failed</h1>"), Layouts: 1},
			Actions: map[string]Action{
				"": func(r *http.Request, values url.Values) (any, error) {
					calls = append(calls, "default:"+r.PathValue("id"))
					if values.Has("title") {
						return state{
							render.NewFormField(public, values["title"], "<invalid>"),
							render.NewFormField(secret, values["password"], "Try again."),
						}, nil
					}
					return nil, nil
				},
				"edit": func(*http.Request, url.Values) (any, error) {
					calls = append(calls, "edit")
					return nil, nil
				},
				"delete": func(*http.Request, url.Values) (any, error) {
					calls = append(calls, "delete")
					return nil, Redirect("/entries", http.StatusSeeOther)
				},
				"missing": func(*http.Request, url.Values) (any, error) { return nil, NotFound() },
				"error":   func(*http.Request, url.Values) (any, error) { return nil, fmt.Errorf("action failed") },
				"panic":   func(*http.Request, url.Values) (any, error) { panic("action panic") },
			},
		},
	}, Endpoint{})

	for _, tc := range []struct {
		name, method, path, data, contentType string
		code                                  int
		allow, location, contains             string
		calls                                 []string
	}{
		{name: "no actions", method: "POST", path: "/plain", code: 405, allow: "GET, HEAD"},
		{name: "unsupported method", method: "PUT", path: "/entries/1", code: 405, allow: "GET, HEAD, POST"},
		{name: "GET ignores selector", method: "GET", path: "/entries/1?action=delete", code: 200, contains: "<main><h1>Form</h1></main>", calls: []string{"layout", "page"}},
		{name: "HEAD", method: "HEAD", path: "/entries/1?action=delete", code: 200, calls: []string{"layout", "page"}},
		{name: "unknown action", method: "POST", path: "/entries/1?action=other", code: 404, contains: "<main><h1>Missing</h1></main>", calls: []string{"layout"}},
		{name: "duplicate selector", method: "POST", path: "/entries/1?action=delete&%61ction=edit", code: 404, contains: "<h1>Missing</h1>", calls: []string{"layout"}},
		{name: "empty selector", method: "POST", path: "/entries/1?action=", code: 404, calls: []string{"layout"}},
		{name: "only named actions match their selector", method: "POST", path: "/entries/1?action=missing", code: 404, contains: "<h1>Missing</h1>", calls: []string{"layout"}},
		{name: "guard redirect before selection and body read", method: "POST", path: "/entries/1?guard=redirect&action=other", code: 303, location: "/sign-in", calls: []string{"layout"}},
		{name: "guard 404 before body read", method: "POST", path: "/entries/1?guard=missing", code: 404, contains: "<h1>Missing</h1>", calls: []string{"layout"}},
		{name: "unsupported body", method: "POST", path: "/entries/1", data: "{}", contentType: "application/json", code: 415, calls: []string{"layout"}},
		{name: "malformed form", method: "POST", path: "/entries/1", data: "title=%ZZ", code: 400, calls: []string{"layout"}},
		{name: "default PRG", method: "POST", path: "/entries/a%2Fb?tag=%2f&tag=a+b", code: 303, location: "/entries/a%2Fb?tag=%2f&tag=a+b", calls: []string{"layout", "default:a/b"}},
		{name: "named PRG", method: "POST", path: "/entries/1?tag=%2f&action=edit&tag=a+b&flag", code: 303, location: "/entries/1?tag=%2f&tag=a+b&flag", calls: []string{"layout", "edit"}},
		{name: "explicit PRG", method: "POST", path: "/entries/1?action=delete", code: 303, location: "/entries", calls: []string{"layout", "delete"}},
		{name: "invalid render", method: "POST", path: "/entries/1", data: "title=%3Cx%3E&password=do-not-echo", code: 422, contains: `value="&lt;x&gt;" aria-invalid="true" aria-describedby="title-error"`, calls: []string{"layout", "default:1", "page"}},
		{name: "action error", method: "POST", path: "/entries/1?action=error", code: 500, contains: "<main><h1>Failed</h1></main>", calls: []string{"layout"}},
		{name: "action panic", method: "POST", path: "/entries/1?action=panic", code: 500, contains: "<main><h1>Failed</h1></main>", calls: []string{"layout"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls = nil
			w := httptest.NewRecorder()
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.data))
			if tc.contentType == "" {
				tc.contentType = "application/x-www-form-urlencoded"
			}
			r.Header.Set("Content-Type", tc.contentType)
			if r.URL.Query().Has("guard") {
				r.Body = io.NopCloser(unreadableBody{})
			}
			h.ServeHTTP(w, r)
			if w.Code != tc.code || w.Header().Get("Allow") != tc.allow || w.Header().Get("Location") != tc.location ||
				!strings.Contains(w.Body.String(), tc.contains) || !slices.Equal(calls, tc.calls) {
				t.Fatalf("status %d, headers %v, calls %v, body %s", w.Code, w.Header(), calls, w.Body.String())
			}
			if tc.method == "HEAD" && (w.Body.Len() != 0 || w.Header().Get("Content-Length") != "26") {
				t.Fatalf("HEAD: headers %v, body %s", w.Header(), w.Body.String())
			}
			if tc.code == 422 && (strings.Contains(w.Body.String(), "do-not-echo") || !strings.Contains(w.Body.String(), "&lt;invalid&gt;")) {
				t.Fatalf("secret or unescaped validation message in response: %s", w.Body.String())
			}
		})
	}
	if !strings.Contains(logs.String(), "route action panicked: action panic") {
		t.Fatalf("panic missing from logs: %s", logs.String())
	}
}

type unreadableBody struct{}

func (unreadableBody) Read([]byte) (int, error) { panic("body read before layout guard") }

func TestActionBodyLimits(t *testing.T) {
	makeMultipart := func(size int, file bool) (body, contentType string) {
		t.Helper()
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		if file {
			if _, err := writer.CreateFormFile("upload", "test.txt"); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.WriteField("name", strings.Repeat("a", size)); err != nil {
			t.Fatal(err)
		}
		if err := writer.WriteField("name", "second"); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.String(), writer.FormDataContentType()
	}
	multipartOK, multipartType := makeMultipart(1, false)
	largeMultipart, largeType := makeMultipart(maxMultipartTextBytes, false)
	file, fileType := makeMultipart(1, true)
	const formType = "application/x-www-form-urlencoded"
	for _, tc := range []struct {
		name, data, contentType string
		limit                   int64
		unknownLength           bool
		code                    int
		values                  []string
	}{
		{"exact body limit", "name=a", formType, 6, false, 303, []string{"a"}},
		{"declared oversized body", "name=a", formType, 5, false, 413, nil},
		{"streamed oversized body", "name=a", formType, 5, true, 413, nil},
		{"default body limit", strings.Repeat("a", defaultFormBytes+1), formType, 0, true, 413, nil},
		{"too many fields", strings.Repeat("ignore=x&", maxFormFields+1), formType, 0, false, 413, nil},
		{"multipart repeated text", multipartOK, multipartType, 0, false, 303, []string{"a", "second"}},
		{"multipart memory limit", largeMultipart, largeType, 0, true, 413, nil},
		{"multipart streamed body limit", multipartOK + strings.Repeat("x", 100), multipartType, int64(len(multipartOK)), true, 413, nil},
		{"multipart file", file, fileType, 0, false, 415, nil},
		{"multipart missing boundary", "", "multipart/form-data", 0, false, 400, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var values []string
			h := New(Options{MaxFormBytes: tc.limit}, []Endpoint{{Pattern: "/{$}", Actions: map[string]Action{
				"": func(_ *http.Request, input url.Values) (any, error) {
					values = input["name"]
					return nil, nil
				},
			}}}, Endpoint{})
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.data))
			r.Header.Set("Content-Type", tc.contentType)
			if tc.unknownLength {
				r.ContentLength = -1
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.code || !slices.Equal(values, tc.values) {
				t.Fatalf("status %d, values %v, body %s", w.Code, values, w.Body.String())
			}
		})
	}
}

// A higher limit for one form does not let it read more than that.
func TestManyFieldsAreRefusedEarly(t *testing.T) {
	const limit, sent = 1256, 100_000
	h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: Stage{Prepare: PrepareDocument},
		Actions:    map[string]Action{"": func(*http.Request, url.Values) (any, error) { t.Error("the action ran"); return nil, nil }},
		FormFields: map[string]int{"": limit}}}, Endpoint{})
	send := func(body io.Reader, kind string) (int, int64) {
		counted := &countingReader{r: body}
		r := httptest.NewRequest(http.MethodPost, "/", counted)
		r.Header.Set("Content-Type", kind)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, counted.n
	}
	if code, _ := send(strings.NewReader(strings.Repeat("ids=1&", sent)), "application/x-www-form-urlencoded"); code != http.StatusRequestEntityTooLarge {
		t.Errorf("URL-encoded: status %d", code)
	}
	const part = "--b\r\nContent-Disposition: form-data; name=\"i\"\r\n\r\n1\r\n"
	// Less than the limit for the whole body, which a longer one would meet first.
	code, read := send(strings.NewReader(strings.Repeat(part, 15_000)+"--b--\r\n"), "multipart/form-data; boundary=b")
	if most := int64((limit+1)*len(part) + 64<<10); code != http.StatusRequestEntityTooLarge || read > most {
		t.Errorf("multipart: status %d after %d bytes, want 413 after at most %d", code, read, most)
	}
}

func TestFormURL(t *testing.T) {
	long := "q=" + strings.Repeat("a%20", 2<<10) + "&page=2"
	for _, test := range []struct{ query, name, want string }{
		{"", "", "/list"},
		{"", "bulk", "/list?action=bulk"},
		{"q=steel", "", "/list?q=steel"},
		{"q=steel", "bulk", "/list?q=steel&action=bulk"},
		// The spelling and the order stay.
		{"b=2&a=1&b=%31+x&b=", "bulk", "/list?b=2&a=1&b=%31+x&b=&action=bulk"},
		{"a=1&&b=2&", "bulk", "/list?a=1&&b=2&&action=bulk"},
		{"a;b=1;c&q=%zz&%zz", "bulk", "/list?a;b=1;c&q=%zz&%zz&action=bulk"},
		{`q="<b>'`, "bulk", `/list?q="<b>'&action=bulk`},
		{long, "bulk", "/list?" + long + "&action=bulk"},
		// Selectors in an address that someone else made.
		{"action=delete", "", "/list"},
		{"action=delete", "bulk", "/list?action=bulk"},
		{"action=delete&q=1&action=x", "bulk", "/list?q=1&action=bulk"},
		{"%61ction=delete&q=1&act%69on", "bulk", "/list?q=1&action=bulk"},
		{"action", "bulk", "/list?action=bulk"},
		{"q=1#", "bulk", "/list?q=1%23&action=bulk"},
		{"actions=1&Action=2", "bulk", "/list?actions=1&Action=2&action=bulk"},
	} {
		r := httptest.NewRequest("GET", "/list", nil)
		r.URL.RawQuery = test.query
		got := FormURL(r, "/list", test.name)
		if got != test.want {
			t.Errorf("%.40q for %q: %.80q, want %.80q", test.query, test.name, got, test.want)
		}
		// The page that comes back with errors has the same address in its form, and the
		// router finds the action.
		_, r.URL.RawQuery, _ = strings.Cut(got, "?")
		if again := FormURL(r, "/list", test.name); again != got {
			t.Errorf("%.40q for %q: after an error %.80q, want %.80q", test.query, test.name, again, got)
		}
		if name, _, ok := actionQuery(r.URL.RawQuery); !ok || name != test.name {
			t.Errorf("%.40q for %q: the router finds %q, %t", test.query, test.name, name, ok)
		}
	}
	r := httptest.NewRequest("GET", "/list?q=1", nil)
	if got := FormURL(r, "", "bulk"); got != "" {
		t.Errorf("without a path: %q", got)
	}
	r = httptest.NewRequest("GET", "/list?", nil)
	path := "/list"
	before := testing.AllocsPerRun(100, func() { formURL = ActionURL(path, "bulk") })
	if n := testing.AllocsPerRun(100, func() { formURL = FormURL(r, path, "bulk") }); n > before {
		t.Errorf("%v allocations without a query, want %v", n, before)
	}
}

var formURL string
