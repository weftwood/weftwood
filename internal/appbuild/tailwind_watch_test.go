//go:build unix

package appbuild

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTailwindWatchLifecycle(t *testing.T) {
	assets, dir, cfg := watchFixture(t)
	initial := prepareWatchFixture(t, assets, dir, cfg, "body{}\n")
	pid := watchPID(t, dir)
	writeWatchFile(t, dir, "app.css", "body{color:red}")
	waitForWatchChange(t, assets)
	updated := prepareWatchFixture(t, assets, dir, cfg, "body{color:red}\n")
	if pid != watchPID(t, dir) || updated == initial {
		t.Fatalf("expected the same watcher and new CSS hash, URLs %q and %q", initial, updated)
	}

	// Removing an input closes the watch, even while the dev session stays open.
	cfg.CSS = nil
	if _, _, err := assets.Prepare(t.Context(), dir, cfg, true, false, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("watcher PID %d survived removal: %v", pid, err)
	}
}

func TestTailwindWatchCrashFallsBack(t *testing.T) {
	assets, dir, cfg := watchFixture(t)
	prepareWatchFixture(t, assets, dir, cfg, "body{}\n")
	pid := watchPID(t, dir)
	writeWatchFile(t, dir, "crash", "")
	waitForWatchChange(t, assets)
	err, fallback := assets.WatchError()
	if !fallback || err == nil || !strings.Contains(err.Error(), "test watch crash") {
		t.Fatalf("expected a watch crash with diagnostic and fallback, got %v, %t", err, fallback)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("watcher PID %d survived crash: %v", pid, err)
	}
	for _, style := range []string{"body{color:red}", "body{color:blue}"} {
		writeWatchFile(t, dir, "app.css", style)
		prepareWatchFixture(t, assets, dir, cfg, style+"\n")
	}
	if err, _ := assets.WatchError(); err != nil {
		t.Fatalf("old watch error after fallback: %v", err)
	}
}

func TestTailwindWatchContextCancellation(t *testing.T) {
	assets, dir, _ := watchFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watch, err := startTailwindWatch(ctx, dir, "app.css", assets.temp, assets.changed)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.close()
	select {
	case <-watch.ready:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher never wrote its initial CSS")
	}
	pid := watchPID(t, dir)
	cancel()
	select {
	case <-watch.done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not exit on cancellation")
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("watcher PID %d survived cancellation: %v", pid, err)
	}
	if err := watch.result.Load().err; err != nil {
		t.Fatalf("cancellation was reported as a crash: %v", err)
	}
}

func watchFixture(t *testing.T) (*DevAssets, string, Config) {
	t.Helper()
	dir := t.TempDir()
	writeWatchFile(t, dir, "app.css", "body{}")
	binary := filepath.Join(dir, "tailwind")
	fixture := `#!/bin/sh
if [ "$5" != "--minify" ]; then exit 2; fi
if [ "$4" = "-" ]; then
  cat "$2"
  printf '\n'
  exit
fi
if [ "$6" != "--watch" ]; then exit 2; fi
echo "$$" > watch-pid
previous=
while :; do
  if [ -f crash ]; then echo "test watch crash" >&2; exit 7; fi
  css=$(cat "$2")
  if [ "$css" != "$previous" ]; then
    printf '%s' "$css" > "$4"
    printf 'Done in 1ms\n' >&2
    previous="$css"
  fi
  sleep 0.02
done
`
	if err := os.WriteFile(binary, []byte(fixture), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEFT_TAILWIND_BIN", binary)
	assets := NewDevAssets(t.TempDir())
	t.Cleanup(assets.Close)
	return assets, dir, Config{Output: "webassets", CSS: map[string]css{"style": {Path: "app.css", Tailwind: true}}}
}

func prepareWatchFixture(t *testing.T, assets *DevAssets, dir string, cfg Config, want string) string {
	t.Helper()
	tree, _, err := assets.Prepare(t.Context(), dir, cfg, false, false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range tree {
		if strings.HasPrefix(name, "raw/") && slices.Equal(data, []byte(want)) {
			return name
		}
	}
	t.Fatalf("expected CSS %q in asset tree", want)
	return ""
}

func waitForWatchChange(t *testing.T, assets *DevAssets) {
	t.Helper()
	select {
	case <-assets.Changed():
	case <-time.After(3 * time.Second):
		t.Fatal("no Tailwind watch update")
	}
}

func watchPID(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "watch-pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func writeWatchFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
