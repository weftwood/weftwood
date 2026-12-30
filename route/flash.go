package route

import (
	"encoding/base64"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	flashCookie   = "weft-flash"
	flashSeconds  = 60
	maxFlashBytes = 2000 // a cookie holds 4096, and base64 takes a third more
)

// FlashMessage is a message that one page shows once, such as "Note saved."
type FlashMessage struct {
	// Kind is a word for the look of the message, such as "success" or "error".
	Kind string
	// Text is empty when there is no message.
	Text string
}

var (
	flashNext = NewKey[FlashMessage]()
	flashSeen = NewKey[bool]() // whether this response shows the message
)

// Flash keeps a message for the next page that calls Flashed. Call it in an action,
// a handler or a server function, usually before a redirect. The last message wins.
// It is lost if the form has errors, if the action fails, or after a minute.
//
// The message travels in a cookie that scripts cannot read. It is not encrypted, and
// a text of more than 2000 bytes is cut. Calling Flash on a request not handled by
// the router is a safe no-op.
func Flash(r *http.Request, kind, text string) {
	flashNext.Set(r, FlashMessage{kind, text})
}

// Flashed returns the message that an earlier request left with Flash, or an empty
// one. The page that is answered shows it, so the next one gets no message. Call it
// in a loader or component of a layout or page, but not in a late section, whose
// response has already begun.
func Flashed(r *http.Request) FlashMessage {
	s := stateFromRequest(r)
	if s == nil {
		return FlashMessage{}
	}
	cookie, err := r.Cookie(cookieName(r, flashCookie))
	if err != nil || cookie.Value == "" {
		return FlashMessage{}
	}
	s.mu.Lock()
	begun := s.begun
	s.mu.Unlock()
	if begun {
		return FlashMessage{}
	}
	// A page that is loaded ahead may never be seen, so the message waits. An open
	// page that asks for its live blocks leaves it to the next one.
	ahead := isLiveRequest(r) || r.Header.Get("Weft-Nav") == "prefetch" || strings.Contains(r.Header.Get("Sec-Purpose"), "prefetch")
	flashSeen.Set(r, !ahead)
	if ahead {
		return FlashMessage{}
	}
	data, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || !utf8.Valid(data) {
		return FlashMessage{}
	}
	kind, text, _ := strings.Cut(string(data), "\n")
	return FlashMessage{kind, text}
}

// cookieName adds the prefix that keeps other subdomains from setting the cookie.
func cookieName(r *http.Request, name string) string {
	if IsHTTPS(r) {
		return "__Host-" + name
	}
	return name
}

func setFlashCookie(h http.Header, r *http.Request, value string, maxAge int) {
	h.Add("Set-Cookie", (&http.Cookie{
		Name: cookieName(r, flashCookie), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: IsHTTPS(r), SameSite: http.SameSiteLaxMode,
	}).String())
}

// sendFlash passes the message on to the next page.
func sendFlash(h http.Header, r *http.Request) {
	next, _ := flashNext.Get(r)
	if next.Text == "" {
		return
	}
	kind, _, _ := strings.Cut(next.Kind, "\n")
	text := kind + "\n" + next.Text
	if len(text) > maxFlashBytes {
		text = text[:maxFlashBytes]
	}
	setFlashCookie(h, r, base64.RawURLEncoding.EncodeToString([]byte(strings.ToValidUTF8(text, ""))), flashSeconds)
}

// showFlash forgets the message that the page in this response shows. The page is
// not stored, so that Back does not show the message again.
func (req *request) showFlash(h http.Header) {
	shown, asked := flashSeen.Get(req.r)
	if !asked || req.r.Method == http.MethodHead {
		return
	}
	if req.r.Method == http.MethodGet {
		h["Cache-Control"] = noStoreHeader
	}
	if next, _ := flashNext.Get(req.r); shown && next.Text == "" {
		setFlashCookie(h, req.r, "", -1)
	}
}
