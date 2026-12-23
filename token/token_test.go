package token_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/token"
)

func key(seed byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = seed + byte(i)
	}
	return k
}

func newSealer(t *testing.T, now *time.Time, keys ...[]byte) *token.Sealer {
	t.Helper()
	s, err := token.New(token.Options{Keys: keys, Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealOpen(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	s := newSealer(t, &now, key(1))
	text := s.Seal("reset", "user-1", "hash-1", time.Hour)

	tok, ok := s.Open("reset", text)
	if !ok || tok.Subject != "user-1" || !tok.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("Open = %+v, %v", tok, ok)
	}
	if !tok.Matches("hash-1") || tok.Matches("hash-2") || tok.Matches("") {
		t.Error("Matches does not follow the sealed state")
	}
	if strings.Trim(text, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		t.Errorf("token is not URL-safe: %q", text)
	}
	if s.Seal("reset", "user-1", "hash-1", time.Hour) == text {
		t.Error("two tokens are identical")
	}
	if _, ok := s.Open("signup", text); ok {
		t.Error("opened for another purpose")
	}

	now = now.Add(time.Hour - time.Millisecond)
	if _, ok := s.Open("reset", text); !ok {
		t.Error("expired early")
	}
	now = now.Add(time.Millisecond)
	if tok, ok := s.Open("reset", text); ok || tok.Subject != "" {
		t.Errorf("expired token = %+v, %v", tok, ok)
	}
}

func TestOpenRejectsEveryChange(t *testing.T) {
	now := time.Now()
	s := newSealer(t, &now, key(1))
	text := s.Seal("reset", "user-1", "", time.Hour)
	for i := range text {
		c := byte('A')
		if text[i] == c {
			c = 'B'
		}
		if _, ok := s.Open("reset", text[:i]+string(c)+text[i+1:]); ok {
			t.Errorf("opened with character %d changed", i)
		}
		if _, ok := s.Open("reset", text[:i]); ok {
			t.Errorf("opened cut to %d characters", i)
		}
	}
	for _, bad := range []string{text + "A", text + "=", " " + text, text + "\n", strings.Repeat("A", 1<<20)} {
		if _, ok := s.Open("reset", bad); ok {
			t.Errorf("opened %.20q", bad)
		}
	}
}

func TestKeyRotation(t *testing.T) {
	now := time.Now()
	old := newSealer(t, &now, key(1))
	both := newSealer(t, &now, key(9), key(1))
	text := old.Seal("reset", "user-1", "", time.Hour)
	if _, ok := both.Open("reset", text); !ok {
		t.Error("old key no longer opens")
	}
	if _, ok := old.Open("reset", both.Seal("reset", "user-1", "", time.Hour)); ok {
		t.Error("new tokens are not sealed with the first key")
	}
}

func TestNewRejectsBadKeys(t *testing.T) {
	for name, keys := range map[string][][]byte{
		"none": nil, "short": {key(1)[:31]}, "weak": {bytes.Repeat([]byte{7}, 32)}, "second short": {key(1), nil},
	} {
		if _, err := token.New(token.Options{Keys: keys}); err == nil || !strings.HasPrefix(err.Error(), "token: ") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
