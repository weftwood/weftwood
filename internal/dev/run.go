// Package dev implements the weft dev command.
package dev

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/appbuild"
	"github.com/weftwood/weftwood/internal/atomicfile"
	"github.com/weftwood/weftwood/internal/execgroup"
)

// Run starts the development proxy and keeps it on the same listening address
// while rebuilding the app in the background.
func Run(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft dev", flag.ContinueOnError)
	flags.SetOutput(stderr)
	addr := flags.String("addr", "127.0.0.1:3000", "development proxy listen address")
	hosts := make(map[string]bool)
	flags.Func("host", "additional allowed host names (comma-separated, without ports)", func(value string) error {
		for name := range strings.SplitSeq(value, ",") {
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" || strings.ContainsAny(name, "/\\:% []\t\r\n") {
				return fmt.Errorf("invalid development host %q", name)
			}
			hosts[name] = true
		}
		return nil
	})
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() > 1 {
		fmt.Fprintln(stderr, "weft dev: expected at most one app directory")
		return 2
	}
	dir := "."
	if flags.NArg() == 1 {
		dir = flags.Arg(0)
	}
	dir, err := filepath.Abs(dir)
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		fmt.Fprintf(stderr, "weft dev: %v\n", err)
		return 1
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		fmt.Fprintf(stderr, "weft dev: %s is not an app directory\n", dir)
		return 1
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "weft dev: %v\n", err)
		return 1
	}
	defer listener.Close()
	if err := serve(ctx, listener, dir, hosts, stderr); err != nil {
		fmt.Fprintf(stderr, "weft dev: %v\n", err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, listener net.Listener, dir string, hosts map[string]bool, stderr io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	temp, err := os.MkdirTemp("", ".weft-dev-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	// DirFS expects this path to remain valid when the app's working directory changes.
	temp, err = filepath.Abs(temp)
	if err != nil {
		return err
	}
	assetDir := filepath.Join(temp, "assets")
	if err := os.Mkdir(assetDir, 0o755); err != nil {
		return err
	}
	mail, err := newInbox(filepath.Join(temp, "mail"))
	if err != nil {
		return err
	}
	events := newEvents()
	logger := log.New(stderr, "", 0)
	pool := newBackends(events, logger)
	p := pipeline{dir: dir, temp: temp, assetDir: assetDir, baseURL: baseURL(listener.Addr()), sessionKey: newSessionKey(), pool: pool, log: logger, assets: appbuild.NewDevAssets(temp)}
	initial, _ := appbuild.ReadConfig(dir)
	p.output.Store(initial.Output)
	previous, err := snapshot(ctx, dir, initial.Output, nil)
	if err != nil {
		return err
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	server := &http.Server{
		Handler:           devHandler{backends: pool, events: events, inbox: mail, port: port, hosts: hosts},
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
	}
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(listener)
		cancel()
	}()
	logger.Printf("weft dev: http://%s", listener.Addr())
	batches := make(chan edits)
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		watch(ctx, dir, func() string { return p.output.Load().(string) }, previous, batches, func(err error) {
			logger.Printf("weft dev: watch: %v", err)
		})
	}()
	reading := make(chan struct{})
	go func() {
		defer close(reading)
		mail.watch(ctx, "http://"+listener.Addr().String(), logger)
	}()
	p.run(ctx, batches)
	cancel()
	_ = server.Close()
	pool.close(ctx)
	<-watching
	<-reading
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// baseURL returns a URL for addr. A server on every interface is reached
// through the loopback one.
func baseURL(addr net.Addr) string {
	tcp := addr.(*net.TCPAddr)
	host := tcp.IP.String()
	if tcp.IP.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(tcp.Port))
}

// newSessionKey returns a key for one run of weft dev. It goes only into the
// environment of the app.
func newSessionKey() string {
	key := make([]byte, 32)
	rand.Read(key) // never fails
	return base64.StdEncoding.EncodeToString(key)
}

type pipeline struct {
	dir, temp, assetDir string
	baseURL             string // where browsers reach the app, for links in emails
	sessionKey          string // keeps people signed in when the app starts again
	pool                *backends
	log                 *log.Logger
	output              atomic.Value // string, read by the watcher
	assets              *appbuild.DevAssets

	config            appbuild.Config
	tree              map[string][]byte // as served
	files             map[string]bool
	public            map[string][]byte // as last saved
	builds            int
	slot              int
	tailwindFailed    bool
	literals          literalState
	publishLiteralsFn func(path string, data []byte) error
}

// tailwindSettle is the quiet period before checking Tailwind watch output.
const tailwindSettle = time.Second

func (p *pipeline) run(ctx context.Context, batches <-chan edits) {
	defer p.assets.Close()
	pending := changes{full: true}
	// After edits settle, a one-shot Tailwind build checks the watch output
	// for removed utilities. A difference restarts the watches and publishes
	// fresh CSS, which keeps the output package current for weft build -check.
	var settle <-chan time.Time
	stale := make(chan bool, 1)
	checking := false
	apply := func(refresh bool) {
		p.pool.setBuilding(true)
		ok := p.apply(ctx, &pending)
		p.pool.setBuilding(false)
		if ok {
			pending = changes{}
			if !refresh && p.config.HasTailwind() {
				settle = time.After(tailwindSettle)
			}
		}
	}
	apply(true)
	var fallback <-chan time.Time
	for ctx.Err() == nil {
		refresh := false
		select {
		case <-ctx.Done():
			return
		case batch := <-batches:
			pending.add(batch)
			if fallback != nil {
				pending.styles = true
				fallback = nil
			}
		case <-p.assets.Changed():
			if err, stopped := p.assets.WatchError(); err != nil {
				result := buildFailure("ASSET", err, "")
				p.pool.events.setFailure(result)
				p.log.Print(result.Log)
				if stopped {
					// Give the browser time to display the crash before
					// attempting a one-shot recovery.
					fallback = time.After(300 * time.Millisecond)
				}
				continue
			}
			if fallback != nil || (pending.full || pending.goBuild || pending.weft) && !p.tailwindFailed {
				continue
			}
			pending.styles = true
		case <-fallback:
			fallback = nil
			if (pending.full || pending.goBuild || pending.weft) && !p.tailwindFailed {
				continue
			}
			pending.styles = true
		case <-settle:
			settle = nil
			if check := p.assets.StaleCheck(ctx, p.dir); check != nil && !checking {
				checking = true
				go func() { stale <- check() }()
			}
			continue
		case isStale := <-stale:
			checking = false
			if !isStale {
				continue
			}
			p.log.Print("weft dev: restarting Tailwind to drop unused utilities")
			p.assets.RestartTailwind()
			pending.styles, refresh = true, true
		}
		apply(refresh)
	}
}

func (p *pipeline) apply(ctx context.Context, pending *changes) bool {
	p.tailwindFailed = false
	var log tail
	// output is what the app has printed, which is in the terminal already.
	fail := func(stage string, err error, output ...byte) bool {
		if ctx.Err() == nil {
			p.pool.events.setFailure(buildFailure(stage, err, string(log)+string(output)))
			p.log.Print(compiler.SourceNames(strings.TrimSpace(string(log) + "\n" + err.Error())))
		}
		return false
	}
	var compiled []compiler.DevFile
	var genFull bool
	var genDirs []string
	var routeTableChanged bool
	if pending.full {
		cfg, err := appbuild.ReadConfig(p.dir)
		if err != nil {
			return fail("CONFIG", err)
		}
		p.config = cfg
		p.output.Store(cfg.Output)
		res, status := compiler.GenerateDevFiles(p.dir, true, &log)
		if status != 0 {
			return fail("GEN", errors.New("weft gen failed"))
		}
		compiled = res.Files
		genFull = true
	} else if touchesOthers(p.config, pending.packages) {
		// Rebuild the entire route table for additions, removals and moves, the
		// browser entries for islands in packages that routes import, and the
		// islands that use types of the edited packages.
		// A deleted directory may also have taken a generated module with it.
		res, status := compiler.GenerateDevFiles(p.dir, true, &log)
		if status != 0 {
			return fail("GEN", errors.New("weft gen failed"))
		}
		compiled = res.Files
		genFull = true
		routeTableChanged = res.RouteTableChanged
		if pending.routeStruct || res.ClientChanged {
			pending.scripts = true
		}
	} else if len(pending.packages) > 0 {
		res, status := compiler.GenerateDevFiles(p.dir, false, &log)
		pending.scripts = pending.scripts || res.ClientChanged
		if status != 0 {
			return fail("GEN", errors.New("weft gen failed"))
		}
		compiled = res.Files
		genDirs = []string{p.dir}
	}
	current := p.pool.current()
	rebuild := pending.full || pending.goBuild || routeTableChanged || current == nil
	literalUpdate := false
	if !rebuild && pending.weft {
		if p.literals.matchesSkeletons(compiled, genFull, genDirs) {
			literalUpdate = true
		} else {
			rebuild = true
		}
	}
	assetsChanged := pending.full || pending.scripts || pending.styles || pending.public || ((pending.goBuild || pending.weft) && p.config.HasTailwind()) || p.tree == nil
	previous := p.tree
	// Bundle in parallel with Go when the generated package exists.
	// Publish only after Go is done reading it, since publication moves
	// the directory out of the way before installing the replacement.
	var goBuild <-chan error
	var goLog tail
	var binary string
	startGo := func() {
		p.builds++
		p.log.Printf("weft dev: go build #%d", p.builds)
		binary = filepath.Join(p.temp, fmt.Sprintf("app-%d", p.slot))
		if runtime.GOOS == "windows" {
			binary = filepath.Join(p.temp, fmt.Sprintf("app-%d.exe", p.builds))
		}
		cmd := execgroup.CommandContext(ctx, "go", "build", "-tags", "weftdev", "-ldflags=-s -w", "-buildvcs=false", "-o", binary, ".")
		cmd.Dir, cmd.Stdout, cmd.Stderr = p.dir, &goLog, &goLog
		cmd.Env = append(cmd.Environ(), "GOGC=off")
		done := make(chan error, 1)
		if err := cmd.Start(); err != nil {
			done <- err
		} else {
			go func() { done <- cmd.Wait() }()
		}
		goBuild = done
	}
	_, packageErr := os.Stat(filepath.Join(p.dir, p.config.Output, "assets_dev_gen.go"))
	if rebuild && (!assetsChanged || packageErr == nil) {
		startGo()
	}

	var goErr error
	if assetsChanged {
		tree, live, err := p.assets.Prepare(ctx, p.dir, p.config, pending.full, pending.scripts, &log)
		var tailwindErr *appbuild.TailwindError
		p.tailwindFailed = errors.As(err, &tailwindErr)
		if err == nil {
			err = p.saveFiles(live)
		}
		if goBuild != nil {
			goErr = <-goBuild
			goBuild = nil
		}
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = appbuild.PublishAssets(p.dir, p.config, tree)
		}
		if err != nil {
			return fail("ASSET", err)
		}
		p.tree = live
		if rebuild && packageErr != nil {
			startGo()
		}
	}
	if !rebuild {
		if literalUpdate {
			nextLiterals := p.literals.withLiterals(compiled)
			nextGen := p.literals.gen + 1
			payload := encodeLiteralsSnapshot(p.literals.token, nextGen, nextLiterals)
			writeFn := p.publishLiteralsFn
			if writeFn == nil {
				writeFn = publishFile
			}
			manifestChanged := assetsChanged && (previous == nil || !bytes.Equal(previous["manifest.json"], p.tree["manifest.json"]))
			err := p.pool.publishLiterals(ctx, current, func() error {
				if manifestChanged {
					if err := publishFile(filepath.Join(p.assetDir, current.manifest), p.tree["manifest.json"]); err != nil {
						return err
					}
				}
				return writeFn(p.literals.path, payload)
			}, cssChanges(previous, p.tree), true)
			if err == nil {
				p.literals.literals = nextLiterals
				p.literals.gen = nextGen
				p.log.Printf("weft dev: literals updated")
				return true
			}
			p.log.Printf("weft dev: literal publish failed (%v); rebuilding", err)
			rebuild = true
			startGo()
		} else {
			if err := publishFile(filepath.Join(p.assetDir, current.manifest), p.tree["manifest.json"]); err != nil {
				p.tree = previous
				return fail("ASSET", err)
			}
			p.pool.publish(current, cssChanges(previous, p.tree), pending.scripts || pending.public)
			return true
		}
	}

	if goBuild != nil {
		goErr = <-goBuild
	}
	if goErr != nil {
		log.Write(goLog)
		return fail("GO", fmt.Errorf("go build: %w", goErr))
	}
	manifest := fmt.Sprintf("manifest-%d.json", p.builds)
	if err := publishFile(filepath.Join(p.assetDir, manifest), p.tree["manifest.json"]); err != nil {
		return fail("ASSET", err)
	}
	literalsPath := filepath.Join(p.temp, fmt.Sprintf("literals-%d.bin", p.builds))
	buildToken := newBuildToken()
	addr, err := childAddr()
	if err != nil {
		return fail("APP", err)
	}
	cmd := exec.Command(binary, p.config.DevArgs(addr)...)
	cmd.Dir = p.dir
	cmd.Env = append(cmd.Environ(),
		"WEFT_DEV=1",
		"WEFT_DEV_ASSETS="+p.assetDir,
		"WEFT_DEV_MANIFEST="+manifest,
		"WEFT_DEV_LITERALS="+literalsPath,
		"WEFT_DEV_LITERALS_BUILD="+buildToken,
		"WEFT_DEV_MAIL="+filepath.Join(p.temp, "mail"),
	)
	if os.Getenv("WEFT_BASE_URL") == "" {
		cmd.Env = append(cmd.Env, "WEFT_BASE_URL="+p.baseURL)
	}
	if strings.TrimSpace(os.Getenv("WEFT_SESSION_KEYS")) == "" {
		cmd.Env = append(cmd.Env, "WEFT_SESSION_KEYS="+p.sessionKey)
	}
	next, err := p.pool.start(cmd, addr, manifest)
	if err != nil {
		return fail("APP", err)
	}
	if err = next.waitReady(ctx); err == nil && p.pool.swap(ctx, next) {
		nextState := p.literals.clone()
		if genFull {
			nextState.applyFull(compiled)
		} else if len(genDirs) > 0 {
			nextState.applyDirs(genDirs, compiled)
		}
		nextState.path = literalsPath
		nextState.token = buildToken
		nextState.gen = 0
		p.literals = nextState
		p.slot = 1 - p.slot
		p.log.Printf("weft dev: app ready")
		return true
	}
	// A candidate that never served traffic has no requests to drain.
	p.pool.mu.Lock()
	p.pool.retire(next)
	p.pool.mu.Unlock()
	next.stop(ctx)
	_ = os.Remove(filepath.Join(p.assetDir, manifest))
	if err == nil {
		err = errors.New("app exited before swap")
	}
	return fail("APP", fmt.Errorf("app readiness: %w", err), next.log...)
}

func (p *pipeline) saveFiles(tree map[string][]byte) error {
	if p.files == nil {
		p.files = make(map[string]bool)
		p.public = make(map[string][]byte)
	}
	for name, data := range tree {
		// These names have no content hash, so the same one can change. The
		// proxy does not ask for their compressed copies.
		public := strings.HasPrefix(name, appbuild.PublicDir+"/raw/")
		if public {
			if old, ok := p.public[name]; ok && bytes.Equal(old, data) {
				continue
			}
		} else if p.files[name] || !(strings.HasPrefix(name, "raw/") || strings.HasPrefix(name, "gzip/")) {
			continue
		}
		path := filepath.Join(p.assetDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := publishFile(path, data); err != nil {
			return err
		}
		if public {
			p.public[name] = data
		} else {
			p.files[name] = true
		}
	}
	return nil
}

func publishFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".publish-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return atomicfile.Rename(file.Name(), path)
}

func cssChanges(previous, next map[string][]byte) []cssPair {
	var before, after assets.Manifest
	// Both manifests came from appbuild in this process.
	_ = json.Unmarshal(previous["manifest.json"], &before)
	_ = json.Unmarshal(next["manifest.json"], &after)
	var pairs []cssPair
	for name, from := range before.Entries {
		to := after.Entries[name]
		if from != to && strings.HasSuffix(from, ".css") && strings.HasSuffix(to, ".css") {
			pairs = append(pairs, cssPair{From: from, To: to})
		}
	}
	for name, from := range before.Styles {
		if to := after.Styles[name]; to != "" && from != to {
			pairs = append(pairs, cssPair{From: from, To: to})
		}
	}
	slices.SortFunc(pairs, func(a, b cssPair) int { return strings.Compare(a.From, b.From) })
	return pairs
}
