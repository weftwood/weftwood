package dev

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/weftwood/weftwood/compiler"
)

const eventHistory = 64

type diagnostic struct {
	Code    string `json:"code"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	Message string `json:"message"`
}

type failure struct {
	Diagnostics []diagnostic `json:"diagnostics"`
	Log         string       `json:"log"`
}

var sourceLocation = regexp.MustCompile(`^(.+?):([0-9]+)(?::([0-9]+))?: (.*)$`)

func buildFailure(stage string, err error, log string) failure {
	log = compiler.SourceNames(strings.TrimSpace(log + "\n" + err.Error()))
	result := failure{Log: log}
	for line := range strings.SplitSeq(log, "\n") {
		match := sourceLocation.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		row, _ := strconv.Atoi(match[2])
		col, _ := strconv.Atoi(match[3])
		code, message := stage, match[4]
		if prefix, rest, ok := strings.Cut(message, ": "); ok && strings.HasPrefix(prefix, "WEFT") {
			code, message = prefix, rest
		}
		result.Diagnostics = append(result.Diagnostics, diagnostic{code, match[1], row, col, message})
	}
	if len(result.Diagnostics) == 0 {
		result.Diagnostics = []diagnostic{{Code: stage, Message: compiler.SourceNames(err.Error())}}
	}
	return result
}

// tail keeps the last bounded bytes of build and child output.
type tail []byte

func (b *tail) Write(p []byte) (int, error) {
	const limit = 64 << 10
	if len(p) >= limit {
		*b = append((*b)[:0], p[len(p)-limit:]...)
		return len(p), nil
	}
	if drop := len(*b) + len(p) - limit; drop > 0 {
		copy(*b, (*b)[drop:])
		*b = (*b)[:len(*b)-drop]
	}
	*b = append(*b, p...)
	return len(p), nil
}

type cssPair struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type event struct {
	kind string
	id   string
	data any
}

func (e event) write(w io.Writer) error {
	data, err := json.Marshal(e.data)
	if err != nil {
		return err
	}
	if e.id != "" {
		if _, err := fmt.Fprintf(w, "id: %s\n", e.id); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.kind, data)
	return err
}

type events struct {
	mu      sync.Mutex
	session string
	rev     uint64
	history [eventHistory]event
	failure *failure
	changed chan struct{}
}

func newEvents() *events {
	var random [16]byte
	rand.Read(random[:])
	return &events{session: hex.EncodeToString(random[:]), changed: make(chan struct{})}
}

func (e *events) id(rev uint64) string {
	return e.session + "-" + strconv.FormatUint(rev, 10)
}

func (e *events) revision() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.id(e.rev)
}

func (e *events) update(kind string, data any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rev++
	e.history[e.rev%eventHistory] = event{kind, e.id(e.rev), data}
	e.failure = nil
	e.notify()
}

func (e *events) setFailure(result failure) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failure = &result
	e.notify()
}

func (e *events) failed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.failure != nil
}

func (e *events) clearFailure() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failure != nil {
		e.failure = nil
		e.notify()
	}
}

func (e *events) notify() {
	close(e.changed)
	e.changed = make(chan struct{})
}

func (e *events) since(cursor string) ([]event, string, <-chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := e.id(e.rev)
	var updates []event
	if cursor != "" && cursor != id {
		session, number, found := strings.Cut(cursor, "-")
		from, err := strconv.ParseUint(number, 10, 64)
		switch {
		case found && session == e.session && err == nil && from < e.rev && e.rev-from <= eventHistory:
			for rev := from + 1; rev <= e.rev; rev++ {
				updates = append(updates, e.history[rev%eventHistory])
			}
		case e.rev != 0:
			updates = append(updates, event{kind: "reload", id: id})
		default:
			// A browser from the previous session must wait for a ready child.
			id = ""
		}
	}
	status := event{kind: "ok", id: id}
	if e.failure != nil {
		status.kind, status.data = "error", e.failure
	}
	return append(updates, status), id, e.changed
}

func (e *events) serve(w http.ResponseWriter, r *http.Request) {
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = r.URL.Query().Get("since")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	rc := http.NewResponseController(w)
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	for {
		batch, id, changed := e.since(cursor)
		if id != "" {
			cursor = id
		}
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		for _, msg := range batch {
			if err := msg.write(w); err != nil {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
		for waiting := true; waiting; {
			select {
			case <-r.Context().Done():
				return
			case <-changed:
				waiting = false
			case <-heartbeat.C:
				_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil || rc.Flush() != nil {
					return
				}
			}
		}
	}
}
