package serve

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type running struct {
	url  string
	stop context.CancelFunc
	done chan error
}

func start(t *testing.T, h http.HandlerFunc, opts Options) *running {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s := &running{"http://" + ln.Addr().String(), cancel, make(chan error, 1)}
	go func() { s.done <- Serve(ctx, ln, h, opts) }()
	return s
}

func (s *running) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
		return nil
	}
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

func TestFinishesRequestsInProgress(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var order []string
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		if r.Context().Err() != nil {
			t.Error("shutdown canceled a request in progress")
		}
		order = append(order, "request")
		fmt.Fprint(w, "finished")
	}, Options{OnShutdown: func(context.Context) error {
		order = append(order, "hook")
		return nil
	}})
	body := make(chan string, 1)
	go func() {
		res, err := http.Get(s.url)
		if err != nil {
			body <- err.Error()
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		body <- string(b)
	}()
	<-entered
	s.stop()
	// New connections must be refused while the old request still runs.
	for deadline := time.Now().Add(5 * time.Second); ; {
		c, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
		if err != nil {
			break
		}
		c.Close()
		if time.Now().After(deadline) {
			t.Fatal("still accepting connections during shutdown")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	if got := <-body; got != "finished" {
		t.Errorf("client got %q", got)
	}
	if err := s.wait(t); err != nil {
		t.Errorf("clean shutdown returned %v", err)
	}
	if got := strings.Join(order, ","); got != "request,hook" {
		t.Errorf("order = %s", got)
	}
}

func TestDrainingEndsStreams(t *testing.T) {
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "open")
		_ = http.NewResponseController(w).Flush()
		<-Draining(r.Context())
		fmt.Fprintln(w, "bye")
	}, Options{ShutdownTimeout: 5 * time.Second})
	res, err := http.Get(s.url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	br := bufio.NewReader(res.Body)
	if line, _ := br.ReadString('\n'); line != "open\n" {
		t.Fatalf("first line = %q", line)
	}
	s.stop()
	if line, _ := br.ReadString('\n'); line != "bye\n" {
		t.Errorf("last line = %q", line)
	}
	if err := s.wait(t); err != nil {
		t.Error(err)
	}
	if Draining(context.Background()) != nil {
		t.Error("Draining outside serve is not nil")
	}
}

func TestShutdownTimeoutLeavesTimeForHook(t *testing.T) {
	entered := make(chan struct{})
	hookErr := errors.New("close database")
	s := start(t, func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}, Options{ShutdownTimeout: 500 * time.Millisecond, OnShutdown: func(ctx context.Context) error {
		if ctx.Err() != nil {
			t.Error("the hook got an expired context")
		}
		return hookErr
	}})
	go func() {
		if res, err := http.Get(s.url); err == nil {
			res.Body.Close()
		}
	}()
	<-entered
	s.stop()
	err := s.wait(t)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, hookErr) {
		t.Errorf("err = %v, want the timeout and the hook error", err)
	}
}

func TestProbes(t *testing.T) {
	var mu sync.Mutex
	var failure error
	var logs bytes.Buffer
	s := start(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "app "+r.URL.Path) }, Options{
		LivePath: "/livez", ReadyPath: "/readyz", DrainDelay: 700 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
		Ready: func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			return failure
		},
	})
	check := func(path string, status int, body string) {
		t.Helper()
		if s, b := get(t, s.url+path); s != status || b != body {
			t.Errorf("%s = %d %q, want %d %q", path, s, b, status, body)
		}
	}
	check("/livez", 200, "ok\n")
	check("/readyz", 200, "ok\n")
	check("/other", 200, "app /other")
	mu.Lock()
	failure = errors.New("dial db.internal: refused")
	mu.Unlock()
	check("/readyz", 503, "unavailable\n")
	check("/livez", 200, "ok\n")
	mu.Lock()
	failure = nil
	mu.Unlock()
	res, err := http.Post(s.url+"/readyz", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /readyz = %d", res.StatusCode)
	}

	// While draining, the app still answers and only readiness fails.
	s.stop()
	time.Sleep(100 * time.Millisecond)
	check("/readyz", 503, "unavailable\n")
	check("/livez", 200, "ok\n")
	check("/other", 200, "app /other")
	if err := s.wait(t); err != nil {
		t.Error(err)
	}
	if !strings.Contains(logs.String(), "db.internal") {
		t.Error("the readiness error was not logged")
	}
}

func TestProbesOffByDefault(t *testing.T) {
	s := start(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "app") }, Options{})
	if _, body := get(t, s.url+"/readyz"); body != "app" {
		t.Errorf("body = %q", body)
	}
}

func TestStalledBodyIsClosed(t *testing.T) {
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err == nil {
			t.Error("read a complete body")
		}
	}, Options{ReadTimeout: 200 * time.Millisecond})
	c, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprint(c, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\na=")
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadAll(c); err != nil {
		t.Errorf("connection stayed open: %v", err)
	}
}

func TestListenFailureRunsHook(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ran := false
	err = Run(http.NotFoundHandler(), Options{Addr: ln.Addr().String(), OnShutdown: func(context.Context) error {
		ran = true
		return nil
	}})
	if err == nil || !ran {
		t.Errorf("err = %v, hook ran = %v", err, ran)
	}
}

func TestListenAddr(t *testing.T) {
	t.Setenv("PORT", "")
	if got := listenAddr(""); got != "127.0.0.1:8080" {
		t.Error(got)
	}
	t.Setenv("PORT", "9000")
	if got := listenAddr(""); got != ":9000" {
		t.Error(got)
	}
	if got := listenAddr("localhost:1"); got != "localhost:1" {
		t.Error(got)
	}
}

// TestSignal runs a real process, stops it with SIGTERM during a request, and
// expects the full response and exit status 0.
func TestSignal(t *testing.T) {
	if os.Getenv("WEFT_SERVE_CHILD") != "" {
		err := Run(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintln(os.Stdout, "entered")
			time.Sleep(300 * time.Millisecond)
			fmt.Fprint(w, "finished")
		}), Options{Addr: os.Getenv("WEFT_SERVE_CHILD")})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSignal$")
	cmd.Env = append(os.Environ(), "WEFT_SERVE_CHILD="+addr)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	body := make(chan string, 1)
	go func() {
		for range 200 {
			res, err := http.Get("http://" + addr)
			if err != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			body <- fmt.Sprint(string(b), err)
			return
		}
		body <- "never connected"
	}()
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "entered\n" {
		t.Fatalf("child said %q, %v", line, err)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if got := <-body; got != "finished<nil>" {
		t.Errorf("client got %q", got)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("child exit: %v", err)
	}
}
