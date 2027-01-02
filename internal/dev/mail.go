package dev

import (
	"bytes"
	"cmp"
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

	// preview is HTML with the images of the message in it. Attachments holds
	// every part that the preview does not show.
	preview string

	recipients []string
	raw        []byte
}

type mailAttachment struct {
	Name, Type, cid string
	Data            []byte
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
		m.showImages()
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
	cid := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(contentID), "<"), ">")
	switch {
	case filename == "" && media == "text/html" && m.HTML == "":
		m.HTML = string(data)
	case filename == "" && media == "text/plain" && m.Text == "":
		m.Text = string(data)
	default:
		name := cmp.Or(filename, cid, media)
		m.Attachments = append(m.Attachments, mailAttachment{name, contentType, cid, data})
	}
	return nil
}

// showImages puts the images that an <img src="cid:..."> names into the preview, and takes
// them off the list of attachments. Everything else in the HTML stays byte for byte.
func (m *mailMessage) showImages() {
	m.preview = m.HTML
	if !slices.ContainsFunc(m.Attachments, func(a mailAttachment) bool { return a.cid != "" }) {
		return
	}
	shown := make(map[int]bool)
	var out strings.Builder
	z := html.NewTokenizer(strings.NewReader(m.HTML))
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		raw := string(z.Raw())
		if kind == html.StartTagToken || kind == html.SelfClosingTagToken {
			if tag := z.Token(); tag.Data == "img" {
				if i := m.showImage(tag); i >= 0 {
					shown[i] = true
					raw = tag.String()
				}
			}
		}
		out.WriteString(raw)
	}
	out.Write(z.Raw()) // a tag that never ends
	m.preview = out.String()
	var rest []mailAttachment
	for i, a := range m.Attachments {
		if !shown[i] {
			rest = append(rest, a)
		}
	}
	m.Attachments = rest
}

// showImage changes the cid: URL of an <img> to a data: URL, and returns the index of the
// attachment, or -1 if the browser would not show one.
func (m *mailMessage) showImage(img html.Token) int {
	if slices.ContainsFunc(img.Attr, func(a html.Attribute) bool { return a.Key == "srcset" }) {
		return -1 // the browser takes that instead
	}
	at := slices.IndexFunc(img.Attr, func(a html.Attribute) bool { return a.Key == "src" })
	if at < 0 {
		return -1
	}
	url := strings.Trim(img.Attr[at].Val, " \t\r\n\f")
	if len(url) <= 4 || !strings.EqualFold(url[:4], "cid:") {
		return -1
	}
	i := slices.IndexFunc(m.Attachments, func(a mailAttachment) bool { return a.cid == url[4:] })
	if i < 0 {
		return -1
	}
	media := m.Attachments[i].imageType()
	if media == "" {
		return -1
	}
	img.Attr[at].Val = "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(m.Attachments[i].Data)
	return i
}

// imageType returns the type of an image that browsers show, or "".
func (a mailAttachment) imageType() string {
	if media := http.DetectContentType(a.Data); strings.HasPrefix(media, "image/") {
		return media
	}
	// The data does not tell these two.
	if media, _, _ := mime.ParseMediaType(a.Type); media == "image/svg+xml" || media == "image/avif" {
		return media
	}
	return ""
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
	if at := mailHead.FindStringIndex(m.preview); at != nil {
		io.WriteString(w, m.preview[:at[1]]+base+m.preview[at[1]:])
	} else {
		io.WriteString(w, base+m.preview)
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
