package dev

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/appbuild"
)

const (
	pollInterval = 35 * time.Millisecond
	debounce     = 15 * time.Millisecond
	// scanBudget caps idle scanning at about 1/(scanBudget+1) of a core: a
	// scan that takes d waits at least scanBudget*d before the next one.
	scanBudget = 8
)

// pollDelay returns the wait before the next scan. Small apps poll every
// pollInterval; large trees back off in proportion to their scan time.
func pollDelay(scan time.Duration) time.Duration {
	return max(pollInterval, scanBudget*scan)
}

type change uint8

const (
	goSource change = iota + 1
	templateSource
	scriptSource
	styleSource
	htmlSource
	configSource
	publicSource
)

const publicPrefix = appbuild.PublicDir + string(filepath.Separator)

func classify(path string) change {
	if path == "weft.json" {
		return configSource
	}
	if strings.HasPrefix(path, publicPrefix) {
		return publicSource
	}
	switch path {
	case "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock":
		return scriptSource // npm packages, which are not watched, changed
	}
	if bundle.IsFile(path) {
		return scriptSource
	}
	if strings.HasSuffix(path, "_weft.go") || strings.HasSuffix(path, "_weft.client.ts") {
		return 0
	}
	switch filepath.Ext(path) {
	case ".go", ".mod", ".sum":
		return goSource
	case ".weft":
		return templateSource
	case ".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".jsx", ".tsx":
		return scriptSource
	case ".css":
		return styleSource
	case ".html", ".htm", ".sql": // go:embed
		return htmlSource
	}
	return 0
}

func ignored(path, output string) bool {
	if name, ok := strings.CutPrefix(path, publicPrefix); ok {
		return slices.ContainsFunc(strings.Split(name, string(filepath.Separator)), appbuild.HiddenPublic)
	}
	for i, part := range strings.Split(path, string(filepath.Separator)) {
		if (i == 0 && part == output) || part == "node_modules" || part == "vendor" || strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

type stamp struct {
	mod  time.Time
	size int64
	hash [sha256.Size]byte
}

func snapshot(ctx context.Context, dir, output string, prev map[string]stamp) (map[string]stamp, error) {
	next := make(map[string]stamp)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || path == dir {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if ignored(rel, output) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || classify(rel) == 0 {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		old, exists := prev[rel]
		if exists && old.mod == info.ModTime() && old.size == info.Size() {
			next[rel] = old
			return nil
		}
		file, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, err = io.Copy(hash, file)
		file.Close()
		if err != nil {
			return err
		}
		next[rel] = stamp{mod: info.ModTime(), size: info.Size(), hash: [sha256.Size]byte(hash.Sum(nil))}
		return nil
	})
	return next, err
}

type edit struct {
	kind    change
	created bool
	deleted bool
}

type edits map[string]edit

func (e edits) compare(prev, next map[string]stamp, output string) bool {
	changed := false
	for path, current := range next {
		old, exists := prev[path]
		if !exists {
			ev := e[path]
			ev.kind = classify(path)
			ev.created = true
			e[path] = ev
			changed = true
		} else if old.hash != current.hash {
			ev := e[path]
			ev.kind = classify(path)
			e[path] = ev
			changed = true
		}
	}
	for path := range prev {
		if _, exists := next[path]; !exists && !ignored(path, output) {
			ev := e[path]
			ev.kind = classify(path)
			ev.deleted = true
			e[path] = ev
			changed = true
		}
	}
	return changed
}

// watch keeps polling during a build and hands over one accumulated batch
// when the pipeline is ready to receive it.
func watch(ctx context.Context, dir string, output func() string, prev map[string]stamp, out chan<- edits, report func(error)) {
	tick := time.NewTimer(pollInterval)
	defer tick.Stop()
	timer := time.NewTimer(debounce)
	defer timer.Stop()
	timer.Stop()
	pending := make(edits)
	var ready chan<- edits
	var quiet <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			outputDir := output()
			started := time.Now()
			next, err := snapshot(ctx, dir, outputDir, prev)
			tick.Reset(pollDelay(time.Since(started)))
			if err != nil {
				if ctx.Err() == nil {
					report(err)
				}
				continue
			}
			if pending.compare(prev, next, outputDir) {
				ready = nil
				timer.Reset(debounce)
				quiet = timer.C
			}
			prev = next
		case <-quiet:
			quiet = nil
			ready = out
		case ready <- pending:
			pending = make(edits)
			ready = nil
		}
	}
}

type changes struct {
	full, goBuild, weft, scripts, styles, public, routeStruct bool
	packages                                                  map[string]bool
}

func (c *changes) addPackage(dir string) {
	if c.packages == nil {
		c.packages = make(map[string]bool)
	}
	c.packages[dir] = true
}

func (c *changes) add(batch edits) {
	for path, ev := range batch {
		switch ev.kind {
		case configSource:
			c.full = true
		case goSource:
			c.goBuild = true
			c.addPackage(filepath.Dir(path))
			if ev.created || ev.deleted {
				c.routeStruct = true
			}
		case templateSource:
			c.addPackage(filepath.Dir(path))
			if ev.created || ev.deleted {
				c.goBuild = true
				c.routeStruct = true
			} else {
				c.weft = true
			}
		case htmlSource:
			c.goBuild = true
		case scriptSource:
			c.scripts = true
		case styleSource:
			c.styles = true
		case publicSource:
			c.public = true
		}
	}
}

// touchesRoutes reports whether an edit can change the generated route files,
// including through a package that they import. They cannot import main.
func touchesRoutes(app string, cfg appbuild.Config, packages map[string]bool) bool {
	root := cfg.Routes
	if root == "" {
		root = "app"
	}
	routes, err := compiler.ResolveRoutes(app, cfg.Routes, cfg.Output)
	routed := err == nil && routes != ""
	for dir := range packages {
		if routed && dir != "." || dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
