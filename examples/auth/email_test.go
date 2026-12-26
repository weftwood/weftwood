package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weftwood/weftwood/examples/auth/app"
	"github.com/weftwood/weftwood/mail"
)

const (
	alice       = "alice@example.com"
	oldPassword = "correct horse battery staple"
	newPassword = "a different horse entirely"
)

// waitMail returns message number n, which is sent in the background.
func waitMail(t *testing.T, box *mail.Recorder, n int) *mail.Message {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if sent := box.Messages(); len(sent) >= n {
			return sent[n-1]
		}
	}
	t.Fatalf("%d emails sent, want %d", len(box.Messages()), n)
	return nil
}

var links = regexp.MustCompile(`https?://[^\s)]+`)

// mailLink returns the link to path in m.
func mailLink(t *testing.T, m *mail.Message, path string) string {
	t.Helper()
	for _, link := range links.FindAllString(m.Text, -1) {
		if u, err := url.Parse(link); err == nil && u.Path == path {
			return link
		}
	}
	t.Fatalf("no link to %s in %q:\n%s", path, m.Subject, m.Text)
	return ""
}

type tester struct {
	*testing.T
	base  string
	box   *mail.Recorder
	users *app.MemoryUserStore
}

func newTester(t *testing.T, opts handlerOptions) tester {
	box := new(mail.Recorder)
	opts.mail = box
	srv, users := newTestServer(t, opts)
	return tester{t, srv.URL, box, users}
}

func (t tester) client() *http.Client {
	return noRedirectClient(t.T, &http.Client{Timeout: 30 * time.Second})
}

type reply struct {
	status         int
	location, body string
	header         http.Header
}

func (t tester) do(c *http.Client, req *http.Request) reply {
	t.Helper()
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return reply{res.StatusCode, res.Header.Get("Location"), readBody(t.T, res), res.Header}
}

func (t tester) get(c *http.Client, target string) reply {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	return t.do(c, req)
}

func (t tester) post(c *http.Client, target string, form url.Values) reply {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return t.do(c, req)
}

func (t tester) wantRedirect(what string, got reply, location string) {
	t.Helper()
	if got.status != http.StatusSeeOther || got.location != location {
		t.Fatalf("%s: %d to %q, want 303 to %q", what, got.status, got.location, location)
	}
}

func (t tester) exists(email string) bool {
	t.Helper()
	_, found, err := t.users.FindByEmail(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// signUp creates an account and returns its signed-in client.
func (t tester) signUp(email, pw string) *http.Client {
	t.Helper()
	c, n := t.client(), len(t.box.Messages())
	t.wantRedirect("signup", t.post(c, t.base+"/signup", url.Values{"email": {email}}), "/signup?sent=1")
	link := mailLink(t.T, waitMail(t.T, t.box, n+1), "/signup/confirm")
	t.wantRedirect("confirm", t.post(c, link, url.Values{"password": {pw}}), "/dashboard")
	return c
}

func (t tester) login(email, pw string) reply {
	t.Helper()
	return t.post(t.client(), t.base+"/login", url.Values{"email": {email}, "password": {pw}})
}

func (t tester) resetLink(email string) string {
	t.Helper()
	n := len(t.box.Messages())
	t.wantRedirect("forgot", t.post(t.client(), t.base+"/forgot-password", url.Values{"email": {email}}), "/forgot-password?sent=1")
	return mailLink(t.T, waitMail(t.T, t.box, n+1), "/reset-password")
}

func TestSignupByEmail(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	c := t.client()

	got := t.post(c, t.base+"/signup", url.Values{"email": {"Alice@Example.com"}, "next": {"/dashboard?tab=team&x=1"}})
	t.wantRedirect("signup", got, "/signup?sent=1")
	if got.header.Get("Set-Cookie") != "" || t.exists(alice) {
		t.Fatal("an account or session exists before the address is confirmed")
	}
	msg := waitMail(tt, t.box, 1)
	if len(msg.To) != 1 || msg.To[0].Address != alice || msg.Subject != "Confirm your email address" {
		t.Fatalf("message to %v: %q", msg.To, msg.Subject)
	}
	link := mailLink(tt, msg, "/signup/confirm")
	if !strings.HasPrefix(link, t.base+"/") {
		t.Fatalf("link = %q", link)
	}

	// Scanners open links, some more than once.
	for range 2 {
		page := t.get(t.client(), link)
		if page.status != 200 || !strings.Contains(page.body, `value="alice@example.com"`) || t.exists(alice) {
			t.Fatalf("open link: %d, account %v\n%s", page.status, t.exists(alice), page.body)
		}
		if page.header.Get("Referrer-Policy") != "same-origin" || page.header.Get("Cache-Control") != "private, no-store" {
			t.Errorf("headers of a page with a token: %v", page.header)
		}
	}
	if page := t.post(c, link, url.Values{"password": {"short"}}); page.status != 422 || !strings.Contains(page.body, "token=") {
		t.Fatalf("short password: %d\n%s", page.status, page.body)
	}
	t.wantRedirect("confirm", t.post(c, link, url.Values{"password": {oldPassword}}), "/dashboard?tab=team&x=1")
	if page := t.get(c, t.base+"/dashboard"); page.status != 200 {
		t.Fatalf("not signed in: %d", page.status)
	}

	// The link cannot set another password.
	t.wantRedirect("open used link", t.get(t.client(), link), "/login")
	t.wantRedirect("post used link", t.post(t.client(), link, url.Values{"password": {newPassword}}), "/login")
	t.wantRedirect("login", t.login(alice, oldPassword), "/dashboard")
}

func TestExistingAccountIsNotRevealed(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	t.signUp(alice, oldPassword)

	strip := func(h http.Header) http.Header { h = h.Clone(); h.Del("Date"); return h }
	for _, path := range []string{"/signup", "/forgot-password"} {
		known := t.post(t.client(), t.base+path, url.Values{"email": {alice}})
		unknown := t.post(t.client(), t.base+path, url.Values{"email": {"nobody@example.com"}})
		if known.status != unknown.status || known.body != unknown.body || !equalHeader(strip(known.header), strip(unknown.header)) {
			t.Errorf("%s answers differ:\n%+v\n%+v", path, known, unknown)
		}
	}

	// alice: signed up, "you have an account", reset. nobody: one signup link
	// and nothing about a reset.
	waitMail(tt, t.box, 4)
	time.Sleep(50 * time.Millisecond)
	subjects := map[string]int{}
	for _, m := range t.box.Messages()[1:] {
		subjects[m.To[0].Address+": "+m.Subject]++
		if m.Subject == "You already have an account" {
			if page := t.get(t.client(), mailLink(tt, m, "/reset-password")); page.status != 200 {
				t.Errorf("reset link in the account exists email: %d", page.status)
			}
			mailLink(tt, m, "/login")
		}
	}
	if len(subjects) != 3 || subjects[alice+": You already have an account"] != 1 ||
		subjects[alice+": Reset your password"] != 1 || subjects["nobody@example.com: Confirm your email address"] != 1 {
		t.Errorf("sent %v", subjects)
	}
}

func equalHeader(a, b http.Header) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if strings.Join(a[k], "\n") != strings.Join(b[k], "\n") {
			return false
		}
	}
	return true
}

func TestResetPassword(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	device := t.signUp(alice, oldPassword)
	first, second := t.resetLink(alice), t.resetLink(alice)

	for range 2 {
		if page := t.get(t.client(), first); page.status != 200 || page.header.Get("Referrer-Policy") != "same-origin" {
			t.Fatalf("open link: %d %v", page.status, page.header)
		}
	}
	if page := t.post(t.client(), first, url.Values{"password": {"short"}}); page.status != 422 {
		t.Fatalf("short password: %d", page.status)
	}
	if page := t.get(device, t.base+"/dashboard"); page.status != 200 {
		t.Fatalf("opening a link signed the owner out: %d", page.status)
	}

	c := t.client()
	t.wantRedirect("reset", t.post(c, first, url.Values{"password": {newPassword}}), "/dashboard")
	if page := t.get(c, t.base+"/dashboard"); page.status != 200 {
		t.Errorf("not signed in after the reset: %d", page.status)
	}
	t.wantRedirect("other device", t.get(device, t.base+"/dashboard"), "/login?next=%2Fdashboard")
	for name, link := range map[string]string{"used": first, "other": second} {
		t.wantRedirect("open "+name+" link", t.get(t.client(), link), "/forgot-password?expired=1")
		t.wantRedirect("post "+name+" link", t.post(t.client(), link, url.Values{"password": {"attacker's password"}}), "/forgot-password?expired=1")
	}
	if got := t.login(alice, oldPassword); got.status != 422 {
		t.Errorf("old password: %d", got.status)
	}
	t.wantRedirect("new password", t.login(alice, newPassword), "/dashboard")
	if m := waitMail(tt, t.box, 4); m.Subject != "Your password was changed" || m.To[0].Address != alice {
		t.Errorf("notice = %q to %v", m.Subject, m.To)
	}
}

func TestResetLinkWorksOnceAtTheSameTime(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	t.signUp(alice, oldPassword)
	link := t.resetLink(alice)
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		c := t.client()
		wg.Go(func() {
			res, err := c.PostForm(link, url.Values{"password": {newPassword}})
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			if res.Header.Get("Location") == "/dashboard" {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Errorf("%d requests used the link", won.Load())
	}
}

func TestLinksExpireAndKeepTheirPurpose(tt *testing.T) {
	tt.Parallel()
	var ahead atomic.Int64
	t := newTester(tt, handlerOptions{now: func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }})
	t.signUp(alice, oldPassword)
	reset := t.resetLink(alice)
	n := len(t.box.Messages())
	t.post(t.client(), t.base+"/signup", url.Values{"email": {"new@example.com"}})
	signup := mailLink(tt, waitMail(tt, t.box, n+1), "/signup/confirm")

	token := func(link string) string { u, _ := url.Parse(link); return u.Query().Get("token") }
	for link, expired := range map[string]string{
		t.base + "/signup/confirm":                              "/signup?expired=1",
		t.base + "/signup/confirm?token=" + token(reset):        "/signup?expired=1",
		t.base + "/reset-password":                              "/forgot-password?expired=1",
		t.base + "/reset-password?token=" + token(signup):       "/forgot-password?expired=1",
		t.base + "/reset-password?token=x" + token(reset):       "/forgot-password?expired=1",
		t.base + "/reset-password?token=&token=" + token(reset): "/forgot-password?expired=1",
	} {
		t.wantRedirect("open "+link, t.get(t.client(), link), expired)
		t.wantRedirect("post "+link, t.post(t.client(), link, url.Values{"password": {newPassword}}), expired)
	}

	for _, step := range []struct {
		ahead         time.Duration
		reset, signup int
	}{{59 * time.Minute, 200, 200}, {61 * time.Minute, 303, 200}, {23 * time.Hour, 303, 200}, {25 * time.Hour, 303, 303}} {
		ahead.Store(int64(step.ahead))
		if a, b := t.get(t.client(), reset).status, t.get(t.client(), signup).status; a != step.reset || b != step.signup {
			t.Errorf("after %v: reset %d, signup %d", step.ahead, a, b)
		}
	}
}

func TestLinksIgnoreTheHostHeader(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	t.signUp(alice, oldPassword)
	req, err := http.NewRequest(http.MethodPost, t.base+"/forgot-password", strings.NewReader("email="+url.QueryEscape(alice)))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.example"
	req.Header.Set("X-Forwarded-Host", "evil.example")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	t.wantRedirect("forgot", t.do(t.client(), req), "/forgot-password?sent=1")
	m := waitMail(tt, t.box, 2)
	if strings.Contains(m.HTML+m.Text, "evil.example") || !strings.HasPrefix(mailLink(tt, m, "/reset-password"), t.base) {
		t.Errorf("email follows the Host header:\n%s", m.Text)
	}
}

func TestNextStaysInTheApp(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	c := t.client()
	t.post(c, t.base+"/signup", url.Values{"email": {alice}, "next": {"//evil.example"}})
	m := waitMail(tt, t.box, 1)
	if strings.Contains(m.HTML+m.Text, "evil") {
		t.Errorf("email carries a foreign address:\n%s", m.Text)
	}
	link := mailLink(tt, m, "/signup/confirm") + "&next=" + url.QueryEscape("//evil.example")
	t.wantRedirect("confirm", t.post(c, link, url.Values{"password": {oldPassword}}), "/dashboard")
}

func TestEmailLimits(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	for range 5 {
		t.wantRedirect("forgot", t.post(t.client(), t.base+"/signup", url.Values{"email": {alice}}), "/signup?sent=1")
	}
	waitMail(tt, t.box, 3)
	time.Sleep(50 * time.Millisecond)
	if n := len(t.box.Messages()); n != 3 {
		t.Errorf("%d emails to one address, want 3", n)
	}
	for i := range 25 {
		if got := t.post(t.client(), t.base+"/forgot-password", url.Values{"email": {string(rune('a'+i)) + "@example.com"}}); got.status != 303 {
			t.Fatalf("request %d: %d", i+6, got.status)
		}
	}
	got := t.post(t.client(), t.base+"/forgot-password", url.Values{"email": {"z@example.com"}})
	if got.status != 429 || got.header.Get("Retry-After") == "" {
		t.Errorf("request 31 from one address: %d, Retry-After %q", got.status, got.header.Get("Retry-After"))
	}
}

// Guesses that arrive together must not all be checked before one is counted.
func TestLoginLimitAtOnce(tt *testing.T) {
	tt.Parallel()
	t := newTester(tt, handlerOptions{})
	var checked, limited atomic.Int32
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			switch got := t.post(t.client(), t.base+"/login", url.Values{"email": {alice}, "password": {"wrong password"}}); got.status {
			case 422:
				checked.Add(1)
			case 429:
				limited.Add(1)
			default:
				t.Errorf("login: %d", got.status)
			}
		})
	}
	wg.Wait()
	if checked.Load() != 5 || limited.Load() != 35 {
		t.Errorf("%d of 40 guesses checked and %d refused, want 5 and 35", checked.Load(), limited.Load())
	}
}

// Limits count an IPv6 customer's network, and other addresses one by one.
func TestLoginLimitAddresses(tt *testing.T) {
	tt.Parallel()
	var ip string
	t := newTester(tt, handlerOptions{clientIP: func(*http.Request) string { return ip }})
	login := func(from string) int {
		ip = from
		return t.post(t.client(), t.base+"/login", url.Values{"email": {alice}, "password": {"wrong password"}}).status
	}
	for i := range 5 {
		if got := login("2001:db8:1:2::" + strconv.Itoa(i+1)); got != 422 {
			t.Fatalf("attempt %d: %d", i+1, got)
		}
		login("192.0.2.1")
	}
	for from, want := range map[string]int{
		"2001:db8:1:2:ffff::9": 429,
		"2001:db8:1:3::1":      422,
		"192.0.2.1":            429,
		"::ffff:192.0.2.1":     429,
		"192.0.2.2":            422,
		"not an address":       422,
	} {
		if got := login(from); got != want {
			t.Errorf("from %s: %d, want %d", from, got, want)
		}
	}
}

// slowStore cannot look up an email until it is released.
type slowStore struct {
	*app.MemoryUserStore
	release chan struct{}
}

func (s slowStore) FindByEmail(ctx context.Context, email string) (app.User, bool, error) {
	select {
	case <-s.release:
	case <-ctx.Done():
		return app.User{}, false, ctx.Err()
	}
	return s.MemoryUserStore.FindByEmail(ctx, email)
}

// The time an answer takes says nothing about the account, because it does not
// wait for the lookup.
func TestRequestDoesNotLookUpTheAccount(tt *testing.T) {
	tt.Parallel()
	store := slowStore{app.NewMemoryUserStore(), make(chan struct{})}
	t := newTester(tt, handlerOptions{users: store})
	c := t.client()
	c.Timeout = 5 * time.Second // a request that waits for the lookup never ends
	t.wantRedirect("signup", t.post(c, t.base+"/signup", url.Values{"email": {alice}}), "/signup?sent=1")
	t.wantRedirect("forgot", t.post(c, t.base+"/forgot-password", url.Values{"email": {alice}}), "/forgot-password?sent=1")
	if n := len(t.box.Messages()); n != 0 {
		t.Fatalf("%d emails sent before the lookup", n)
	}
	close(store.release)
	waitMail(tt, t.box, 1)
}

type failingMail struct{ err error }

func (f failingMail) Send(context.Context, *mail.Message) error {
	if f.err == nil {
		panic("mail panics")
	}
	return f.err
}

func TestMailFailureDoesNotReachTheVisitor(tt *testing.T) {
	tt.Parallel()
	for _, m := range []failingMail{{errors.New("server down")}, {nil}} {
		srv, _ := newTestServer(tt, handlerOptions{mail: m})
		t := tester{T: tt, base: srv.URL}
		for range 2 {
			t.wantRedirect("signup", t.post(t.client(), t.base+"/signup", url.Values{"email": {alice}}), "/signup?sent=1")
		}
	}
}

func TestBadBaseURL(t *testing.T) {
	for _, bad := range []string{"", "example.com", "//example.com", "ftp://example.com", "https://", "https://example.com/app", "https://example.com?x=1"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("accepted base URL %q", bad)
				}
			}()
			newHandler(handlerOptions{keys: testKeys(), mail: new(mail.Recorder), baseURL: bad})
		}()
	}
}
