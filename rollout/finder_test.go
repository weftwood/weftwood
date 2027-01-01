package rollout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/weftwood/weftwood/assets"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	os.Exit(m.Run())
}

// shared is a table of files that counts its queries. The tests run in a
// synctest bubble, whose clock moves only while everything waits.
type shared struct {
	mu     sync.Mutex
	files  map[string]*assets.File
	err    error
	delay  time.Duration
	lists  []time.Time
	reads  []string
	active int
	most   int
}

func (s *shared) query(ctx context.Context, note func()) error {
	s.mu.Lock()
	note()
	s.active++
	s.most = max(s.most, s.active)
	delay, err := s.delay, s.err
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
	}()
	select {
	case <-time.After(delay):
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *shared) list(ctx context.Context) ([]string, error) {
	// What a query sees is what was there when it started.
	s.mu.Lock()
	names := slices.Collect(maps.Keys(s.files))
	s.mu.Unlock()
	return names, s.query(ctx, func() { s.lists = append(s.lists, time.Now()) })
}

func (s *shared) read(ctx context.Context, name string) (*assets.File, error) {
	if err := s.query(ctx, func() { s.reads = append(s.reads, name) }); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[name], nil
}

func (s *shared) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *shared) put(name string, data string) {
	s.set(func() { s.files[name] = &assets.File{Raw: []byte(data)} })
}

// bubble runs a test with a build that has own.js and finds other files in s.
func bubble(t *testing.T, test func(t *testing.T, s *shared, b *assets.Build)) {
	synctest.Test(t, func(t *testing.T) {
		s := &shared{files: map[string]*assets.File{}}
		b := assets.FromFS(fstest.MapFS{"manifest.json": {Data: []byte("{}")}, "raw/own.js": {Data: []byte("own")}})
		b.OnMissing(newFinder(nil, s.list, s.read).find)
		test(t, s, b)
	})
}

func get(ctx context.Context, b *assets.Build, name string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	b.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/assets/"+name, nil))
	return w
}

func want(t *testing.T, w *httptest.ResponseRecorder, code int, body string) {
	t.Helper()
	cache := "no-store"
	if code == 200 {
		cache = "public, max-age=31536000, immutable"
	}
	if w.Code != code || w.Header().Get("Cache-Control") != cache || code == 200 && w.Body.String() != body {
		t.Errorf("got %d %q %v, want %d %q", w.Code, w.Body, w.Header(), code, body)
	}
}

func TestUnknownNamesShareOneRead(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		ctx, start := t.Context(), time.Now()
		var wg sync.WaitGroup
		for i := range 5000 {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * time.Millisecond) // 5 seconds of traffic
				arrived := time.Now()
				want(t, get(ctx, b, fmt.Sprintf("made-up-%d.js", i)), 404, "")
				if waited := time.Since(arrived); waited > listEvery {
					t.Errorf("a 404 took %v", waited)
				}
			})
		}
		wg.Wait()
		if len(s.lists) > 7 || len(s.reads) != 0 {
			t.Errorf("%d reads of the list and %d of files in %v", len(s.lists), len(s.reads), time.Since(start))
		}
		for i := 1; i < len(s.lists); i++ {
			if gap := s.lists[i].Sub(s.lists[i-1]); gap < listEvery {
				t.Errorf("two reads of the list within %v", gap)
			}
		}
	})
}

// A file that arrives while the list is being read is not in that list, so the
// request for it needs the next one.
func TestNewFileAfterTheListStarted(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		ctx := t.Context()
		s.delay = 200 * time.Millisecond
		var wg sync.WaitGroup
		wg.Go(func() { want(t, get(ctx, b, "new.js"), 404, "") })
		time.Sleep(100 * time.Millisecond)
		s.put("new.js", "new")
		want(t, get(ctx, b, "new.js"), 200, "new")
		wg.Wait()
		// And one that arrives just after a read.
		s.put("newer.js", "newer")
		want(t, get(ctx, b, "newer.js"), 200, "newer")
	})
}

func TestOwnAndInvalidNamesNeedNoDatabase(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		want(t, get(t.Context(), b, "own.js"), 200, "own")
		for _, name := range []string{
			"", ".", "..", "../own.js", "a/../own.js", "%2e%2e/x.js", "a%2fb.js", "a//b.js", "/a.js", "a/",
			"a%00.js", "%ff.js", "a%c3.js", "a%0a.js", "a%5cb.js", strings.Repeat("a", 10_000) + ".js",
		} {
			want(t, get(t.Context(), b, name), 404, "")
		}
		if len(s.lists)+len(s.reads) != 0 {
			t.Errorf("%d reads of the list, files read: %q", len(s.lists), s.reads)
		}
	})
}

func TestFilesAreReadOnceAndFewAtATime(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		for i := range 12 {
			s.put(fmt.Sprintf("f%d.js", i), fmt.Sprint(i))
		}
		get(t.Context(), b, "f0.js")
		s.set(func() { s.delay, s.reads = 100*time.Millisecond, nil })
		var wg sync.WaitGroup
		for i := range 1200 {
			wg.Go(func() { want(t, get(t.Context(), b, fmt.Sprintf("f%d.js", i%12)), 200, fmt.Sprint(i%12)) })
		}
		wg.Wait()
		if len(s.reads) != 11 || s.most != maxReads {
			t.Errorf("%d reads, %d at a time; want 11 and %d", len(s.reads), s.most, maxReads)
		}
	})
}

func TestMemory(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		half := strings.Repeat("x", maxCache/2)
		s.put("a.js", half)
		s.put("b.js", half)
		s.put("c.js", "c")
		s.put("big.js", half+half+"x")
		for _, name := range []string{"a.js", "b.js", "a.js", "b.js", "big.js", "big.js", "a.js", "c.js", "b.js", "c.js", "a.js"} {
			want(t, get(t.Context(), b, name), 200, string(s.files[name].Raw))
		}
		// c.js pushes out a.js, and the last a.js is read again.
		if got := strings.Join(s.reads, " "); got != "a.js b.js big.js big.js c.js a.js" {
			t.Errorf("read %s", got)
		}
	})
}

func TestDatabaseFailsAndComesBack(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		ctx := t.Context()
		s.put("a.js", "a")
		s.err = errors.New("connection refused")
		want(t, get(ctx, b, "a.js"), 503, "") // the list fails
		s.set(func() { s.err = nil })
		want(t, get(ctx, b, "a.js"), 200, "a")

		s.put("b.js", "b")
		get(ctx, b, "unknown.js")
		s.set(func() { s.err = errors.New("connection refused") })
		want(t, get(ctx, b, "b.js"), 503, "") // the file fails
		want(t, get(ctx, b, "a.js"), 200, "a")
		want(t, get(ctx, b, "own.js"), 200, "own")
		s.set(func() { s.err = nil })
		want(t, get(ctx, b, "b.js"), 200, "b")
	})
}

func TestSlowDatabase(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		s.put("a.js", "a")
		s.delay = time.Hour
		for range 2 {
			start := time.Now()
			want(t, get(t.Context(), b, "a.js"), 503, "")
			if waited := time.Since(start); waited != maxWait {
				t.Errorf("waited %v, want %v", waited, maxWait)
			}
		}
		s.set(func() { s.delay = 0 })
		want(t, get(t.Context(), b, "a.js"), 200, "a")
	})
}

func TestCanceledRequestDoesNotStopOthers(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		s.put("a.js", "a")
		s.delay = 600 * time.Millisecond
		leaves, leave := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		// The first one leaves during the read of the list that it started. The
		// second starts the next one, and leaves while the file is read.
		for _, after := range []time.Duration{300 * time.Millisecond, 1800 * time.Millisecond} {
			ctx, cancel := context.WithTimeout(leaves, after)
			defer cancel()
			wg.Go(func() {
				start := time.Now()
				want(t, get(ctx, b, "a.js"), 503, "")
				if waited := time.Since(start); waited != after {
					t.Errorf("a canceled request waited %v, want %v", waited, after)
				}
			})
			synctest.Wait()
		}
		want(t, get(t.Context(), b, "a.js"), 200, "a")
		wg.Wait()
		leave()
		if len(s.reads) != 1 {
			t.Errorf("%d reads", len(s.reads))
		}
	})
}

// Another server can delete a file after this one read the list.
func TestDeletedFile(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, b *assets.Build) {
		s.put("a.js", "a")
		s.put("b.js", "b")
		want(t, get(t.Context(), b, "a.js"), 200, "a")
		s.set(func() { delete(s.files, "b.js") })
		want(t, get(t.Context(), b, "b.js"), 404, "")
		s.put("b.js", "b")
		want(t, get(t.Context(), b, "b.js"), 200, "b")
	})
}

// A file of another build has the same answer as an own file.
func TestSameAnswerAsOwnFile(t *testing.T) {
	bubble(t, func(t *testing.T, s *shared, other *assets.Build) {
		own := assets.FromFS(fstest.MapFS{
			"manifest.json":  {Data: []byte("{}")},
			"raw/a.js":       {Data: []byte("raw script")},
			"gzip/a.js":      {Data: []byte("zip")},
			"raw/b.css":      {Data: []byte("css")},
			"raw/c.woff2":    {Data: []byte("font")},
			"raw/d.png":      {Data: []byte("image")},
			"raw/empty.js":   {Data: nil},
			"raw/x/e.js":     {Data: []byte("chunk")},
			"retained/raw/f": {Data: []byte("f")}, "retained/gzip/f": {Data: []byte("g")},
		})
		names, err := own.Files()
		if err != nil || strings.Join(names, " ") != "a.js b.css c.woff2 d.png empty.js f x/e.js" {
			t.Fatal(names, err)
		}
		for _, name := range names {
			file, err := own.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			s.files[name] = &file
		}
		for _, name := range append(names, "missing.js") {
			for _, method := range []string{"GET", "HEAD", "POST", "OPTIONS"} {
				for _, encoding := range []string{"", "gzip", "gzip;q=0", "br"} {
					var got [2]*httptest.ResponseRecorder
					for i, b := range []*assets.Build{own, other} {
						r := httptest.NewRequest(method, "/assets/"+name, nil)
						r.Header.Set("Accept-Encoding", encoding)
						got[i] = httptest.NewRecorder()
						b.ServeHTTP(got[i], r)
					}
					if got[0].Code != got[1].Code || !maps.EqualFunc(got[0].Header(), got[1].Header(), slices.Equal) ||
						!bytes.Equal(got[0].Body.Bytes(), got[1].Body.Bytes()) {
						t.Errorf("%s %s %q: own %d %v, other %d %v", method, name, encoding,
							got[0].Code, got[0].Header(), got[1].Code, got[1].Header())
					}
				}
			}
		}
	})
}

func TestShareArguments(t *testing.T) {
	b := assets.FromFS(fstest.MapFS{"manifest.json": {Data: []byte("{}")}})
	if err := Share(t.Context(), nil, SQLite, b); err == nil {
		t.Error("no error for a nil database")
	}
	w := httptest.NewRecorder()
	b.ServeHTTP(w, httptest.NewRequest("GET", "/assets/a.js", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("got %d", w.Code)
	}
}
