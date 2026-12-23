// Package token makes expiring, encrypted tokens for links sent by email, such
// as "confirm your address" and "reset your password".
//
// Nothing is stored. A token becomes single-use by sealing the state that
// using it changes: a reset link sealed with the current password hash stops
// matching once the password is different.
package token

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"github.com/weftwood/weftwood/internal/keyring"
)

const (
	hkdfInfo = "weftwood-token-aes256gcm-v1"

	expiryLen = 8
	headerLen = expiryLen + sha256.Size

	// maxLen bounds the work done for a token from a request.
	maxLen = 4096
)

var b64 = base64.RawURLEncoding.Strict()

// Options configures New.
type Options struct {
	// Keys are secrets of at least 32 bytes. The first one seals and all of
	// them open, so keys can be rotated. The keys of a session.Store can be
	// used here too: each package derives its own from them.
	Keys [][]byte

	// Now replaces time.Now in tests.
	Now func() time.Time
}

// Sealer makes and opens tokens. It is safe for concurrent use.
type Sealer struct {
	aeads []cipher.AEAD
	now   func() time.Time
}

// New checks the keys and returns a Sealer.
func New(opts Options) (*Sealer, error) {
	aeads, err := keyring.AEADs(opts.Keys, hkdfInfo)
	if err != nil {
		return nil, fmt.Errorf("token: %w", err)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Sealer{aeads: aeads, now: now}, nil
}

// Token is an opened token.
type Token struct {
	Subject   string
	ExpiresAt time.Time

	state [sha256.Size]byte
}

// Seal returns a URL-safe token for subject, such as a user ID or an email
// address. It opens only with the same purpose and before ttl has passed.
// Pass the values that using the token changes as state, or "" for none.
func (s *Sealer) Seal(purpose, subject, state string, ttl time.Duration) string {
	aead := s.aeads[0]
	digest := sha256.Sum256([]byte(state))

	plain := make([]byte, 0, headerLen+len(subject))
	plain = binary.BigEndian.AppendUint64(plain, uint64(s.now().Add(ttl).UnixMilli()))
	plain = append(plain, digest[:]...)
	plain = append(plain, subject...)

	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plain)+aead.Overhead())
	rand.Read(nonce) // never fails
	return b64.EncodeToString(aead.Seal(nonce, nonce, plain, []byte(purpose)))
}

// Open returns the token sealed in text, or false if it is damaged, expired or
// was sealed for another purpose. A token sealed with state is only good if
// Matches reports true as well.
func (s *Sealer) Open(purpose, text string) (Token, bool) {
	// The decoder skips line breaks, which no token contains.
	if len(text) > maxLen || strings.ContainsAny(text, "\r\n") {
		return Token{}, false
	}
	data, err := b64.DecodeString(text)
	if err != nil {
		return Token{}, false
	}
	for _, aead := range s.aeads {
		if len(data) < aead.NonceSize() {
			return Token{}, false
		}
		plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte(purpose))
		if err != nil || len(plain) < headerLen {
			continue
		}
		t := Token{
			Subject:   string(plain[headerLen:]),
			ExpiresAt: time.UnixMilli(int64(binary.BigEndian.Uint64(plain))),
			state:     [sha256.Size]byte(plain[expiryLen:headerLen]),
		}
		if !s.now().Before(t.ExpiresAt) {
			return Token{}, false
		}
		return t, true
	}
	return Token{}, false
}

// Matches reports whether the token was sealed with this state.
func (t Token) Matches(state string) bool {
	digest := sha256.Sum256([]byte(state))
	return subtle.ConstantTimeCompare(t.state[:], digest[:]) == 1
}
