package mail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"reflect"
	"strings"
	"testing"
	"time"
)

// checkWire asserts what every mail server may rely on.
func checkWire(t *testing.T, data []byte) {
	t.Helper()
	for line := range strings.SplitSeq(string(data), "\r\n") {
		if len(line) > 998 || strings.ContainsAny(line, "\r\n\x00") || !ascii(strings.ReplaceAll(line, "\t", " ")) {
			t.Fatalf("bad line %.80q (%d bytes)", line, len(line))
		}
	}
	header, _, _ := strings.Cut(string(data), "\r\n\r\n")
	for line := range strings.SplitSeq(header, "\r\n") {
		if strings.TrimSpace(line) == "" {
			t.Fatal("blank header line")
		}
	}
}

func sample() *Message {
	return &Message{
		From:    Address{Name: "Weft", Address: "app@example.com"},
		To:      []Address{{Name: "Ada Lovelace", Address: "ada@example.com"}},
		Subject: "Hello", HTML: "<p>Hi</p>", Text: "Hi\n",
	}
}

func read(t *testing.T, m *Message) *netmail.Message {
	t.Helper()
	data, err := m.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	checkWire(t, data)
	msg, err := netmail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	return msg
}

func parts(t *testing.T, contentType string, r io.Reader) []*multipart.Part {
	t.Helper()
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatal(err)
	}
	var out []*multipart.Part
	mr := multipart.NewReader(r, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		p.Header.Set("X-Body", string(data))
		out = append(out, p)
	}
}

func TestRoundTrip(t *testing.T) {
	long := strings.Repeat("slovo žluťoučký 🐎 ", 250)
	m := sample()
	m.From.Name = `Ødegård "Ø", Inc.`
	m.To = append(m.To, Address{Name: `Quote "Q" <x>`, Address: "q@example.com"}, Address{Address: "plain@example.com"})
	m.Cc = []Address{{Name: "=?utf-8?q?fake?=", Address: "cc@example.com"}}
	m.Bcc = []Address{{Name: "Secret", Address: "hidden@example.com"}}
	m.ReplyTo = []Address{{Address: "reply@example.com"}}
	m.Subject = long
	m.ID = "order-1@example.com"
	m.Date = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	m.Header = map[string]string{"List-Unsubscribe": "<https://a.test/u>", "X-Note": "é"}
	m.Text = ".\n.dot = 100%\n" + strings.Repeat("x", 3000) + "\ntrailing \nžluť\n"
	m.HTML = "<p>" + strings.Repeat("ž", 2000) + "</p>"
	binary := bytes.Repeat([]byte{0, 1, 2, 255}, 500)
	m.Attachments = []Attachment{
		{Name: "účet.pdf", ContentType: "application/pdf", Data: binary},
		{Name: "a b.txt", ContentType: "text/plain; charset=utf-8", Data: nil},
	}
	before := m.clone()

	msg := read(t, m)
	if !reflect.DeepEqual(before, m) {
		t.Error("Bytes modified the message")
	}
	raw, _ := m.Bytes()
	// Random boundaries can spell "bcc", so look for the header itself.
	if bytes.Contains(raw, []byte("hidden@")) || bytes.Contains(raw, []byte("Secret")) || bytes.Contains(bytes.ToLower(raw), []byte("\nbcc:")) {
		t.Error("Bcc leaked")
	}
	decoder := new(mime.WordDecoder)
	for name, want := range map[string]string{
		"Subject": strings.TrimSpace(long), "Message-Id": "<order-1@example.com>",
		"Date": "Sun, 20 Dec 2026 10:00:00 +0000", "List-Unsubscribe": "<https://a.test/u>", "X-Note": "é", "Mime-Version": "1.0",
	} {
		if got, err := decoder.DecodeHeader(msg.Header.Get(name)); err != nil || got != want {
			t.Errorf("%s = %.80q, %v", name, got, err)
		}
	}
	for name, want := range map[string][]Address{"From": {m.From}, "To": m.To, "Cc": m.Cc, "Reply-To": m.ReplyTo} {
		list, err := msg.Header.AddressList(name)
		if err != nil || len(list) != len(want) {
			t.Fatalf("%s: %v, %v", name, list, err)
		}
		for i := range list {
			if *list[i] != want[i] {
				t.Errorf("%s[%d] = %v, want %v", name, i, *list[i], want[i])
			}
		}
	}

	mixed := parts(t, msg.Header.Get("Content-Type"), msg.Body)
	if len(mixed) != 3 {
		t.Fatalf("%d parts", len(mixed))
	}
	alt := parts(t, mixed[0].Header.Get("Content-Type"), strings.NewReader(mixed[0].Header.Get("X-Body")))
	if len(alt) != 2 || !strings.HasPrefix(alt[0].Header.Get("Content-Type"), "text/plain") || !strings.HasPrefix(alt[1].Header.Get("Content-Type"), "text/html") {
		t.Fatalf("alternative parts: %v", alt)
	}
	if got := strings.ReplaceAll(alt[0].Header.Get("X-Body"), "\r\n", "\n"); got != m.Text {
		t.Errorf("text = %.200q", got)
	}
	if alt[1].Header.Get("X-Body") != m.HTML {
		t.Error("HTML changed")
	}
	if mixed[1].FileName() != "účet.pdf" || mixed[2].FileName() != "a b.txt" {
		t.Errorf("names %q, %q", mixed[1].FileName(), mixed[2].FileName())
	}
	got, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(mixed[1].Header.Get("X-Body"), "\r\n", ""))
	if err != nil || !bytes.Equal(got, binary) {
		t.Errorf("attachment changed: %v", err)
	}
}

func TestSingleBody(t *testing.T) {
	m := sample()
	m.HTML = ""
	msg := read(t, m)
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if msg.Header.Get("Content-Type") != "text/plain; charset=utf-8" || string(body) != "Hi\r\n" || err != nil {
		t.Fatalf("%v %q %v", msg.Header, body, err)
	}
	if id := msg.Header.Get("Message-Id"); !strings.HasSuffix(id, "@example.com>") || len(id) < 40 {
		t.Errorf("generated ID %q", id)
	}
}

func TestFolding(t *testing.T) {
	for _, subject := range []string{
		strings.Repeat("word ", 1000) + "end",
		"a" + strings.Repeat(" ", 300) + "b",
		strings.Repeat("x", 900),
		"=?utf-8?b?DQpCY2M6IHhAeS50ZXN0?=",
	} {
		m := sample()
		m.Subject = subject
		got, err := new(mime.WordDecoder).DecodeHeader(read(t, m).Header.Get("Subject"))
		// Go's reader joins folded lines with a single space.
		if err != nil || strings.Join(strings.Fields(got), " ") != strings.Join(strings.Fields(subject), " ") {
			t.Errorf("subject %.40q came back as %.40q, %v", subject, got, err)
		}
	}
}

func TestInvalidMessages(t *testing.T) {
	for name, change := range map[string]func(*Message){
		"no from":           func(m *Message) { m.From = Address{} },
		"no recipient":      func(m *Message) { m.To = nil },
		"no subject":        func(m *Message) { m.Subject = " " },
		"no body":           func(m *Message) { m.HTML, m.Text = "", "" },
		"subject CRLF":      func(m *Message) { m.Subject = "a\r\nBcc: SECRET@b.test" },
		"subject LF":        func(m *Message) { m.Subject = "é\nBcc: SECRET@b.test" },
		"subject NUL":       func(m *Message) { m.Subject = "SECRET\x00" },
		"subject too long":  func(m *Message) { m.Subject = strings.Repeat("SECRET", 200) },
		"name CRLF":         func(m *Message) { m.To[0].Name = "a\r\nBcc: SECRET@b.test" },
		"unicode name LF":   func(m *Message) { m.From.Name = "é\nSECRET" },
		"address CRLF":      func(m *Message) { m.To[0].Address = "a@b.test\r\nDATA SECRET" },
		"address brackets":  func(m *Message) { m.To[0].Address = "a@b.test> SIZE=SECRET" },
		"address list":      func(m *Message) { m.To[0].Address = "a@b.test, SECRET@b.test" },
		"address with name": func(m *Message) { m.To[0].Address = "SECRET <a@b.test>" },
		"address comment":   func(m *Message) { m.To[0].Address = "a@b.test (SECRET)" },
		"unicode address":   func(m *Message) { m.To[0].Address = "SECRETé@b.test" },
		"empty address":     func(m *Message) { m.To[0].Address = "" },
		"bcc address":       func(m *Message) { m.Bcc = []Address{{Address: "SECRET"}} },
		"reply-to CRLF":     func(m *Message) { m.ReplyTo = []Address{{Name: "\r\nSECRET", Address: "a@b.test"}} },
		"ID CRLF":           func(m *Message) { m.ID = "a@b\r\nBcc: SECRET" },
		"ID brackets":       func(m *Message) { m.ID = "<SECRET@b>" },
		"ID without @":      func(m *Message) { m.ID = "SECRET" },
		"header value":      func(m *Message) { m.Header = map[string]string{"X-A": "a\r\nBcc: SECRET"} },
		"header name":       func(m *Message) { m.Header = map[string]string{"X-A: SECRET\r\nX-B": "a"} },
		"header empty":      func(m *Message) { m.Header = map[string]string{"": "a"} },
		"header bcc":        func(m *Message) { m.Header = map[string]string{"bCC": "SECRET@b.test"} },
		"header content":    func(m *Message) { m.Header = map[string]string{"content-type": "SECRET"} },
		"header duplicate":  func(m *Message) { m.Header = map[string]string{"X-A": "a", "x-a": "SECRET"} },
		"attachment name":   func(m *Message) { m.Attachments = []Attachment{{Name: "a\r\nSECRET: b"}} },
		"attachment empty":  func(m *Message) { m.Attachments = []Attachment{{}} },
		"attachment type":   func(m *Message) { m.Attachments = []Attachment{{Name: "a", ContentType: "text/plain\r\nSECRET: b"}} },
		"attachment multi":  func(m *Message) { m.Attachments = []Attachment{{Name: "a", ContentType: "multipart/mixed"}} },
		"attachment long":   func(m *Message) { m.Attachments = []Attachment{{Name: strings.Repeat("SECRET", 200)}} },
	} {
		m := sample()
		change(m)
		data, err := m.Bytes()
		if err == nil || data != nil || !IsPermanent(err) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: err = %v, %d bytes", name, err, len(data))
		}
	}
}

func TestParseAddress(t *testing.T) {
	got, err := ParseAddress("Ada <ada@example.com>")
	if err != nil || got != (Address{Name: "Ada", Address: "ada@example.com"}) {
		t.Fatalf("%v, %v", got, err)
	}
	for _, bad := range []string{"", "ada", "é@example.com", "a@b.test, c@d.test"} {
		if _, err := ParseAddress(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestRecorder(t *testing.T) {
	var r Recorder
	m := sample()
	m.From = Address{}
	m.Attachments = []Attachment{{Name: "a", Data: []byte("x")}}
	if err := r.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	m.To[0].Name, m.Attachments[0].Data[0] = "changed", 'y'
	r.Messages()[0].To[0].Name = "changed"
	got := r.Messages()
	if len(got) != 1 || got[0].To[0].Name != "Ada Lovelace" || string(got[0].Attachments[0].Data) != "x" {
		t.Fatalf("recorded message changed: %+v", got[0])
	}
	if err := r.Send(t.Context(), &Message{}); !IsPermanent(err) {
		t.Fatalf("invalid message: %v", err)
	}
}
