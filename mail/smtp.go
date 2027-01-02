package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"sync"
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

	// MaxIdle is the maximum number of idle SMTP connections kept open for reuse
	// across Send calls. Zero disables connection reuse (each Send opens and
	// closes its own connection). Negative values are an error. Call Close when
	// shutting down to close idle connections cleanly.
	MaxIdle int

	// IdleTimeout is how long a connection may sit unused and still be reused.
	// The next Send closes older ones. Nonpositive uses 30 seconds.
	IdleTimeout time.Duration
}

// defaultResetTimeout bounds the RSET probe on a reused pooled connection,
// which must not wait for the whole send Timeout.
const defaultResetTimeout = 2 * time.Second

// idleConn is a pooled connection that has completed the handshake.
type idleConn struct {
	client   *smtp.Client
	raw      net.Conn
	lastUsed time.Time
}

// SMTP sends messages over SMTP. By default each Send uses its own connection;
// set SMTPOptions.MaxIdle to reuse connections and call Close on shutdown. It
// is safe for concurrent use. Under weft dev it hands messages to the
// development inbox instead.
type SMTP struct {
	opts    SMTPOptions
	host    string
	capture string // development inbox directory
	now     func() time.Time

	resetTimeout time.Duration // bounds the RSET probe on a reused connection

	mu     sync.Mutex
	idle   []*idleConn
	closed bool
}

// NewSMTP checks the options. It does not connect.
func NewSMTP(opts SMTPOptions) (*SMTP, error) {
	if opts.MaxIdle < 0 {
		return nil, errors.New("mail: SMTP MaxIdle must not be negative")
	}
	s := &SMTP{opts: opts, capture: captureDir(), now: time.Now, resetTimeout: defaultResetTimeout}
	if s.opts.IdleTimeout <= 0 {
		s.opts.IdleTimeout = 30 * time.Second
	}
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
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return errors.New("mail: SMTP sender is closed")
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
	if s.opts.MaxIdle > 0 {
		ic, err := s.takeIdle()
		if err != nil {
			return err
		}
		if ic != nil {
			err, retryable := s.sendOn(ctx, ic, env, true)
			if err == nil || !retryable {
				return err
			}
		}
	}
	ic, err := s.dial(ctx)
	if err != nil {
		return err
	}
	err, _ = s.sendOn(ctx, ic, env, false)
	return err
}

// Close closes every idle pooled connection. It is safe for concurrent use
// and idempotent. Sends after Close fail.
func (s *SMTP) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conns := s.idle
	s.idle = nil
	s.mu.Unlock()
	var closing sync.WaitGroup
	for _, ic := range conns {
		closing.Go(func() { closeIdle(ic) })
	}
	closing.Wait()
	return nil
}

func closeIdle(ic *idleConn) {
	_ = ic.raw.SetDeadline(time.Now().Add(2 * time.Second))
	_ = ic.client.Quit()
	_ = ic.raw.Close()
}

// takeIdle returns the freshest non-expired pooled connection, removing it
// from the pool, or nil when the pool is empty. Expired connections are closed
// in the background: a server that is gone must not hold up the message.
func (s *SMTP) takeIdle() (*idleConn, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("mail: SMTP sender is closed")
	}
	now := s.now()
	var expired []*idleConn
	kept := s.idle[:0]
	for _, ic := range s.idle {
		if now.Sub(ic.lastUsed) >= s.opts.IdleTimeout {
			expired = append(expired, ic)
		} else {
			kept = append(kept, ic)
		}
	}
	var taken *idleConn
	if n := len(kept); n > 0 {
		taken = kept[n-1]
		kept = kept[:n-1]
	}
	clear(s.idle[len(kept):])
	s.idle = kept
	s.mu.Unlock()
	for _, ic := range expired {
		go closeIdle(ic)
	}
	return taken, nil
}

// putIdle returns ic to the pool for reuse, or closes it when the pool is full
// or the sender is closed.
func (s *SMTP) putIdle(ic *idleConn) {
	s.mu.Lock()
	if s.closed || len(s.idle) >= s.opts.MaxIdle {
		s.mu.Unlock()
		closeIdle(ic)
		return
	}
	ic.lastUsed = s.now()
	s.idle = append(s.idle, ic)
	s.mu.Unlock()
}

// dial opens a new connection and completes the handshake. It returns an
// error if ctx is canceled or expires during the handshake.
func (s *SMTP) dial(ctx context.Context) (*idleConn, error) {
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", s.opts.Addr)
	if err != nil {
		return nil, fmt.Errorf("mail: connect: %w", err)
	}
	// net/smtp knows no contexts. Expiring the deadline unblocks its I/O. Only
	// the context sets it, so ctx.Err explains every interrupted read.
	raw := conn
	stop := context.AfterFunc(ctx, func() { raw.SetDeadline(time.Unix(1, 0)) })
	fail := func(err error) (*idleConn, error) {
		stop()
		_ = raw.Close()
		return nil, err
	}

	if s.opts.TLS == TLSImplicit {
		conn = tls.Client(conn, s.opts.TLSConfig)
	}
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return fail(fmt.Errorf("mail: greeting: %w", err))
	}
	if err := c.Hello(s.opts.LocalName); err != nil {
		return fail(fmt.Errorf("mail: EHLO: %w", err))
	}
	if s.opts.TLS == TLSStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return fail(errors.New("mail: the server does not offer STARTTLS"))
		}
		if err := c.StartTLS(s.opts.TLSConfig); err != nil {
			return fail(fmt.Errorf("mail: STARTTLS: %w", err))
		}
	}
	if s.opts.Username != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return fail(errors.New("mail: the server does not offer AUTH"))
		}
		if err := c.Auth(smtp.PlainAuth("", s.opts.Username, s.opts.Password, s.host)); err != nil {
			return fail(fmt.Errorf("mail: AUTH: %w", err))
		}
	}
	if !stop() {
		// The context expired while we were dialing; the connection is dead.
		_ = raw.Close()
		return nil, fmt.Errorf("mail: %w", ctx.Err())
	}
	raw.SetDeadline(time.Time{})
	return &idleConn{client: c, raw: raw}, nil
}

// sendOn runs the message transaction on ic. When reused, ic came from the
// pool. retryable reports whether the server cannot have taken the message, so
// that the caller can try again on a new connection.
func (s *SMTP) sendOn(ctx context.Context, ic *idleConn, env envelope, reused bool) (err error, retryable bool) {
	if reused {
		// A pooled connection may have gone stale in the server's hands, or
		// been silently blackholed: the RSET probe gets its own short deadline
		// so it never burns the whole send Timeout, and it runs before the main
		// send deadline callback is armed so clearing it cannot race with ctx.
		rctx, rcancel := context.WithTimeout(ctx, s.resetTimeout)
		rstop := context.AfterFunc(rctx, func() { ic.raw.SetDeadline(time.Unix(1, 0)) })
		err := ic.client.Reset()
		stopped := rstop()
		rcancel()
		if err != nil {
			_ = ic.raw.Close()
			return fmt.Errorf("mail: RSET: %w", err), ctx.Err() == nil
		}
		if !stopped {
			// rctx expired or ctx was canceled right as Reset returned; the
			// deadline callback ran or is running, so drop this connection.
			_ = ic.raw.Close()
			if ctx.Err() != nil {
				return fmt.Errorf("mail: %w", ctx.Err()), false
			}
			return errors.New("mail: RSET: timed out"), true
		}
		ic.raw.SetDeadline(time.Time{})
	}
	stop := context.AfterFunc(ctx, func() { ic.raw.SetDeadline(time.Unix(1, 0)) })
	fail := func(err error, retryable bool) (error, bool) {
		stop()
		_ = ic.raw.Close()
		return err, retryable
	}
	if err := ic.client.Mail(env.from); err != nil {
		err = refused("MAIL", err)
		return fail(err, reused && ctx.Err() == nil && !IsPermanent(err))
	}
	for _, to := range env.to {
		if err := ic.client.Rcpt(to); err != nil {
			// MAIL already succeeded, so the server holds transaction state;
			// never retry and never return the connection to the pool.
			return fail(refused("RCPT", err), false)
		}
	}
	w, err := ic.client.Data()
	if err != nil {
		return fail(refused("DATA", err), false)
	}
	if _, err := w.Write(env.data); err != nil {
		return fail(fmt.Errorf("mail: DATA: %w", err), false)
	}
	if err := w.Close(); err != nil {
		return fail(refused("DATA", err), false)
	}
	if s.opts.MaxIdle <= 0 {
		// The server has the message now, so a failing goodbye changes nothing.
		_ = ic.client.Quit()
		stop()
		_ = ic.raw.Close()
		return nil, false
	}
	if !stop() {
		// The message was accepted, but the context expired while the server
		// confirmed it. The connection may be deadlined; do not pool it.
		_ = ic.raw.Close()
		return nil, false
	}
	ic.raw.SetDeadline(time.Time{})
	s.putIdle(ic)
	return nil, false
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
