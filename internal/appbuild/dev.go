package appbuild

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"

	"github.com/weftwood/weftwood/bundle"
)

// DevAssets owns the build caches and Tailwind children for one dev session.
// The pipeline serializes access. Tailwind children signal updates on Changed.
type DevAssets struct {
	temp    string
	changed chan struct{}
	watches map[string]*tailwindWatch // a nil watch uses one-shot builds
	css     map[string]css

	js, liveJS bundle.AppBuilder
	entries    map[string]string
	app, live  *bundle.App
}

func NewDevAssets(temp string) *DevAssets {
	return &DevAssets{
		temp: temp, changed: make(chan struct{}, 1), watches: make(map[string]*tailwindWatch),
	}
}

func (d *DevAssets) Changed() <-chan struct{} { return d.changed }

func (d *DevAssets) Close() {
	d.closeJS()
	d.resetTailwind()
}

func (d *DevAssets) closeJS() {
	d.js.Close()
	d.liveJS.Close()
	d.entries, d.app, d.live = nil, nil, nil
}

func (d *DevAssets) resetTailwind() {
	for _, watch := range d.watches {
		if watch != nil {
			watch.close()
		}
	}
	clear(d.watches)
}

// StaleCheck snapshots the CSS of the running Tailwind watches. Watch mode
// keeps utilities whose classes were removed, so dev compares its output with
// a fresh one-shot build after edits settle. The returned function may run on
// another goroutine and reports whether any input differs. It is nil when no
// watch has output.
func (d *DevAssets) StaleCheck(ctx context.Context, dir string) func() bool {
	current := make(map[string][]byte)
	for input, watch := range d.watches {
		if watch == nil {
			continue
		}
		if result := watch.result.Load(); result != nil && result.err == nil {
			current[input] = result.css
		}
	}
	if len(current) == 0 {
		return nil
	}
	return func() bool {
		for input, css := range current {
			build, cancel := context.WithTimeout(ctx, tailwindBuildTimeout)
			fresh, err := compileTailwind(build, dir, input, io.Discard)
			cancel()
			if err == nil && !bytes.Equal(fresh, css) {
				return true
			}
		}
		return false
	}
}

// RestartTailwind stops the watches so the next build starts each one with a
// fresh scan.
func (d *DevAssets) RestartTailwind() { d.resetTailwind() }

// TailwindError identifies a watch error that can recover on a CSS update.
type TailwindError struct{ error }

// WatchError reports diagnostics and switches exited watches to one-shot mode.
func (d *DevAssets) WatchError() (err error, fallback bool) {
	for path, watch := range d.watches {
		if watch == nil {
			continue
		}
		if result := watch.result.Load(); result != nil && result.err != nil {
			if result.stopped {
				watch.close()
				d.watches[path] = nil
				fallback = true
			}
			err = errors.Join(err, result.err)
		}
	}
	return err, fallback
}

// Prepare returns the output package as weft build would write it, and the tree
// to serve during development. They differ only in their scripts: the live ones
// keep the state of islands across reloads.
func (d *DevAssets) Prepare(ctx context.Context, dir string, cfg Config, full, scripts bool, stderr io.Writer) (tree, live map[string][]byte, err error) {
	if !maps.Equal(d.css, cfg.CSS) {
		d.resetTailwind()
		d.css = maps.Clone(cfg.CSS)
	}
	entries, err := jsEntries(dir, cfg)
	if err != nil {
		return nil, nil, err
	}
	if len(entries) == 0 {
		d.closeJS()
	} else if d.app == nil || scripts || full || len(d.app.Styles) > 0 || !maps.Equal(d.entries, entries) {
		if err := d.bundle(entries, dir); err != nil {
			return nil, nil, err
		}
	}
	// Both trees need the same CSS, which one-shot Tailwind builds slowly.
	styles := make(map[string][]byte)
	readTailwind := func(ctx context.Context, dir, input string, stderr io.Writer) ([]byte, error) {
		if data, ok := styles[input]; ok {
			return data, nil
		}
		data, err := d.readTailwind(ctx, dir, input, stderr)
		if err == nil {
			styles[input] = data
		}
		return data, err
	}
	if tree, err = generate(ctx, dir, cfg, d.app, readTailwind, stderr); err != nil {
		return nil, nil, err
	}
	live, err = generate(ctx, dir, cfg, d.live, readTailwind, stderr)
	return tree, live, err
}

func (d *DevAssets) bundle(entries map[string]string, dir string) error {
	var live *bundle.App
	var liveErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		live, liveErr = d.liveJS.Rebuild(entries, bundle.Options{Minify: true, WorkingDir: dir, KeepState: true})
	}()
	app, err := d.js.Rebuild(entries, bundle.Options{Minify: true, WorkingDir: dir})
	<-done
	if err = cmp.Or(err, liveErr); err != nil {
		return err
	}
	d.entries, d.app, d.live = entries, app, live
	return nil
}

func (d *DevAssets) readTailwind(ctx context.Context, dir, input string, stderr io.Writer) ([]byte, error) {
	key := filepath.Clean(input)
	watch, exists := d.watches[key]
	if !exists && input != "-" {
		var err error
		watch, err = startTailwindWatch(ctx, dir, input, d.temp, d.changed)
		if err == nil {
			wait, cancel := context.WithTimeout(ctx, tailwindBuildTimeout)
			defer cancel()
			select {
			case <-watch.ready:
			case <-wait.Done():
				err = wait.Err()
				watch.close()
				watch = nil
			}
		}
		if err != nil {
			fmt.Fprintf(stderr, "Tailwind watch for %s: %v; using one-shot builds\n", input, err)
		}
		d.watches[key] = watch
	}
	if watch == nil {
		build, cancel := context.WithTimeout(ctx, tailwindBuildTimeout)
		defer cancel()
		return compileTailwind(build, dir, input, stderr)
	}
	result := watch.result.Load()
	if result.err != nil {
		return nil, &TailwindError{result.err}
	}
	return result.css, nil
}
