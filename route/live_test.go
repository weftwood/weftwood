package route

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
)

// liveValue is a value in a store, with its source.
type liveValue struct {
	mu     sync.Mutex
	values map[string]string
	err    error
	loads  atomic.Int32
	source *LiveSource[string, string]
}

func newLiveValue() *liveValue {
	v := &liveValue{values: make(map[string]string)}
	v.source = NewLive("value", func(ctx context.Context, key string) (string, error) {
		v.loads.Add(1)
		if ctx.Value(reqStateKey{}) != nil || ctx.Value(http.ServerContextKey) != nil {
			return "", errors.New("the loader can see the request")
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.err != nil {
			return "", v.err
		}
		value, ok := v.values[key]
		if !ok {
			return "", NotFound()
		}
		return value, nil
	})
	return v
}

func (v *liveValue) set(key, value string) {
	v.mu.Lock()
	v.values[key] = value
	v.mu.Unlock()
	v.source.Changed(key)
}

func (v *liveValue) fail(err error) {
	v.mu.Lock()
	v.err = err
	v.mu.Unlock()
}

func (v *liveValue) topics() int {
	v.source.mu.Lock()
	defer v.source.mu.Unlock()
	return len(v.source.topics)
}

func showLive(l Live[string], place string) func(io.Writer) error {
	return func(w io.Writer) error {
		return LiveBlock(w, l, place, func(w io.Writer) error {
			_, err := io.WriteString(w, "<b>"+LiveValue(l)+"</b>")
			return err
		})
	}
}

// page is a page that shows the value of a key in a live block.
func (v *liveValue) page(key string) Stage {
	return Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		l, err := v.source.Get(r, key)
		return View{Render: func(w io.Writer, _ render.Children) error { return showLive(l, "page")(w) }}, err
	}}
}

type livePatch struct{ ID, Hash, HTML string }

// liveStream reads a live response.
type liveStream struct {
	t   *testing.T
	res *http.Response
	ch  chan livePatch // closed at the end
}

func openLive(t *testing.T, url, has string) *liveStream {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Weft-Live", "1"+has)
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	s := &liveStream{t: t, res: res, ch: make(chan livePatch, 100)}
	t.Cleanup(func() { res.Body.Close() })
	go func() {
		defer close(s.ch)
		lines := bufio.NewScanner(res.Body)
		for lines.Scan() {
			data, ok := strings.CutPrefix(lines.Text(), "data: ")
			if !ok {
				continue
			}
			var p [3]string
			if err := json.Unmarshal([]byte(data), &p); err != nil {
				t.Errorf("%s: %v", data, err)
			}
			s.ch <- livePatch{p[0], p[1], p[2]}
		}
	}()
	return s
}

func (s *liveStream) next() livePatch {
	s.t.Helper()
	select {
	case p, ok := <-s.ch:
		if !ok {
			s.t.Fatal("the stream ended")
		}
		return p
	case <-time.After(5 * time.Second):
		s.t.Fatal("no patch")
	}
	return livePatch{}
}

// until reads patches up to one with this markup.
func (s *liveStream) until(html string) {
	s.t.Helper()
	for s.next().HTML != html {
	}
}

func (s *liveStream) quiet(d time.Duration) {
	s.t.Helper()
	select {
	case p, ok := <-s.ch:
		s.t.Fatalf("got %+v (open: %v), want nothing", p, ok)
	case <-time.After(d):
	}
}

func (s *liveStream) ended() {
	s.t.Helper()
	select {
	case p, ok := <-s.ch:
		if ok {
			s.t.Fatalf("got %+v, want the end", p)
		}
	case <-time.After(5 * time.Second):
		s.t.Fatal("the stream did not end")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not within five seconds: " + what)
		}
	}
}

func liveServer(t *testing.T, opts Options, endpoints ...Endpoint) *httptest.Server {
	t.Helper()
	if opts.OnError == nil {
		opts.OnError = func(r *http.Request, status int, err error) { t.Errorf("%s: %d %v", r.URL, status, err) }
	}
	srv := httptest.NewServer(New(opts, endpoints, Endpoint{}))
	t.Cleanup(srv.Close)
	return srv
}

var liveMark = regexp.MustCompile(`<!--w:v:([\w-]+)-->(.*?)<!--/w:v:([\w-]+):(\w+)-->`)

func getPage(t *testing.T, url string) (status int, body, has string) {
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
	for _, m := range liveMark.FindAllStringSubmatch(string(b), -1) {
		if m[1] != m[3] {
			t.Errorf("markers %s and %s", m[1], m[3])
		}
		has += "," + m[1] + ":" + m[4]
	}
	return res.StatusCode, string(b), has
}

func TestLiveSendsWhatChanged(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	v.set("b", "other")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: v.page("a")})
	_, body, has := getPage(t, srv.URL)
	if !strings.Contains(body, "<b>one</b>") || strings.Count(has, ",") != 1 {
		t.Fatalf("page %s", body)
	}
	if v.topics() != 0 {
		t.Error("an ordinary page watches its values")
	}

	// A browser that has the newest gets nothing, and one that has not gets it at once.
	s := openLive(t, srv.URL, has)
	if got := s.res.Header.Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Errorf("Content-Type %q", got)
	}
	if got := s.res.Header.Get("Cache-Control"); got != "private, no-cache, no-store, no-transform" {
		t.Errorf("Cache-Control %q", got)
	}
	s.quiet(100 * time.Millisecond)
	if p := openLive(t, srv.URL, "").next(); p.HTML != "<b>one</b>" || !strings.Contains(has, p.ID+":"+p.Hash) {
		t.Errorf("patch %+v, page has %s", p, has)
	}

	v.set("a", `two & "more"`+"\n\n<i>")
	if p := s.next(); p.HTML != "<b>two & \"more\"\n\n<i></b>" {
		t.Errorf("patch %+v", p)
	}
	v.source.Changed("a") // the same value
	v.set("b", "of no page")
	s.quiet(200 * time.Millisecond)

	// Between loading the page and opening the stream, too.
	_, _, has = getPage(t, srv.URL)
	v.set("a", "three")
	openLive(t, srv.URL, has).until("<b>three</b>")
}

func TestLiveLoadsOnceForAll(t *testing.T) {
	v := newLiveValue()
	v.set("a", "0")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: v.page("a")})
	const visitors = 50
	streams := make([]*liveStream, visitors)
	for i := range streams {
		streams[i] = openLive(t, srv.URL, "")
		streams[i].until("<b>0</b>")
	}
	before := v.loads.Load()
	v.set("a", "1")
	for _, s := range streams {
		s.until("<b>1</b>")
	}
	if n := v.loads.Load() - before; n != 1 {
		t.Errorf("%d loads for one change", n)
	}
	// Many changes in a row are few loads, and the last one always arrives.
	before = v.loads.Load()
	for i := range 1000 {
		v.set("a", fmt.Sprint("n", i))
	}
	for _, s := range streams {
		s.until("<b>n999</b>")
	}
	if n := v.loads.Load() - before; n > 10 {
		t.Errorf("%d loads for 1000 changes", n)
	}
	for _, s := range streams {
		s.res.Body.Close()
	}
	eventually(t, "the source forgets the value", func() bool { return v.topics() == 0 })
}

// Changes while pages come and go: every page that stays ends up with the last one.
func TestLiveMissesNoChange(t *testing.T) {
	v := newLiveValue()
	v.set("a", "start")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: v.page("a")})
	stop := make(chan struct{})
	var writer sync.WaitGroup
	writer.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				v.set("a", "last")
				return
			default:
				v.set("a", fmt.Sprint(i))
				time.Sleep(time.Millisecond)
			}
		}
	})
	var streams []*liveStream
	for i := range 40 {
		_, _, has := getPage(t, srv.URL)
		s := openLive(t, srv.URL, has)
		if i%4 == 0 {
			s.res.Body.Close()
		} else {
			streams = append(streams, s)
		}
	}
	close(stop)
	writer.Wait()
	for _, s := range streams {
		s.until("<b>last</b>")
	}
}

func TestLiveRunsLayouts(t *testing.T) {
	v := newLiveValue()
	v.set("a", "secret")
	var out atomic.Bool
	var status atomic.Int32
	guard := Stage{ID: "guard", Prepare: func(r *http.Request, _ *Document) (View, error) {
		if out.Load() {
			if s := int(status.Load()); s != 0 {
				return View{}, Status(s)
			}
			return View{}, Redirect("/sign-in", http.StatusSeeOther)
		}
		SetCookie(r, &http.Cookie{Name: "seen", Value: "1"})
		return View{Render: func(w io.Writer, c render.Children) error { return c(w) }}, nil
	}}
	srv := liveServer(t, Options{OnError: func(*http.Request, int, error) {}}, Endpoint{Pattern: "/{$}", Page: v.page("a"), Layouts: []Stage{guard}})
	s := openLive(t, srv.URL, "")
	s.until("<b>secret</b>")
	if len(s.res.Cookies()) != 1 {
		t.Error("the cookie of the layout is missing")
	}

	// Signed out: the browser is told not to come back, and learns nothing.
	out.Store(true)
	for want, code := range map[int]int{http.StatusNoContent: 0, http.StatusServiceUnavailable: 503} {
		status.Store(int32(code))
		s := openLive(t, srv.URL, "")
		if s.res.StatusCode != want {
			t.Errorf("status %d, want %d", s.res.StatusCode, want)
		}
		s.ended()
	}
	status.Store(403)
	if s := openLive(t, srv.URL, ""); s.res.StatusCode != http.StatusNoContent {
		t.Errorf("status %d for a page that is forbidden", s.res.StatusCode)
	}

	// Another site cannot ask: without the header, this is the page.
	out.Store(false)
	if _, body, _ := getPage(t, srv.URL+"/?weft-live=stream"); !strings.Contains(body, "<!--w:v:") {
		t.Errorf("without the header: %s", body)
	}
}

func TestLiveSessionEnds(t *testing.T) {
	defer func(d time.Duration) { liveLifetime = d }(liveLifetime)
	liveLifetime = 100 * time.Millisecond
	v := newLiveValue()
	v.set("a", "one")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: v.page("a")})
	s := openLive(t, srv.URL, "")
	s.next()
	s.ended()
}

func TestLiveErrors(t *testing.T) {
	defer func(d time.Duration) { liveRetry = d }(liveRetry)
	liveRetry = 50 * time.Millisecond
	v := newLiveValue()
	v.set("a", "one")
	var reports atomic.Int32
	srv := liveServer(t, Options{OnError: func(*http.Request, int, error) { reports.Add(1) }}, Endpoint{Pattern: "/{$}", Page: v.page("a")})
	s, other := openLive(t, srv.URL, ""), openLive(t, srv.URL, "")
	s.next()
	other.next()

	// The page keeps what it shows, and gets the change once the store is back.
	v.fail(errors.New("no connection"))
	v.set("a", "two")
	eventually(t, "a report", func() bool { return reports.Load() > 0 })
	s.quiet(20 * time.Millisecond)
	if n := reports.Load(); n > 2 {
		t.Errorf("%d reports: one for each page?", n)
	}
	v.fail(nil)
	s.until("<b>two</b>")
	other.until("<b>two</b>")

	// Once the thing is gone, a reload shows another page, so the browser asks again.
	v.mu.Lock()
	delete(v.values, "a")
	v.mu.Unlock()
	before := reports.Load()
	v.source.Changed("a")
	s.ended()
	if s := openLive(t, srv.URL, ""); s.res.StatusCode != http.StatusNoContent {
		t.Errorf("status %d for a page that is gone", s.res.StatusCode)
	}
	if reports.Load() != before {
		t.Error("NotFound was reported as an error")
	}
}

func TestLivePanics(t *testing.T) {
	var bad atomic.Bool
	source := NewLive("panics", func(context.Context, int) (int, error) {
		if bad.Load() {
			panic("in the loader")
		}
		return 1, nil
	})
	var shown atomic.Int32
	var reported atomic.Pointer[PanicError]
	srv := liveServer(t, Options{OnError: func(_ *http.Request, _ int, err error) {
		var p *PanicError
		if errors.As(err, &p) {
			reported.Store(p)
		}
	}}, Endpoint{Pattern: "/{$}", Page: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		l, err := source.Get(r, 7)
		return View{Render: func(w io.Writer, _ render.Children) error {
			return LiveBlock(w, l, "p", func(w io.Writer) error {
				if shown.Add(1) == 3 {
					panic("in the markup")
				}
				_, err := fmt.Fprint(w, shown.Load())
				return err
			})
		}}, err
	}}})
	s := openLive(t, srv.URL, "")
	s.next()
	source.Changed(7)
	eventually(t, "a report", func() bool { return reported.Load() != nil && reported.Load().Value == "in the markup" })
	bad.Store(true)
	source.Changed(7)
	eventually(t, "a report", func() bool { return reported.Load().Value == "in the loader" })
	s.res.Body.Close()
}

func TestLiveBlocks(t *testing.T) {
	v := newLiveValue()
	v.set("a", "x")
	v.set("b", "y")
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		a, err := v.source.Get(r, "a")
		if err != nil {
			return View{}, err
		}
		b, err := v.source.Get(r, "b")
		if err != nil {
			return View{}, err
		}
		return View{Render: func(w io.Writer, _ render.Children) error {
			fmt.Fprintf(w, "<p>%s</p>", r.URL.String())
			for _, show := range []func(io.Writer) error{
				showLive(a, "1"), showLive(b, "1"), showLive(a, "2"), showLive(a, "1"),
				// One block in another belongs to it.
				func(w io.Writer) error {
					return LiveBlock(w, a, "outer", func(w io.Writer) error {
						fmt.Fprintf(w, "%s(", LiveValue(a))
						defer fmt.Fprint(w, r.URL.String()+")")
						return showLive(b, "inner")(w)
					})
				},
			} {
				if err := show(w); err != nil {
					return err
				}
			}
			return nil
		}}, nil
	}}
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: page})
	_, body, has := getPage(t, srv.URL+"/?q=%20+&z=1")
	marks := liveMark.FindAllStringSubmatch(body, -1)
	if len(marks) != 5 {
		t.Fatalf("%d blocks in %s", len(marks), body)
	}
	seen := make(map[string]bool)
	for _, m := range marks {
		if seen[m[1]] {
			t.Errorf("block %s twice", m[1])
		}
		seen[m[1]] = true
	}
	// The page does not see how the browser asks.
	s := openLive(t, srv.URL+"/?q=%20+&z=1&weft-live=stream", has)
	s.quiet(50 * time.Millisecond)
	v.set("b", "Y")
	got := []string{s.next().HTML, s.next().HTML}
	if got[0] != "<b>Y</b>" || got[1] != "x(<b>Y</b>/?q=%20+&z=1)" {
		t.Errorf("patches %q", got)
	}
	s.quiet(50 * time.Millisecond)
}

func TestLiveOnce(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: v.page("a")})
	_, _, has := getPage(t, srv.URL)
	openLive(t, srv.URL+"/?weft-live=once", has).ended()
	v.set("a", "two")
	s := openLive(t, srv.URL+"/?weft-live=once", has)
	s.until("<b>two</b>")
	s.ended()
}

func TestLiveOutsideTheRouter(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	for _, r := range []*http.Request{nil, httptest.NewRequest(http.MethodGet, "/", nil)} {
		l, err := v.source.Get(r, "a")
		if err != nil || l.Value() != "one" {
			t.Fatalf("Get: %q, %v", l.Value(), err)
		}
		var b strings.Builder
		if err := showLive(l, "p")(&b); err != nil || b.String() != "<b>one</b>" {
			t.Errorf("block %q, %v", b.String(), err)
		}
	}
	if err := showLive(Live[string]{}, "p")(io.Discard); err != nil {
		t.Error(err)
	}
}

func TestLiveBeatsWhenQuiet(t *testing.T) {
	defer func(d time.Duration) { liveHeartbeat = d }(liveHeartbeat)
	liveHeartbeat = 20 * time.Millisecond
	v := newLiveValue()
	v.set("a", "one")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: v.page("a")})
	_, _, has := getPage(t, srv.URL)
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Weft-Live", "1"+has)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b := make([]byte, 9)
	if _, err := io.ReadFull(res.Body, b); err != nil || string(b) != ":\n\n:\n\n:\n\n" {
		t.Errorf("%q, %v", b, err)
	}
}

func TestLiveLayoutStays(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	var title atomic.Pointer[string]
	set := func(s string) { title.Store(&s) }
	set("Shop")
	layout := Stage{ID: "l", Prepare: func(r *http.Request, _ *Document) (View, error) {
		l, err := v.source.Get(r, "a")
		return View{Render: func(w io.Writer, c render.Children) error {
			fmt.Fprint(w, "<nav>", *title.Load())
			if err := showLive(l, "1")(w); err != nil {
				return err
			}
			fmt.Fprint(w, "|")
			if err := showLive(l, "2")(w); err != nil {
				return err
			}
			fmt.Fprint(w, "</nav>")
			return c(w)
		}}, err
	}}
	page := Stage{Prepare: func(*http.Request, *Document) (View, error) {
		return View{Render: func(w io.Writer, _ render.Children) error { return nil }}, nil
	}}
	srv := liveServer(t, Options{Navigation: true}, Endpoint{Pattern: "/{$}", Page: page, Layouts: []Stage{layout}})
	hash := func() string {
		_, body, _ := getPage(t, srv.URL)
		m := regexp.MustCompile(`<!--w:l:l:(\w+)-->`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no layout in %s", body)
		}
		return m[1]
	}
	first := hash()
	v.set("a", "two")
	if hash() != first {
		t.Error("a change in a live block replaces the layout")
	}
	set("Store")
	if hash() == first {
		t.Error("a change outside the live blocks does not replace the layout")
	}
}

func TestLiveRelay(t *testing.T) {
	type key struct{ Team, User int }
	var n atomic.Int32
	source := NewLive("a name with spaces", func(_ context.Context, k key) (string, error) {
		return fmt.Sprint(k.User, " ", n.Add(1)), nil
	})
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		l, err := source.Get(r, key{1, 2})
		return View{Render: func(w io.Writer, _ render.Children) error { return showLive(l, "p")(w) }}, err
	}}})
	var messages []string
	RelayLive(func(m string) { messages = append(messages, m) })
	defer RelayLive(nil)
	s := openLive(t, srv.URL, "")
	s.until("<b>2 1</b>")
	source.Changed(key{1, 2})
	s.until("<b>2 2</b>")
	if len(messages) != 1 {
		t.Fatalf("messages %q", messages)
	}
	// Its own message comes back, and then the same from another process.
	if err := LiveChanged(messages[0]); err != nil {
		t.Error(err)
	}
	s.quiet(3 * liveGap / 2)
	_, rest, _ := strings.Cut(messages[0], " ")
	if err := LiveChanged("other " + rest); err != nil {
		t.Error(err)
	}
	s.until("<b>2 3</b>")
	if len(messages) != 1 {
		t.Errorf("a change from another process was sent again: %q", messages)
	}
	for message, want := range map[string]string{
		"":                                   "needs a message",
		"other x":                            "needs a message",
		"other a+name+with+spaces [1]":       "the key of",
		"other %zz 1":                        "invalid URL escape",
		"other of+a+newer+version {\"a\":1}": "",
	} {
		if err := LiveChanged(message); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", message, err, want)
		}
	}
}

// A load that fails leaves the pages at the newest value, not at the first.
func TestLiveKeepsTheNewestAfterAnError(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	v.set("b", "other")
	page := Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		a, err := v.source.Get(r, "a")
		if err != nil {
			return View{}, err
		}
		b, err := v.source.Get(r, "b")
		return View{Render: func(w io.Writer, _ render.Children) error {
			if err := showLive(a, "a")(w); err != nil {
				return err
			}
			return showLive(b, "b")(w)
		}}, err
	}}
	failed := make(chan error, 10)
	srv := liveServer(t, Options{OnError: func(_ *http.Request, _ int, err error) { failed <- err }}, Endpoint{Pattern: "/{$}", Page: page})
	_, _, has := getPage(t, srv.URL)
	s := openLive(t, srv.URL, has)
	v.set("a", "two")
	s.until("<b>two</b>")

	v.fail(errors.New("no database"))
	v.source.Changed("a")
	<-failed
	s.quiet(50 * time.Millisecond)
	v.fail(nil)
	v.set("b", "third") // renders all blocks again
	if p := s.next(); p.HTML != "<b>third</b>" {
		t.Errorf("got %+v", p)
	}
}

// Someone who comes just after a thing was deleted and made again sees it.
func TestLiveIgnoresOldErrors(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		l, err := v.source.Get(r, "a")
		if err == nil {
			// The source learns that it is gone, and Get that it is not.
			l.topic.mu.Lock()
			l.topic.err, l.topic.seq = NotFound(), l.topic.seq+1
			l.topic.mu.Unlock()
			l, err = v.source.Get(r, "a")
		}
		return View{Render: func(w io.Writer, _ render.Children) error { return showLive(l, "page")(w) }}, err
	}}})
	if p := openLive(t, srv.URL, "").next(); p.HTML != "<b>one</b>" {
		t.Errorf("got %+v", p)
	}
}

// A component with a live block can be in another one. When its value is gone, so
// may be the page.
func TestLiveNestedEnds(t *testing.T) {
	v := newLiveValue()
	v.set("outer", "one")
	v.set("inner", "two")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		outer, err := v.source.Get(r, "outer")
		if err != nil {
			return View{}, err
		}
		inner, err := v.source.Get(r, "inner")
		return View{Render: func(w io.Writer, _ render.Children) error {
			return LiveBlock(w, outer, "outer", showLive(inner, "inner"))
		}}, err
	}}})
	_, _, has := getPage(t, srv.URL)
	s := openLive(t, srv.URL, has)
	v.mu.Lock()
	delete(v.values, "inner")
	v.mu.Unlock()
	v.source.Changed("inner")
	s.ended()
	if res := openLive(t, srv.URL, has).res; res.StatusCode != http.StatusNoContent {
		t.Errorf("status %d", res.StatusCode)
	}
}

// A page that decides while it renders that the visitor may not see it does not
// send the blocks that it had until then.
func TestLiveForbiddenWhileRendering(t *testing.T) {
	v := newLiveValue()
	v.set("a", "secret")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		l, err := v.source.Get(r, "a")
		return View{Render: func(w io.Writer, _ render.Children) error {
			if err := showLive(l, "page")(w); err != nil {
				return err
			}
			return Status(http.StatusForbidden)
		}}, err
	}}})
	s := openLive(t, srv.URL, "")
	if s.res.StatusCode != http.StatusNoContent {
		t.Errorf("status %d", s.res.StatusCode)
	}
	s.ended()
}

func TestLiveForgetsTopics(t *testing.T) {
	// A function that outlives its request asks for a value.
	v := newLiveValue()
	v.set("a", "one")
	asked := make(chan struct{})
	srv := liveServer(t, Options{OnError: func(*http.Request, int, error) {}}, Endpoint{Pattern: "/{$}", Page: Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		Go(r, func(ctx context.Context) (string, error) {
			defer close(asked)
			<-ctx.Done()
			_, err := v.source.Get(r, "a")
			return "", err
		})
		return View{}, errors.New("broken")
	}}})
	openLive(t, srv.URL, "")
	<-asked
	if v.topics() != 0 {
		t.Error("the source still has a value that no page shows")
	}

	// NaN is not equal to itself, so a map cannot find it again.
	source := NewLive("nan", func(context.Context, float64) (string, error) { return "ok", nil })
	srv = liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		l, err := source.Get(r, math.NaN())
		return View{Render: func(w io.Writer, _ render.Children) error { return showLive(l, "page")(w) }}, err
	}}})
	s := openLive(t, srv.URL+"/?weft-live=once", "")
	if p := s.next(); p.HTML != "<b>ok</b>" {
		t.Errorf("got %+v", p)
	}
	s.ended()
	source.mu.Lock()
	defer source.mu.Unlock()
	if len(source.topics) != 0 {
		t.Error("the source keeps a key that it cannot find")
	}
}

// Late sections come when they are ready, and the blocks in them have the same IDs
// as for a live request, which renders them in order.
func TestLiveInLateSections(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	second := make(chan struct{})
	section := func(w io.Writer, name string, l Later[Live[string]]) error {
		return Await(w, l, func(w io.Writer) error {
			return LiveBlock(w, AwaitValue(l), "same", func(w io.Writer) error {
				_, err := io.WriteString(w, name+" "+LiveValue(AwaitValue(l)))
				return err
			})
		}, nil, nil)
	}
	srv := liveServer(t, Options{}, Endpoint{
		Pattern: "/{$}",
		Layouts: []Stage{{ID: "root", Prepare: PrepareDocument}},
		Page: Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
			live := isLiveRequest(r)
			first := Go(r, func(context.Context) (Live[string], error) {
				if !live {
					<-second
					time.Sleep(50 * time.Millisecond)
				}
				return v.source.Get(r, "a")
			})
			last := Go(r, func(context.Context) (Live[string], error) {
				if !live {
					time.Sleep(2 * lateGraceDefault)
					close(second)
				}
				return v.source.Get(r, "a")
			})
			return View{Render: func(w io.Writer, _ render.Children) error {
				if err := section(w, "first", first); err != nil {
					return err
				}
				return section(w, "last", last)
			}}, nil
		}},
	})
	_, body, has := getPage(t, srv.URL)
	if first, last := strings.Index(body, "first one"), strings.Index(body, "last one"); last < 0 || first < last {
		t.Fatalf("the page does not have the last section first:\n%s", body)
	}
	openLive(t, srv.URL+"/?weft-live=once", has).ended()
	v.set("a", "two")
	s := openLive(t, srv.URL+"/?weft-live=once", has)
	for _, name := range []string{"first", "last"} {
		if p := s.next(); p.HTML != name+" two" || !strings.Contains(body, p.ID+"-->"+name) {
			t.Errorf("got %+v for\n%s", p, body)
		}
	}
	s.ended()
}

// A cache must not keep a page for the address of a live request, and a message
// waits for a page that people see.
func TestLiveCachesAndMessages(t *testing.T) {
	v := newLiveValue()
	v.set("a", "one")
	srv := liveServer(t, Options{}, Endpoint{Pattern: "/{$}", Page: Stage{Live: true, Prepare: func(r *http.Request, _ *Document) (View, error) {
		CacheControl(r, Public(time.Hour, 0))
		l, err := v.source.Get(r, "a")
		flash := Flashed(r)
		return View{Render: func(w io.Writer, _ render.Children) error {
			return LiveBlock(w, l, "page", func(w io.Writer) error {
				_, err := io.WriteString(w, LiveValue(l)+flash.Text)
				return err
			})
		}}, err
	}}})
	for query, want := range map[string]string{"/": "public", "/?weft-live=stream": "no-store", "/?a=1&weft-live=once": "no-store"} {
		res, err := http.Get(srv.URL + query)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Header.Get("Cache-Control"); !strings.Contains(got, want) {
			t.Errorf("%s: Cache-Control %q, want %s", query, got, want)
		}
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/?weft-live=once", nil)
	req.Header.Set("Weft-Live", "1")
	req.AddCookie(&http.Cookie{Name: flashCookie, Value: base64.RawURLEncoding.EncodeToString([]byte("ok\nSaved"))})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if len(res.Cookies()) != 0 || strings.Contains(string(body), "Saved") || !strings.Contains(string(body), `"one"`) {
		t.Errorf("cookies %v, body %s", res.Cookies(), body)
	}
}

func TestLiveSourceCollected(t *testing.T) {
	load := func(context.Context, int) (int, error) { return 0, nil }
	count := func() int {
		relay.RLock()
		defer relay.RUnlock()
		return len(relay.sources["collected"])
	}
	defer func() {
		relay.Lock()
		defer relay.Unlock()
		delete(relay.sources, "collected")
	}()
	for range 100 {
		NewLive("collected", load)
	}
	runtime.GC()
	used := NewLive("collected", load)
	if n := count(); n > 2 { // the last one can still be in a register
		t.Errorf("%d sources are kept", n)
	}
	conn := &liveConn{wake: make(chan struct{}, 1)}
	used.watch(1, conn)
	used = nil // the page that shows it is enough
	runtime.GC()
	NewLive("collected", load)
	if err := LiveChanged("other collected 1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-conn.wake:
	case <-time.After(5 * time.Second):
		t.Error("the open page heard nothing")
	}
	conn.close()
}
