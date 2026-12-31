package dev

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFakeDevChild(t *testing.T) {
	addr := os.Getenv("WEFT_TEST_CHILD_ADDRESS")
	if addr == "" {
		return
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stderr, "fake app stderr")
	err = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(12 * time.Millisecond)
		fmt.Fprintf(w, "%s %s", r.Method, r.URL.Path)
	}))
	t.Fatal(err)
}

func TestProxySwapStress(t *testing.T) {
	if testing.Short() {
		t.Skip("swap stress starts real subprocesses")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := newEvents()
	pool := newBackends(events, log.New(io.Discard, "", 0))
	t.Cleanup(func() { cancel(); pool.close(ctx) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		devHandler{backends: pool, events: events}.serveApp(w, r)
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second
	var children []*child
	start := func() *child {
		t.Helper()
		addr, err := childAddr()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestFakeDevChild$")
		cmd.Env = append(os.Environ(), "WEFT_TEST_CHILD_ADDRESS="+addr)
		p, err := pool.start(cmd, addr, "")
		if err != nil {
			t.Fatal(err)
		}
		children = append(children, p)
		t.Cleanup(func() {
			_ = p.cmd.Process.Kill()
			<-p.done
		})
		return p
	}
	swap := func() *child {
		t.Helper()
		p := start()
		if err := p.waitReady(ctx); err != nil {
			t.Fatal(err)
		}
		if !pool.swap(ctx, p) {
			t.Fatal("failed to swap a ready child")
		}
		return p
	}
	check := func(method string) error {
		req, err := http.NewRequest(method, server.URL+"/test", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || err != nil || string(body) != method+" /test" {
			return fmt.Errorf("proxy response %d: %q (%v)", resp.StatusCode, body, err)
		}
		return nil
	}

	const clients = 16
	var wg sync.WaitGroup
	done := make(chan struct{})
	stop := sync.OnceFunc(func() { close(done) })
	defer stop()
	started := make(chan struct{}, clients)
	failures := make(chan error, clients)
	for i := range clients {
		wg.Go(func() {
			started <- struct{}{}
			method := http.MethodGet
			if i%2 == 0 {
				method = http.MethodPost
			}
			for {
				if err := check(method); err != nil {
					failures <- err
					return
				}
				select {
				case <-done:
					return
				default:
				}
			}
		})
	}
	for range clients {
		<-started
	}
	// Give the clients time to enter the startup queue before there is a child.
	time.Sleep(35 * time.Millisecond)
	select {
	case err := <-failures:
		t.Fatal(err)
	default:
	}
	for range 13 {
		swap()
	}
	stop()
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}

	// A crash clears the target. With no build running, requests get the
	// error page at once. During a build they queue until a replacement is ready.
	p := pool.current()
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-p.done
	status, _, _ := events.since(events.revision())
	if pool.current() != nil || status[0].kind != "error" ||
		!containsLog(status[0].data, "fake app stderr") {
		t.Fatalf("crashed app state: %v, %v", pool.current(), status)
	}
	if err := check(http.MethodGet); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("crashed app with no build running: got %v, want an immediate 503", err)
	}
	pool.setBuilding(true)
	queued := make(chan error, 1)
	go func() { queued <- check(http.MethodPost) }()
	select {
	case err := <-queued:
		t.Fatalf("request returned before a replacement was ready: %v", err)
	case <-time.After(35 * time.Millisecond):
	}
	swap()
	pool.setBuilding(false)
	if err := <-queued; err != nil {
		t.Fatal(err)
	}

	cancel()
	pool.close(ctx)
	for _, p := range children {
		select {
		case <-p.done:
		default:
			t.Errorf("child %d still has a running waiter", p.cmd.Process.Pid)
		}
		if p.cmd.ProcessState == nil {
			t.Errorf("child %d has no exit state", p.cmd.Process.Pid)
		}
		checkReaped(t, p.cmd.Process)
	}
}

// An app can start programs that keep its output open. They must not keep weft
// dev from stopping.
func TestStopWithDescendant(t *testing.T) {
	const key = "WEFT_TEST_DESCENDANT"
	role, file, _ := strings.Cut(os.Getenv(key), "|")
	switch role {
	case "app":
		cmd := exec.Command(os.Args[0], "-test.run=^TestStopWithDescendant$")
		cmd.Env = append(os.Environ(), key+"=helper|"+file)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	case "helper":
		fmt.Fprintln(os.Stderr, "helper runs")
		for range 1000 { // until the test removes the file
			if _, err := os.Stat(file); err != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		return
	}

	file = filepath.Join(t.TempDir(), "run")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var out devLog
	pool := newBackends(newEvents(), log.New(&out, "", 0))
	cmd := exec.Command(os.Args[0], "-test.run=^TestStopWithDescendant$")
	cmd.Env = append(os.Environ(), key+"=app|"+file)
	p, err := pool.start(cmd, "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), "helper runs"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the helper did not start: %s", out.String())
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stopped := make(chan struct{})
	go func() { p.stop(ctx); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("the output of the helper keeps the app from stopping")
	}
	removeAll(t, file)
	<-p.done
}

func containsLog(data any, part string) bool {
	result, ok := data.(*failure)
	return ok && strings.Contains(result.Log, part)
}
