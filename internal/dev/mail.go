package dev

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	netmail "net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	mailPoll = 250 * time.Millisecond
	mailKeep = 200
	mailClip = 102 << 10 // Gmail cuts longer HTML
)

//go:embed mail.html mail.css
var mailFiles embed.FS

var (
	mailPages = template.Must(template.ParseFS(mailFiles, "mail.html"))
	mailFile  = regexp.MustCompile(`^([0-9]{20}-[0-9a-f]{8})\.eml$`)
	mailHead  = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)
)

// inbox shows the emails the app sent under weft dev. The mail package writes
// them into the directory instead of connecting to a mail server.
type inbox struct {
	dir string
	mux *http.ServeMux
}

func newInbox(dir string) (*inbox, error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	b := &inbox{dir: dir, mux: http.NewServeMux()}
	b.mux.HandleFunc("GET /__weft/mail", b.list)
	b.mux.HandleFunc("GET /__weft/mail.css", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, mailFiles, "mail.css")
	})
	b.mux.HandleFunc("GET /__weft/mail/{id}", b.message(b.show))
	b.mux.HandleFunc("GET /__weft/mail/{id}/html", b.message(b.preview))
	b.mux.HandleFunc("GET /__weft/mail/{id}/raw", b.message(func(w http.ResponseWriter, _ *http.Request, m *mailMessage) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(m.raw)
	}))
	b.mux.HandleFunc("GET /__weft/mail/{id}/attachment/{n}", b.message(b.attachment))
	return b, nil
}

func (b *inbox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	b.mux.ServeHTTP(w, r)
}

// ids lists the stored messages, oldest first.
func (b *inbox) ids() []string {
	entries, _ := os.ReadDir(b.dir)
	var ids []string
	for _, entry := range entries {
		if m := mailFile.FindStringSubmatch(entry.Name()); m != nil {
			ids = append(ids, m[1])
		}
	}
	return ids
}

// watch logs each new message once and drops the oldest ones.
func (b *inbox) watch(ctx context.Context, base string, log *log.Logger) {
	seen := make(map[string]bool)
	tick := time.NewTicker(mailPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		ids := b.ids()
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			to, subject := "?", "unreadable message"
			if m, err := b.open(id, false); err == nil {
				subject = m.Subject
				if len(m.recipients) > 0 {
					to = m.recipients[0]
				}
			}
			// %q keeps control characters in a message off the terminal.
			log.Printf("weft dev: mail to %q: %q %s/__weft/mail/%s", to, subject, base, id)
		}
		for _, id := range ids[:max(0, len(ids)-mailKeep)] {
			_ = os.Remove(filepath.Join(b.dir, id+".eml"))
			delete(seen, id)
		}
	}
}

type mailMessage struct {
	ID, Subject, From, To, Cc, Bcc, ReplyTo string

	Date        time.Time
	HTML, Text  string
	Attachments []mailAttachment

	// inline holds the parts that carry a Content-ID: the images the HTML shows
	// with a cid: URL. They are not attachments and stay out of Attachments.
	inline map[string]mailAttachment

	recipients []string
	raw        []byte
}

type mailAttachment struct {
	Name, Type string
	Data       []byte
}

func (m *mailMessage) Clipped() bool { return len(m.HTML) > mailClip }
func (m *mailMessage) Size() string  { return kilobytes(len(m.HTML)) }

func (a mailAttachment) Size() string { return kilobytes(len(a.Data)) }

func kilobytes(n int) string { return fmt.Sprintf("%.1f KB", float64(n)/1024) }

// open parses what the mail package encoded, so the inbox shows what a mail
// server would have received.
func (b *inbox) open(id string, withBody bool) (*mailMessage, error) {
	raw, err := os.ReadFile(filepath.Join(b.dir, id+".eml"))
	if err != nil {
		return nil, err
	}
	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	header := func(name string) string {
		value := msg.Header.Get(name)
		if decoded, err := new(mime.WordDecoder).DecodeHeader(value); err == nil {
			return decoded
		}
		return value
	}
	m := &mailMessage{ID: id, raw: raw, Subject: header("Subject"), From: header("From"), To: header("To"),
		Cc: header("Cc"), ReplyTo: header("Reply-To"), recipients: msg.Header["X-Weft-Rcpt-To"]}
	m.Date, _ = msg.Header.Date()
	m.Bcc = strings.Join(hiddenRecipients(m.recipients, msg.Header), ", ")
	if withBody {
		err = m.read(msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding"), "", msg.Header.Get("Content-ID"), msg.Body)
	}
	return m, err
}

func hiddenRecipients(recipients []string, header netmail.Header) []string {
	visible := make(map[string]bool)
	for _, name := range []string{"To", "Cc"} {
		list, _ := header.AddressList(name)
		for _, a := range list {
			visible[a.Address] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(recipients), func(a string) bool { return visible[a] })
}

func (m *mailMessage) read(contentType, encoding, filename, contentID string, body io.Reader) error {
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return err
	}
	if strings.HasPrefix(media, "multipart/") {
		parts := multipart.NewReader(body, params["boundary"])
		for {
			part, err := parts.NextRawPart()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if err := m.read(part.Header.Get("Content-Type"), part.Header.Get("Content-Transfer-Encoding"), part.FileName(), part.Header.Get("Content-ID"), part); err != nil {
				return err
			}
		}
	}
	encoding = strings.ToLower(strings.TrimSpace(encoding))
	switch encoding {
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	cid := parseContentID(contentID)
	switch {
	case cid != "":
		if m.inline == nil {
			m.inline = make(map[string]mailAttachment)
		}
		m.inline[cid] = mailAttachment{filename, media, data}
	case filename != "":
		m.Attachments = append(m.Attachments, mailAttachment{filename, contentType, data})
	case media == "text/html":
		m.HTML = string(data)
	default:
		m.Text = string(data)
	}
	return nil
}

// parseContentID takes off the angle brackets a Content-ID header carries.
func parseContentID(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '<' && s[len(s)-1] == '>' {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// cidFromURL reports the content ID of a cid: URL.
func cidFromURL(raw string) (string, bool) {
	s := strings.Trim(raw, " \t\r\n\f")
	if len(s) < 4 || !strings.EqualFold(s[:4], "cid:") {
		return "", false
	}
	return s[4:], true
}

// inlineImageType reports a media type safe to inline as a data: URL.
func inlineImageType(att mailAttachment) (string, bool) {
	media := att.Type
	if media == "application/octet-stream" || media == "" {
		media = http.DetectContentType(att.Data)
	}
	if !strings.HasPrefix(media, "image/") {
		return "", false
	}
	return media, true
}

// inlineImages replaces the cid: URLs of an HTML part with data: URLs of the
// inline attachments they name. Anything else stays byte for byte: text,
// comments, styles and URLs the sandbox cannot load are left alone.
func inlineImages(src string, inline map[string]mailAttachment) string {
	if src == "" || len(inline) == 0 {
		return src
	}
	z := html.NewTokenizer(strings.NewReader(src))
	var out strings.Builder
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if !errors.Is(z.Err(), io.EOF) {
				out.Write(z.Raw())
			}
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			out.Write(z.Raw())
			continue
		}
		raw := slices.Clone(z.Raw())
		tok := z.Token()
		if tok.Data != "img" {
			out.Write(raw)
			continue
		}
		// Browsers and mail/html.go take the first src attribute only.
		inlined := false
		for i, a := range tok.Attr {
			if !strings.EqualFold(a.Key, "src") {
				continue
			}
			id, ok := cidFromURL(a.Val)
			if !ok {
				break
			}
			att, ok := inline[id]
			if !ok {
				break
			}
			media, safe := inlineImageType(att)
			if !safe {
				break
			}
			tok.Attr[i].Val = "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(att.Data)
			inlined = true
			break
		}
		if inlined {
			out.WriteString(tok.String())
			continue
		}
		out.Write(raw)
	}
	return out.String()
}

func (b *inbox) list(w http.ResponseWriter, _ *http.Request) {
	ids := b.ids()
	slices.Reverse(ids)
	messages := make([]*mailMessage, len(ids))
	for i, id := range ids {
		m, err := b.open(id, false)
		if err != nil {
			m = &mailMessage{ID: id, Subject: "Unreadable message"}
		}
		messages[i] = m
	}
	renderMail(w, "list", messages)
}

func renderMail(w http.ResponseWriter, name string, data any) {
	var page bytes.Buffer
	if err := mailPages.ExecuteTemplate(&page, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page.Bytes())
}

func (b *inbox) message(next func(http.ResponseWriter, *http.Request, *mailMessage)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !mailFile.MatchString(id + ".eml") {
			http.NotFound(w, r)
			return
		}
		m, err := b.open(id, true)
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Unreadable message", http.StatusInternalServerError)
			return
		}
		next(w, r, m)
	}
}

func (b *inbox) show(w http.ResponseWriter, _ *http.Request, m *mailMessage) {
	renderMail(w, "message", m)
}

// preview serves the HTML part for the sandboxed frame. An email is untrusted
// here: it may quote anything a user typed.
func (b *inbox) preview(w http.ResponseWriter, _ *http.Request, m *mailMessage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "sandbox allow-popups allow-popups-to-escape-sandbox; default-src 'none'; img-src http: https: data:; style-src 'unsafe-inline'; font-src https:; frame-ancestors 'self'")
	// Links open in a new tab because most sites refuse to load in a frame.
	const base = `<base target="_blank">`
	body := inlineImages(m.HTML, m.inline)
	if at := mailHead.FindStringIndex(body); at != nil {
		io.WriteString(w, body[:at[1]]+base+body[at[1]:])
	} else {
		io.WriteString(w, base+body)
	}
}

func (b *inbox) attachment(w http.ResponseWriter, r *http.Request, m *mailMessage) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(m.Attachments) {
		http.NotFound(w, r)
		return
	}
	a := m.Attachments[n]
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": a.Name})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", disposition)
	w.Write(a.Data)
}
