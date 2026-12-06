package appbuild

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/weftwood/weftwood/internal/execgroup"
)

const tailwindBuildTimeout = 8 * time.Second

type tailwindResult struct {
	css     []byte
	err     error
	stopped bool
}

type tailwindWatch struct {
	cancel context.CancelFunc
	ready  chan struct{}
	done   chan struct{}
	result atomic.Pointer[tailwindResult]
}

func startTailwindWatch(ctx context.Context, dir, input, temp string, changed chan<- struct{}) (*tailwindWatch, error) {
	binary, err := resolveTailwind(ctx)
	if err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(temp, "tailwind-")
	if err != nil {
		return nil, err
	}
	read, write, err := os.Pipe()
	if err != nil {
		os.RemoveAll(work)
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	output := filepath.Join(work, "watch.css")
	cmd := execgroup.CommandContext(ctx, binary, "--input", input, "--output", output, "--minify", "--watch")
	cmd.Dir, cmd.Stderr = dir, write
	// Keep stdin open. Tailwind also watches for EOF, so it can exit if
	// the parent disappears before it can cancel the process group.
	_, err = cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	write.Close()
	if err != nil {
		cancel()
		read.Close()
		os.RemoveAll(work)
		return nil, err
	}

	watch := &tailwindWatch{cancel: cancel, ready: make(chan struct{}), done: make(chan struct{})}
	report := func(result *tailwindResult) {
		old := watch.result.Swap(result)
		if old == nil {
			close(watch.ready)
			if result.err == nil {
				return
			}
		} else if !result.stopped && result.err == nil && old.err == nil && bytes.Equal(result.css, old.css) {
			return
		}
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	logged := make(chan string, 1)
	go func() {
		log, err := readTailwindWatch(ctx, dir, input, output, read, report)
		if err != nil {
			// If the log pipe breaks, stop the watcher so Wait cannot hang.
			_ = execgroup.Kill(cmd.Process)
			log += "\n" + err.Error()
		}
		logged <- log
	}()
	go func() {
		defer close(watch.done)
		defer read.Close()
		defer os.RemoveAll(work)
		err := cmd.Wait()
		// As with an app child, reap the leader and shut down any descendants
		// before draining the log.
		_ = execgroup.Kill(cmd.Process)
		_ = read.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		log := <-logged
		if ctx.Err() == nil {
			msg := "process exited"
			if err != nil {
				msg = err.Error()
			}
			report(&tailwindResult{
				stopped: true,
				err:     fmt.Errorf("Tailwind watch for %s: %s\n%s", input, msg, log),
			})
		}
	}()
	return watch, nil
}

func (w *tailwindWatch) close() {
	w.cancel()
	<-w.done
}

var tailwindANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// The pinned CLI prints a completion line after writing the output file,
// including on an unchanged result. It prints diagnostics before that line.
func readTailwindWatch(ctx context.Context, dir, input, output string, read *os.File, report func(*tailwindResult)) (string, error) {
	scan := bufio.NewScanner(read)
	var log strings.Builder
	failed, recovering := false, false
	for scan.Scan() {
		line := tailwindANSI.ReplaceAllString(scan.Text(), "")
		if strings.HasPrefix(line, "Done in ") {
			switch {
			case failed:
				report(&tailwindResult{err: fmt.Errorf("Tailwind watch for %s:\n%s", input, strings.TrimSpace(log.String()))})
				recovering = true
			default:
				if recovering {
					// An unrelated content edit can finish using the previous
					// compiler while the CSS is still invalid. Verify recovery
					// with a fresh compile before clearing the overlay.
					check, cancel := context.WithTimeout(ctx, tailwindBuildTimeout)
					_, err := compileTailwind(check, dir, input, &log)
					cancel()
					if err != nil {
						log.Reset()
						continue
					}
					recovering = false
				}
				data, err := os.ReadFile(output)
				if err != nil {
					report(&tailwindResult{err: err})
				} else {
					// The CLI's stdout output, used by weft build, appends LF.
					report(&tailwindResult{css: append(data, '\n')})
				}
			}
			log.Reset()
			failed = false
			continue
		}
		if strings.HasPrefix(line, "Error:") {
			failed = true
		}
		if log.Len()+len(line) < 64<<10 {
			log.WriteString(line)
			log.WriteByte('\n')
		}
	}
	return strings.TrimSpace(log.String()), scan.Err()
}
