// Command auth demonstrates Weftwood session and password authentication.
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/weftwood/weftwood/examples/auth/app"
	"github.com/weftwood/weftwood/examples/auth/webassets"
	"github.com/weftwood/weftwood/mail"
	"github.com/weftwood/weftwood/ratelimit"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"
	"github.com/weftwood/weftwood/session"
	"github.com/weftwood/weftwood/token"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

type handlerOptions struct {
	users    app.UserStore
	keys     [][]byte
	mail     mail.Sender
	baseURL  string
	limits   func(string, int, time.Duration) ratelimit.Limiter
	clientIP func(*http.Request) string
	now      func() time.Time
}

func newHandler(opts handlerOptions) (http.Handler, *session.Store[app.Session], error) {
	users := opts.users
	if users == nil {
		users = app.NewMemoryUserStore()
	}
	keys := opts.keys
	if len(keys) == 0 {
		var err error
		keys, err = loadSessionKeys()
		if err != nil {
			return nil, nil, err
		}
	}
	sessions, err := session.New[app.Session](session.Options{
		Name:        "weft_auth",
		Keys:        keys,
		MaxAge:      24 * time.Hour,
		IdleTimeout: 30 * time.Minute,
		Now:         opts.now,
	})
	if err != nil {
		return nil, nil, err
	}
	tokens, err := token.New(token.Options{Keys: keys, Now: opts.now})
	if err != nil {
		return nil, nil, err
	}
	pages := app.Routes(route.Options{
		Assets:     webassets.Build,
		Styles:     []string{"style"},
		Navigation: true,
	})
	authed := app.WithAuth(pages, app.AuthConfig{
		Users:          users,
		Sessions:       sessions,
		Tokens:         tokens,
		Mail:           opts.mail,
		BaseURL:        opts.baseURL,
		Limits:         opts.limits,
		ClientIP:       opts.clientIP,
		AfterLoginPath: "/dashboard",
	})
	handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(authed))
	return route.SecureHeaders(handler, route.SecureHeadersOptions{
		ContentSecurityPolicy: contentSecurityPolicy,
	}), sessions, nil
}

// loadSessionKeys reads comma-separated base64-encoded 32+-byte keys from
// WEFT_SESSION_KEYS. When unset, it generates an ephemeral random key for
// local development only (sessions reset when the process restarts).
func loadSessionKeys() ([][]byte, error) {
	raw := strings.TrimSpace(os.Getenv("WEFT_SESSION_KEYS"))
	if raw == "" {
		// DEV FALLBACK: ephemeral per-process key. Set WEFT_SESSION_KEYS in production.
		key := make([]byte, session.MinKeyBytes)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("generate dev session key: %w", err)
		}
		log.Print("auth: WEFT_SESSION_KEYS is unset; using an ephemeral random dev key")
		return [][]byte{key}, nil
	}
	parts := strings.Split(raw, ",")
	keys := make([][]byte, 0, len(parts))
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(part)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(part)
		}
		if err != nil {
			return nil, fmt.Errorf("WEFT_SESSION_KEYS[%d]: invalid base64: %w", i, err)
		}
		keys = append(keys, decoded)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("WEFT_SESSION_KEYS must contain at least one key")
	}
	return keys, nil
}

// newMail reads the mail server from SMTP_ADDR, SMTP_USERNAME, SMTP_PASSWORD
// and MAIL_FROM. Under weft dev they may be unset: emails go to its inbox.
func newMail() (mail.Sender, error) {
	from := mail.Address{Name: "Weftwood Auth", Address: "auth@localhost"}
	if raw := os.Getenv("MAIL_FROM"); raw != "" {
		var err error
		if from, err = mail.ParseAddress(raw); err != nil {
			return nil, fmt.Errorf("MAIL_FROM: %w", err)
		}
	}
	addr := os.Getenv("SMTP_ADDR")
	smtp, err := mail.NewSMTP(mail.SMTPOptions{
		Addr:     addr,
		Username: os.Getenv("SMTP_USERNAME"),
		Password: os.Getenv("SMTP_PASSWORD"),
		From:     from,
	})
	if err != nil && addr == "" {
		// DEV FALLBACK: whoever reads the log can use the links. Set SMTP_ADDR in production.
		log.Print("auth: SMTP_ADDR is unset; printing emails here instead of sending them")
		return logMail{}, nil
	}
	return smtp, err
}

type logMail struct{}

func (logMail) Send(_ context.Context, m *mail.Message) error {
	log.Printf("mail to %s: %s\n\n%s\n", m.To[0].Address, m.Subject, m.Text)
	return nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	sender, err := newMail()
	if err != nil {
		log.Fatal(err)
	}
	handler, _, err := newHandler(handlerOptions{
		mail: sender,
		// weft dev sets WEFT_BASE_URL to its own address.
		baseURL: cmp.Or(os.Getenv("WEFT_BASE_URL"), "http://"+*addr),
	})
	if err != nil {
		log.Fatal(err)
	}
	if err := serve.Run(handler, serve.Options{Addr: *addr, LivePath: "/livez", ReadyPath: "/readyz"}); err != nil {
		log.Fatal(err)
	}
}
