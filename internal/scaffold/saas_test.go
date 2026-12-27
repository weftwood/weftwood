package scaffold

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/internal/navtest"
)

// TestNewSaaS creates the app of weft new -saas, runs its own tests and checks,
// and then uses it in Chrome under weft dev, from signup to a paid plan. The
// app's tests use PostgreSQL if TEST_DATABASE_URL is set.
func TestNewSaaS(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "shop")
	var stdout, stderr bytes.Buffer
	if status := Run([]string{"-saas", "-local", root, "-module", "example.com/acme/shop", dir}, "", &stdout, &stderr); status != 0 {
		t.Fatalf("weft new -saas = %d\n%s", status, stderr.String())
	}
	env := append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	if out := run("gofmt", "-l", "."); out != "" {
		t.Errorf("not formatted: %s", out)
	}
	run("go", "mod", "tidy", "-diff")
	run("go", "tool", "weft", "build", "-check")
	if out := run("go", "tool", "weft", "check"); out != "" {
		t.Errorf("weft check: %s", out)
	}
	run("go", "test", "./...")
	t.Run("chrome", func(t *testing.T) { saasInChrome(t, dir, env) })
}

func saasInChrome(t *testing.T, dir string, env []string) {
	b := navtest.New(t, 2*time.Minute)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	weft := filepath.Join(t.TempDir(), "weft")
	build := exec.Command("go", "build", "-o", weft, "github.com/weftwood/weftwood/cmd/weft")
	build.Dir, build.Env = dir, env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var log bytes.Buffer
	dev := exec.Command(weft, "dev", "-addr", addr)
	dev.Dir, dev.Env, dev.Stdout, dev.Stderr = dir, env, &log, &log
	if err := dev.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dev.Process.Signal(syscall.SIGTERM)
		_ = dev.Wait()
		if t.Failed() {
			t.Logf("weft dev:\n%s", log.String())
		}
	})
	base := "http://" + addr
	read := func(path string) (int, string) {
		res, err := http.Get(base + path)
		if err != nil {
			return 0, ""
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 600 {
			if ok() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("%s did not happen", what)
	}
	wait("the first build", func() bool { code, body := read("/"); return code == 200 && strings.Contains(body, "Pricing") })

	shown := func(text string) {
		t.Helper()
		b.WaitJS(`document.querySelector("main, body").innerText.includes(` + "`" + text + "`" + `)`)
	}
	b.Load(base + "/")
	b.Do(chromedp.Click(`main a[href="/signup"]`, chromedp.ByQuery))
	b.Do(chromedp.SendKeys(`main input[type="email"]`, "ada@example.com", chromedp.ByQuery), submit("Continue"))
	shown("Check your email")
	var link string
	wait("the signup email", func() bool {
		_, list := read("/__weft/mail")
		for _, m := range regexp.MustCompile(`/__weft/mail/[^"/]+`).FindAllString(list, -1) {
			_, raw := read(m + "/raw")
			raw = strings.ReplaceAll(strings.ReplaceAll(raw, "=\r\n", ""), "=3D", "=")
			if link = regexp.MustCompile(base + `/signup/confirm\?token=[\w.%-]+`).FindString(raw); link != "" {
				return true
			}
		}
		return false
	})
	b.Load(link)
	b.Do(chromedp.SendKeys(`main input[type="password"]`, "correct horse battery", chromedp.ByQuery), submit("Create account"))
	shown("ada's team")
	b.Mark()
	b.Do(chromedp.Click(`main a.ui-card`, chromedp.ByQuery))
	b.Do(chromedp.SendKeys(`main input[name="name"]`, "Website", chromedp.ByQuery), submit("Add project"))
	shown("Website")
	b.Do(chromedp.Click(`//main//a[text()="Billing"]`, chromedp.BySearch))
	shown("Free plan")
	if !b.Marked() {
		t.Error("the pages of a team load the whole document")
	}
	b.Run(submit("Upgrade to Pro"))
	shown("No money moves")
	b.Run(submit("Pay"))
	shown("Pro plan")
	if p := b.Problems(); len(p) != 0 {
		t.Errorf("browser problems: %v", p)
	}
}

// submit clicks the button with a text.
func submit(button string) chromedp.Action {
	return chromedp.Click(`//button[contains(normalize-space(.), "`+button+`")]`, chromedp.BySearch)
}
