package route

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
)

func docLayout() Stage {
	return Stage{Prepare: PrepareDocument, ID: "default"}
}

func TestLateFastGraceAndETag(t *testing.T) {
	// Ready before render and settled within 20ms must produce a complete,
	// buffered response with ETag, 304, Content-Length, and no Weft-Late header.
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		val := Go(r, func(context.Context) (string, error) { return "fast-data", nil })
		return View{Render: func(w io.Writer, _ render.Children) error {
			io.WriteString(w, "<h1>Fast</h1>")
			return Await(w, val,
				func(w io.Writer) error {
					io.WriteString(w, "<p>"+AwaitValue(val)+"</p>")
					return nil
				},
				func(w io.Writer) error {
					io.WriteString(w, "<p>pending</p>")
					return nil
				},
				func(w io.Writer) error {
					io.WriteString(w, "<p>failed</p>")
					return nil
				},
			)
		}}, nil
	}}
	h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if w.Header().Get("Weft-Late") != "" {
		t.Fatalf("unexpected Weft-Late header on fast page")
	}
	if w.Header().Get("ETag") == "" || w.Header().Get("Content-Length") == "" {
		t.Fatalf("missing ETag or Content-Length: %v", w.Header())
	}
	body := w.Body.String()
	if !strings.Contains(body, "<p>fast-data</p>") || strings.Contains(body, "weft-late") || strings.Contains(body, "<?start") {
		t.Fatalf("unexpected fast body: %s", body)
	}

	// Revalidate with If-None-Match -> 304.
	req304 := httptest.NewRequest(http.MethodGet, "/", nil)
	req304.Header.Set("If-None-Match", w.Header().Get("ETag"))
	w304 := httptest.NewRecorder()
	h.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", w304.Code)
	}
}

func TestLateStreamingRealHTTPAndGzip(t *testing.T) {
	for _, useGzip := range []bool{false, true} {
		name := "identity"
		if useGzip {
			name = "gzip"
		}
		t.Run(name, func(t *testing.T) {
			slowGate := make(chan struct{})
			fastGate := make(chan struct{})
			page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				// slow is written FIRST in markup, but settles LAST.
				slow := Go(r, func(ctx context.Context) (string, error) {
					select {
					case <-slowGate:
						return "slow-ready", nil
					case <-ctx.Done():
						return "", ctx.Err()
					}
				})
				fast := Go(r, func(ctx context.Context) (string, error) {
					select {
					case <-fastGate:
						return "fast-ready", nil
					case <-ctx.Done():
						return "", ctx.Err()
					}
				})
				return View{Render: func(w io.Writer, _ render.Children) error {
					io.WriteString(w, "<h1>Shell Title</h1>")
					if err := Await(w, slow,
						func(w io.Writer) error {
							_, err := io.WriteString(w, "<section id=\"s1\">"+AwaitValue(slow)+"</section>")
							return err
						},
						func(w io.Writer) error { _, err := io.WriteString(w, "<p>pending-1</p>"); return err },
						nil,
					); err != nil {
						return err
					}
					return Await(w, fast,
						func(w io.Writer) error {
							_, err := io.WriteString(w, "<section id=\"s2\">"+AwaitValue(fast)+"</section>")
							return err
						},
						func(w io.Writer) error { _, err := io.WriteString(w, "<p>pending-2</p>"); return err },
						nil,
					)
				}}, nil
			}}

			handler := SecureHeaders(
				New(Options{}, []Endpoint{{Pattern: "/stream", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{}),
				SecureHeadersOptions{ContentSecurityPolicy: "default-src 'self'"},
			)
			srv := httptest.NewServer(handler)
			t.Cleanup(srv.Close)

			tr := &http.Transport{DisableCompression: true}
			t.Cleanup(tr.CloseIdleConnections)
			client := &http.Client{Transport: tr}

			req, err := http.NewRequest(http.MethodGet, srv.URL+"/stream?tab=1&q=a+b", nil)
			if err != nil {
				t.Fatal(err)
			}
			if useGzip {
				req.Header.Set("Accept-Encoding", "gzip")
			}

			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()

			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", res.StatusCode)
			}
			if res.Header.Get("Weft-Late") != "1" {
				t.Fatalf("Weft-Late = %q, want 1", res.Header.Get("Weft-Late"))
			}
			if res.Header.Get("X-Accel-Buffering") != "no" {
				t.Fatalf("X-Accel-Buffering = %q", res.Header.Get("X-Accel-Buffering"))
			}
			if res.Header.Get("Cache-Control") != PrivateNoCache {
				t.Fatalf("Cache-Control = %q", res.Header.Get("Cache-Control"))
			}
			if res.Header.Get("ETag") != "" || res.Header.Get("Content-Length") != "" {
				t.Fatalf("unexpected ETag or Content-Length: %v", res.Header)
			}
			if res.Header.Get("Content-Security-Policy") != "default-src 'self'" {
				t.Fatalf("missing security header: %v", res.Header)
			}
			if useGzip && res.Header.Get("Content-Encoding") != "gzip" {
				t.Fatalf("expected gzip Content-Encoding, got %q", res.Header.Get("Content-Encoding"))
			}

			var reader io.Reader = res.Body
			if useGzip {
				gz, err := gzip.NewReader(res.Body)
				if err != nil {
					t.Fatalf("gzip.NewReader: %v", err)
				}
				defer gz.Close()
				reader = gz
			}

			// Read until the end of the shell BEFORE releasing either gate.
			shell := readUntil(t, reader, shellEnd)
			for _, want := range []string{
				"<h1>Shell Title</h1>",
				"<p>pending-1</p>",
				"<p>pending-2</p>",
				`<noscript><meta http-equiv="refresh" content="0;url=/stream?q=a+b&amp;tab=1&amp;weft-late=wait"></noscript>`,
			} {
				if !strings.Contains(shell, want) {
					t.Errorf("shell missing %q:\n%s", want, shell)
				}
			}
			if strings.Contains(shell, "</body>") {
				t.Fatalf("shell must not contain </body> yet:\n%s", shell)
			}

			// Release fastGate FIRST; second section must arrive before slowGate is released.
			close(fastGate)
			// The name of the markers in the shell, and an element on both sides.
			m := regexp.MustCompile(`<\?start name="([^"]+)"><p>pending-2</p><\?end name="([^"]+)">`).FindStringSubmatch(shell)
			if m == nil || m[1] != m[2] {
				t.Fatalf("markers of the second section:\n%s", shell)
			}
			mark := `<weft-late for="` + m[1] + `"></weft-late>`
			chunk1 := readUntil(t, reader, "</template>"+mark)
			if chunk1 != mark+`<template for="`+m[1]+`"><section id="s2">fast-ready</section></template>`+mark {
				t.Fatalf("first chunk should be fast-ready:\n%s", chunk1)
			}

			// Now release slowGate; first section and held-back </body></html> must follow.
			close(slowGate)
			rest, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			tail := string(rest)
			if !strings.Contains(tail, `<section id="s1">slow-ready</section>`) || !strings.HasSuffix(tail, "</body></html>") {
				t.Fatalf("unexpected tail:\n%s", tail)
			}
		})
	}
}

// Sections that are ready in time take their place in the page, whichever they
// are. The rest of the page arrives as it was rendered.
func TestLateSomeSectionsReady(t *testing.T) {
	const sections = 3
	layout := Stage{Prepare: func(_ *http.Request, doc *Document) (View, error) {
		return View{Render: func(w io.Writer, children render.Children) error {
			_ = doc.Head(w)
			io.WriteString(w, "</head>")
			return render.WriteChildren(w, children)
		}}, nil
	}}
	for ready := range 1<<sections - 1 {
		for _, content := range []string{"x", strings.Repeat("long ", 40)} {
			t.Run(fmt.Sprintf("%03b, %d bytes", ready, len(content)), func(t *testing.T) {
				t.Parallel()
				page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
					var values [sections]Later[string]
					for i := range values {
						values[i] = Go(r, func(context.Context) (string, error) {
							if ready&(1<<i) == 0 {
								time.Sleep(5 * lateGrace)
							}
							return content, nil
						})
					}
					return View{Render: func(w io.Writer, _ render.Children) error {
						for i, value := range values {
							fmt.Fprintf(w, "<h2>%d</h2>", i)
							err := Await(w, value,
								func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(value)); return err },
								func(w io.Writer) error { _, err := io.WriteString(w, "wait"); return err }, nil)
							if err != nil {
								return err
							}
						}
						_, err := io.WriteString(w, "<footer>end</footer>")
						return err
					}}, nil
				}}
				h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{layout}}}, Endpoint{})
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
				_, shell, _ := strings.Cut(w.Body.String(), "</head>")
				shell, _, _ = strings.Cut(shell, "<weft-late shell>")
				shell = regexp.MustCompile(`<\?(start|end) name="[^"]*">`).ReplaceAllString(shell, "|")
				var want strings.Builder
				for i := range sections {
					fmt.Fprintf(&want, "<h2>%d</h2>", i)
					if ready&(1<<i) != 0 {
						want.WriteString(content)
					} else {
						want.WriteString("|wait|")
					}
				}
				want.WriteString("<footer>end</footer>")
				if shell != want.String() {
					t.Errorf("got %s\nwant %s", shell, &want)
				}
			})
		}
	}
}

func readUntil(t *testing.T, r io.Reader, delim string) string {
	t.Helper()
	br := bufio.NewReaderSize(r, 1)
	var buf bytes.Buffer
	done := make(chan error, 1)
	go func() {
		for {
			b, err := br.ReadByte()
			if err != nil {
				done <- err
				return
			}
			buf.WriteByte(b)
			if strings.HasSuffix(buf.String(), delim) {
				done <- nil
				return
			}
		}
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("readUntil(%q) failed after %q: %v", delim, buf.String(), err)
		}
		return buf.String()
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %q (got %q)", delim, buf.String())
		return ""
	}
}

func TestLateNestedAwait(t *testing.T) {
	outerGate := make(chan struct{})
	innerGate := make(chan struct{})
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		inner := Go(r, func(ctx context.Context) (string, error) {
			select {
			case <-innerGate:
				return "inner-value", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		outer := Go(r, func(ctx context.Context) (string, error) {
			select {
			case <-outerGate:
				return "outer-value", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		return View{Render: func(w io.Writer, _ render.Children) error {
			return Await(w, outer,
				func(w io.Writer) error {
					io.WriteString(w, "<div>"+AwaitValue(outer))
					if err := Await(w, inner,
						func(w io.Writer) error { _, err := io.WriteString(w, "<span>"+AwaitValue(inner)+"</span>"); return err },
						func(w io.Writer) error { _, err := io.WriteString(w, "<span>inner-pending</span>"); return err },
						nil,
					); err != nil {
						return err
					}
					_, err := io.WriteString(w, "</div>")
					return err
				},
				func(w io.Writer) error { _, err := io.WriteString(w, "<p>outer-pending</p>"); return err },
				nil,
			)
		}}, nil
	}}
	srv := httptest.NewServer(New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{}))
	t.Cleanup(srv.Close)

	res, err := srv.Client().Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	shell := readUntil(t, res.Body, shellEnd)
	if !strings.Contains(shell, "outer-pending") {
		t.Fatalf("shell missing outer-pending: %s", shell)
	}
	close(outerGate)
	chunk1 := readUntil(t, res.Body, "</template>")
	if !strings.Contains(chunk1, "outer-value") || !strings.Contains(chunk1, "inner-pending") {
		t.Fatalf("outer chunk missing nested placeholder:\n%s", chunk1)
	}
	close(innerGate)
	rest, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rest), "<span>inner-value</span>") {
		t.Fatalf("missing inner chunk:\n%s", rest)
	}
}

func TestLateFailuresAndPanics(t *testing.T) {
	for _, stream := range []bool{false, true} {
		mode := "buffered"
		if stream {
			mode = "streamed"
		}
		t.Run(mode, func(t *testing.T) {
			cases := []struct {
				name string
				fn   func(context.Context) (string, error)
			}{
				{"error", func(context.Context) (string, error) { return "", errors.New("db down") }},
				{"panic", func(context.Context) (string, error) { panic("boom") }},
				{"not_found", func(context.Context) (string, error) { return "", NotFound() }},
				{"redirect", func(context.Context) (string, error) { return "", Redirect("/other", http.StatusSeeOther) }},
				{"status_403", func(context.Context) (string, error) { return "", Status(http.StatusForbidden) }},
				{"status_503", func(context.Context) (string, error) { return "", Status(http.StatusServiceUnavailable) }},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					var mu sync.Mutex
					var reported []int
					var errs []error
					gate := make(chan struct{})
					if !stream {
						close(gate)
					}
					page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
						l := Go(r, func(ctx context.Context) (string, error) {
							<-gate
							return tc.fn(ctx)
						})
						return View{Render: func(w io.Writer, _ render.Children) error {
							return Await(w, l,
								func(w io.Writer) error { _, err := io.WriteString(w, "OK"); return err },
								func(w io.Writer) error { _, err := io.WriteString(w, "PENDING"); return err },
								func(w io.Writer) error { _, err := io.WriteString(w, "FAILED"); return err },
							)
						}}, nil
					}}
					srv := httptest.NewServer(New(Options{
						OnError: func(_ *http.Request, status int, err error) {
							mu.Lock()
							reported = append(reported, status)
							errs = append(errs, err)
							mu.Unlock()
						},
					}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{}))
					t.Cleanup(srv.Close)

					res, err := srv.Client().Get(srv.URL + "/")
					if err != nil {
						t.Fatal(err)
					}
					defer res.Body.Close()
					if stream {
						_ = readUntil(t, res.Body, shellEnd)
						close(gate)
					}
					body, err := io.ReadAll(res.Body)
					if err != nil {
						t.Fatal(err)
					}
					if res.StatusCode != http.StatusOK {
						t.Fatalf("status = %d, want 200", res.StatusCode)
					}
					if !strings.Contains(string(body), "FAILED") || strings.Contains(string(body), "OK") {
						t.Fatalf("unexpected body: %s", body)
					}
					mu.Lock()
					defer mu.Unlock()
					if len(reported) != 1 || reported[0] != http.StatusInternalServerError {
						t.Fatalf("reported = %v (errs %v), want single 500", reported, errs)
					}
					if tc.name == "panic" {
						var pe *PanicError
						if !errors.As(errs[0], &pe) || pe.Value != "boom" {
							t.Fatalf("expected *PanicError(boom), got %T %v", errs[0], errs[0])
						}
					}
				})
			}
		})
	}
}

func TestLateZeroAndOutsideRequest(t *testing.T) {
	// Zero Later shows failed (and nothing when failed block is absent).
	var zero Later[string]
	var b bytes.Buffer
	if err := Await(&b, zero,
		func(w io.Writer) error { _, err := io.WriteString(w, "ok"); return err },
		func(w io.Writer) error { _, err := io.WriteString(w, "pending"); return err },
		func(w io.Writer) error { _, err := io.WriteString(w, "zero-failed"); return err },
	); err != nil {
		t.Fatal(err)
	}
	if b.String() != "zero-failed" {
		t.Fatalf("zero Later = %q, want zero-failed", b.String())
	}
	b.Reset()
	if err := Await(&b, zero,
		func(w io.Writer) error { _, err := io.WriteString(w, "ok"); return err },
		nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	if b.String() != "" {
		t.Fatalf("zero Later without failed = %q", b.String())
	}

	// Outside a weftwood request, Go works and Await waits for the value.
	gate := make(chan struct{})
	l := Go(nil, func(context.Context) (string, error) {
		<-gate
		return "standalone", nil
	})
	go func() { close(gate) }()
	b.Reset()
	if err := Await(&b, l,
		func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(l)); return err },
		func(w io.Writer) error { _, err := io.WriteString(w, "pending"); return err },
		nil,
	); err != nil {
		t.Fatal(err)
	}
	if b.String() != "standalone" {
		t.Fatalf("standalone = %q, want standalone", b.String())
	}
}

func TestLateContextIsolation(t *testing.T) {
	userKey := NewKey[string]()
	gate := make(chan struct{})
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		userKey.Set(r, "alice")
		Header(r).Set("X-Page", "yes")
		l := Go(r, func(ctx context.Context) (string, error) {
			<-gate
			// Attempting to reach response state through ctx must be a safe no-op with no race.
			fake := (&http.Request{}).WithContext(ctx)
			Header(fake).Set("X-Late", "bad")
			SetCookie(fake, &http.Cookie{Name: "late", Value: "bad"})
			CacheControl(fake, "public, max-age=999")
			userKey.Set(fake, "mallory")
			if v, ok := userKey.Get(fake); ok || v != "" {
				return "", fmt.Errorf("leaked key: %q", v)
			}
			if s := ErrorStatus(fake); s != 0 {
				return "", fmt.Errorf("leaked error status: %d", s)
			}
			return "clean", nil
		})
		return View{Render: func(w io.Writer, _ render.Children) error {
			return Await(w, l,
				func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(l)); return err },
				func(w io.Writer) error { _, err := io.WriteString(w, "wait"); return err },
				func(w io.Writer) error { _, err := io.WriteString(w, "fail"); return err },
			)
		}}, nil
	}}
	srv := httptest.NewServer(New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{}))
	t.Cleanup(srv.Close)

	res, err := srv.Client().Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_ = readUntil(t, res.Body, shellEnd)
	close(gate)
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "clean") {
		t.Fatalf("unexpected body: %s", body)
	}
	if res.Header.Get("X-Late") != "" || len(res.Cookies()) != 0 {
		t.Fatalf("late function mutated response headers/cookies: %v", res.Header)
	}
	if res.Header.Get("X-Page") != "yes" {
		t.Fatalf("lost page header: %v", res.Header)
	}
}

func TestLateCancellationAndNoGoroutineLeaks(t *testing.T) {
	t.Run("client_disconnect", func(t *testing.T) {
		started := make(chan struct{})
		exited := make(chan struct{})
		var onErrCalls atomic.Int32
		handlerReturned := make(chan struct{})

		page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			l := Go(r, func(ctx context.Context) (string, error) {
				close(started)
				<-ctx.Done()
				close(exited)
				return "", ctx.Err()
			})
			return View{Render: func(w io.Writer, _ render.Children) error {
				return Await(w, l,
					func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(l)); return err },
					func(w io.Writer) error { _, err := io.WriteString(w, "pending"); return err },
					nil,
				)
			}}, nil
		}}

		inner := New(Options{
			OnError: func(*http.Request, int, error) { onErrCalls.Add(1) },
		}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{})
		wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inner.ServeHTTP(w, r)
			select {
			case <-exited:
			default:
				t.Error("handler returned while late goroutine was still running")
			}
			close(handlerReturned)
		})
		srv := httptest.NewServer(wrapped)
		t.Cleanup(srv.Close)

		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/", nil)
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = readUntil(t, res.Body, shellEnd)
		<-started
		cancel()
		res.Body.Close()

		select {
		case <-handlerReturned:
		case <-time.After(5 * time.Second):
			t.Fatal("handler did not finish after client disconnect")
		}
		if onErrCalls.Load() != 0 {
			t.Fatalf("client disconnect reported %d errors", onErrCalls.Load())
		}
	})

	for _, kind := range []string{"redirect", "not_found", "error"} {
		t.Run("page_"+kind, func(t *testing.T) {
			exited := make(chan struct{})
			var onErrCalls atomic.Int32
			page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				_ = Go(r, func(ctx context.Context) (string, error) {
					<-ctx.Done()
					close(exited)
					return "", ctx.Err()
				})
				switch kind {
				case "redirect":
					return View{}, Redirect("/elsewhere", http.StatusSeeOther)
				case "not_found":
					return View{}, NotFound()
				default:
					return View{}, errors.New("loader failed")
				}
			}}
			h := New(Options{
				OnError: func(*http.Request, int, error) { onErrCalls.Add(1) },
			}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
			select {
			case <-exited:
			default:
				t.Fatalf("handler returned before %s cancelled goroutine exited", kind)
			}
			wantErrs := int32(0)
			if kind == "error" {
				wantErrs = 1 // the loader error itself, NOT the cancelled goroutine
			}
			if onErrCalls.Load() != wantErrs {
				t.Fatalf("OnError calls = %d, want %d", onErrCalls.Load(), wantErrs)
			}
		})
	}
}

func TestLateNeverStreamCases(t *testing.T) {
	makePage := func(setup func(*http.Request), delay time.Duration) Stage {
		return Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
			if setup != nil {
				setup(r)
			}
			l := Go(r, func(ctx context.Context) (string, error) {
				if delay > 0 {
					select {
					case <-time.After(delay):
					case <-ctx.Done():
						return "", ctx.Err()
					}
				}
				return "resolved", nil
			})
			return View{Render: func(w io.Writer, _ render.Children) error {
				return Await(w, l,
					func(w io.Writer) error { _, err := io.WriteString(w, "<p>"+AwaitValue(l)+"</p>"); return err },
					func(w io.Writer) error { _, err := io.WriteString(w, "<p>pending</p>"); return err },
					nil,
				)
			}}, nil
		}}
	}
	slow := 35 * time.Millisecond

	t.Run("HEAD", func(t *testing.T) {
		h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(nil, slow), Layouts: []Stage{docLayout()}}}, Endpoint{})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodHead, "/", nil))
		if w.Code != 200 || w.Header().Get("Weft-Late") != "" || w.Header().Get("ETag") == "" || w.Body.Len() != 0 {
			t.Fatalf("HEAD: code=%d header=%v body=%d", w.Code, w.Header(), w.Body.Len())
		}
	})

	// Writing to the map directly does not give the names their canonical form.
	for name, value := range map[string]string{"ETag": `"custom"`, "cache-control": "public, max-age=300"} {
		t.Run("map_key_"+name, func(t *testing.T) {
			set := func(r *http.Request) { Header(r)[name] = []string{value} }
			h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(set, slow), Layouts: []Stage{docLayout()}}}, Endpoint{})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			if w.Header().Get("Weft-Late") != "" || w.Header().Get(name) != value || !strings.Contains(w.Body.String(), "<p>resolved</p>") {
				t.Fatalf("header=%v body=%s", w.Header(), w.Body.String())
			}
		})
	}

	t.Run("public_cache_control", func(t *testing.T) {
		for _, cc := range []string{Public(time.Minute, 0), "s-maxage=60", "max-age=60"} {
			h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(func(r *http.Request) { CacheControl(r, cc) }, slow), Layouts: []Stage{docLayout()}}}, Endpoint{})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
			if w.Header().Get("Weft-Late") != "" || !strings.Contains(w.Body.String(), "<p>resolved</p>") {
				t.Fatalf("cc=%q streamed unexpectedly: header=%v body=%s", cc, w.Header(), w.Body.String())
			}
		}
	})

	t.Run("custom_etag", func(t *testing.T) {
		h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(func(r *http.Request) { Header(r).Set("ETag", `"custom"`) }, slow), Layouts: []Stage{docLayout()}}}, Endpoint{})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Header().Get("Weft-Late") != "" || w.Header().Get("ETag") != `"custom"` || !strings.Contains(w.Body.String(), "<p>resolved</p>") {
			t.Fatalf("custom ETag: header=%v body=%s", w.Header(), w.Body.String())
		}
	})

	t.Run("weft_late_wait_query", func(t *testing.T) {
		h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(nil, slow), Layouts: []Stage{docLayout()}}}, Endpoint{})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?weft-late=wait", nil))
		if w.Header().Get("Weft-Late") != "" || !strings.Contains(w.Body.String(), "<p>resolved</p>") {
			t.Fatalf("wait query: header=%v body=%s", w.Header(), w.Body.String())
		}
	})

	t.Run("prefetch", func(t *testing.T) {
		// Far longer than the grace time, as a busy computer can sleep through both. The
		// answer does not wait for it.
		h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(nil, time.Second), Layouts: []Stage{docLayout()}}}, Endpoint{})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Weft-Nav", "prefetch")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		// The browser keeps nothing, so the click loads the page as a stream.
		if w.Code != http.StatusNoContent || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
			t.Fatalf("slow prefetch: code=%d header=%v body=%s", w.Code, w.Header(), w.Body.String())
		}

		h = New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(nil, 0), Layouts: []Stage{docLayout()}}}, Endpoint{})
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<p>resolved</p>") {
			t.Fatalf("fast prefetch: code=%d body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("non_flushing_writer_and_secure_headers", func(t *testing.T) {
		h := SecureHeaders(
			New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(nil, slow), Layouts: []Stage{docLayout()}}}, Endpoint{}),
			SecureHeadersOptions{},
		)
		nw := &nonFlushingWriter{h: make(http.Header)}
		h.ServeHTTP(nw, httptest.NewRequest(http.MethodGet, "/", nil))
		if nw.h.Get("Weft-Late") != "" || !strings.Contains(nw.buf.String(), "<p>resolved</p>") {
			t.Fatalf("non-flusher: header=%v body=%s", nw.h, nw.buf.String())
		}
	})

	t.Run("head_not_tracked", func(t *testing.T) {
		// Layout that never calls document.Head -> headEnd == -1 -> must not stream.
		noHeadLayout := wrapper("<html><body>", "</body></html>")
		h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: makePage(nil, slow), Layouts: []Stage{noHeadLayout}}}, Endpoint{})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Header().Get("Weft-Late") != "" || !strings.Contains(w.Body.String(), "<p>resolved</p>") {
			t.Fatalf("untracked head: header=%v body=%s", w.Header(), w.Body.String())
		}
	})

	t.Run("422_and_error_page", func(t *testing.T) {
		h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{{
			Pattern: "/{$}",
			Page:    makePage(nil, slow),
			Layouts: []Stage{docLayout()},
			Actions: map[string]Action{
				"": func(*http.Request, url.Values) (any, error) { return "invalid", nil },
			},
			NotFound: Boundary{Stage: makePage(nil, slow), Layouts: 1},
		}}, Endpoint{})
		// 422 POST re-render
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("a=1"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusUnprocessableEntity || w.Header().Get("Weft-Late") != "" || !strings.Contains(w.Body.String(), "<p>resolved</p>") {
			t.Fatalf("422: code=%d header=%v body=%s", w.Code, w.Header(), w.Body.String())
		}
		// 404 error page using Go
		h404 := New(Options{}, []Endpoint{{
			Pattern:  "/{$}",
			Page:     Stage{Prepare: func(*http.Request, *Document) (View, error) { return View{}, NotFound() }},
			Layouts:  []Stage{docLayout()},
			NotFound: Boundary{Stage: makePage(nil, slow), Layouts: 1},
		}}, Endpoint{})
		w404 := httptest.NewRecorder()
		h404.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "/", nil))
		if w404.Code != http.StatusNotFound || w404.Header().Get("Weft-Late") != "" || !strings.Contains(w404.Body.String(), "<p>resolved</p>") {
			t.Fatalf("404: code=%d header=%v body=%s", w404.Code, w404.Header(), w404.Body.String())
		}
	})
}

type nonFlushingWriter struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (w *nonFlushingWriter) Header() http.Header         { return w.h }
func (w *nonFlushingWriter) WriteHeader(code int)        { w.code = code }
func (w *nonFlushingWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }

func TestLateLayoutAlwaysWaitsAndRunsConcurrently(t *testing.T) {
	// Both layout Later and page Later wait on a shared barrier so the test
	// proves they execute concurrently (would deadlock if layout waited before page started).
	layoutStarted := make(chan struct{})
	pageStarted := make(chan struct{})
	layout := Stage{
		ID: "root",
		Prepare: func(r *http.Request, doc *Document) (View, error) {
			nav := Go(r, func(ctx context.Context) (string, error) {
				close(layoutStarted)
				select {
				case <-pageStarted:
				case <-ctx.Done():
					return "", ctx.Err()
				}
				time.Sleep(3 * lateGrace) // longer than the page would wait for its own work
				return "NavReady", nil
			})
			return View{Render: func(w io.Writer, children render.Children) error {
				io.WriteString(w, "<!doctype html><html><head>")
				_ = doc.Head(w)
				io.WriteString(w, "</head><body><nav>")
				if err := Await(w, nav,
					func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(nav)); return err },
					func(w io.Writer) error { _, err := io.WriteString(w, "nav-pending"); return err },
					nil,
				); err != nil {
					return err
				}
				io.WriteString(w, "</nav><main>")
				if err := render.WriteChildren(w, children); err != nil {
					return err
				}
				_, err := io.WriteString(w, "</main></body></html>")
				return err
			}}, nil
		},
	}
	pageGate := make(chan struct{})
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		body := Go(r, func(ctx context.Context) (string, error) {
			close(pageStarted)
			select {
			case <-layoutStarted:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			select {
			case <-pageGate:
				return "PageReady", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		return View{Render: func(w io.Writer, _ render.Children) error {
			return Await(w, body,
				func(w io.Writer) error { _, err := io.WriteString(w, "<p>"+AwaitValue(body)+"</p>"); return err },
				func(w io.Writer) error { _, err := io.WriteString(w, "<p>page-pending</p>"); return err },
				nil,
			)
		}}, nil
	}}

	srv := httptest.NewServer(New(Options{Navigation: true}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{layout}}}, Endpoint{}))
	t.Cleanup(srv.Close)

	res, err := srv.Client().Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	shell := readUntil(t, res.Body, shellEnd)
	if !strings.Contains(shell, "<nav>NavReady</nav>") || strings.Contains(shell, "nav-pending") {
		t.Fatalf("layout Later was not resolved in shell:\n%s", shell)
	}
	if !strings.Contains(shell, "<p>page-pending</p>") {
		t.Fatalf("page Later should still be pending in shell:\n%s", shell)
	}
	close(pageGate)
	rest, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rest), "<p>PageReady</p>") {
		t.Fatalf("missing page chunk:\n%s", rest)
	}
}

func TestLateUniqueIDsAndNoBodyTag(t *testing.T) {
	oldGrace := lateGrace
	lateGrace = time.Millisecond
	t.Cleanup(func() { lateGrace = oldGrace })
	noBodyLayout := Stage{Prepare: func(_ *http.Request, doc *Document) (View, error) {
		return View{Render: func(w io.Writer, children render.Children) error {
			io.WriteString(w, "<!doctype html><head>")
			_ = doc.Head(w)
			io.WriteString(w, "</head>")
			return render.WriteChildren(w, children)
		}}, nil
	}}
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		l := Go(r, func(ctx context.Context) (string, error) {
			time.Sleep(100 * time.Millisecond) // timers on Windows can be 15 ms late
			return "ok", nil
		})
		return View{Render: func(w io.Writer, _ render.Children) error {
			return Await(w, l,
				func(w io.Writer) error { _, err := io.WriteString(w, "DONE"); return err },
				func(w io.Writer) error { _, err := io.WriteString(w, "WAIT"); return err },
				nil,
			)
		}}, nil
	}}
	h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{noBodyLayout}}}, Endpoint{})
	idRe := regexp.MustCompile(`<\?start name="(w:[0-9a-f]+-1-)">`)
	getID := func() string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		m := idRe.FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing placeholder ID in %s", w.Body.String())
		}
		if !strings.HasSuffix(w.Body.String(), `</weft-late>`) {
			t.Fatalf("expected no held-back tail without </body>, got %s", w.Body.String())
		}
		return m[1]
	}
	if id1, id2 := getID(), getID(); id1 == id2 {
		t.Fatalf("expected unique IDs across requests, both were %q", id1)
	}
}

func TestLateRefreshURLSafety(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"/stream", "/stream?weft-late=wait", true},
		{"/stream?a=1&b=hello+world", "/stream?a=1&b=hello+world&weft-late=wait", true},
		{`/stream?x="><script>`, "/stream?weft-late=wait&x=%22%3E%3Cscript%3E", true},
		{"//evil.com/path", "", false},
		{"/\\evil.com/path", "", false},
	} {
		u, err := url.Parse(tc.raw)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.raw, err)
		}
		got, ok := waitRefreshURL(u)
		if ok != tc.ok || got != tc.want {
			t.Errorf("waitRefreshURL(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLateSlowSectionNotCutOffByServerWriteTimeout(t *testing.T) {
	gate := make(chan struct{})
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		l := Go(r, func(ctx context.Context) (string, error) {
			select {
			case <-gate:
				return "after-write-timeout", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		return View{Render: func(w io.Writer, _ render.Children) error {
			return Await(w, l,
				func(w io.Writer) error { _, err := io.WriteString(w, "<p>"+AwaitValue(l)+"</p>"); return err },
				func(w io.Writer) error { _, err := io.WriteString(w, "<p>waiting</p>"); return err },
				nil,
			)
		}}, nil
	}}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler:      New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{}),
		WriteTimeout: 80 * time.Millisecond,
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	res, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	_ = readUntil(t, res.Body, shellEnd)
	// Wait longer than srv.WriteTimeout (80ms) before releasing the late work.
	time.Sleep(150 * time.Millisecond)
	close(gate)
	rest, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("slow stream was cut off: %v", err)
	}
	if !strings.Contains(string(rest), "<p>after-write-timeout</p>") {
		t.Fatalf("missing late content: %s", rest)
	}
}

func TestLateStalledClientTimesOut(t *testing.T) {
	prev := streamWriteTimeout
	streamWriteTimeout = 100 * time.Millisecond
	t.Cleanup(func() { streamWriteTimeout = prev })

	// Send a large late payload so the kernel TCP send buffer fills when the
	// peer stops reading, exercising the per-chunk write deadline.
	big := strings.Repeat("x", 8<<20)
	gate := make(chan struct{})
	done := make(chan struct{})
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		l := Go(r, func(ctx context.Context) (string, error) {
			select {
			case <-gate:
				return big, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		return View{Render: func(w io.Writer, _ render.Children) error {
			return Await(w, l,
				func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(l)); return err },
				func(w io.Writer) error { _, err := io.WriteString(w, "pending"); return err },
				nil,
			)
		}}, nil
	}}

	inner := New(Options{DisableCompression: true}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r)
		close(done)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	// Read just the shell so streaming starts, then stop reading to stall.
	_ = readUntil(t, conn, shellEnd)
	close(gate)

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not time out on stalled client")
	}
}

// An await inside the pending markup of another await must not hide the outer one.
func TestLateAwaitInsidePending(t *testing.T) {
	outerGate, innerGate := make(chan struct{}), make(chan struct{})
	wait := func(gate chan struct{}, value string) func(context.Context) (string, error) {
		return func(ctx context.Context) (string, error) {
			select {
			case <-gate:
				return value, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
	}
	page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
		outer, inner := Go(r, wait(outerGate, "outer-value")), Go(r, wait(innerGate, "inner-value"))
		return View{Render: func(w io.Writer, _ render.Children) error {
			return Await(w, outer,
				func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(outer)); return err },
				func(w io.Writer) error {
					return Await(w, inner,
						func(w io.Writer) error { _, err := io.WriteString(w, AwaitValue(inner)); return err },
						func(w io.Writer) error { _, err := io.WriteString(w, "inner-pending"); return err },
						nil)
				}, nil)
		}}, nil
	}}
	h := New(Options{}, []Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{})

	t.Run("stream", func(t *testing.T) {
		srv := httptest.NewServer(h)
		defer srv.Close()
		res, err := srv.Client().Get(srv.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if shell := readUntil(t, res.Body, shellEnd); !strings.Contains(shell, "inner-pending") {
			t.Fatalf("shell: %s", shell)
		}
		close(innerGate)
		if chunk := readUntil(t, res.Body, "</template>"); !strings.Contains(chunk, "inner-value") {
			t.Fatalf("inner chunk: %s", chunk)
		}
		close(outerGate)
		rest, err := io.ReadAll(res.Body)
		if err != nil || !strings.Contains(string(rest), "outer-value") {
			t.Fatalf("err=%v rest: %s", err, rest)
		}
	})
	t.Run("complete", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if body := w.Body.String(); !strings.Contains(body, "outer-value") || strings.Contains(body, "inner") || strings.Contains(body, "<?start") {
			t.Fatalf("body: %s", body)
		}
	})
}

// A time limit set by the app is a server error, not a client that left: the
// page shows the failed block and the error is reported.
func TestLateRequestDeadline(t *testing.T) {
	for name, limit := range map[string]time.Duration{"before streaming": time.Millisecond, "while streaming": 80 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			page := Stage{Prepare: func(r *http.Request, _ *Document) (View, error) {
				l := Go(r, func(ctx context.Context) (string, error) { <-ctx.Done(); return "", ctx.Err() })
				return View{Render: func(w io.Writer, _ render.Children) error {
					return Await(w, l,
						func(w io.Writer) error { return nil },
						func(w io.Writer) error { _, err := io.WriteString(w, "pending"); return err },
						func(w io.Writer) error { _, err := io.WriteString(w, "could-not-load"); return err })
				}}, nil
			}}
			var reported []error
			h := New(Options{OnError: func(_ *http.Request, _ int, err error) { reported = append(reported, err) }},
				[]Endpoint{{Pattern: "/{$}", Page: page, Layouts: []Stage{docLayout()}}}, Endpoint{})
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
			body := w.Body.String()
			if !strings.Contains(body, "could-not-load") || !strings.HasSuffix(body, "</body></html>") {
				t.Errorf("body: %q", body)
			}
			if len(reported) != 1 || !errors.Is(reported[0], context.DeadlineExceeded) {
				t.Errorf("reported %v", reported)
			}
		})
	}
}
