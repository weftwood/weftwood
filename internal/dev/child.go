package dev

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/weftwood/weftwood/internal/execgroup"
)

const (
	readyTimeout = 8 * time.Second
	drainTimeout = 5 * time.Second
	stopTimeout  = 750 * time.Millisecond
)

type child struct {
	addr, manifest string
	cmd            *exec.Cmd
	proxy          *httputil.ReverseProxy
	exited         chan struct{}
	done           chan struct{}
	drained        chan struct{}

	// Protected by backends.mu.
	requests int
	retired  bool

	// Read after done is closed.
	err error
	log tail
}

type backends struct {
	mu         sync.Mutex
	active     *child
	changed    chan struct{}
	closed     bool
	building   bool
	publishing bool
	wg         sync.WaitGroup

	events *events
	log    *log.Logger
}

func newBackends(events *events, log *log.Logger) *backends {
	return &backends{changed: make(chan struct{}), events: events, log: log}
}

func (b *backends) current() *child {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active
}

func (b *backends) acquire(ctx context.Context) (*child, string, <-chan struct{}, error) {
	for {
		b.mu.Lock()
		p, changed, closed, publishing := b.active, b.changed, b.closed, b.publishing
		if p != nil && !publishing {
			p.requests++
			revision := b.events.revision()
			b.mu.Unlock()
			return p, revision, changed, nil
		}
		// With no build running, a failed app will not recover until the next
		// edit, so answer with the error page instead of holding the request.
		failed := !publishing && !b.building && b.events.failed()
		b.mu.Unlock()
		if closed {
			return nil, "", nil, net.ErrClosed
		}
		if failed {
			return nil, "", nil, errAppFailed
		}
		select {
		case <-ctx.Done():
			return nil, "", nil, ctx.Err()
		case <-changed:
		}
	}
}

var errAppFailed = errors.New("development app failed")

// setBuilding wakes queued requests so they re-check whether to keep waiting.
func (b *backends) setBuilding(building bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.building = building
	b.notify()
}

func (b *backends) release(p *child) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p.requests--
	if p.requests == 0 {
		if p.retired {
			close(p.drained)
		}
		if b.publishing {
			b.notify()
		}
	}
}

func (b *backends) retire(p *child) {
	p.retired = true
	if p.requests == 0 {
		close(p.drained)
	}
}

func (b *backends) notify() {
	close(b.changed)
	b.changed = make(chan struct{})
}

func (b *backends) swap(ctx context.Context, next *child) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case <-next.exited:
		return false
	default:
	}
	if b.closed || ctx.Err() != nil {
		return false
	}
	old := b.active
	b.active = next
	b.events.update("reload", nil)
	b.notify()
	if old != nil {
		b.retire(old)
		b.wg.Go(func() { old.stop(ctx) })
	}
	return true
}

const literalQuiesceTimeout = 100 * time.Millisecond

// publishLiterals pauses new requests briefly while in-flight requests on p
// drain so the new literal snapshot is atomically visible before SSE reload
// and no request observes a torn read across files.
func (b *backends) publishLiterals(ctx context.Context, p *child, write func() error, pairs []cssPair, reload bool) error {
	b.mu.Lock()
	if b.closed || p != b.active {
		b.mu.Unlock()
		return errors.New("active child changed before literal publish")
	}
	b.publishing = true
	deadline := time.NewTimer(literalQuiesceTimeout)
	defer deadline.Stop()
	for p.requests > 0 && p == b.active && !b.closed {
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-changed:
		case <-deadline.C:
			b.mu.Lock()
			goto publish
		case <-ctx.Done():
			b.mu.Lock()
			b.publishing = false
			b.notify()
			b.mu.Unlock()
			return ctx.Err()
		}
		b.mu.Lock()
	}
publish:
	defer func() {
		b.publishing = false
		b.notify()
		b.mu.Unlock()
	}()
	if b.closed || p != b.active {
		return errors.New("active child changed before literal publish")
	}
	if err := write(); err != nil {
		return err
	}
	switch {
	case reload:
		b.events.update("reload", nil)
	case len(pairs) != 0:
		b.events.update("css", pairs)
	default:
		b.events.clearFailure()
	}
	return nil
}

func (b *backends) publish(p *child, pairs []cssPair, reload bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p != b.active {
		return
	}
	switch {
	case reload:
		b.events.update("reload", nil)
	case len(pairs) != 0:
		b.events.update("css", pairs)
	default:
		b.events.clearFailure()
	}
}

func (b *backends) start(cmd *exec.Cmd, addr, manifest string) (*child, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	execgroup.Set(cmd)
	cmd.Stdout, cmd.Stderr = write, write
	err = cmd.Start()
	write.Close()
	if err != nil {
		read.Close()
		return nil, err
	}
	p := &child{addr: addr, manifest: manifest, cmd: cmd, proxy: newProxy(addr),
		exited: make(chan struct{}), done: make(chan struct{}), drained: make(chan struct{})}
	b.wg.Go(func() {
		defer read.Close()
		copied := make(chan struct{})
		go func() {
			_, _ = io.Copy(io.MultiWriter(&p.log, b.log.Writer()), read)
			close(copied)
		}()
		p.err = cmd.Wait()
		b.mu.Lock()
		close(p.exited)
		crashed := b.active == p
		if crashed {
			b.active = nil
			b.retire(p)
			b.notify()
		}
		idle := b.changed
		b.mu.Unlock()
		// The leader can exit before its descendants. Close the group before
		// waiting to read the last bytes of its output.
		_ = execgroup.Kill(cmd.Process)
		if read.SetReadDeadline(time.Now().Add(250*time.Millisecond)) != nil {
			// Pipes on Windows have no deadline, and there a descendant can still
			// run and keep the pipe open.
			select {
			case <-copied:
			case <-time.After(250 * time.Millisecond):
				read.Close()
			}
		}
		<-copied
		var result failure
		if crashed {
			result = p.failure()
		}
		b.mu.Lock()
		if crashed && b.changed == idle {
			b.events.setFailure(result)
			b.notify()
		}
		close(p.done)
		b.mu.Unlock()
		if crashed {
			b.log.Printf("weft dev: child: %v", p.exitError())
		}
		p.proxy.Transport.(*http.Transport).CloseIdleConnections()
	})
	return p, nil
}

func (p *child) failure() failure {
	return buildFailure("APP", fmt.Errorf("weft dev: child: %w", p.exitError()), string(p.log))
}

func (p *child) exitError() error {
	return cmp.Or(p.err, errors.New("app exited"))
}

func (p *child) waitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	dialer := net.Dialer{Timeout: 50 * time.Millisecond}
	for {
		select {
		case <-p.exited:
			return errors.New("app exited before readiness")
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			conn, err := dialer.DialContext(ctx, "tcp", p.addr)
			if err == nil {
				conn.Close()
				return nil
			}
		}
	}
}

func (p *child) stop(ctx context.Context) {
	timer := time.NewTimer(drainTimeout)
	defer timer.Stop()
	select {
	case <-p.exited:
		<-p.done
		return
	case <-p.drained:
	case <-ctx.Done():
	case <-timer.C:
	}
	_ = execgroup.Terminate(p.cmd.Process)
	timer.Reset(stopTimeout)
	select {
	case <-p.exited:
		<-p.done
	case <-timer.C:
		_ = execgroup.Kill(p.cmd.Process)
		<-p.done
	}
}

func (b *backends) close(ctx context.Context) {
	b.mu.Lock()
	last := b.active
	b.closed, b.active = true, nil
	b.notify()
	if last != nil {
		b.retire(last)
	}
	b.mu.Unlock()
	if last != nil {
		last.stop(ctx)
	}
	b.wg.Wait()
}

func childAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := l.Addr().String()
	return addr, l.Close()
}
