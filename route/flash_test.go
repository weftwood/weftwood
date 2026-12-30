package route

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
)

// flashApp shows messages on / and ignores them on /plain. A form posted to / keeps
// the message in its text field.
func flashApp() http.Handler {
	page := func(show bool) Stage {
		return Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			CacheControl(r, Public(time.Minute, 0))
			var m FlashMessage
			if show {
				m = Flashed(r)
			}
			return View{Render: func(w io.Writer, _ render.Children) error {
				_, err := io.WriteString(w, "["+m.Kind+"|"+m.Text+"]")
				return err
			}}, nil
		}}
	}
	return New(Options{}, []Endpoint{
		{Pattern: "/{$}", Page: page(true), Actions: map[string]Action{"": func(r *http.Request, v url.Values) (any, error) {
			Flash(r, "error", "replaced")
			Flash(r, "success", v.Get("text"))
			switch v.Get("then") {
			case "errors":
				return "state", nil
			case "fail":
				return nil, errors.New("broken")
			case "away":
				return nil, Redirect("/plain", 303)
			}
			return nil, nil
		}}},
		{Pattern: "/plain", Page: page(false)},
		{Pattern: "/file", Handlers: map[string]Handler{"GET": func(w http.ResponseWriter, r *http.Request) error {
			Flash(r, "info", "from a handler")
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return nil
		}, "PUT": func(w http.ResponseWriter, r *http.Request) error {
			_, err := io.WriteString(w, Flashed(r).Text) // no page, so it does not count
			return err
		}}},
	}, Endpoint{})
}

type flashBrowser struct {
	t       *testing.T
	h       http.Handler
	origin  string
	cookies map[string]string
}

func (b *flashBrowser) do(method, path string, form url.Values, header ...string) *http.Response {
	b.t.Helper()
	r := httptest.NewRequest(method, b.origin+path, strings.NewReader(form.Encode()))
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	for name, value := range b.cookies {
		r.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	for _, line := range w.Result().Header["Set-Cookie"] {
		if len(line) > 4096 {
			b.t.Errorf("a cookie of %d bytes", len(line))
		}
	}
	for _, c := range w.Result().Cookies() {
		if !c.HttpOnly || c.Path != "/" || c.SameSite != http.SameSiteLaxMode || c.Secure != strings.HasPrefix(b.origin, "https") {
			b.t.Errorf("cookie %s", c)
		}
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return w.Result()
}

func (b *flashBrowser) see(res *http.Response, want string) {
	b.t.Helper()
	body, _ := io.ReadAll(res.Body)
	if string(body) != want {
		b.t.Errorf("got %q, want %q", body, want)
	}
}

func TestFlash(t *testing.T) {
	for _, origin := range []string{"http://example.com", "https://example.com"} {
		b := &flashBrowser{t, flashApp(), origin, map[string]string{}}
		none := "[|]"
		text := func(s string) url.Values { return url.Values{"text": {s}} }

		b.see(b.do("GET", "/", nil), none)
		if res := b.do("POST", "/", text("Saved: <é>\nline 2")); res.StatusCode != 303 || len(b.cookies) != 1 {
			t.Fatalf("%d, cookies %v", res.StatusCode, b.cookies)
		}
		if _, ok := b.cookies["__Host-weft-flash"]; ok != strings.HasPrefix(origin, "https") {
			t.Errorf("%s: cookies %v", origin, b.cookies)
		}

		// These do not show the message, so it waits.
		b.see(b.do("GET", "/plain", nil), none)
		for _, ahead := range [][]string{{"Weft-Nav", "prefetch"}, {"Sec-Purpose", "prefetch;prerender"}} {
			res := b.do("GET", "/", nil, ahead...)
			if got := res.Header.Get("Cache-Control"); got != NoStore {
				t.Errorf("%v: Cache-Control %q, so the click would use a page without the message", ahead, got)
			}
			b.see(res, none)
		}
		b.do("HEAD", "/", nil)
		b.do("PUT", "/file", nil)

		res := b.do("GET", "/", nil)
		if got := res.Header.Get("Cache-Control"); got != NoStore {
			t.Errorf("Cache-Control %q, so Back would show the message again", got)
		}
		b.see(res, "[success|Saved: <é>\nline 2]")
		res = b.do("GET", "/", nil)
		if got := res.Header.Get("Cache-Control"); !strings.HasPrefix(got, "public") {
			t.Errorf("Cache-Control %q without a message", got)
		}
		b.see(res, none)

		b.do("GET", "/file", nil)
		b.see(b.do("GET", "/", nil), "[info|from a handler]")

		b.do("POST", "/", url.Values{"text": {"away"}, "then": {"away"}})
		b.see(b.do("GET", "/", nil), "[success|away]")

		// The next message replaces one that nobody saw.
		b.do("POST", "/", text("first"))
		b.do("POST", "/", text("second"))
		b.see(b.do("GET", "/", nil), "[success|second]")

		// The form has errors, or the action failed.
		for _, then := range []string{"errors", "fail"} {
			b.do("POST", "/", url.Values{"text": {"Saved."}, "then": {then}})
			b.see(b.do("GET", "/", nil), none)
		}
		// A page that answers a form with errors shows an earlier message, once.
		b.do("POST", "/", text("earlier"))
		b.see(b.do("POST", "/", url.Values{"then": {"errors"}}), "[success|earlier]")
		b.see(b.do("GET", "/", nil), none)

		b.do("POST", "/", text(strings.Repeat("é", 3000)))
		b.see(b.do("GET", "/", nil), "[success|"+strings.Repeat("é", (maxFlashBytes-len("success\n"))/2)+"]")

		// Whatever a visitor puts in the cookie is no error.
		for _, value := range []string{"%%%", "_w", "", strings.Repeat("A", 5000)} {
			b.cookies[cookieName(httptest.NewRequest("GET", origin, nil), flashCookie)] = value
			if res := b.do("GET", "/", nil); res.StatusCode != 200 {
				t.Errorf("%q: %d", value, res.StatusCode)
			}
		}
	}

	r, state := withState(httptest.NewRequest("GET", "/", nil))
	r.AddCookie(&http.Cookie{Name: flashCookie, Value: "aW5mbwpsYXRl"})
	if m := Flashed(r); m != (FlashMessage{"info", "late"}) {
		t.Errorf("%+v", m)
	}
	state.applyHeaders(httptest.NewRecorder())
	if m := Flashed(r); m != (FlashMessage{}) {
		t.Errorf("a late section shows %+v, and so would the next page", m)
	}

	outside := httptest.NewRequest("GET", "/", nil)
	Flash(outside, "success", "nowhere")
	if m := Flashed(outside); m != (FlashMessage{}) {
		t.Error(m)
	}
}
