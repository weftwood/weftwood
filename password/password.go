// Package password hashes and verifies user passwords using PBKDF2-HMAC-SHA256
// from the Go standard library.
//
// Passwords are stored in a PHC-style string encoding the algorithm, iteration
// count, random salt, and derived key:
//
//	$pbkdf2-sha256$i=600000$<base64-salt>$<base64-hash>
//
// PBKDF2-HMAC-SHA256 is chosen over Argon2id so application binaries remain
// stdlib-only with zero third-party Go dependencies (Argon2id requires
// golang.org/x/crypto).
package password

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// MinLength is a recommended minimum password length for applications to
	// enforce during signup. Hash does not enforce composition rules (per NIST
	// SP 800-63B).
	MinLength = 8

	// MaxBytes is the maximum accepted password length in bytes. Longer inputs
	// are rejected to prevent hashing DoS.
	MaxBytes = 1024

	// DefaultIterations is the default PBKDF2-HMAC-SHA256 iteration count,
	// following OWASP 2023 recommendations.
	DefaultIterations = 600_000

	algorithm     = "pbkdf2-sha256"
	saltBytes     = 16
	keyBytes      = 32
	minIterations = 1
	maxIterations = 5_000_000
	maxSaltBytes  = 64
	maxKeyBytes   = 64
)

var (
	// ErrPasswordTooLong is returned when a password exceeds MaxBytes.
	ErrPasswordTooLong = errors.New("password: exceeds maximum length")

	// ErrMalformedHash is returned when an encoded password hash cannot be
	// parsed or has out-of-range parameters.
	ErrMalformedHash = errors.New("password: malformed hash")
)

// dummyHash is a syntactically valid DefaultIterations hash (16-byte salt,
// 32-byte key) used by VerifyDummy to equalize timing when a user account does
// not exist.
const dummyHash = "$pbkdf2-sha256$i=600000$d2VmdHdvb2QtZHVtbXkxNg$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

var b64 = base64.RawStdEncoding.Strict()

// Hash derives a PBKDF2-HMAC-SHA256 key for pw with a fresh 16-byte random
// salt and DefaultIterations, returning a PHC-style encoded string.
//
// Passwords longer than MaxBytes are rejected with ErrPasswordTooLong. No
// other length or composition rules are enforced here.
func Hash(pw string) (string, error) {
	if len(pw) > MaxBytes {
		return "", ErrPasswordTooLong
	}
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password: generate salt: %w", err)
	}
	return hashWith(pw, salt, DefaultIterations)
}

func hashWith(pw string, salt []byte, iterations int) (string, error) {
	if len(pw) > MaxBytes {
		return "", ErrPasswordTooLong
	}
	if iterations < minIterations || iterations > maxIterations {
		return "", ErrMalformedHash
	}
	dk, err := pbkdf2.Key(sha256.New, pw, salt, iterations, keyBytes)
	if err != nil {
		return "", err
	}
	return "$" + algorithm + "$i=" + strconv.Itoa(iterations) + "$" +
		b64.EncodeToString(salt) + "$" + b64.EncodeToString(dk), nil
}

// Verify checks pw against a PHC-style encoded hash produced by Hash.
//
// When ok is true and needsRehash is true, the stored parameters are weaker
// than the current defaults and the caller should re-hash pw with Hash and
// update the stored record.
func Verify(pw, encoded string) (ok bool, needsRehash bool, err error) {
	if len(pw) > MaxBytes {
		return false, false, ErrPasswordTooLong
	}
	iterations, salt, want, err := parseHash(encoded)
	if err != nil {
		return false, false, err
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iterations, len(want))
	if err != nil {
		return false, false, err
	}
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return false, false, nil
	}
	rehash := iterations < DefaultIterations || len(salt) < saltBytes || len(want) != keyBytes
	return true, rehash, nil
}

// VerifyDummy runs a full DefaultIterations PBKDF2-HMAC-SHA256 verification
// against a dummy hash. Call it on login when an email address is not found so
// response timing matches a real password check and does not reveal whether an
// account exists.
func VerifyDummy(pw string) {
	_, _, _ = Verify(pw, dummyHash)
}

func parseHash(encoded string) (iterations int, salt, hash []byte, err error) {
	// Expected format: $pbkdf2-sha256$i=<iterations>$<salt>$<hash>
	if !strings.HasPrefix(encoded, "$") {
		return 0, nil, nil, ErrMalformedHash
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "" || parts[1] != algorithm {
		return 0, nil, nil, ErrMalformedHash
	}
	iterStr, ok := strings.CutPrefix(parts[2], "i=")
	if !ok || !isCanonicalPositiveInt(iterStr) {
		return 0, nil, nil, ErrMalformedHash
	}
	iterations, err = strconv.Atoi(iterStr)
	if err != nil || iterations < minIterations || iterations > maxIterations {
		return 0, nil, nil, ErrMalformedHash
	}
	salt, err = b64.DecodeString(parts[3])
	if err != nil || len(salt) == 0 || len(salt) > maxSaltBytes {
		return 0, nil, nil, ErrMalformedHash
	}
	hash, err = b64.DecodeString(parts[4])
	if err != nil || len(hash) == 0 || len(hash) > maxKeyBytes {
		return 0, nil, nil, ErrMalformedHash
	}
	return iterations, salt, hash, nil
}

func isCanonicalPositiveInt(s string) bool {
	if len(s) == 0 || len(s) > 9 || s[0] == '0' {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
