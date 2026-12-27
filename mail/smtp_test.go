//go:build !weftdev

package mail

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// server is an SMTP server with configurable faults.
type server struct {
	implicit  bool
	noTLS     bool
	noAuth    bool
	reply     map[string]string // overrides the reply to a verb, a "RCPT <address>", or "." for the message
	stall     string            // verb to leave unanswered
	hangup    string            // verb to close the connection on
	config    *tls.Config
	addr      string
	mu        sync.Mutex
	commands  []string
	delivered []string
}

func (s *server) record(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, line)
}

func (s *server) seen(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.commands {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (s *server) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.delivered
}

func (s *server) serve(conn net.Conn) {
	defer conn.Close()
	encrypted := s.implicit
	if s.implicit {
		conn = tls.Server(conn, s.config)
	}
	in := bufio.NewReader(conn)
	say := func(line string) { conn.Write([]byte(line + "\r\n")) }
	if s.stall == "greeting" {
		in.ReadByte()
		return
	}
	say("220 test ESMTP")
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSuffix(line, "\r\n")
		s.record(line)
		verb, _, _ := strings.Cut(line, " ")
		if s.stall == verb {
			in.ReadByte()
			return
		}
		if s.hangup == verb {
			return
		}
		reply := s.reply[verb]
		if verb == "RCPT" && reply == "" {
			to, _, _ := strings.Cut(strings.TrimPrefix(line, "RCPT TO:<"), ">")
			reply = s.reply["RCPT "+to]
		}
		if reply != "" {
			say(reply)
			continue
		}
		switch verb {
		case "EHLO":
			say("250-test")
			if !encrypted && !s.noTLS {
				say("250-STARTTLS")
			}
			if !s.noAuth {
				say("250-AUTH PLAIN")
			}
			say("250 8BITMIME")
		case "STARTTLS":
			say("220 go")
			conn = tls.Server(conn, s.config)
			in = bufio.NewReader(conn)
			encrypted = true
		case "AUTH":
			say("235 ok")
		case "DATA":
			say("354 go")
			var body strings.Builder
			for {
				line, err := in.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				body.WriteString(strings.TrimPrefix(line, "."))
			}
			if s.stall == "." {
				in.ReadByte()
				return
			}
			if r := s.reply["."]; r != "" {
				say(r)
				continue
			}
			s.mu.Lock()
			s.delivered = append(s.delivered, body.String())
			s.mu.Unlock()
			say("250 queued")
		default:
			say("250 ok")
		}
	}
}

// start runs s on loopback and returns options that trust it.
func start(t *testing.T, s *server) SMTPOptions {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	s.config = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			wg.Go(func() { s.serve(conn) })
		}
	})
	t.Cleanup(func() { l.Close(); wg.Wait() })
	opts := SMTPOptions{Addr: l.Addr().String(), Username: "user", Password: "hunter2", TLSConfig: &tls.Config{RootCAs: roots}, Timeout: 10 * time.Second}
	if s.implicit {
		opts.TLS = TLSImplicit
	}
	return opts
}

func send(t *testing.T, ctx context.Context, opts SMTPOptions, m *Message) error {
	t.Helper()
	s, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(ctx, m)
	if err != nil && (strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "Hello") || !strings.HasPrefix(err.Error(), "mail: ")) {
		t.Errorf("error text: %v", err)
	}
	return err
}

func TestSMTPDelivers(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		s := &server{implicit: implicit}
		opts := start(t, s)
		opts.From = Address{Address: "default@example.com"}
		m := sample()
		m.From = Address{}
		m.Cc = []Address{m.To[0]}
		m.Bcc = []Address{{Address: "hidden@example.com"}}
		m.Text = ".leading dot\n"
		if err := send(t, t.Context(), opts, m); err != nil {
			t.Fatal(err)
		}
		got := s.messages()
		if len(got) != 1 || !strings.Contains(got[0], "\r\n.leading dot\r\n") || strings.Contains(got[0], "hidden@") {
			t.Fatalf("delivered %q", got)
		}
		if s.seen("MAIL FROM:<default@example.com>") != 1 || s.seen("RCPT") != 2 || s.seen("RCPT TO:<hidden@example.com>") != 1 || s.seen("AUTH PLAIN") != 1 {
			t.Fatalf("commands %q", s.commands)
		}
	}
}

func TestSMTPRefusesPlaintext(t *testing.T) {
	s := &server{noTLS: true}
	opts := start(t, s)
	if err := send(t, t.Context(), opts, sample()); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v", err)
	}
	if s.seen("AUTH")+s.seen("MAIL") != 0 {
		t.Fatalf("commands sent in the clear: %q", s.commands)
	}

	// An untrusted certificate must stop the send as well.
	s = &server{}
	opts = start(t, s)
	opts.TLSConfig = nil
	if err := send(t, t.Context(), opts, sample()); err == nil || IsPermanent(err) || s.seen("AUTH")+s.seen("MAIL") != 0 {
		t.Fatalf("untrusted certificate: %v, %q", err, s.commands)
	}

	s = &server{noTLS: true}
	opts = start(t, s)
	opts.TLS, opts.Username, opts.Password = TLSNone, "", ""
	if err := send(t, t.Context(), opts, sample()); err != nil || len(s.messages()) != 1 {
		t.Fatalf("explicit TLSNone: %v", err)
	}
}

func TestSMTPFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		server    *server
		permanent bool
	}{
		"no auth":        {&server{noAuth: true}, false},
		"bad password":   {&server{reply: map[string]string{"AUTH": "535 no"}}, false},
		"mail 4xx":       {&server{reply: map[string]string{"MAIL": "451 later"}}, false},
		"mail 5xx":       {&server{reply: map[string]string{"MAIL": "550 no"}}, true},
		"rcpt 4xx":       {&server{reply: map[string]string{"RCPT": "450 later"}}, false},
		"second rcpt":    {&server{reply: map[string]string{"RCPT bad@example.com": "550 unknown"}}, true},
		"data 4xx":       {&server{reply: map[string]string{"DATA": "451 later"}}, false},
		"message 4xx":    {&server{reply: map[string]string{".": "451 later"}}, false},
		"message 5xx":    {&server{reply: map[string]string{".": "554 spam"}}, true},
		"hangup at mail": {&server{hangup: "MAIL"}, false},
		"hangup at data": {&server{hangup: "DATA"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := tc.server
			opts := start(t, s)
			m := sample()
			m.To = append(m.To, Address{Address: "bad@example.com"})
			err := send(t, t.Context(), opts, m)
			if err == nil || IsPermanent(err) != tc.permanent {
				t.Fatalf("err = %v, permanent %t", err, IsPermanent(err))
			}
			if len(s.messages()) != 0 {
				t.Fatal("message delivered")
			}
			if name == "second rcpt" && s.seen("DATA") != 0 {
				t.Fatal("DATA sent after a refused recipient")
			}
		})
	}
}

func TestSMTPQuitFailureIsSuccess(t *testing.T) {
	s := &server{hangup: "QUIT"}
	if err := send(t, t.Context(), start(t, s), sample()); err != nil || len(s.messages()) != 1 {
		t.Fatalf("err = %v", err)
	}
}

func TestSMTPCancel(t *testing.T) {
	for _, stage := range []string{"greeting", "EHLO", "STARTTLS", "MAIL", "."} {
		s := &server{stall: stage}
		opts := start(t, s)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)
		began := time.Now()
		if err := send(t, ctx, opts, sample()); !errors.Is(err, context.Canceled) || IsPermanent(err) {
			t.Errorf("cancel at %s: %v", stage, err)
		}
		opts.Timeout = 100 * time.Millisecond
		if err := send(t, t.Context(), opts, sample()); !errors.Is(err, context.DeadlineExceeded) || IsPermanent(err) {
			t.Errorf("timeout at %s: %v", stage, err)
		}
		if time.Since(began) > 3*time.Second {
			t.Errorf("%s took %s", stage, time.Since(began))
		}
	}
}

func TestSMTPConcurrent(t *testing.T) {
	s := &server{}
	sender, err := NewSMTP(start(t, s))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	m := sample()
	for range 10 {
		wg.Go(func() {
			if err := sender.Send(t.Context(), m); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(s.messages()) != 10 {
		t.Fatalf("%d messages", len(s.messages()))
	}
}

func TestNewSMTPOptions(t *testing.T) {
	for name, opts := range map[string]SMTPOptions{
		"empty":          {},
		"no port":        {Addr: "a.test"},
		"no host":        {Addr: ":25"},
		"no password":    {Addr: "a.test:587", Username: "u"},
		"no username":    {Addr: "a.test:587", Password: "SECRET"},
		"plain password": {Addr: "127.0.0.1:25", Username: "u", Password: "SECRET", TLS: TLSNone},
		"bad from":       {Addr: "a.test:587", From: Address{Address: "x"}},
		"bad mode":       {Addr: "a.test:587", TLS: 9},
	} {
		if _, err := NewSMTP(opts); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for addr, want := range map[string]TLSMode{"a.test:465": TLSImplicit, "a.test:587": TLSStartTLS, "[::1]:25": TLSStartTLS} {
		config := &tls.Config{MinVersion: tls.VersionTLS10}
		s, err := NewSMTP(SMTPOptions{Addr: addr, TLSConfig: config})
		if err != nil || s.opts.TLS != want || s.opts.TLSConfig.MinVersion != tls.VersionTLS12 || config.ServerName != "" {
			t.Errorf("%s: %+v, %v", addr, s, err)
		}
	}
}

func TestProductionBinaryHasNoCapture(t *testing.T) {
	if testing.Short() {
		t.Skip("builds binaries")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	source := `package main
import "github.com/weftwood/weftwood/mail"
func main() {
	s, err := mail.NewSMTP(mail.SMTPOptions{})
	if err != nil { panic(err) }
	s.Send(nil, &mail.Message{})
}`
	mod := "module example.test/app\ngo 1.26.0\nrequire github.com/weftwood/weftwood v0.0.0\nreplace github.com/weftwood/weftwood => " + root + "\n"
	for name, content := range map[string]string{"main.go": source, "go.mod": mod} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for tag, want := range map[string]bool{"prod": false, "weftdev": true} {
		cmd := exec.Command("go", "build", "-tags", tag, "-o", tag, ".")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		data, err := os.ReadFile(filepath.Join(dir, tag))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(data), "WEFT_DEV_MAIL") || strings.Contains(string(data), "X-Weft-Rcpt-To"); got != want {
			t.Errorf("%s build contains capture code: %t", tag, got)
		}
	}
}
