package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	components "github.com/weftwood/weftwood/examples/auth/components"
	"github.com/weftwood/weftwood/mail"
	"github.com/weftwood/weftwood/password"
	"github.com/weftwood/weftwood/ratelimit"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/session"
	"github.com/weftwood/weftwood/token"
)

// User represents an authenticated application account. An account is created
// from a link sent to Email, so its address is always a confirmed one.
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

	// SetPassword stores a password hash and session version for user, but only
	// if the stored ones still equal user's, and reports whether it did. The
	// condition must be part of the write (UPDATE ... WHERE), so that of two
	// requests with the same reset link only one succeeds.
	SetPassword(ctx context.Context, user User, passwordHash string, sessionVersion int) (bool, error)
}

// Session is the encrypted cookie payload issued after login or signup.
// SessionVersion enables server-side revocation: a password reset increments
// it, and so should "log out all devices" or disabling an account.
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

// AuthConfig wires the application's dependencies into the auth routes. Fields
// not marked optional are required.
type AuthConfig struct {
	Users    UserStore
	Sessions *session.Store[Session]

	// Tokens seals the links in emails. It can use the session keys.
	Tokens *token.Sealer
	// Mail sends the emails.
	Mail mail.Sender
	// BaseURL is the public address of the app, such as https://example.com.
	// Links in emails start with it. Never take it from a request: an attacker
	// controls the Host header and could receive someone else's reset link.
	BaseURL string

	// QueueEmail stores an email to be sent by DeliverEmail later, usually as a
	// background job. The default sends from memory without retrying, so a
	// restart or a mail server failure loses the email. Optional.
	QueueEmail func(context.Context, AuthEmail) error

	// Limits returns the limiter for name, which allows max events per key in
	// each window. The default counts in memory, separately on each server. With
	// several servers, pass the Limiter method of a ratelimit.Store. Optional.
	Limits func(name string, max int, window time.Duration) ratelimit.Limiter

	// AfterLoginPath is where users go after signing in, "/" by default.
	AfterLoginPath string

	// ClientIP returns the address that the limits count by. The default is the
	// TCP peer (r.RemoteAddr). Behind a reverse proxy every visitor shares the
	// proxy's address, so a few bad attempts would lock an email out for
	// everyone, and a few dozen emails would stop signups for everyone: return
	// the client IP from your proxy's trusted header instead.
	ClientIP func(*http.Request) string
}

type authRuntime struct {
	users          UserStore
	sessions       *session.Store[Session]
	tokens         *token.Sealer
	queueEmail     func(context.Context, AuthEmail) error
	logins         ratelimit.Limiter // By IP address and email.
	emailsFrom     ratelimit.Limiter // By IP address.
	emailsTo       ratelimit.Limiter // By email.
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
	if cfg.Tokens == nil {
		panic("auth: AuthConfig.Tokens is required")
	}
	if cfg.Mail == nil {
		panic("auth: AuthConfig.Mail is required")
	}
	if base, err := url.Parse(cfg.BaseURL); err != nil || (base.Scheme != "https" && base.Scheme != "http") ||
		base.Host == "" || strings.Trim(base.Path, "/") != "" || base.RawQuery != "" || base.Fragment != "" {
		panic("auth: AuthConfig.BaseURL must look like https://example.com")
	}
	limits := cfg.Limits
	if limits == nil {
		limits = func(_ string, max int, window time.Duration) ratelimit.Limiter {
			return ratelimit.Memory(max, window)
		}
	}
	queueEmail := cfg.QueueEmail
	if queueEmail == nil {
		queueEmail = sendFromMemory(cfg.DeliverEmail)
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
		tokens:         cfg.Tokens,
		queueEmail:     queueEmail,
		logins:         limits("auth-login", 5, 15*time.Minute),
		emailsFrom:     limits("auth-email-from", 30, 15*time.Minute),
		emailsTo:       limits("auth-email-to", 3, 15*time.Minute),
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

// signIn starts a new session for user and redirects to next, or to
// AfterLoginPath if next is not a path in this app.
func signIn(r *http.Request, user User, next string) error {
	rt := authFor(r)
	if err := rt.sessions.Renew(r, Session{UserID: user.ID, SessionVersion: user.SessionVersion}); err != nil {
		return err
	}
	dest := rt.afterLoginPath
	if safe, ok := route.LocalPath(next); ok {
		dest = safe
	}
	return route.Redirect(dest, http.StatusSeeOther)
}

// passwordProblem says why pw cannot be a new password, or returns "".
func passwordProblem(pw string) string {
	switch {
	case utf8.RuneCountInString(pw) < password.MinLength:
		return "Password must be at least " + strconv.Itoa(password.MinLength) + " characters."
	case len(pw) > password.MaxBytes:
		return "Password is too long."
	}
	return ""
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// clientIP returns the address that limits count by. For IPv6 it is the /64
// network, because one customer can use every address in it.
func clientIP(r *http.Request) string {
	ip := authFor(r).clientIP(r)
	if addr, err := netip.ParseAddr(ip); err == nil {
		if addr = addr.Unmap(); addr.Is4() {
			return addr.String()
		}
		if network, err := addr.WithZone("").Prefix(64); err == nil {
			return network.String()
		}
	}
	return ip
}

// loginKey is what failed logins count by: five from one address do not lock
// the account for everyone else.
func loginKey(r *http.Request, email string) string {
	return clientIP(r) + " " + email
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
