package app

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/route"
)

const langCookie = "lang"

// langOf is the language in the address. Without one, as on the start page, it is the one
// that people chose before, or else the one that their browser asks for.
func langOf(r *http.Request) Lang {
	first, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if lang, ok := ParseLang(first); ok {
		return lang
	}
	if cookie, err := r.Cookie(langCookie); err == nil {
		if lang, ok := ParseLang(cookie.Value); ok {
			return lang
		}
	}
	return preferred(r.Header.Get("Accept-Language"))
}

// preferred reads a header such as "de-AT,de;q=0.9,en;q=0.5". The highest q wins, and the
// first one of equals. q=0 means "not this one".
func preferred(header string) Lang {
	best, bestQ := English, 0.0
	for part := range strings.SplitSeq(strings.ToLower(header), ",") {
		tag, weight, weighted := strings.Cut(part, ";")
		base, _, _ := strings.Cut(strings.TrimSpace(tag), "-")
		lang, ok := ParseLang(base)
		if !ok {
			continue
		}
		q := 1.0
		if weighted {
			value, _ := strings.CutPrefix(strings.TrimSpace(weight), "q=")
			q, _ = strconv.ParseFloat(value, 64) // 0 if it is not a number
		}
		if q > bestQ && q <= 1 {
			best, bestQ = lang, q
		}
	}
	return best
}

// In is the address of the same page in this language. Without a language in it, it stays.
func (l Lang) In(path string) string {
	first, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if _, ok := ParseLang(first); !ok {
		return path
	}
	return strings.TrimSuffix(Path.ByLang(string(l))+"/"+rest, "/")
}

// FormMessage words the checks of form fields.
func FormMessage(r *http.Request, p route.FormProblem) string {
	return langOf(r).T().Problem(p)
}
