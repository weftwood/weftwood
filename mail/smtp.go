package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"time"
)

// TLSMode says how the connection to the mail server is encrypted.
type TLSMode int

const (
	TLSAuto     TLSMode = iota // TLSImplicit on port 465, TLSStartTLS elsewhere
	TLSImplicit                // TLS from the first byte
	TLSStartTLS                // STARTTLS, and an error if the server lacks it
	TLSNone                    // no encryption and no credentials, for a local relay
)

// SMTPOptions configures NewSMTP. Addr is required, as host:port.
type SMTPOptions struct {
	Addr, Username, Password string

	From      Address // used for messages without From
	TLS       TLSMode
	TLSConfig *tls.Config   // optional; TLS 1.2 is the minimum either way
	LocalName string        // name for EHLO, "localhost" when empty
	Timeout   time.Duration // for one whole send, 30 seconds when zero
}

// SMTP sends each message over its own connection. It is safe for concurrent
// use. Under weft dev it hands messages to the development inbox instead.
type SMTP struct {
	opts    SMTPOptions
	host    string
	capture string // development inbox directory
}

// NewSMTP checks the options. It does not connect.
func NewSMTP(opts SMTPOptions) (*SMTP, error) {
	s := &SMTP{opts: opts, capture: captureDir()}
	if s.capture != "" {
		if opts.From == (Address{}) {
			s.opts.From = Address{Address: "dev@localhost"}
		}
		return s, nil
	}
	host, port, err := net.SplitHostPort(opts.Addr)
	if err != nil || host == "" || port == "" {
		return nil, errors.New("mail: SMTP Addr must be host:port")
	}
	s.host = host
	if (opts.Username == "") != (opts.Password == "") {
		return nil, errors.New("mail: SMTP needs both a username and a password, or neither")
	}
	switch opts.TLS {
	case TLSAuto:
		s.opts.TLS = TLSStartTLS
		if port == "465" {
			s.opts.TLS = TLSImplicit
		}
	case TLSImplicit, TLSStartTLS:
	case TLSNone:
		if opts.Username != "" {
			return nil, errors.New("mail: refusing to send SMTP credentials without TLS")
		}
	default:
		return nil, errors.New("mail: unknown TLS mode")
	}
	if opts.From != (Address{}) {
		if err := checkAddress(opts.From); err != nil {
			return nil, fmt.Errorf("%w (From)", err)
		}
	}
	if opts.Timeout <= 0 {
		s.opts.Timeout = 30 * time.Second
	}
	if opts.LocalName == "" {
		s.opts.LocalName = "localhost"
	}
	config := &tls.Config{}
	if opts.TLSConfig != nil {
		config = opts.TLSConfig.Clone()
	}
	if config.ServerName == "" {
		config.ServerName = host
	}
	config.MinVersion = max(config.MinVersion, tls.VersionTLS12)
	s.opts.TLSConfig = config
	return s, nil
}

// Send delivers m to every recipient or returns an error. If the connection
// breaks while the server confirms the message, it may have been accepted.
func (s *SMTP) Send(ctx context.Context, m *Message) error {
	env, err := m.encode(s.opts.From)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	if s.capture != "" {
		return capture(s.capture, env)
	}
	ctx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
	defer cancel()
	err = s.deliver(ctx, env)
	if err != nil && ctx.Err() != nil && !IsPermanent(err) {
		return fmt.Errorf("mail: %w", ctx.Err())
	}
	return err
}

func (s *SMTP) deliver(ctx context.Context, env envelope) error {
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", s.opts.Addr)
	if err != nil {
		return fmt.Errorf("mail: connect: %w", err)
	}
	defer conn.Close()
	// net/smtp knows no contexts. Expiring the deadline unblocks its I/O. Only
	// the context sets it, so ctx.Err explains every interrupted read.
	raw := conn
	stop := context.AfterFunc(ctx, func() { raw.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	if s.opts.TLS == TLSImplicit {
		conn = tls.Client(conn, s.opts.TLSConfig)
	}
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return fmt.Errorf("mail: greeting: %w", err)
	}
	if err := c.Hello(s.opts.LocalName); err != nil {
		return fmt.Errorf("mail: EHLO: %w", err)
	}
	if s.opts.TLS == TLSStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mail: the server does not offer STARTTLS")
		}
		if err := c.StartTLS(s.opts.TLSConfig); err != nil {
			return fmt.Errorf("mail: STARTTLS: %w", err)
		}
	}
	if s.opts.Username != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return errors.New("mail: the server does not offer AUTH")
		}
		if err := c.Auth(smtp.PlainAuth("", s.opts.Username, s.opts.Password, s.host)); err != nil {
			return fmt.Errorf("mail: AUTH: %w", err)
		}
	}
	if err := c.Mail(env.from); err != nil {
		return refused("MAIL", err)
	}
	for _, to := range env.to {
		if err := c.Rcpt(to); err != nil {
			return refused("RCPT", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return refused("DATA", err)
	}
	if _, err := w.Write(env.data); err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if err := w.Close(); err != nil {
		return refused("DATA", err)
	}
	// The server has the message now, so a failing goodbye changes nothing.
	_ = c.Quit()
	return nil
}

// refused marks 5xx replies about the message itself as permanent. Login and
// connection failures stay temporary: fixing the configuration cures them.
func refused(stage string, err error) error {
	var reply *textproto.Error
	if errors.As(err, &reply) && reply.Code >= 500 {
		return permanent("%s: %w", stage, err)
	}
	return fmt.Errorf("mail: %s: %w", stage, err)
}
