// Package session provides typed, encrypted, authenticated cookie sessions
// using Go's standard library cryptography.
//
// Each session value is serialized as a JSON envelope carrying a random
// 128-bit session ID and server-enforced timestamps, then encrypted with
// AES-256-GCM using a fresh random 96-bit nonce and the wire cookie name as
// associated data. Keys are derived from 32+-byte master secrets via
// HKDF-SHA256, and multiple keys are supported for zero-downtime rotation.
//
// Inside Weftwood loaders and actions, Save, Renew, Get, and Clear read from
// the request and write Set-Cookie headers via route.SetCookie. Plain
// http.Handlers can use SaveResponse, RenewResponse, GetResponse, and
// ClearResponse.
package session

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/weftwood/weftwood/route"
)

const (
	// DefaultName is the cookie name used when Options.Name is empty.
	DefaultName = "weft_session"

	// DefaultMaxAge is the absolute session lifetime used when Options.MaxAge is 0.
	DefaultMaxAge = 24 * time.Hour

	// MaxCookieBytes is the maximum permitted serialized Set-Cookie header length.
	MaxCookieBytes = 4096

	// MinKeyBytes is the minimum length in bytes of each secret in Options.Keys.
	MinKeyBytes = 32

	hostPrefix    = "__Host-"
	securePrefix  = "__Secure-"
	formatVersion = 1
	sessionIDLen  = 16
	hkdfInfo      = "weftwood-session-aes256gcm-v1"
)

// ErrCookieTooLarge is returned by Save or Renew when the serialized cookie
// would exceed MaxCookieBytes.
var ErrCookieTooLarge = errors.New("session: cookie exceeds 4096-byte limit")

var b64 = base64.RawURLEncoding.Strict()

// Options configures a session Store.
type Options struct {
	// Name is the base cookie name. Empty defaults to DefaultName.
	//
	// When Domain is empty and Path is "/" (the defaults), requests over HTTPS
	// (per route.IsHTTPS) automatically use the "__Host-" prefix unless Name
	// already starts with "__Host-" or "__Secure-".
	Name string

	// Keys holds one or more master secrets, each at least 32 bytes long.
	// Keys[0] is used for encryption; all keys are tried in order for
	// decryption so keys can be rotated without invalidating active sessions.
	Keys [][]byte

	// MaxAge is the absolute server-enforced session lifetime. Zero defaults to
	// DefaultMaxAge. Negative values are rejected.
	MaxAge time.Duration

	// IdleTimeout optionally enforces a sliding inactivity timeout. When
	// positive, Get refreshes the cookie on routed requests (and GetResponse on
	// plain handlers) up to the session's absolute MaxAge. Zero disables idle
	// expiration. Negative values are rejected.
	IdleTimeout time.Duration

	// Domain optionally sets the cookie Domain attribute. Setting Domain is
	// disallowed when Name starts with "__Host-" and disables automatic
	// "__Host-" prefixing on HTTPS.
	Domain string

	// Path sets the cookie Path attribute. Empty defaults to "/". Paths other
	// than "/" are disallowed when Name starts with "__Host-" and disable
	// automatic "__Host-" prefixing on HTTPS.
	Path string

	// SameSite sets the cookie SameSite attribute. Zero defaults to
	// http.SameSiteLaxMode.
	SameSite http.SameSite

	// Now overrides the clock used for expiry checks and timestamps. Nil
	// defaults to time.Now.
	Now func() time.Time
}

// Meta describes server-enforced metadata carried alongside a session value.
type Meta struct {
	ID            string
	IssuedAt      time.Time
	ExpiresAt     time.Time
	IdleExpiresAt time.Time
}

type envelope[T any] struct {
	ID   string `json:"id"`
	IAT  int64  `json:"iat"`
	EXP  int64  `json:"exp"`
	Idle int64  `json:"idle,omitempty"`
	Data T      `json:"d"`
}

// Store reads, writes, and clears typed encrypted session cookies.
// A Store is safe for concurrent use by multiple goroutines.
type Store[T any] struct {
	name                 string
	domain               string
	path                 string
	sameSite             http.SameSite
	maxAge               time.Duration
	idleTimeout          time.Duration
	aeads                []cipher.AEAD
	now                  func() time.Time
	explicitHostPrefix   bool
	explicitSecurePrefix bool
	autoHostPrefix       bool
	refreshedKey         route.Key[bool]
}

// New validates opts, derives AES-256-GCM keys via HKDF-SHA256, and returns a
// ready-to-use session Store.
func New[T any](opts Options) (*Store[T], error) {
	if len(opts.Keys) == 0 {
		return nil, errors.New("session: at least one key is required")
	}
	aeads := make([]cipher.AEAD, 0, len(opts.Keys))
	for i, secret := range opts.Keys {
		if len(secret) < MinKeyBytes {
			return nil, fmt.Errorf("session: key %d must be at least %d bytes", i, MinKeyBytes)
		}
		if isWeakKey(secret) {
			return nil, fmt.Errorf("session: key %d is weak (all bytes identical)", i)
		}
		derived, err := hkdf.Key(sha256.New, secret, nil, hkdfInfo, 32)
		if err != nil {
			return nil, fmt.Errorf("session: derive key %d: %w", i, err)
		}
		block, err := aes.NewCipher(derived)
		if err != nil {
			return nil, fmt.Errorf("session: init cipher %d: %w", i, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("session: init gcm %d: %w", i, err)
		}
		aeads = append(aeads, aead)
	}

	name := opts.Name
	if name == "" {
		name = DefaultName
	}
	if !validCookieName(name) {
		return nil, fmt.Errorf("session: invalid cookie name %q", name)
	}
	explicitHost := strings.HasPrefix(name, hostPrefix)
	explicitSecure := strings.HasPrefix(name, securePrefix)
	if (explicitHost && len(name) == len(hostPrefix)) || (explicitSecure && len(name) == len(securePrefix)) {
		return nil, fmt.Errorf("session: cookie name %q is missing a suffix after prefix", name)
	}

	path := opts.Path
	if path == "" {
		path = "/"
	}
	if !validCookiePath(path) {
		return nil, fmt.Errorf("session: invalid cookie path %q", path)
	}

	domain := opts.Domain
	if domain != "" && !validCookieDomain(domain) {
		return nil, fmt.Errorf("session: invalid cookie domain %q", domain)
	}
	if explicitHost {
		if domain != "" {
			return nil, errors.New("session: __Host- cookies cannot set Domain")
		}
		if path != "/" {
			return nil, errors.New("session: __Host- cookies require Path \"/\"")
		}
	}

	sameSite := opts.SameSite
	switch sameSite {
	case 0:
		sameSite = http.SameSiteLaxMode
	case http.SameSiteLaxMode, http.SameSiteStrictMode, http.SameSiteNoneMode:
	default:
		return nil, fmt.Errorf("session: invalid SameSite mode %d", sameSite)
	}

	maxAge := opts.MaxAge
	if maxAge < 0 {
		return nil, errors.New("session: MaxAge must not be negative")
	}
	if maxAge == 0 {
		maxAge = DefaultMaxAge
	}
	if opts.IdleTimeout < 0 {
		return nil, errors.New("session: IdleTimeout must not be negative")
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Store[T]{
		name:                 name,
		domain:               domain,
		path:                 path,
		sameSite:             sameSite,
		maxAge:               maxAge,
		idleTimeout:          opts.IdleTimeout,
		aeads:                aeads,
		now:                  nowFn,
		explicitHostPrefix:   explicitHost,
		explicitSecurePrefix: explicitSecure,
		autoHostPrefix:       !explicitHost && !explicitSecure && domain == "" && path == "/",
		refreshedKey:         route.NewKey[bool](),
	}, nil
}

// Get reads and validates the session from r. Malformed, tampered, expired,
// oversized, or wrong-key cookies return (zero, false).
//
// When IdleTimeout is configured and r is handled by the Weftwood router, Get
// automatically writes a sliding-refreshed cookie via route.SetCookie (at most
// once per request).
func (s *Store[T]) Get(r *http.Request) (T, bool) {
	v, _, ok := s.GetMeta(r)
	return v, ok
}

// GetMeta reads the session value and its server-enforced metadata from r.
// Like Get, it performs sliding refresh via route.SetCookie when IdleTimeout
// is configured.
func (s *Store[T]) GetMeta(r *http.Request) (T, Meta, bool) {
	var zero T
	if r == nil {
		return zero, Meta{}, false
	}
	now := s.now()
	name, secure := s.cookieNameAndSecure(r)
	env, ok := s.readRequest(r, name, now)
	if !ok {
		return zero, Meta{}, false
	}
	if s.idleTimeout > 0 {
		if refreshed, _ := s.refreshedKey.Get(r); !refreshed {
			if nextEnv, changed := s.slideIdle(env, now); changed {
				if cookie, err := s.makeCookie(name, secure, nextEnv, now); err == nil {
					route.SetCookie(r, cookie)
					s.refreshedKey.Set(r, true)
					env = nextEnv
				}
			}
		}
	}
	return env.Data, env.meta(), true
}

// GetResponse reads and validates the session from r for plain http.Handlers.
// When IdleTimeout is configured and the idle window advances, it writes the
// refreshed cookie to w.
func (s *Store[T]) GetResponse(w http.ResponseWriter, r *http.Request) (T, bool) {
	var zero T
	if r == nil {
		return zero, false
	}
	now := s.now()
	name, secure := s.cookieNameAndSecure(r)
	env, ok := s.readRequest(r, name, now)
	if !ok {
		return zero, false
	}
	if s.idleTimeout > 0 && w != nil {
		if nextEnv, changed := s.slideIdle(env, now); changed {
			if cookie, err := s.makeCookie(name, secure, nextEnv, now); err == nil {
				http.SetCookie(w, cookie)
				env = nextEnv
			}
		}
	}
	return env.Data, true
}

// Save encrypts v and attaches the Set-Cookie header to r via route.SetCookie.
// If r already carries a valid session cookie, Save preserves its session ID
// and absolute expiry while updating the payload (and sliding idle expiry).
// Otherwise, Save creates a fresh session with a new random 128-bit ID.
//
// Use Renew instead on login or privilege change to prevent session fixation.
func (s *Store[T]) Save(r *http.Request, v T) error {
	cookie, err := s.buildSaveCookie(r, v, false)
	if err != nil {
		return err
	}
	route.SetCookie(r, cookie)
	return nil
}

// Renew encrypts v under a brand-new random 128-bit session ID and fresh
// expiry timestamps, writing the cookie via route.SetCookie. Always use Renew
// on authentication or privilege escalation to prevent session fixation.
func (s *Store[T]) Renew(r *http.Request, v T) error {
	cookie, err := s.buildSaveCookie(r, v, true)
	if err != nil {
		return err
	}
	route.SetCookie(r, cookie)
	return nil
}

// Clear expires the session cookie on r via route.SetCookie.
func (s *Store[T]) Clear(r *http.Request) {
	if r == nil {
		return
	}
	route.SetCookie(r, s.expiredCookie(r))
}

// SaveResponse is the plain http.Handler equivalent of Save.
func (s *Store[T]) SaveResponse(w http.ResponseWriter, r *http.Request, v T) error {
	if w == nil {
		return errors.New("session: nil ResponseWriter")
	}
	cookie, err := s.buildSaveCookie(r, v, false)
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)
	return nil
}

// RenewResponse is the plain http.Handler equivalent of Renew.
func (s *Store[T]) RenewResponse(w http.ResponseWriter, r *http.Request, v T) error {
	if w == nil {
		return errors.New("session: nil ResponseWriter")
	}
	cookie, err := s.buildSaveCookie(r, v, true)
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)
	return nil
}

// ClearResponse is the plain http.Handler equivalent of Clear.
func (s *Store[T]) ClearResponse(w http.ResponseWriter, r *http.Request) {
	if w == nil || r == nil {
		return
	}
	http.SetCookie(w, s.expiredCookie(r))
}

func (s *Store[T]) buildSaveCookie(r *http.Request, v T, renew bool) (*http.Cookie, error) {
	if r == nil {
		return nil, errors.New("session: nil request")
	}
	now := s.now()
	name, secure := s.cookieNameAndSecure(r)

	var env envelope[T]
	if !renew {
		if existing, ok := s.readRequest(r, name, now); ok {
			env = existing
			env.Data = v
			if s.idleTimeout > 0 {
				env.Idle = min(now.Add(s.idleTimeout).UnixMilli(), env.EXP)
			}
		}
	}
	if env.ID == "" {
		id, err := newSessionID()
		if err != nil {
			return nil, err
		}
		exp := now.Add(s.maxAge).UnixMilli()
		var idle int64
		if s.idleTimeout > 0 {
			idle = min(now.Add(s.idleTimeout).UnixMilli(), exp)
		}
		env = envelope[T]{
			ID:   id,
			IAT:  now.UnixMilli(),
			EXP:  exp,
			Idle: idle,
			Data: v,
		}
	}
	return s.makeCookie(name, secure, env, now)
}

func (s *Store[T]) readRequest(r *http.Request, cookieName string, now time.Time) (envelope[T], bool) {
	// A cookie set for a parent domain or path can shadow ours with the same
	// name, so try each one rather than only the first.
	for _, c := range r.CookiesNamed(cookieName) {
		if env, ok := s.decode(cookieName, c.Value, now); ok {
			return env, true
		}
	}
	return envelope[T]{}, false
}

func (s *Store[T]) encode(cookieName string, env envelope[T]) (string, error) {
	plaintext, err := json.Marshal(env)
	if err != nil {
		return "", fmt.Errorf("session: marshal payload: %w", err)
	}
	aead := s.aeads[0]
	nonceSize := aead.NonceSize()
	raw := make([]byte, 1+nonceSize, 1+nonceSize+len(plaintext)+aead.Overhead())
	raw[0] = formatVersion
	if _, err := rand.Read(raw[1 : 1+nonceSize]); err != nil {
		return "", fmt.Errorf("session: generate nonce: %w", err)
	}
	sealed := aead.Seal(raw, raw[1:1+nonceSize], plaintext, []byte(cookieName))
	return b64.EncodeToString(sealed), nil
}

func (s *Store[T]) decode(cookieName, value string, now time.Time) (envelope[T], bool) {
	var zero envelope[T]
	if value == "" || len(cookieName)+1+len(value) > MaxCookieBytes {
		return zero, false
	}
	raw, err := b64.DecodeString(value)
	if err != nil {
		return zero, false
	}
	nonceSize := s.aeads[0].NonceSize()
	overhead := s.aeads[0].Overhead()
	if len(raw) < 1+nonceSize+overhead || raw[0] != formatVersion {
		return zero, false
	}
	nonce := raw[1 : 1+nonceSize]
	ciphertext := raw[1+nonceSize:]
	aad := []byte(cookieName)

	var plaintext []byte
	for _, aead := range s.aeads {
		pt, err := aead.Open(nil, nonce, ciphertext, aad)
		if err == nil {
			plaintext = pt
			break
		}
	}
	if plaintext == nil {
		return zero, false
	}

	var env envelope[T]
	if err := json.Unmarshal(plaintext, &env); err != nil {
		return zero, false
	}
	if env.ID == "" || env.IAT <= 0 || env.EXP <= env.IAT {
		return zero, false
	}
	nowMs := now.UnixMilli()
	if nowMs >= env.EXP {
		return zero, false
	}
	if env.Idle > 0 {
		if env.Idle > env.EXP || nowMs >= env.Idle {
			return zero, false
		}
	} else if s.idleTimeout > 0 {
		return zero, false
	}
	return env, true
}

func (s *Store[T]) slideIdle(env envelope[T], now time.Time) (envelope[T], bool) {
	nextIdle := min(now.Add(s.idleTimeout).UnixMilli(), env.EXP)
	// Re-issue the cookie only after a tenth of the idle window has passed,
	// so busy sessions don't send a new Set-Cookie on every request.
	if nextIdle-env.Idle < max(s.idleTimeout/10, time.Second).Milliseconds() && nextIdle < env.EXP {
		return env, false
	}
	if nextIdle <= env.Idle {
		return env, false
	}
	env.Idle = nextIdle
	return env, true
}

func (s *Store[T]) makeCookie(name string, secure bool, env envelope[T], now time.Time) (*http.Cookie, error) {
	encoded, err := s.encode(name, env)
	if err != nil {
		return nil, err
	}
	effectiveExp := env.EXP
	if env.Idle > 0 && env.Idle < effectiveExp {
		effectiveExp = env.Idle
	}
	remaining := time.UnixMilli(effectiveExp).Sub(now)
	maxAgeSec := max(1, int(math.Ceil(remaining.Seconds())))
	cookie := &http.Cookie{
		Name:     name,
		Value:    encoded,
		Path:     s.path,
		Domain:   s.domain,
		MaxAge:   maxAgeSec,
		HttpOnly: true,
		Secure:   secure,
		SameSite: s.sameSite,
	}
	if len(cookie.String()) > MaxCookieBytes {
		return nil, ErrCookieTooLarge
	}
	return cookie, nil
}

func (s *Store[T]) expiredCookie(r *http.Request) *http.Cookie {
	name, secure := s.cookieNameAndSecure(r)
	return &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     s.path,
		Domain:   s.domain,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
		HttpOnly: true,
		Secure:   secure,
		SameSite: s.sameSite,
	}
}

func (s *Store[T]) cookieNameAndSecure(r *http.Request) (string, bool) {
	isHTTPS := route.IsHTTPS(r)
	if s.explicitHostPrefix || s.explicitSecurePrefix {
		return s.name, true
	}
	if isHTTPS && s.autoHostPrefix {
		return hostPrefix + s.name, true
	}
	return s.name, isHTTPS
}

func (e envelope[T]) meta() Meta {
	m := Meta{
		ID:        e.ID,
		IssuedAt:  time.UnixMilli(e.IAT).UTC(),
		ExpiresAt: time.UnixMilli(e.EXP).UTC(),
	}
	if e.Idle > 0 {
		m.IdleExpiresAt = time.UnixMilli(e.Idle).UTC()
	}
	return m
}

func newSessionID() (string, error) {
	var buf [sessionIDLen]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("session: generate id: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

func isWeakKey(k []byte) bool {
	return len(k) == 0 || bytes.Count(k, k[:1]) == len(k)
}

func validCookieName(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
		switch c {
		case '(', ')', '<', '>', '@', ',', ';', ':', '\\', '"', '/', '[', ']', '?', '=', '{', '}':
			return false
		}
	}
	return true
}

func validCookiePath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	for i := range len(p) {
		c := p[i]
		if c <= 0x20 || c >= 0x7f || c == ';' {
			return false
		}
	}
	return true
}

func validCookieDomain(d string) bool {
	d = strings.TrimPrefix(d, ".")
	if d == "" || len(d) > 253 {
		return false
	}
	for label := range strings.SplitSeq(d, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := range len(label) {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}
