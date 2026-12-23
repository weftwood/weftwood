// Package keyring derives encryption keys from an application's secrets.
package keyring

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
)

// MinBytes is the shortest secret that AEADs accepts.
const MinBytes = 32

// AEADs derives one AES-256-GCM key per secret. Different info labels give
// unrelated keys, so several packages can share the same secrets.
func AEADs(secrets [][]byte, info string) ([]cipher.AEAD, error) {
	if len(secrets) == 0 {
		return nil, errors.New("at least one key is required")
	}
	aeads := make([]cipher.AEAD, 0, len(secrets))
	for i, secret := range secrets {
		if len(secret) < MinBytes {
			return nil, fmt.Errorf("key %d must be at least %d bytes", i, MinBytes)
		}
		if bytes.Count(secret, secret[:1]) == len(secret) {
			return nil, fmt.Errorf("key %d is weak (all bytes identical)", i)
		}
		derived, err := hkdf.Key(sha256.New, secret, nil, info, 32)
		if err != nil {
			return nil, fmt.Errorf("derive key %d: %w", i, err)
		}
		block, err := aes.NewCipher(derived)
		if err != nil {
			return nil, fmt.Errorf("init cipher %d: %w", i, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("init gcm %d: %w", i, err)
		}
		aeads = append(aeads, aead)
	}
	return aeads, nil
}
