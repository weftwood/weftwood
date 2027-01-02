package dev

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/internal/uikit"
	"github.com/weftwood/weftwood/mail"
)

const (
	mailID    = "00001797709260305039-0a1b2c3d"
	brokenID  = "00001797709260305040-0a1b2c3d"
	evilText  = `"><script>alert(1)</script>`
	evilProps = "X-Weft-Mail-From: a@b.test\r\nX-Weft-Rcpt-To: ada@example.com\r\nX-Weft-Rcpt-To: hidden@example.com\r\n"
)

func testInbox(t *testing.T) devHandler {
	t.Helper()
	b, err := newInbox(filepath.Join(t.TempDir(), "mail"))
	if err != nil {
		t.Fatal(err)
	}
	m := &mail.Message{
		From:    mail.Address{Name: evilText, Address: "app@example.com"},
		To:      []mail.Address{{Address: "ada@example.com"}},
		Subject: "é " + evilText,
		HTML:    "<html><head><title>x</title></head><body><header>" + strings.Repeat("x", mailClip) + "</header></body></html>",
		Text:    evilText,
		Attachments: []mail.Attachment{
			{Name: evilText + ".html", ContentType: "text/html", Data: []byte("<script>alert(1)</script>")},
		},
	}
	data, err := m.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for id, content := range map[string]string{mailID: evilProps + string(data), brokenID: "broken"} {
		if err := os.WriteFile(filepath.Join(b.dir, id+".eml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(b.dir), "secret.eml"), []byte("Subject: secret\r\n\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return devHandler{inbox: b, port: "4321"}
}

func TestMailInbox(t *testing.T) {
	h := testInbox(t)
	request := func(method, host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	get := func(method, path string) *httptest.ResponseRecorder { return request(method, "localhost:4321", path) }
	page := "/__weft/mail/" + mailID
	for path, wants := range map[string][]string{
		"/__weft/mail":     {"é &#34;&gt;&lt;script&gt;", "Unreadable message", `href="` + page + `"`, `http-equiv="refresh"`},
		page:               {"<dt>Bcc</dt><dd>hidden@example.com</dd>", "Gmail clips", `sandbox="allow-popups allow-popups-to-escape-sandbox"`, page + "/attachment/0"},
		"/__weft/mail.css": {"color-scheme"},
	} {
		w := get("GET", path)
		body, csp := w.Body.String(), w.Header().Get("Content-Security-Policy")
		for _, want := range wants {
			if w.Code != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("%s: status %d, missing %q", path, w.Code, want)
			}
		}
		if strings.Contains(body, "<script") || strings.Contains(csp, "unsafe") || !strings.Contains(csp, "default-src 'none'") ||
			w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: unsafe page, headers %v", path, w.Header())
		}
	}

	w := get("GET", page+"/html")
	if csp := w.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox allow-popups allow-popups-to-escape-sandbox; default-src 'none';") ||
		strings.Contains(csp, "allow-scripts") || strings.Contains(csp, "allow-same-origin") ||
		!strings.HasPrefix(w.Body.String(), `<html><head><base target="_blank"><title>`) {
		t.Errorf("preview: %v, %.80s", csp, w.Body)
	}
	w = get("GET", page+"/raw")
	if w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || !strings.HasPrefix(w.Body.String(), evilProps) {
		t.Errorf("raw: %v", w.Header())
	}
	w = get("GET", page+"/attachment/0")
	if w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") ||
		w.Body.String() != "<script>alert(1)</script>" {
		t.Errorf("attachment: %v %q", w.Header(), w.Body)
	}

	for path, want := range map[string]int{
		page + "/attachment/1":                     404,
		page + "/attachment/-1":                    404,
		page + "/other":                            404,
		"/__weft/mail/..%2fsecret":                 404,
		"/__weft/mail/..%2fsecret/raw":             404,
		"/__weft/mail/secret/raw":                  404,
		"/__weft/mail/" + mailID + ".eml/raw":      404,
		"/__weft/mail/" + mailID + "%0a/raw":       404,
		"/__weft/mail/" + brokenID:                 500,
		"/__weft/mail/99" + mailID[2:] + "/raw":    404,
		"/__weft/mail/" + mailID + "%2f..%2fx/raw": 404,
	} {
		if w := get("GET", path); w.Code != want {
			t.Errorf("%s: status %d, want %d", path, w.Code, want)
		}
	}
	for _, path := range []string{"/__weft/mail", page, page + "/html", page + "/raw"} {
		if w := get("POST", path); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: status %d", path, w.Code)
		}
		if w := request("GET", "evil.test:4321", path); w.Code != http.StatusForbidden {
			t.Errorf("rebound Host reached %s", path)
		}
	}
}

// inlineInbox serves one message with cid: images and a file attachment.
func inlineInbox(t *testing.T, id, content string) devHandler {
	t.Helper()
	b, err := newInbox(filepath.Join(t.TempDir(), "mail"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dir, id+".eml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return devHandler{inbox: b, port: "4321"}
}

func testMailGet(h devHandler, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "localhost:4321"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// testPNG and testGIF are real signatures long enough for http.DetectContentType.
func testPNG(size int) []byte {
	data := make([]byte, size)
	copy(data, "\x89PNG\r\n\x1a\nIHDR")
	return data
}

func testGIF(size int) []byte {
	data := make([]byte, size)
	copy(data, "GIF89a")
	return data
}

func TestMailInlineImages(t *testing.T) {
	const id = "00001797709260305050-0a1b2c3d"
	page := "/__weft/mail/" + id
	png := testPNG(64)
	gif := testGIF(32)
	// Bigger than mailClip: the size of the message must still come from the
	// small HTML part, not from the image data.
	big := testPNG(mailClip + 1024)
	src := `<html><head><title>x</title></head><body><img alt="Acme" width="120" src="cid:logo">` +
		`<img SRC="CID:badge@example.com" alt="Badge"><img alt='a"b' src="cid:a&#64;b" />` +
		`<img src="https://example.com/p.png">` +
		`<pre>&lt;img src="cid:logo"&gt;</pre><!-- <img src="cid:logo"> --></body></html>`
	m := &mail.Message{
		From:    mail.Address{Address: "app@example.com"},
		To:      []mail.Address{{Address: "ada@example.com"}},
		Subject: "Inline images",
		HTML:    src,
		Attachments: []mail.Attachment{
			{Name: "logo.png", ContentType: "image/png", Data: big, ContentID: "logo"},
			{Name: "badge.png", Data: png, ContentID: "badge@example.com"}, // octet-stream, sniffed
			{Name: "a.gif", ContentType: "image/gif", Data: gif, ContentID: "a@b"},
			{Name: "report.pdf", ContentType: "application/pdf", Data: []byte("%PDF")},
		},
	}
	data, err := m.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	h := inlineInbox(t, id, string(data))

	show := testMailGet(h, page)
	if body := show.Body.String(); show.Code != http.StatusOK || !strings.Contains(body, page+"/attachment/0") ||
		!strings.Contains(body, "report.pdf") || strings.Contains(body, "logo.png") ||
		strings.Contains(body, "badge.png") || strings.Contains(body, "a.gif") || strings.Contains(body, "Gmail clips") {
		t.Errorf("message page: status %d, attachments or size wrong: %.400s", show.Code, body)
	}
	if w := testMailGet(h, page+"/attachment/0"); w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "%PDF") {
		t.Errorf("attachment/0: status %d %q", w.Code, w.Body)
	}
	if w := testMailGet(h, page+"/attachment/1"); w.Code != http.StatusNotFound {
		t.Errorf("inline image listed as attachment: status %d", w.Code)
	}

	w := testMailGet(h, page+"/html")
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("preview: status %d", w.Code)
	}
	if csp := w.Header().Get("Content-Security-Policy"); csp !=
		"sandbox allow-popups allow-popups-to-escape-sandbox; default-src 'none'; img-src http: https: data:; style-src 'unsafe-inline'; font-src https:; frame-ancestors 'self'" {
		t.Errorf("preview CSP: %q", csp)
	}
	if !strings.Contains(body, `<html><head><base target="_blank"><title>`) {
		t.Errorf("preview: no base tag: %.120s", body)
	}
	for _, want := range []struct {
		name, media string
		data        []byte
	}{
		{"logo.png", "image/png", big},
		{"badge.png", "image/png", png},
		{"a.gif", "image/gif", gif},
	} {
		url := "data:" + want.media + ";base64," + base64.StdEncoding.EncodeToString(want.data)
		if !strings.Contains(body, url) {
			t.Errorf("preview: %s not inlined", want.name)
		}
	}
	if n := strings.Count(body, `src="data:`); n != 3 {
		t.Errorf("preview: %d images inlined, want 3: %.400s", n, body)
	}
	if !strings.Contains(body, `src="https://example.com/p.png"`) ||
		!strings.Contains(body, `alt="a&#34;b"`) ||
		!strings.Contains(body, `<pre>&lt;img src="cid:logo"&gt;</pre>`) ||
		!strings.Contains(body, `<!-- <img src="cid:logo"> -->`) {
		t.Errorf("preview: changed what it should not: %.400s", body)
	}
}

// A part is an attachment unless the preview shows it. Otherwise nobody would see it.
func TestMailPartsThatThePreviewDoesNotShow(t *testing.T) {
	const id = "00001797709260305051-0a1b2c3d"
	part := func(header, data string) string {
		return "--B\r\n" + header + "\r\nContent-Transfer-Encoding: BASE64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(data)) + "\r\n"
	}
	png := string(testPNG(64))
	src := `<html><head></head><body><img src="cid:unknown"><!-- <img src="cid:comment"> -->` +
		`<img src="cid:logo" src="https://example.com/other.png"><img src="https://example.com/first.png" src="cid:second">` +
		`<img src="cid:set" srcset="https://example.com/2x.png 2x"><img src="cid:pdf"><img src="cid:fake"><img src="cid:page">` +
		`<img src="cid:drawing"><a href="cid:link">x</a></body></html><img src="cid:logo`
	h := inlineInbox(t, id, "Subject: parts\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=\"B\"\r\n\r\n"+
		part("Content-Type: text/html; charset=utf-8\r\nContent-ID: <body>", src)+
		part("Content-Type: text/html\r\nContent-ID: <page>", "<script>alert(1)</script>")+
		part("Content-Type: image/png; name=\"x\\\" onclick=alert(1)\"\r\nContent-ID: <logo>", png)+
		part("Content-Type: image/svg+xml\r\nContent-ID: <drawing>", "<svg/>")+
		part("Content-Type: image/png\r\nContent-ID: <unused>", png)+
		part("Content-Type: image/png\r\nContent-ID: <comment>", png)+
		part("Content-Type: image/png\r\nContent-ID: <second>", png)+
		part("Content-Type: image/png\r\nContent-ID: <set>", png)+
		part("Content-Type: image/png\r\nContent-ID: <link>", png)+
		part("Content-Type: image/png\r\nContent-ID: <fake>", "not an image")+
		part("Content-Type: application/pdf\r\nContent-Disposition: attachment; filename=terms.pdf\r\nContent-ID: <pdf>", "%PDF")+
		part("Content-Type: text/plain\r\nContent-ID: <text>", "the text")+
		"--B--\r\n")

	// The preview has the two images and nothing else is different.
	want := strings.Replace(src, `cid:logo" src="https://example.com/other.png"`, `data:image/png;base64,`+base64.StdEncoding.EncodeToString([]byte(png))+`"`, 1)
	want = strings.Replace(want, `cid:drawing`, `data:image/svg+xml;base64,`+base64.StdEncoding.EncodeToString([]byte("<svg/>")), 1)
	want = strings.Replace(want, "<head>", `<head><base target="_blank">`, 1)
	if got := testMailGet(h, "/__weft/mail/"+id+"/html").Body.String(); got != want {
		t.Errorf("preview:\n%s\nwant\n%s", got, want)
	}

	body := testMailGet(h, "/__weft/mail/"+id).Body.String()
	for i, name := range []string{"page", "unused", "comment", "second", "set", "link", "fake", "terms.pdf"} {
		if !strings.Contains(body, fmt.Sprintf(`/attachment/%d">%s</a>`, i, name)) {
			t.Errorf("%s is not attachment %d:\n%s", name, i, body)
		}
	}
	if strings.Contains(body, "/attachment/8") || !strings.Contains(body, "<pre>the text</pre>") {
		t.Errorf("more attachments than expected, or no text:\n%s", body)
	}
	if got := testMailGet(h, "/__weft/mail/"+id+"/attachment/7").Body.String(); got != "%PDF" {
		t.Errorf("terms.pdf holds %q", got)
	}
}

// What the mail package sends: a file with a ContentID that the HTML does not show.
func TestMailUnusedContentID(t *testing.T) {
	const id = "00001797709260305052-0a1b2c3d"
	m := &mail.Message{
		From: mail.Address{Address: "app@example.com"}, To: []mail.Address{{Address: "ada@example.com"}},
		Subject: "Terms", HTML: "<p>See the terms.</p>",
		Attachments: []mail.Attachment{{Name: "terms.pdf", ContentType: "application/pdf", Data: []byte("%PDF"), ContentID: "terms"}},
	}
	data, err := m.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	h := inlineInbox(t, id, string(data))
	if body := testMailGet(h, "/__weft/mail/"+id).Body.String(); !strings.Contains(body, `/attachment/0">terms.pdf</a>`) {
		t.Errorf("terms.pdf is not listed:\n%s", body)
	}
}

func TestMailWatchLogsOnceAndPrunes(t *testing.T) {
	b, err := newInbox(filepath.Join(t.TempDir(), "mail"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range mailKeep + 5 {
		name := fmt.Sprintf("%020d-00000000.eml", i)
		content := "X-Weft-Rcpt-To: a@b.test\r\nSubject: =?utf-8?b?G1szMW0=?=\r\n\r\nx"
		if err := os.WriteFile(filepath.Join(b.dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 4*mailPoll)
	defer cancel()
	b.watch(ctx, "http://localhost:3000", log.New(&out, "", 0))
	if n := strings.Count(out.String(), "\n"); n != mailKeep+5 || strings.Contains(out.String(), "\x1b") {
		t.Errorf("%d log lines, want %d: %.200q", n, mailKeep+5, out.String())
	}
	if ids := b.ids(); len(ids) != mailKeep || !strings.HasPrefix(ids[0], fmt.Sprintf("%020d", 5)) {
		t.Errorf("%d messages kept, first %s", len(ids), ids[0])
	}
}

func TestBaseURL(t *testing.T) {
	for addr, want := range map[string]string{
		"127.0.0.1:3000": "http://127.0.0.1:3000",
		"192.0.2.7:80":   "http://192.0.2.7:80",
		"[::1]:3000":     "http://[::1]:3000",
		"0.0.0.0:3000":   "http://127.0.0.1:3000",
		"[::]:3000":      "http://127.0.0.1:3000",
	} {
		tcp, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := baseURL(tcp); got != want {
			t.Errorf("baseURL(%s) = %s, want %s", addr, got, want)
		}
	}
}

func TestMailFromDevApp(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles and runs a child binary")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	app := t.TempDir()
	for name, content := range map[string]string{
		"go.mod": "module example.test/app\n\ngo 1.26.0\nrequire github.com/weftwood/weftwood v0.0.0\n" +
			"replace github.com/weftwood/weftwood => " + strconv.Quote(root) + "\n",
		"weft.json": `{"output":"webassets","css":{"style":{"path":"app.css"}}}`,
		"app.css":   "body { color: black; }\n",
		"main.go": `package main

import (
	"flag"
	"log"
	"net/http"
	"os"

	"example.test/app/emails"
	"example.test/app/webassets"
	"github.com/weftwood/weftwood/mail"
)

func main() {
	addr := flag.String("addr", "", "listen address")
	flag.Parse()
	if os.Getenv("WEFT_DEV") != "1" {
		log.Fatal("WEFT_DEV is not set")
	}
	// No server is configured, which is fine under weft dev.
	sender, err := mail.NewSMTP(mail.SMTPOptions{})
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		m, err := mail.New(emails.Welcome, emails.WelcomeProps{Name: "Ada", URL: os.Getenv("WEFT_BASE_URL") + "/start"})
		if err == nil {
			m.To = []mail.Address{{Name: "Ada", Address: "ada@example.com"}}
			err = sender.Send(r.Context(), m)
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
		}
	})
	log.Fatal(http.ListenAndServe(*addr, webassets.Build.Mount(mux)))
}
`,
	} {
		if err := os.WriteFile(filepath.Join(app, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := uikit.Run("add", app, []string{"email"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	var out devLog
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, app, nil, &out) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()

	client := &http.Client{Timeout: time.Minute}
	fetch := func(method, path string) string {
		t.Helper()
		req, err := http.NewRequest(method, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d %v %s\n%s", method, path, res.StatusCode, err, body, out.String())
		}
		return string(body)
	}
	fetch("POST", "/send")
	list := fetch("GET", "/__weft/mail")
	link := regexp.MustCompile(`/__weft/mail/[0-9]{20}-[0-9a-f]{8}`).FindString(list)
	if link == "" || !strings.Contains(list, "Welcome, Ada") {
		t.Fatalf("inbox: %s", list)
	}
	if page := fetch("GET", link); !strings.Contains(page, "Get started ("+base+"/start)") || !strings.Contains(page, "dev@localhost") {
		t.Errorf("message page: %s", page)
	}
	if html := fetch("GET", link+"/html"); !strings.Contains(html, `<base target="_blank">`) || !strings.Contains(html, ">Get started</a>") {
		t.Errorf("preview: %s", html)
	}
	want := `weft dev: mail to "ada@example.com": "Welcome, Ada" ` + base + link
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(out.String(), want); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("log has no %q:\n%s", want, out.String())
		}
	}
}
