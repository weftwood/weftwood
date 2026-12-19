//go:build weftdev

package mail

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCapture(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WEFT_DEV_MAIL", dir)
	s, err := NewSMTP(SMTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := sample()
	m.From = Address{}
	m.Bcc = []Address{{Address: "hidden@example.com"}}
	if err := s.Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(t.Context(), &Message{}); !IsPermanent(err) {
		t.Fatalf("invalid message in dev: %v", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || !regexp.MustCompile(`^[0-9]{20}-[0-9a-f]{8}\.eml$`).MatchString(files[0].Name()) {
		t.Fatalf("files %v, %v", files, err)
	}
	if info, _ := files[0].Info(); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	data, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
	want := "X-Weft-Mail-From: dev@localhost\r\nX-Weft-Rcpt-To: ada@example.com\r\nX-Weft-Rcpt-To: hidden@example.com\r\nFrom: <dev@localhost>\r\n"
	if err != nil || !strings.HasPrefix(string(data), want) {
		t.Fatalf("%v\n%s", err, data)
	}
}

func TestCaptureNeedsWeftDev(t *testing.T) {
	t.Setenv("WEFT_DEV_MAIL", "")
	if _, err := NewSMTP(SMTPOptions{}); err == nil {
		t.Fatal("empty options accepted outside weft dev")
	}
}
