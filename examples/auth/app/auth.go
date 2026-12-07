package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	components "github.com/weftwood/weftwood/examples/auth/components"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/session"
)

// User represents an authenticated application account.
type User struct {
	ID             string
	Email          string
	PasswordHash   string
	SessionVersion int
}

// ErrEmailTaken is returned by UserStore.Create when an email is already registered.
var ErrEmailTaken = errors.New("email already registered")

// UserStore is implemented by the application to load and persist users.
type UserStore interface {
	FindByID(ctx context.Context, id string) (User, bool, error)
	FindByEmail(ctx context.Context, email string) (User, bool, error)
	Create(ctx context.Context, email, passwordHash string) (User, error)
	UpdatePasswordHash(ctx context.Context, id, passwordHash string) error
}

// Session is the encrypted cookie payload issued after login or signup.
// SessionVersion enables server-side revocation: increment a user's
// SessionVersion (for example on password reset or "log out all devices") and
// RequireUser/LoadUser immediately reject older cookies.
type Session struct {
	UserID         string `json:"u"`
	SessionVersion int    `json:"v"`
}

// currentUser stores the authenticated user for the current routed request so
// layout loaders can pass it down to pages, actions, and error boundaries.
var currentUser = route.NewKey[User]()

// CurrentUser returns the authenticated user stored on r by LoadUser or
// RequireUser during the current routed request.
func CurrentUser(r *http.Request) (User, bool) {
	return currentUser.Get(r)
}

// RateLimiter throttles repeated failed login attempts. Replace the default
// in-memory implementation via AuthConfig.Limiter when deploying across
// multiple processes or behind a reverse proxy.
type RateLimiter interface {
	Allow(ip, email string) (retryAfter time.Duration, limited bool)
	RecordFailure(ip, email string)
	Reset(ip, email string)
}

// AuthConfig wires the application's UserStore, session Store, and optional
// login rate limiter into the auth routes.
type AuthConfig struct {
	Users          UserStore
	Sessions       *session.Store[Session]
	Limiter        RateLimiter
	AfterLoginPath string

	// ClientIP returns the address the login limiter keys on. The default is
	// the TCP peer (r.RemoteAddr). Behind a reverse proxy every visitor shares
	// the proxy's address, so five bad attempts would lock an email out for
	// everyone: return the client IP from your proxy's trusted header instead.
	ClientIP func(*http.Request) string
}

type authRuntime struct {
	users          UserStore
	sessions       *session.Store[Session]
	limiter        RateLimiter
	afterLoginPath string
	clientIP       func(*http.Request) string
}

type authContextKey struct{}

// WithAuth attaches authentication dependencies to requests handled by next.
func WithAuth(next http.Handler, cfg AuthConfig) http.Handler {
	if cfg.Users == nil {
		panic("auth: AuthConfig.Users is required")
	}
	if cfg.Sessions == nil {
		panic("auth: AuthConfig.Sessions is required")
	}
	limiter := cfg.Limiter
	if limiter == nil {
		limiter = NewMemoryRateLimiter(5, 15*time.Minute)
	}
	afterLogin := cfg.AfterLoginPath
	if safe, ok := route.LocalPath(afterLogin); ok {
		afterLogin = safe
	} else {
		afterLogin = "/"
	}
	rt := &authRuntime{
		users:          cfg.Users,
		sessions:       cfg.Sessions,
		limiter:        limiter,
		afterLoginPath: afterLogin,
		clientIP:       cfg.ClientIP,
	}
	if rt.clientIP == nil {
		rt.clientIP = remoteIP
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authContextKey{}, rt)))
	})
}

func authFor(r *http.Request) *authRuntime {
	rt, _ := r.Context().Value(authContextKey{}).(*authRuntime)
	if rt == nil {
		panic("auth: wrap routes with WithAuth")
	}
	return rt
}

// LoadUser validates the session cookie on r, checks the user's current
// SessionVersion in UserStore, and stores the user on currentUser when valid.
// Stale or revoked session cookies are cleared automatically.
func LoadUser(r *http.Request) (User, bool, error) {
	if user, ok := currentUser.Get(r); ok {
		return user, true, nil
	}
	rt := authFor(r)
	sess, ok := rt.sessions.Get(r)
	if !ok {
		return User{}, false, nil
	}
	user, found, err := rt.users.FindByID(r.Context(), sess.UserID)
	if err != nil {
		return User{}, false, err
	}
	if !found || user.SessionVersion != sess.SessionVersion {
		rt.sessions.Clear(r)
		return User{}, false, nil
	}
	currentUser.Set(r, user)
	return user, true, nil
}

// RequireUser ensures r has a valid, non-revoked authenticated session. Call
// it from a layout loader to protect every nested page and action.
// Unauthenticated requests receive a 303 redirect to /login?next=<path>.
func RequireUser(r *http.Request) (User, error) {
	user, ok, err := LoadUser(r)
	if err != nil {
		return User{}, err
	}
	if ok {
		return user, nil
	}
	target := Path.Login()
	if next, valid := route.LocalPath(r.URL.RequestURI()); valid && next != Path.Login() && next != Path.Signup() {
		target += "?next=" + url.QueryEscape(next)
	}
	return User{}, route.Redirect(target, http.StatusSeeOther)
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func clientIP(r *http.Request) string {
	return authFor(r).clientIP(r)
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

// UI kit aliases shared by the generated auth pages without colliding with
// component aliases defined in application pages.
var (
	AuthCard   = components.Card
	AuthLabel  = components.Label
	AuthInput  = components.Input
	AuthButton = components.Button
)

type (
	AuthCardProps   = components.CardProps
	AuthLabelProps  = components.LabelProps
	AuthInputProps  = components.InputProps
	AuthButtonProps = components.ButtonProps
)

// MemoryRateLimiter is a small, bounded in-memory per-(IP, email) login
// attempt limiter suitable for single-process deployments and tests.
type MemoryRateLimiter struct {
	mu          sync.Mutex
	maxAttempts int
	window      time.Duration
	now         func() time.Time
	entries     map[string]attemptEntry
}

type attemptEntry struct {
	count   int
	resetAt time.Time
}

const maxRateLimiterEntries = 4096

// NewMemoryRateLimiter blocks a (client IP, email) pair for the remainder of
// window after maxAttempts failed logins.
func NewMemoryRateLimiter(maxAttempts int, window time.Duration) *MemoryRateLimiter {
	if maxAttempts < 1 {
		maxAttempts = 5
	}
	if window <= 0 {
		window = 15 * time.Minute
	}
	return &MemoryRateLimiter{
		maxAttempts: maxAttempts,
		window:      window,
		now:         time.Now,
		entries:     make(map[string]attemptEntry),
	}
}

func (l *MemoryRateLimiter) key(ip, email string) string {
	return ip + "\x00" + email
}

// Allow reports whether (ip, email) is currently rate-limited and how long the
// caller should wait before retrying.
func (l *MemoryRateLimiter) Allow(ip, email string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := l.key(ip, email)
	entry, ok := l.entries[k]
	if !ok {
		return 0, false
	}
	now := l.now()
	if !now.Before(entry.resetAt) {
		delete(l.entries, k)
		return 0, false
	}
	if entry.count >= l.maxAttempts {
		return entry.resetAt.Sub(now), true
	}
	return 0, false
}

// RecordFailure records a failed login attempt for (ip, email).
func (l *MemoryRateLimiter) RecordFailure(ip, email string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.entries) >= maxRateLimiterEntries {
		for k, e := range l.entries {
			if !now.Before(e.resetAt) {
				delete(l.entries, k)
			}
		}
		// Still full: evict the entry closest to expiry. Never clear the whole
		// table, or flooding it with random emails would reset every lockout.
		for len(l.entries) >= maxRateLimiterEntries {
			var oldest string
			var oldestAt time.Time
			for k, e := range l.entries {
				if oldest == "" || e.resetAt.Before(oldestAt) {
					oldest, oldestAt = k, e.resetAt
				}
			}
			delete(l.entries, oldest)
		}
	}
	k := l.key(ip, email)
	entry, ok := l.entries[k]
	if !ok || !now.Before(entry.resetAt) {
		l.entries[k] = attemptEntry{count: 1, resetAt: now.Add(l.window)}
		return
	}
	entry.count++
	l.entries[k] = entry
}

// Reset clears recorded failures for (ip, email) after a successful login.
func (l *MemoryRateLimiter) Reset(ip, email string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, l.key(ip, email))
}
