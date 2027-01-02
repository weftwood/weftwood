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
	stallOnce string            // verb to stall on exactly once, then clear
	hangup    string            // verb to close the connection on
	config    *tls.Config
	addr      string
	mu        sync.Mutex
	commands  []string
	delivered []string

	// dropAfter, when positive, counts down in DATA: after replying "250
	// queued" it closes the server side of the connection instead, so pooled
	// connections go stale.
	dropAfter int
	// onData, when non-nil, runs in DATA right before the "250 queued" reply,
	// letting tests synchronize concurrent sends deterministically.
	onData func()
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
		s.mu.Lock()
		stall := s.stallOnce == verb
		if stall {
			s.stallOnce = ""
		}
		s.mu.Unlock()
		if stall {
			// Go completely silent on this verb without replying or closing.
			in.ReadByte()
			return
		}
		if s.hangup == verb {
			return
		}
		s.mu.Lock()
		reply := s.reply[verb]
		if verb == "RCPT" && reply == "" {
			to, _, _ := strings.Cut(strings.TrimPrefix(line, "RCPT TO:<"), ">")
			reply = s.reply["RCPT "+to]
		}
		s.mu.Unlock()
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
			s.mu.Lock()
			r := s.reply["."]
			onData := s.onData
			s.mu.Unlock()
			if r != "" {
				say(r)
				continue
			}
			s.mu.Lock()
			s.delivered = append(s.delivered, body.String())
			s.mu.Unlock()
			if onData != nil {
				onData()
			}
			say("250 queued")
			s.mu.Lock()
			drop := s.dropAfter > 0
			if drop {
				s.dropAfter--
			}
			s.mu.Unlock()
			if drop {
				return
			}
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

func TestSMTPReuse(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		s := &server{implicit: implicit}
		opts := start(t, s)
		opts.MaxIdle = 2
		sender, err := NewSMTP(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sender.Close() })
		m := sample()
		for range 5 {
			if err := sender.Send(t.Context(), m); err != nil {
				t.Fatal(err)
			}
		}
		if len(s.messages()) != 5 {
			t.Fatalf("delivered %d messages", len(s.messages()))
		}
		// net/smtp re-sends EHLO after STARTTLS upgrades the connection, so a
		// STARTTLS run greets twice and an implicit TLS run greets once.
		wantEHLO := 1
		if !implicit {
			wantEHLO = 2
		}
		if s.seen("EHLO") != wantEHLO || s.seen("AUTH PLAIN") != 1 || s.seen("RSET") != 4 || s.seen("MAIL") != 5 {
			t.Fatalf("commands %q", s.commands)
		}
		if err := sender.Close(); err != nil {
			t.Fatal(err)
		}
		if s.seen("QUIT") != 1 {
			t.Fatalf("commands %q", s.commands)
		}
	}
}

func TestSMTPClose(t *testing.T) {
	s := &server{}
	sender, err := NewSMTP(start(t, s))
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if err := sender.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := sender.Send(t.Context(), sample()); err == nil || err.Error() != "mail: SMTP sender is closed" {
		t.Fatalf("Send after Close: %v", err)
	}
	if _, err := NewSMTP(SMTPOptions{Addr: "a.test:587", MaxIdle: -1}); err == nil || err.Error() != "mail: SMTP MaxIdle must not be negative" {
		t.Fatalf("negative MaxIdle: %v", err)
	}
}

func TestSMTPReuseStaleReconnect(t *testing.T) {
	s := &server{dropAfter: 1}
	opts := start(t, s)
	opts.MaxIdle = 2
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sender.Close() })
	m := sample()
	for range 3 {
		if err := sender.Send(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.messages()) != 3 {
		t.Fatalf("delivered %d messages", len(s.messages()))
	}
	// Send 1's connection is dropped by the server after the reply, so Send 2
	// reconnects transparently; Send 3 reuses that fresh connection.
	if s.seen("AUTH PLAIN") != 2 || s.seen("MAIL") != 3 || s.seen("RSET") != 1 {
		t.Fatalf("commands %q", s.commands)
	}
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if s.seen("QUIT") != 1 {
		t.Fatalf("commands %q", s.commands)
	}
}

func TestSMTPReuseSilentServer(t *testing.T) {
	s := &server{stallOnce: "RSET"}
	opts := start(t, s)
	opts.MaxIdle = 2
	opts.Timeout = 5 * time.Second
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	if sender.resetTimeout != 2*time.Second {
		t.Fatalf("default resetTimeout = %v", sender.resetTimeout)
	}
	sender.resetTimeout = 80 * time.Millisecond
	t.Cleanup(func() { sender.Close() })

	if err := sender.Send(t.Context(), sample()); err != nil {
		t.Fatal(err)
	}
	if s.seen("AUTH PLAIN") != 1 {
		t.Fatalf("commands %q", s.commands)
	}
	began := time.Now()
	if err := sender.Send(t.Context(), sample()); err != nil {
		t.Fatal(err)
	}
	// The silent RSET must be dropped quickly and a fresh connection dialed,
	// not hang for the whole send Timeout.
	if elapsed := time.Since(began); elapsed >= 2*time.Second {
		t.Fatalf("second Send took %v", elapsed)
	}
	if len(s.messages()) != 2 || s.seen("AUTH PLAIN") != 2 || s.seen("RSET") != 1 {
		t.Fatalf("delivered %d, commands %q", len(s.messages()), s.commands)
	}
	if err := sender.Send(t.Context(), sample()); err != nil {
		t.Fatal(err)
	}
	if s.seen("AUTH PLAIN") != 2 || s.seen("RSET") != 2 || len(s.messages()) != 3 {
		t.Fatalf("reconnected connection not reused: delivered %d, commands %q", len(s.messages()), s.commands)
	}

	// Caller cancellation during a silent RSET must surface context.Canceled
	// without reconnecting.
	s2 := &server{stall: "RSET"}
	opts2 := start(t, s2)
	opts2.MaxIdle = 2
	opts2.Timeout = 5 * time.Second
	sender2, err := NewSMTP(opts2)
	if err != nil {
		t.Fatal(err)
	}
	sender2.resetTimeout = 2 * time.Second
	t.Cleanup(func() { sender2.Close() })
	if err := sender2.Send(t.Context(), sample()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancelAfter := time.AfterFunc(80*time.Millisecond, cancel)
	defer func() { cancelAfter.Stop(); cancel() }()
	begin := time.Now()
	err = sender2.Send(ctx, sample())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled RSET: %v", err)
	}
	if elapsed := time.Since(begin); elapsed >= time.Second {
		t.Fatalf("canceled Send took %v", elapsed)
	}
	if s2.seen("AUTH PLAIN") != 1 {
		t.Fatalf("canceled send reconnected: commands %q", s2.commands)
	}
}

func TestSMTPReusePermanentNoRetry(t *testing.T) {
	s := &server{}
	opts := start(t, s)
	opts.MaxIdle = 2
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sender.Close() })
	m := sample()
	if err := sender.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if s.seen("AUTH PLAIN") != 1 {
		t.Fatalf("commands %q", s.commands)
	}
	s.mu.Lock()
	s.reply = map[string]string{"MAIL": "550 blocked"}
	s.mu.Unlock()
	err = sender.Send(t.Context(), m)
	if err == nil || !IsPermanent(err) {
		t.Fatalf("blocked MAIL: err = %v", err)
	}
	// A permanent error must not reconnect and retry.
	if s.seen("AUTH PLAIN") != 1 || s.seen("MAIL") != 2 {
		t.Fatalf("commands %q", s.commands)
	}
	s.mu.Lock()
	s.reply = nil
	s.mu.Unlock()
	if err := sender.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	// The errored connection was discarded, not pooled, so this dials fresh.
	if s.seen("AUTH PLAIN") != 2 || len(s.messages()) != 2 {
		t.Fatalf("commands %q, delivered %d", s.commands, len(s.messages()))
	}
	s.mu.Lock()
	s.reply = map[string]string{"RCPT": "550 unknown"}
	s.mu.Unlock()
	err = sender.Send(t.Context(), m)
	if err == nil || !IsPermanent(err) {
		t.Fatalf("blocked RCPT: err = %v", err)
	}
	if s.seen("AUTH PLAIN") != 2 {
		t.Fatalf("commands %q", s.commands)
	}
	s.mu.Lock()
	s.reply = nil
	s.mu.Unlock()
	if err := sender.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if s.seen("AUTH PLAIN") != 3 || len(s.messages()) != 3 {
		t.Fatalf("commands %q, delivered %d", s.commands, len(s.messages()))
	}
}

func TestSMTPReuseIdleExpiry(t *testing.T) {
	s := &server{}
	opts := start(t, s)
	opts.MaxIdle = 2
	opts.IdleTimeout = 10 * time.Second
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sender.Close() })
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	sender.now = func() time.Time { return now }
	m := sample()
	if err := sender.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if s.seen("AUTH PLAIN") != 1 {
		t.Fatalf("commands %q", s.commands)
	}
	now = now.Add(9 * time.Second)
	if err := sender.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if s.seen("AUTH PLAIN") != 1 || s.seen("RSET") != 1 {
		t.Fatalf("connection not reused within the idle timeout: commands %q", s.commands)
	}
	now = now.Add(10 * time.Second)
	if err := sender.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	// At the exact IdleTimeout boundary the pooled connection is expired and
	// closed in the background, and a fresh one is dialed.
	for deadline := time.Now().Add(5 * time.Second); s.seen("QUIT") != 1 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if s.seen("QUIT") != 1 || s.seen("AUTH PLAIN") != 2 || s.seen("RSET") != 1 {
		t.Fatalf("expired connection not replaced: commands %q", s.commands)
	}
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if s.seen("QUIT") != 2 {
		t.Fatalf("commands %q", s.commands)
	}
}

// Old connections to a server that no longer answers do not hold up a message,
// and Close says goodbye to all of them at once.
func TestSMTPReuseSilentGoodbye(t *testing.T) {
	s := &server{stall: "QUIT"}
	opts := start(t, s)
	opts.MaxIdle = 3
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	first := sender
	t.Cleanup(func() { first.Close() })
	fill := func() {
		for range opts.MaxIdle {
			ic, err := sender.dial(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			sender.putIdle(ic)
		}
	}
	fill()
	sender.now = func() time.Time { return time.Now().Add(time.Hour) }
	began := time.Now()
	if err := sender.Send(t.Context(), sample()); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(began); elapsed >= 1500*time.Millisecond {
		t.Errorf("Send waited %v for old connections", elapsed)
	}

	if sender, err = NewSMTP(opts); err != nil {
		t.Fatal(err)
	}
	fill()
	began = time.Now()
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(began); elapsed >= 3500*time.Millisecond {
		t.Errorf("Close took %v", elapsed)
	}
}

func TestSMTPReuseMaxIdleCap(t *testing.T) {
	s := &server{}
	opts := start(t, s)
	opts.MaxIdle = 1
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sender.Close() })
	var mu sync.Mutex
	reached, release := make(chan struct{}), make(chan struct{})
	inData := 0
	s.onData = func() {
		mu.Lock()
		inData++
		if inData == 3 {
			close(reached)
		}
		mu.Unlock()
		<-release
	}
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range 3 {
		wg.Go(func() { errs[i] = sender.Send(context.Background(), sample()) })
	}
	<-reached
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	if len(s.messages()) != 3 || s.seen("AUTH PLAIN") != 3 {
		t.Fatalf("commands %q, delivered %d", s.commands, len(s.messages()))
	}
	// Only MaxIdle=1 connection stays pooled; the other two are closed at once.
	if s.seen("QUIT") != 2 {
		t.Fatalf("commands %q", s.commands)
	}
	s.mu.Lock()
	s.onData = nil
	s.mu.Unlock()
	if err := sender.Send(t.Context(), sample()); err != nil {
		t.Fatal(err)
	}
	if s.seen("AUTH PLAIN") != 3 || s.seen("RSET") != 1 {
		t.Fatalf("pooled connection not reused: commands %q", s.commands)
	}
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if s.seen("QUIT") != 3 {
		t.Fatalf("commands %q", s.commands)
	}
}

func TestSMTPReuseConcurrentAndClose(t *testing.T) {
	s := &server{}
	opts := start(t, s)
	opts.MaxIdle = 3
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sender.Close() })
	var wg sync.WaitGroup
	errs := make([]error, 30)
	for i := range 10 {
		wg.Go(func() {
			for j := range 3 {
				errs[i*3+j] = sender.Send(context.Background(), sample())
			}
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	if len(s.messages()) != 30 {
		t.Fatalf("delivered %d messages", len(s.messages()))
	}
	closes := make([]error, 4)
	var cwg sync.WaitGroup
	for i := range 4 {
		cwg.Go(func() { closes[i] = sender.Close() })
	}
	cwg.Wait()
	for i, err := range closes {
		if err != nil {
			t.Fatalf("close %d: %v", i, err)
		}
	}
	if err := sender.Send(t.Context(), sample()); err == nil || err.Error() != "mail: SMTP sender is closed" {
		t.Fatalf("Send after Close: %v", err)
	}
}

func TestSMTPQuitStallBounded(t *testing.T) {
	s := &server{stall: "QUIT"}
	opts := start(t, s)
	opts.Timeout = 100 * time.Millisecond
	sender, err := NewSMTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sender.Close() })
	begin := time.Now()
	if err := sender.Send(t.Context(), sample()); err != nil {
		t.Fatal(err)
	}
	if len(s.messages()) != 1 {
		t.Fatalf("delivered %d messages", len(s.messages()))
	}
	// The server never answers QUIT, but the message is already accepted and
	// the send must not hang on the goodbye.
	if elapsed := time.Since(begin); elapsed >= 2*time.Second {
		t.Fatalf("Send took %v", elapsed)
	}
}
