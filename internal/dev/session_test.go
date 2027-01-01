package dev

import (
	"context"
	"encoding/base64"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestStaysSignedIn runs an app that reads its keys with the code of
// examples/auth, which makes a random key at each start without WEFT_SESSION_KEYS.
func TestStaysSignedIn(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles and runs a child binary")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile(filepath.Join(root, "examples/auth/main.go"))
	if err != nil {
		t.Fatal(err)
	}
	_, loadKeys, ok := strings.Cut(string(example), "\nfunc loadSessionKeys()")
	loadKeys, _, end := strings.Cut(loadKeys, "\n}\n")
	if !ok || !end {
		t.Fatal("examples/auth has no function loadSessionKeys")
	}
	app := t.TempDir()
	source := `package main

import (
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"example.test/app/webassets"
	"github.com/weftwood/weftwood/session"
)

const version = "first"

func loadSessionKeys()` + loadKeys + `
}

func main() {
	addr := flag.String("addr", "", "listen address")
	flag.Parse()
	keys, err := loadSessionKeys()
	if err != nil {
		log.Fatal(err)
	}
	sessions, err := session.New[string](session.Options{Keys: keys})
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		if err := sessions.SaveResponse(w, r, "Ada"); err != nil {
			http.Error(w, err.Error(), 500)
		}
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		name, _ := sessions.Get(r)
		fmt.Fprintf(w, "%s %q %s", version, name, os.Getenv("WEFT_SESSION_KEYS"))
	})
	log.Fatal(http.ListenAndServe(*addr, webassets.Build.Mount(mux)))
}
`
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(app, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.test/app\n\ngo 1.26.0\nrequire github.com/weftwood/weftwood v0.0.0\n"+
		"replace github.com/weftwood/weftwood => "+strconv.Quote(root)+"\n")
	write("weft.json", `{"output":"webassets","css":{"style":{"path":"app.css"}}}`)
	write("app.css", "body { color: black; }\n")

	// run starts weft dev, signs in, edits main.go and returns the keys that the
	// app had.
	run := func() string {
		t.Helper()
		write("main.go", source)
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		base := "http://" + listener.Addr().String()
		temp := t.TempDir()
		t.Setenv("TMPDIR", temp)
		ctx, cancel := context.WithCancel(t.Context())
		var out devLog
		done := make(chan error, 1)
		go func() { done <- serve(ctx, listener, app, nil, &out) }()
		defer func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("serve: %v", err)
			}
		}()
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Jar: jar, Timeout: time.Minute}
		read := func(res *http.Response, err error) string {
			t.Helper()
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != http.StatusOK {
				t.Fatalf("%d %v %s\n%s", res.StatusCode, err, body, out.String())
			}
			return string(body)
		}
		read(client.Post(base+"/login", "", nil))
		first := read(client.Get(base))
		keys, ok := strings.CutPrefix(first, `first "Ada" `)
		if !ok {
			t.Fatalf("after signing in: %s", first)
		}
		write("main.go", strings.Replace(source, `"first"`, `"second"`, 1))
		second := first
		for deadline := time.Now().Add(time.Minute); !strings.HasPrefix(second, "second"); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("the edit does not show:\n%s", out.String())
			}
			second = read(client.Get(base))
		}
		if want := `second "Ada" ` + keys; second != want {
			t.Errorf("after a Go edit: %s, want %s", second, want)
		}
		if strings.Contains(out.String(), keys) || strings.Contains(out.String(), "WEFT_SESSION_KEYS") {
			t.Errorf("the log has the keys or a warning about them:\n%s", out.String())
		}
		for _, dir := range []string{app, temp} {
			err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || !entry.Type().IsRegular() {
					return nil // weft dev is still at work
				}
				if data, _ := os.ReadFile(path); strings.Contains(string(data), keys) {
					t.Errorf("%s has the keys", path)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return keys
	}

	t.Setenv("WEFT_SESSION_KEYS", "")
	first := run()
	if key, err := base64.StdEncoding.DecodeString(first); err != nil || len(key) != 32 {
		t.Errorf("the key %q has %d bytes: %v", first, len(key), err)
	}
	t.Setenv("WEFT_SESSION_KEYS", " ") // examples/auth takes this as unset
	if second := run(); second == first || strings.TrimSpace(second) == "" {
		t.Errorf("another run of weft dev has the key %q, and the first had %q", second, first)
	}
	own := base64.StdEncoding.EncodeToString([]byte("a key that the developer has made"))
	t.Setenv("WEFT_SESSION_KEYS", own)
	if got := run(); got != own {
		t.Errorf("the developer's own key %q became %q", own, got)
	}
}
