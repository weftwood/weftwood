package app

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/weftwood/weftwood/examples/auth/emails"
	"github.com/weftwood/weftwood/mail"
	"github.com/weftwood/weftwood/route"
)

// AuthEmail asks for one email. It holds no secret, so it can be stored as the
// arguments of a background job: the link is made when the email is sent.
type AuthEmail struct {
	Kind  string // EmailSignup, EmailReset or EmailPasswordChanged
	Email string
	Next  string // where to go after signing up
}

const (
	EmailSignup          = "signup"
	EmailReset           = "reset"
	EmailPasswordChanged = "password-changed"
)

const (
	signupLinkLife = 24 * time.Hour
	resetLinkLife  = time.Hour

	// Tokens open only for the purpose they were made for.
	signupPurpose = "auth: sign up"
	resetPurpose  = "auth: reset password"
)

// DeliverEmail sends m. Call it from the job that AuthConfig.QueueEmail adds.
//
// Whether the address has an account is looked up here and not in the request,
// so neither a page nor its response time gives the answer away.
func (cfg AuthConfig) DeliverEmail(ctx context.Context, m AuthEmail) error {
	user, found, err := cfg.Users.FindByEmail(ctx, m.Email)
	if err != nil {
		return err
	}
	resetURL := func() string {
		return cfg.link(Path.ResetPassword(), cfg.Tokens.Seal(resetPurpose, user.ID, resetState(user), resetLinkLife), "")
	}
	var msg *mail.Message
	switch m.Kind {
	case EmailSignup:
		if found {
			msg, err = mail.New(emails.AccountExists, emails.AccountExistsProps{
				LoginURL: cfg.link(Path.Login(), "", m.Next),
				ResetURL: resetURL(),
			})
			break
		}
		msg, err = mail.New(emails.ConfirmEmail, emails.ConfirmEmailProps{
			URL: cfg.link(Path.SignupConfirm(), cfg.Tokens.Seal(signupPurpose, m.Email, "", signupLinkLife), m.Next),
		})
	case EmailReset:
		if !found {
			return nil
		}
		msg, err = mail.New(emails.ResetPassword, emails.ResetPasswordProps{URL: resetURL()})
	case EmailPasswordChanged:
		if !found {
			return nil
		}
		msg, err = mail.New(emails.PasswordChanged, emails.PasswordChangedProps{
			ResetURL: cfg.link(Path.ForgotPassword(), "", ""),
		})
	default:
		return fmt.Errorf("auth: unknown email kind %q", m.Kind)
	}
	if err != nil {
		return err
	}
	msg.To = append(msg.To, mail.Address{Address: m.Email})
	return cfg.Mail.Send(ctx, msg)
}

func (cfg AuthConfig) link(path, token, next string) string {
	link := strings.TrimRight(cfg.BaseURL, "/") + path
	if query := linkQuery(token, next); query != "" {
		link += "?" + query
	}
	return link
}

func linkQuery(token, next string) string {
	query := url.Values{}
	if token != "" {
		query.Set("token", token)
	}
	if safe, ok := route.LocalPath(next); ok {
		query.Set("next", safe)
	}
	return query.Encode()
}

// resetState is what a password reset changes. A reset link stops working when
// any of it differs, which makes the link single-use.
func resetState(user User) string {
	return strings.Join([]string{user.Email, user.PasswordHash, strconv.Itoa(user.SessionVersion)}, "\n")
}

// requestEmail queues m unless too many were requested.
func requestEmail(r *http.Request, m AuthEmail) error {
	rt := authFor(r)
	ip := clientIP(r)
	if retryAfter, limited := rt.emailLimiter.Allow(ip, ""); limited {
		return tooManyRequests(r, retryAfter)
	}
	rt.emailLimiter.RecordFailure(ip, "")
	if _, limited := rt.emailLimiter.Allow("", m.Email); limited {
		// Answer as usual. The emails already sent hold working links.
		return nil
	}
	rt.emailLimiter.RecordFailure("", m.Email)
	return rt.queueEmail(r.Context(), m)
}

func tooManyRequests(r *http.Request, retryAfter time.Duration) error {
	route.Header(r).Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(retryAfter.Seconds())))))
	return route.Status(http.StatusTooManyRequests)
}

// signupLink returns the address confirmed by the link in r.
func signupLink(r *http.Request) (string, error) {
	protectLink(r)
	rt := authFor(r)
	tok, ok := rt.tokens.Open(signupPurpose, r.URL.Query().Get("token"))
	if !ok {
		return "", route.Redirect(Path.Signup()+"?expired=1", http.StatusSeeOther)
	}
	_, found, err := rt.users.FindByEmail(r.Context(), tok.Subject)
	if err != nil {
		return "", err
	}
	if found {
		return "", route.Redirect(Path.Login(), http.StatusSeeOther)
	}
	return tok.Subject, nil
}

// resetLink returns the user whose password the link in r can change.
func resetLink(r *http.Request) (User, error) {
	protectLink(r)
	rt := authFor(r)
	tok, ok := rt.tokens.Open(resetPurpose, r.URL.Query().Get("token"))
	if ok {
		user, found, err := rt.users.FindByID(r.Context(), tok.Subject)
		if err != nil {
			return User{}, err
		}
		if found && tok.Matches(resetState(user)) {
			return user, nil
		}
	}
	return User{}, resetLinkExpired()
}

func resetLinkExpired() error {
	return route.Redirect(Path.ForgotPassword()+"?expired=1", http.StatusSeeOther)
}

// protectLink keeps the address of a page with a token in it out of caches and
// away from other sites.
func protectLink(r *http.Request) {
	route.Header(r).Set("Cache-Control", "private, no-store")
	// Not no-referrer: browsers would then post the form with "Origin: null",
	// which cross-origin protection can refuse.
	route.Header(r).Set("Referrer-Policy", "same-origin")
}

// sendFromMemory is the default AuthConfig.QueueEmail.
func sendFromMemory(deliver func(context.Context, AuthEmail) error) func(context.Context, AuthEmail) error {
	slots := make(chan struct{}, 32)
	return func(ctx context.Context, m AuthEmail) error {
		select {
		case slots <- struct{}{}:
		default:
			return route.Status(http.StatusServiceUnavailable)
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		go func() {
			defer func() {
				if v := recover(); v != nil {
					slog.Error("auth: sending an email panicked", "kind", m.Kind, "panic", v, "stack", string(debug.Stack()))
				}
				cancel()
				<-slots
			}()
			if err := deliver(ctx, m); err != nil {
				slog.Error("auth: email not sent", "kind", m.Kind, "error", err)
			}
		}()
		return nil
	}
}

// memoryEmailLimiter allows 30 emails per IP address and 3 per email address
// every 15 minutes.
type memoryEmailLimiter struct {
	perIP, perEmail *MemoryRateLimiter
}

func newMemoryEmailLimiter() memoryEmailLimiter {
	return memoryEmailLimiter{
		perIP:    NewMemoryRateLimiter(30, 15*time.Minute),
		perEmail: NewMemoryRateLimiter(3, 15*time.Minute),
	}
}

func (l memoryEmailLimiter) of(email string) *MemoryRateLimiter {
	if email == "" {
		return l.perIP
	}
	return l.perEmail
}

func (l memoryEmailLimiter) Allow(ip, email string) (time.Duration, bool) {
	return l.of(email).Allow(ip, email)
}

func (l memoryEmailLimiter) RecordFailure(ip, email string) { l.of(email).RecordFailure(ip, email) }
func (l memoryEmailLimiter) Reset(ip, email string)         { l.of(email).Reset(ip, email) }
