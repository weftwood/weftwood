// Package mail renders .weft components as emails and sends them.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/weftwood/weftwood/render"
)

// Address is a mailbox with an optional display name.
type Address = netmail.Address

// ParseAddress reads "ada@example.com" or "Ada <ada@example.com>".
func ParseAddress(s string) (Address, error) {
	a, err := netmail.ParseAddress(s)
	if err != nil {
		return Address{}, permanent("invalid address")
	}
	return *a, checkAddress(*a)
}

// Message is one email. Sending never modifies it.
type Message struct {
	From                 Address // the sender's default when empty
	To, Cc, Bcc, ReplyTo []Address
	Subject, HTML, Text  string

	// ID is the Message-ID without angle brackets. Each send generates one
	// when it is empty. Set it to keep retries of one message recognizable.
	ID          string
	Date        time.Time // the time of sending when zero
	Header      map[string]string
	Attachments []Attachment
}

// Attachment is a file sent with a message. ContentType defaults to
// application/octet-stream.
type Attachment struct {
	Name, ContentType string
	Data              []byte

	// ContentID makes the file an image of the HTML: <img src="cid:logo"> shows
	// the attachment with the ContentID "logo".
	ContentID string
}

// Sender delivers messages. SMTP and Recorder implement it.
type Sender interface {
	Send(ctx context.Context, m *Message) error
}

// New renders a compiled component such as emails.Welcome. The subject comes
// from its <title> and the plain text alternative from its content. Markup
// that cannot work in an email is an error.
func New[P any](component func(io.Writer, P, render.Children) error, props P) (*Message, error) {
	var buf bytes.Buffer
	if err := component(&buf, props, nil); err != nil {
		return nil, fmt.Errorf("mail: render: %w", err)
	}
	return fromHTML(buf.String())
}

func fromHTML(src string) (*Message, error) {
	doc, err := parse(src)
	if err != nil {
		return nil, permanent("%w", err)
	}
	m := &Message{HTML: src}
	if title := doc.find("title"); title != nil {
		for _, text := range title.children {
			m.Subject += text.text
		}
		m.Subject = printable(strings.Join(strings.Fields(strings.ToValidUTF8(m.Subject, "\uFFFD")), " "))
	}
	if m.Text = plainText(doc); m.Text != "" {
		m.Text += "\n"
	}
	return m, nil
}

type permanentError struct{ err error }

func (e *permanentError) Error() string { return "mail: " + e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func permanent(format string, args ...any) error {
	return &permanentError{fmt.Errorf(format, args...)}
}

// IsPermanent reports whether sending the same message again would fail the
// same way: the message is invalid, or the server refused it for good.
func IsPermanent(err error) bool {
	var target *permanentError
	return errors.As(err, &target)
}

// envelope is an encoded message with the addresses SMTP needs beside it.
type envelope struct {
	from string
	to   []string
	data []byte
}

// Bytes encodes the message as it is sent. Bcc recipients are left out.
func (m *Message) Bytes() ([]byte, error) {
	env, err := m.encode(Address{})
	return env.data, err
}

func (m *Message) encode(defaultFrom Address) (envelope, error) {
	from := m.From
	if from == (Address{}) {
		from = defaultFrom
	}
	env := envelope{from: from.Address}
	if err := checkAddress(from); err != nil {
		return envelope{}, fmt.Errorf("%w (From)", err)
	}
	for _, list := range [][]Address{m.To, m.Cc, m.Bcc, m.ReplyTo} {
		for _, a := range list {
			if err := checkAddress(a); err != nil {
				return envelope{}, err
			}
		}
	}
	for _, a := range slices.Concat(m.To, m.Cc, m.Bcc) {
		if !slices.Contains(env.to, a.Address) {
			env.to = append(env.to, a.Address)
		}
	}
	if len(env.to) == 0 {
		return envelope{}, permanent("message has no recipients")
	}
	if strings.TrimSpace(m.Subject) == "" {
		return envelope{}, permanent("message has no subject")
	}
	if m.HTML == "" && m.Text == "" {
		return envelope{}, permanent("message has no body")
	}

	id := m.ID
	if id == "" {
		var random [16]byte
		rand.Read(random[:])
		id = hex.EncodeToString(random[:]) + from.Address[strings.LastIndexByte(from.Address, '@'):]
	} else if local, domain, ok := strings.Cut(id, "@"); !ok || local == "" || domain == "" ||
		strings.ContainsAny(id, " <>") || !ascii(id) {
		return envelope{}, permanent("invalid message ID")
	}
	date := m.Date
	if date.IsZero() {
		date = time.Now()
	}

	var h header
	h.addresses("From", []Address{from})
	h.addresses("To", m.To)
	h.addresses("Cc", m.Cc)
	h.addresses("Reply-To", m.ReplyTo)
	h.add("Subject", encodeWords(strings.TrimSpace(m.Subject)))
	h.add("Date", date.Format(time.RFC1123Z))
	h.add("Message-ID", "<"+id+">")
	if err := h.extra(m.Header); err != nil {
		return envelope{}, err
	}
	h.add("MIME-Version", "1.0")

	body, err := m.body()
	if err != nil {
		return envelope{}, err
	}
	for _, name := range slices.Sorted(maps.Keys(body.header)) {
		h.add(name, body.header.Get(name))
	}
	if h.err != nil {
		return envelope{}, h.err
	}
	h.buf.WriteString("\r\n")
	h.buf.Write(body.data)
	env.data = h.buf.Bytes()
	return env, nil
}

// checkAddress keeps its argument out of the error, which may be logged.
func checkAddress(a Address) error {
	if !ascii(a.Address) {
		return permanent("email addresses outside ASCII are not supported")
	}
	parsed, err := netmail.ParseAddress(a.Address)
	if err != nil || parsed.Name != "" || parsed.Address != a.Address || strings.ContainsAny(a.Address, " <>") {
		return permanent("invalid address")
	}
	if hasControl(a.Name) {
		return permanent("control character in an address name")
	}
	return nil
}

func ascii(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r <= ' ' && r != ' ' || r > '~' }) < 0
}

func hasControl(s string) bool { return strings.IndexFunc(s, unicode.IsControl) >= 0 }

// header collects encoded header lines and the first error.
type header struct {
	buf bytes.Buffer
	err error
}

const (
	foldColumn = 76
	lineLimit  = 998
)

// add writes one header, folded at spaces where that is possible.
func (h *header) add(name, value string) {
	if h.err != nil {
		return
	}
	if hasControl(value) {
		h.err = permanent("control character in the %s header", name)
		return
	}
	line := name + ":"
	first := true
	for value != "" {
		// A token is a word with the spaces before it.
		end := len(value) - len(strings.TrimLeft(value, " "))
		if next := strings.IndexByte(value[end:], ' '); next >= 0 {
			end += next
		} else {
			end = len(value)
		}
		token := value[:end]
		value = value[end:]
		if first {
			token = " " + token
		} else if len(line)+len(token) > foldColumn && strings.TrimSpace(token) != "" {
			h.line(name, line)
			line = ""
		}
		first = false
		line += token
	}
	h.line(name, line)
}

func (h *header) line(name, line string) {
	if len(line) > lineLimit {
		h.err = permanent("the %s header has a line that is too long", name)
		return
	}
	h.buf.WriteString(line + "\r\n")
}

func (h *header) addresses(name string, list []Address) {
	if len(list) == 0 {
		return
	}
	encoded := make([]string, len(list))
	for i, a := range list {
		if words := encodeWords(a.Name); words != a.Name {
			encoded[i] = words + " <" + a.Address + ">"
		} else {
			encoded[i] = a.String()
		}
	}
	h.add(name, strings.Join(encoded, ", "))
}

var reserved = words("bcc cc date from message-id mime-version reply-to resent-bcc return-path subject to")

func (h *header) extra(extra map[string]string) error {
	seen := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(extra)) {
		lower := strings.ToLower(name)
		if name == "" || strings.ContainsAny(name, " :") || !ascii(name) {
			return permanent("invalid header name")
		}
		if reserved[lower] || strings.HasPrefix(lower, "content-") {
			return permanent("set %s through the message fields", textproto.CanonicalMIMEHeaderKey(name))
		}
		if seen[lower] {
			return permanent("duplicate %s header", textproto.CanonicalMIMEHeaderKey(name))
		}
		seen[lower] = true
		if hasControl(extra[name]) {
			return permanent("control character in the %s header", name)
		}
		h.add(name, encodeWords(strings.TrimSpace(extra[name])))
	}
	return nil
}

// encodeWords returns plain ASCII unchanged and other text as RFC 2047 words
// separated by spaces, which the header folds. mime.WordEncoder would leave
// ASCII text alone that already looks like an encoded word.
func encodeWords(s string) string {
	if hasControl(s) || ascii(s) && !strings.Contains(s, "=?") {
		return s
	}
	s = strings.ToValidUTF8(s, "\uFFFD")
	const size = 36 // a 60 character word, which fits beside a header name
	var words []string
	for s != "" {
		end := min(size, len(s))
		for end < len(s) && !utf8.RuneStart(s[end]) {
			end--
		}
		words = append(words, "=?utf-8?b?"+base64.StdEncoding.EncodeToString([]byte(s[:end]))+"?=")
		s = s[end:]
	}
	return strings.Join(words, " ")
}

// part is an encoded body with its own headers.
type part struct {
	header textproto.MIMEHeader
	data   []byte
}

func (m *Message) body() (part, error) {
	var images, files []part
	ids := make(map[string]string) // by their lower case, since some mail clients ignore case
	for _, a := range m.Attachments {
		p, err := attachmentPart(a)
		if err != nil {
			return part{}, err
		}
		if a.ContentID == "" {
			files = append(files, p)
			continue
		}
		lower := strings.ToLower(a.ContentID)
		if ids[lower] != "" {
			return part{}, permanent("two attachments have the same content ID")
		}
		ids[lower] = a.ContentID
		images = append(images, p)
	}
	if len(images) > 0 && m.HTML == "" {
		return part{}, permanent("an attachment with a content ID needs HTML that shows it")
	}
	for _, id := range imageIDs(m.HTML) {
		if id == "" || ids[strings.ToLower(id)] != id {
			return part{}, permanent("an <img> has a cid URL without an attachment of that content ID")
		}
	}
	var bodies []part
	if m.Text != "" {
		bodies = append(bodies, textPart("text/plain", m.Text))
	}
	if m.HTML != "" {
		p := textPart("text/html", m.HTML)
		if len(images) > 0 {
			p = join("multipart/related", append([]part{p}, images...))
		}
		bodies = append(bodies, p)
	}
	body := bodies[0]
	if len(bodies) > 1 {
		body = join("multipart/alternative", bodies)
	}
	if len(files) == 0 {
		return body, nil
	}
	return join("multipart/mixed", append([]part{body}, files...)), nil
}

func newPart(contentType, encoding string, data []byte) part {
	return part{textproto.MIMEHeader{
		"Content-Type":              {contentType},
		"Content-Transfer-Encoding": {encoding},
	}, data}
}

func textPart(contentType, text string) part {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	io.WriteString(w, strings.ToValidUTF8(text, "\uFFFD"))
	w.Close()
	return newPart(contentType+"; charset=utf-8", "quoted-printable", buf.Bytes())
}

func attachmentPart(a Attachment) (part, error) {
	contentType := a.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if a.Name == "" || hasControl(a.Name) || hasControl(contentType) {
		return part{}, permanent("invalid attachment name or type")
	}
	media, params, err := mime.ParseMediaType(contentType)
	if err == nil {
		contentType = mime.FormatMediaType(media, params)
	}
	kind := "attachment"
	if a.ContentID != "" {
		if !validContentID(a.ContentID) {
			return part{}, permanent("invalid attachment content ID")
		}
		kind = "inline"
	}
	disposition := mime.FormatMediaType(kind, map[string]string{"filename": strings.ToValidUTF8(a.Name, "\uFFFD")})
	if err != nil || contentType == "" || disposition == "" || !strings.Contains(media, "/") ||
		strings.HasPrefix(media, "multipart/") || strings.HasPrefix(media, "message/") {
		return part{}, permanent("invalid attachment name or type")
	}
	if len(disposition) > lineLimit/2 || len(contentType) > lineLimit/2 {
		return part{}, permanent("attachment name or type is too long")
	}
	encoded := base64.StdEncoding.EncodeToString(a.Data)
	var buf bytes.Buffer
	for chunk := range slices.Chunk([]byte(encoded), 76) {
		buf.Write(chunk)
		buf.WriteString("\r\n")
	}
	p := newPart(contentType, "base64", buf.Bytes())
	p.header.Set("Content-Disposition", disposition)
	if a.ContentID != "" {
		p.header.Set("Content-ID", "<"+a.ContentID+">")
	}
	return p, nil
}

func join(contentType string, parts []part) part {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		// Writes to a bytes.Buffer cannot fail.
		out, _ := w.CreatePart(p.header)
		out.Write(p.data)
	}
	w.Close()
	return part{textproto.MIMEHeader{
		"Content-Type": {contentType + "; boundary=" + w.Boundary()},
	}, buf.Bytes()}
}
