package main

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/examples/languages/app"
)

const event = "/events/park-concert"

func send(method, path string, form url.Values, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	newHandler().ServeHTTP(w, r)
	return w
}

func TestUnknownLanguages(t *testing.T) {
	for _, path := range []string{"/fr", "/EN", "/de-AT", "/favicon.ico", "/fr" + event, "/EN" + event, "/fr/nothing", "/de/nothing", "/de/events/nothing"} {
		for _, method := range []string{"GET", "POST"} {
			w := send(method, path, url.Values{"name": {"Ada"}, "seats": {"2"}}, "Accept-Language", "de")
			if method == "POST" && w.Code == http.StatusMethodNotAllowed && strings.Count(path, "/") == 1 {
				continue // the list has no form, whatever its language
			}
			if w.Code != http.StatusNotFound || w.Header().Get("Set-Cookie") != "" {
				t.Errorf("%s %s: %d %v, want a 404", method, path, w.Code, w.Header())
			}
			body := w.Body.String()
			if !strings.Contains(body, `<html lang="de"`) || !strings.Contains(body, "Seite nicht gefunden") || strings.Contains(body, "hreflang") {
				t.Errorf("%s %s does not say so in the language of the browser:\n%s", method, path, body)
			}
		}
	}
}

func TestStartPage(t *testing.T) {
	for _, test := range []struct{ accept, cookie, want string }{
		{"", "", "/en"},
		{"*", "", "/en"},
		{"fr", "", "/en"},
		{"de-AT,en;q=0.5", "", "/de"},
		{"en;q=0.1,de;q=0.9", "", "/de"},
		{"de;q=0", "", "/en"},
		{strings.Repeat("?;=,\x7f", 2000), "", "/en"},
		{"de", "en", "/en"},
		{"en", "de", "/de"},
		{"de", "fr", "/de"},
		{"de", "//evil.example", "/de"},
		{"en", "DE", "/en"},
	} {
		w := send("GET", "/", nil, "Accept-Language", test.accept, "Cookie", "lang="+test.cookie)
		if w.Code != http.StatusFound || w.Header().Get("Location") != test.want {
			t.Errorf("Accept-Language %.30q, cookie %q: %d to %q, want %q", test.accept, test.cookie, w.Code, w.Header().Get("Location"), test.want)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q: a shared cache could give one visitor's language to others", got)
		}
	}
}

func TestSwitch(t *testing.T) {
	const site = "http://example.com" // the host of httptest requests
	for _, test := range []struct{ lang, referer, want string }{
		{"de", site + "/en" + event, "/de" + event},
		{"en", site + "/de" + event + "?a=1&b=%2F", "/en" + event + "?a=1&b=%2F"},
		{"de", site + "/en", "/de"},
		{"de", site + "/de" + event, "/de" + event},
		{"de", site + "/fr" + event, "/fr" + event}, // the 404 page, now in German
		{"de", site + "/", "/"},
		{"de", "", "/de"},
		{"de", "https://evil.example/en" + event, "/de"},
		{"de", site + "//evil.example", "/de"},
		{"de", site + "/en//evil.example", "/de"},
		{"de", site + `/en?\evil.example`, "/de"},
		{"de", "::", "/de"},
	} {
		w := send("POST", "/language", url.Values{"lang": {test.lang}}, "Referer", test.referer)
		if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != test.want {
			t.Errorf("from %q to %s: %d to %q, want %q", test.referer, test.lang, w.Code, got, test.want)
		}
		if got := w.Header().Get("Set-Cookie"); !strings.HasPrefix(got, "lang="+test.lang+"; Path=/; Max-Age=31536000; HttpOnly; SameSite=Lax") {
			t.Errorf("cookie = %q", got)
		}
	}
	for _, lang := range []string{"", "fr", "DE", "//evil.example"} {
		if w := send("POST", "/language", url.Values{"lang": {lang}}); w.Code != http.StatusBadRequest || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("language %q: %d %v, want a 400", lang, w.Code, w.Header())
		}
	}
}

func TestAlternates(t *testing.T) {
	t.Setenv("WEFT_BASE_URL", "https://events.example")
	for _, rest := range []string{"", "/events/lantern-walk", "/events/bread-workshop", event} {
		for _, lang := range app.Languages {
			w := send("GET", "/"+string(lang)+rest+"?from=mail", nil)
			body := w.Body.String()
			if w.Code != 200 || strings.Count(body, `rel="alternate"`) != len(app.Languages) {
				t.Errorf("/%s%s: %d with %d alternates", lang, rest, w.Code, strings.Count(body, `rel="alternate"`))
			}
			for _, other := range app.Languages {
				want := `<link rel="alternate" href="https://events.example/` + string(other) + rest + `" hreflang="` + string(other) + `">`
				if !strings.Contains(body, want) {
					t.Errorf("/%s%s has no %s:\n%s", lang, rest, want, body)
				}
			}
		}
	}
}

func TestFailedForm(t *testing.T) {
	for _, test := range []struct{ name, seats, want string }{
		{"", "2", "Bitte ausfüllen."},
		{"Ada", "9", "Höchstens 8."},
		{"Ada", "0", "Mindestens 1."},
		{"Ada", "x", "Bitte prüfen."},
		{strings.Repeat("a", 61), "2", "Höchstens 60 Zeichen."},
	} {
		// The address counts, not the browser or the cookie.
		w := send("POST", "/de"+event, url.Values{"name": {test.name}, "seats": {test.seats}}, "Accept-Language", "en", "Cookie", "lang=en")
		body := html.UnescapeString(w.Body.String())
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `<html lang="de"`) || !strings.Contains(body, ">"+test.want+"<") || !strings.Contains(body, "Plätze buchen") {
			t.Errorf("%.10q, %q: %d, want %q in\n%s", test.name, test.seats, w.Code, test.want, body)
		}
	}
	if w := send("POST", "/de/events/bread-workshop", url.Values{"name": {"Ada"}, "seats": {"2"}}); w.Code != 422 || !strings.Contains(w.Body.String(), `role="alert">Noch 1 Platz<`) {
		t.Errorf("more seats than free: %d\n%s", w.Code, w.Body)
	}
	if w := send("POST", "/en"+event, url.Values{"seats": {"2"}}, "Accept-Language", "de"); !strings.Contains(w.Body.String(), ">This field is required.<") {
		t.Errorf("in English:\n%s", w.Body)
	}
}

func TestKitSpeaksGerman(t *testing.T) {
	body := send("GET", "/de"+event, nil).Body.String()
	for _, want := range []string{">Schließen<", `aria-label="Datum wählen"`, `aria-label="Voriger Monat"`, `data-weft-failed-text="Das wurde vielleicht nicht gesendet.`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in\n%s", want, body)
		}
	}
	for _, english := range []string{"Close", "Choose date", "Previous month"} {
		if strings.Contains(body, english) {
			t.Errorf("the German page says %q", english)
		}
	}
}
