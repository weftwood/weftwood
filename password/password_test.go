package password

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	pw := "correct horse battery staple 🐎"
	encoded, err := Hash(pw)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(encoded, "$pbkdf2-sha256$i="+strconv.Itoa(DefaultIterations)+"$") {
		t.Fatalf("unexpected format: %q", encoded)
	}

	ok, rehash, err := Verify(pw, encoded)
	if err != nil || !ok || rehash {
		t.Fatalf("Verify(correct) = (%v, %v, %v), want (true, false, nil)", ok, rehash, err)
	}

	ok, rehash, err = Verify("wrong password", encoded)
	if err != nil || ok || rehash {
		t.Fatalf("Verify(wrong) = (%v, %v, %v), want (false, false, nil)", ok, rehash, err)
	}

	// Each call uses a fresh random salt.
	encoded2, err := Hash(pw)
	if err != nil {
		t.Fatalf("Hash 2: %v", err)
	}
	if encoded == encoded2 {
		t.Fatal("two hashes of the same password matched; salt was not random")
	}
}

func TestKnownAnswerVectors(t *testing.T) {
	// Standard PBKDF2-HMAC-SHA256 test vectors (e.g. OpenSSL / Python hashlib /
	// draft-josefsson-scrypt-kdf).
	vectors := []struct {
		name     string
		password string
		salt     string
		iter     int
		dkHex    string
	}{
		{
			name:     "iter=1",
			password: "password",
			salt:     "salt",
			iter:     1,
			dkHex:    "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b",
		},
		{
			name:     "iter=2",
			password: "password",
			salt:     "salt",
			iter:     2,
			dkHex:    "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43",
		},
		{
			name:     "iter=4096",
			password: "password",
			salt:     "salt",
			iter:     4096,
			dkHex:    "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a",
		},
		{
			name:     "long password and salt iter=4096",
			password: "passwordPASSWORDpassword",
			salt:     "saltSALTsaltSALTsaltSALTsaltSALTsalt",
			iter:     4096,
			dkHex:    "348c89dbcbd32b2f32d814b8116e84cf2b17347ebc1800181c4e2a1fb8dd53e1",
		},
		{
			name:     "embedded nul bytes iter=4096",
			password: "pass\x00word",
			salt:     "sa\x00lt",
			iter:     4096,
			dkHex:    "89b69d0516f829893c696226650a8687",
		},
	}

	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			wantDK, err := hex.DecodeString(tc.dkHex)
			if err != nil {
				t.Fatal(err)
			}
			encoded := "$pbkdf2-sha256$i=" + strconv.Itoa(tc.iter) + "$" +
				base64.RawStdEncoding.EncodeToString([]byte(tc.salt)) + "$" +
				base64.RawStdEncoding.EncodeToString(wantDK)

			ok, rehash, err := Verify(tc.password, encoded)
			if err != nil || !ok {
				t.Fatalf("Verify(KAT) = (%v, %v, %v), want ok=true, err=nil", ok, rehash, err)
			}
			if !rehash {
				t.Errorf("expected needsRehash=true for iter=%d < DefaultIterations", tc.iter)
			}

			ok, rehash, err = Verify(tc.password+"x", encoded)
			if err != nil || ok || rehash {
				t.Fatalf("Verify(wrong KAT) = (%v, %v, %v), want (false, false, nil)", ok, rehash, err)
			}
		})
	}
}

func TestNeedsRehash(t *testing.T) {
	salt := []byte("0123456789abcdef")
	low, err := hashWith("secret", salt, 1000)
	if err != nil {
		t.Fatal(err)
	}
	ok, rehash, err := Verify("secret", low)
	if err != nil || !ok || !rehash {
		t.Fatalf("Verify(low cost) = (%v, %v, %v), want (true, true, nil)", ok, rehash, err)
	}
	ok, rehash, err = Verify("wrong", low)
	if err != nil || ok || rehash {
		t.Fatalf("Verify(low cost, wrong pw) = (%v, %v, %v), want (false, false, nil)", ok, rehash, err)
	}
}

func TestPasswordLengthBounds(t *testing.T) {
	// Exactly MaxBytes is accepted (use low cost via hashWith to keep fast,
	// plus verify Hash accepts MaxBytes).
	maxPW := strings.Repeat("a", MaxBytes)
	h, err := hashWith(maxPW, []byte("0123456789abcdef"), 10)
	if err != nil {
		t.Fatalf("hashWith(MaxBytes): %v", err)
	}
	ok, _, err := Verify(maxPW, h)
	if err != nil || !ok {
		t.Fatalf("Verify(MaxBytes) = (%v, %v), want (true, nil)", ok, err)
	}

	// Empty password is not rejected by Hash (minimum length is app policy).
	emptyH, err := hashWith("", []byte("0123456789abcdef"), 10)
	if err != nil {
		t.Fatalf("hashWith(empty): %v", err)
	}
	ok, _, err = Verify("", emptyH)
	if err != nil || !ok {
		t.Fatalf("Verify(empty) = (%v, %v), want (true, nil)", ok, err)
	}

	// MaxBytes + 1 is rejected with ErrPasswordTooLong.
	tooLong := strings.Repeat("a", MaxBytes+1)
	if _, err := Hash(tooLong); !errors.Is(err, ErrPasswordTooLong) {
		t.Errorf("Hash(MaxBytes+1) err = %v, want ErrPasswordTooLong", err)
	}
	if ok, rehash, err := Verify(tooLong, h); ok || rehash || !errors.Is(err, ErrPasswordTooLong) {
		t.Errorf("Verify(MaxBytes+1) = (%v, %v, %v), want (false, false, ErrPasswordTooLong)", ok, rehash, err)
	}
	// VerifyDummy must not DoS on oversized input.
	VerifyDummy(tooLong)
}

func TestMalformedEncodingsAndCostBounds(t *testing.T) {
	validSalt := base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef"))
	validHash := base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	paddedSalt := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	oversizedSalt := base64.RawStdEncoding.EncodeToString(make([]byte, maxSaltBytes+1))
	oversizedHash := base64.RawStdEncoding.EncodeToString(make([]byte, maxKeyBytes+1))

	cases := []struct {
		name    string
		encoded string
	}{
		{"empty", ""},
		{"no leading dollar", "pbkdf2-sha256$i=10$" + validSalt + "$" + validHash},
		{"too few parts", "$pbkdf2-sha256$i=10$" + validSalt},
		{"too many parts", "$pbkdf2-sha256$i=10$" + validSalt + "$" + validHash + "$extra"},
		{"wrong algorithm", "$argon2id$i=10$" + validSalt + "$" + validHash},
		{"wrong param key", "$pbkdf2-sha256$c=10$" + validSalt + "$" + validHash},
		{"extra param", "$pbkdf2-sha256$i=10,r=1$" + validSalt + "$" + validHash},
		{"empty iterations", "$pbkdf2-sha256$i=$" + validSalt + "$" + validHash},
		{"zero iterations", "$pbkdf2-sha256$i=0$" + validSalt + "$" + validHash},
		{"negative iterations", "$pbkdf2-sha256$i=-1$" + validSalt + "$" + validHash},
		{"plus sign iterations", "$pbkdf2-sha256$i=+10$" + validSalt + "$" + validHash},
		{"leading zero iterations", "$pbkdf2-sha256$i=010$" + validSalt + "$" + validHash},
		{"non-numeric iterations", "$pbkdf2-sha256$i=abc$" + validSalt + "$" + validHash},
		{"iterations above max", "$pbkdf2-sha256$i=" + strconv.Itoa(maxIterations+1) + "$" + validSalt + "$" + validHash},
		{"absurd huge iterations", "$pbkdf2-sha256$i=999999999$" + validSalt + "$" + validHash},
		{"overflow iterations", "$pbkdf2-sha256$i=999999999999999999999$" + validSalt + "$" + validHash},
		{"empty salt", "$pbkdf2-sha256$i=10$$" + validHash},
		{"empty hash", "$pbkdf2-sha256$i=10$" + validSalt + "$"},
		{"padded salt", "$pbkdf2-sha256$i=10$" + paddedSalt + "$" + validHash},
		{"invalid base64 salt", "$pbkdf2-sha256$i=10$!!!$" + validHash},
		{"invalid base64 hash", "$pbkdf2-sha256$i=10$" + validSalt + "$!!!"},
		{"non-canonical base64", "$pbkdf2-sha256$i=10$AB$" + validHash},
		{"oversized salt", "$pbkdf2-sha256$i=10$" + oversizedSalt + "$" + validHash},
		{"oversized hash", "$pbkdf2-sha256$i=10$" + validSalt + "$" + oversizedHash},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, rehash, err := Verify("password", tc.encoded)
			if ok || rehash || !errors.Is(err, ErrMalformedHash) {
				t.Errorf("Verify(%q) = (%v, %v, %v), want (false, false, ErrMalformedHash)", tc.encoded, ok, rehash, err)
			}
		})
	}
}

func TestVerifyDummy(t *testing.T) {
	// Sanity-check that dummyHash parses at DefaultIterations and VerifyDummy
	// executes cleanly.
	iter, salt, hash, err := parseHash(dummyHash)
	if err != nil {
		t.Fatalf("dummyHash failed to parse: %v", err)
	}
	if iter != DefaultIterations || len(salt) != saltBytes || len(hash) != keyBytes {
		t.Fatalf("unexpected dummyHash params: iter=%d salt=%d hash=%d", iter, len(salt), len(hash))
	}
	VerifyDummy("some-password")
}
