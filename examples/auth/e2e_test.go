package main

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/auth/app"
	"github.com/weftwood/weftwood/mail"
	"github.com/weftwood/weftwood/ratelimit"
	"github.com/weftwood/weftwood/route"
)

func testKeys() [][]byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i + 1)
	}
	return [][]byte{k}
}

func newTestServer(t *testing.T, opts handlerOptions) (*httptest.Server, *app.MemoryUserStore) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	if opts.mail == nil {
		opts.mail = new(mail.Recorder)
	}
	if opts.baseURL == "" {
		opts.baseURL = "http://" + srv.Listener.Addr().String()
	}
	store := app.NewMemoryUserStore()
	if opts.users == nil {
		opts.users = store
	}
	if len(opts.keys) == 0 {
		opts.keys = testKeys()
	}
	h, _, err := newHandler(opts)
	if err != nil {
		t.Fatalf("newHandler: %v", err)
	}
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, store
}

func noRedirectClient(t *testing.T, base *http.Client) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := *base
	c.Jar = jar
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

func readBody(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestE2EAuthHTTP(t *testing.T) {
	var mailbox mail.Recorder
	srv, users := newTestServer(t, handlerOptions{
		mail: &mailbox,
		limits: func(name string, max int, window time.Duration) ratelimit.Limiter {
			if name == "auth-login" {
				max = 3
			}
			return ratelimit.Memory(max, window)
		},
	})
	client := noRedirectClient(t, srv.Client())

	// 1. Protected page redirects unauthenticated users to /login?next=...
	res, err := client.Get(srv.URL + "/dashboard?tab=billing")
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("unauthenticated /dashboard: status=%d, want 303", res.StatusCode)
	}
	wantLoc := "/login?next=" + url.QueryEscape("/dashboard?tab=billing")
	if got := res.Header.Get("Location"); got != wantLoc {
		t.Fatalf("unauthenticated /dashboard Location = %q, want %q", got, wantLoc)
	}
	if res.Header.Get("Content-Security-Policy") != contentSecurityPolicy ||
		res.Header.Get("X-Content-Type-Options") != "nosniff" ||
		res.Header.Get("Referrer-Policy") != "strict-origin-when-cross-origin" ||
		res.Header.Get("Cross-Origin-Opener-Policy") != "same-origin" ||
		res.Header.Get("X-Frame-Options") != "DENY" ||
		res.Header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("missing expected security or cache headers: %v", res.Header)
	}

	// 2. The link from the signup email creates the user, sets HttpOnly SameSite=Lax cookie, redirects to /dashboard.
	res, err = client.PostForm(srv.URL+app.Action.Signup().Default(), url.Values{"email": {"alice@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	res, err = client.PostForm(mailLink(t, waitMail(t, &mailbox, 1), "/signup/confirm"), url.Values{
		"password": {"correct horse battery staple"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/dashboard" {
		t.Fatalf("signup: status=%d location=%q", res.StatusCode, res.Header.Get("Location"))
	}
	signupCookies := res.Cookies()
	if len(signupCookies) != 1 {
		t.Fatalf("signup cookies = %d, want 1", len(signupCookies))
	}
	sc := signupCookies[0]
	if sc.Name != "weft_auth" || !sc.HttpOnly || sc.Secure || sc.Path != "/" || sc.SameSite != http.SameSiteLaxMode || sc.MaxAge <= 0 {
		t.Errorf("unexpected HTTP signup cookie attributes: %+v", sc)
	}

	// 3. Dashboard renders authenticated user.
	res, err = client.Get(srv.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "alice@example.com") {
		t.Fatalf("dashboard after signup: status=%d body=%s", res.StatusCode, body)
	}

	// 4. GET /logout must fail with 405 Allow: POST and NOT log out.
	res, err = client.Get(srv.URL + "/logout")
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != http.MethodPost {
		t.Fatalf("GET /logout: status=%d Allow=%q, want 405 POST", res.StatusCode, res.Header.Get("Allow"))
	}
	res, err = client.Get(srv.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /logout should not clear session; /dashboard status=%d", res.StatusCode)
	}

	// 5. POST /logout clears cookie and redirects to /login.
	res, err = client.PostForm(srv.URL+app.Action.Logout().Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Fatalf("POST /logout: status=%d location=%q", res.StatusCode, res.Header.Get("Location"))
	}
	res, err = client.Get(srv.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login?next=%2Fdashboard" {
		t.Fatalf("dashboard after logout: status=%d location=%q", res.StatusCode, res.Header.Get("Location"))
	}

	// 6. Login with next=//evil.example rejects open redirect and falls back to /dashboard.
	res, err = client.PostForm(srv.URL+app.Action.Login().Default()+"?next=//evil.example", url.Values{
		"email":    {"alice@example.com"},
		"password": {"correct horse battery staple"},
		"next":     {"//evil.example/phish"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/dashboard" {
		t.Fatalf("login with evil next: status=%d location=%q, want 303 /dashboard", res.StatusCode, res.Header.Get("Location"))
	}
	loginCookie := res.Cookies()[0]

	// 7. Tampered cookie is treated as logged out.
	tampered := *loginCookie
	tampered.Value = "X" + tampered.Value[1:]
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/dashboard", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&tampered)
	rawClient := *srv.Client()
	rawClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err = rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login?next=%2Fdashboard" {
		t.Fatalf("tampered cookie: status=%d location=%q, want redirect to /login", res.StatusCode, res.Header.Get("Location"))
	}

	// 8. Server-side revocation via SessionVersion invalidates existing cookie.
	alice, found, err := users.FindByEmail(t.Context(), "alice@example.com")
	if err != nil || !found {
		t.Fatalf("FindByEmail alice: found=%v err=%v", found, err)
	}
	if err := users.RevokeSessions(t.Context(), alice.ID); err != nil {
		t.Fatal(err)
	}
	res, err = client.Get(srv.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login?next=%2Fdashboard" {
		t.Fatalf("revoked session: status=%d location=%q, want redirect to /login", res.StatusCode, res.Header.Get("Location"))
	}

	// 9. Valid ?next=/dashboard?tab=billing works on login.
	res, err = client.PostForm(srv.URL+app.Action.Login().Default(), url.Values{
		"email":    {"alice@example.com"},
		"password": {"correct horse battery staple"},
		"next":     {"/dashboard?tab=billing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/dashboard?tab=billing" {
		t.Fatalf("login with valid next: status=%d location=%q", res.StatusCode, res.Header.Get("Location"))
	}
	res, err = client.Get(srv.URL + "/dashboard?tab=billing")
	if err != nil {
		t.Fatal(err)
	}
	body = readBody(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Active tab: billing") {
		t.Fatalf("dashboard with tab: status=%d body=%s", res.StatusCode, body)
	}

	// Log out before testing wrong password / unknown user / rate limiting.
	res, err = client.PostForm(srv.URL+app.Action.Logout().Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, res)

	// 10. Wrong password and unknown user produce identical responses (no enumeration).
	wrongRes, err := client.PostForm(srv.URL+app.Action.Login().Default(), url.Values{
		"email":    {"alice@example.com"},
		"password": {"wrong-password"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wrongBody := readBody(t, wrongRes)

	unknownRes, err := client.PostForm(srv.URL+app.Action.Login().Default(), url.Values{
		"email":    {"nobody@example.com"},
		"password": {"wrong-password"},
	})
	if err != nil {
		t.Fatal(err)
	}
	unknownBody := readBody(t, unknownRes)

	if wrongRes.StatusCode != http.StatusUnprocessableEntity || unknownRes.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("wrong=%d unknown=%d, want both 422", wrongRes.StatusCode, unknownRes.StatusCode)
	}
	if !strings.Contains(wrongBody, "Invalid email or password.") || !strings.Contains(unknownBody, "Invalid email or password.") {
		t.Fatalf("missing generic login error message")
	}
	// Replacing the echoed email value must make the rendered HTML byte-identical.
	if strings.ReplaceAll(wrongBody, "alice@example.com", "EMAIL") != strings.ReplaceAll(unknownBody, "nobody@example.com", "EMAIL") {
		t.Errorf("wrong-password and unknown-user responses differ beyond echoed email")
	}

	// 11. Rate limiter returns 429 with Retry-After after 3 failed attempts.
	// alice@example.com already has 1 failure above; send 2 more to reach limit=3.
	for i := 2; i <= 3; i++ {
		r, err := client.PostForm(srv.URL+app.Action.Login().Default(), url.Values{
			"email":    {"alice@example.com"},
			"password": {"wrong-password"},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = readBody(t, r)
		if r.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d: status=%d, want 422", i, r.StatusCode)
		}
	}
	limitedRes, err := client.PostForm(srv.URL+app.Action.Login().Default(), url.Values{
		"email":    {"alice@example.com"},
		"password": {"correct horse battery staple"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, limitedRes)
	if limitedRes.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("4th attempt: status=%d, want 429", limitedRes.StatusCode)
	}
	retryAfter, err := strconv.Atoi(limitedRes.Header.Get("Retry-After"))
	if err != nil || retryAfter <= 0 {
		t.Errorf("Retry-After = %q, want positive integer seconds", limitedRes.Header.Get("Retry-After"))
	}

	// 12. Cross-origin POST is blocked with 403 Forbidden.
	for _, path := range []string{
		app.Action.Login().Default(), app.Action.Signup().Default(), app.Action.Logout().Default(),
		app.Action.SignupConfirm().Default(), app.Action.ForgotPassword().Default(), app.Action.ResetPassword().Default(),
	} {
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader("email=a@b.c&password=password123"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = readBody(t, r)
		if r.StatusCode != http.StatusForbidden {
			t.Errorf("cross-origin POST %s: status=%d, want 403", path, r.StatusCode)
		}
	}
}

func TestE2EAuthHTTPSCookieFlags(t *testing.T) {
	var mailbox mail.Recorder
	base, _, err := newHandler(handlerOptions{keys: testKeys(), mail: &mailbox, baseURL: "https://app.example/"})
	if err != nil {
		t.Fatal(err)
	}
	h := route.TrustProxyProto(base)
	post := func(target, body string) *http.Response {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		res := rec.Result()
		res.Body.Close()
		return res
	}

	post("http://app.example"+app.Action.Signup().Default(), "email=bob%40example.com")
	link := mailLink(t, waitMail(t, &mailbox, 1), "/signup/confirm")
	if !strings.HasPrefix(link, "https://app.example/signup/confirm?") {
		t.Fatalf("link = %q", link)
	}
	res := post(link, "password=super-secret-passphrase")
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("HTTPS signup status = %d, want 303", res.StatusCode)
	}
	cookies := res.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != "__Host-weft_auth" || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected HTTPS cookie: %+v", c)
	}
}

func TestE2EChromeAuth(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the auth Chrome E2E")
	}
	var mailbox mail.Recorder
	srv, _ := newTestServer(t, handlerOptions{mail: &mailbox})

	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	t.Cleanup(cancel)

	var mu sync.Mutex
	var cspViolations []string
	chromedp.ListenTarget(ctx, func(event any) {
		if e, ok := event.(*runtime.EventBindingCalled); ok && e.Name == "reportCSP" {
			mu.Lock()
			cspViolations = append(cspViolations, e.Payload)
			mu.Unlock()
		}
	})

	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}

	run(runtime.Enable(), runtime.AddBinding("reportCSP"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`
				document.addEventListener("securitypolicyviolation", e => reportCSP(e.violatedDirective + ": " + e.blockedURI))
			`).Do(ctx)
			return err
		}))

	// Create an account through the real form, sign out, then log in with scripts
	// disabled to verify the full zero-JS auth flow.
	var emailText, location string
	run(
		chromedp.Navigate(srv.URL+"/signup"),
		chromedp.WaitVisible(`form input[name="email"]`, chromedp.ByQuery),
		chromedp.SendKeys(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`[role="status"]`, chromedp.ByQuery),
	)
	run(
		chromedp.Navigate(mailLink(t, waitMail(t, &mailbox, 1), "/signup/confirm")),
		chromedp.SendKeys(`form input[name="password"]`, "analytical-engine-1843", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#user-email`, chromedp.ByQuery),
		chromedp.Text(`#user-email`, &emailText, chromedp.ByQuery),
		chromedp.Location(&location),
	)
	if emailText != "ada@example.com" || location != srv.URL+"/dashboard" {
		t.Fatalf("after signup: email=%q location=%q", emailText, location)
	}

	// Sign out via the native POST form, then disable scripts and sign back in
	// after being redirected from /dashboard.
	run(
		chromedp.Click(`.dashboard-actions form[action="/logout"] button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#login-heading`, chromedp.ByQuery),
		emulation.SetScriptExecutionDisabled(true),
		chromedp.Navigate(srv.URL+"/dashboard?tab=profile"),
		chromedp.WaitVisible(`#login-heading`, chromedp.ByQuery),
		chromedp.SendKeys(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.SendKeys(`form input[name="password"]`, "analytical-engine-1843", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#user-email`, chromedp.ByQuery),
		chromedp.Text(`#user-email`, &emailText, chromedp.ByQuery),
		chromedp.Location(&location),
	)
	if emailText != "ada@example.com" || location != srv.URL+"/dashboard?tab=profile" {
		t.Fatalf("after zero-JS login: email=%q location=%q", emailText, location)
	}

	// Forget the password and choose a new one, still without scripts.
	const newPassword = "difference-engine-1822"
	run(
		chromedp.Click(`.dashboard-actions form[action="/logout"] button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#login-heading`, chromedp.ByQuery),
		chromedp.Click(`a[href="/forgot-password"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#forgot-heading`, chromedp.ByQuery),
		chromedp.SendKeys(`form input[name="email"]`, "ada@example.com", chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`[role="status"]`, chromedp.ByQuery),
	)
	link := mailLink(t, waitMail(t, &mailbox, 2), "/reset-password")
	run(
		chromedp.Navigate(link),
		chromedp.SendKeys(`form input[name="password"]`, newPassword, chromedp.ByQuery),
		chromedp.Click(`form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`#user-email`, chromedp.ByQuery),
		chromedp.Location(&location),
	)
	if location != srv.URL+"/dashboard" {
		t.Fatalf("after reset: %q", location)
	}
	run(
		chromedp.Navigate(link),
		chromedp.WaitVisible(`#forgot-heading`, chromedp.ByQuery),
		chromedp.Text(`[role="alert"]`, &emailText, chromedp.ByQuery),
	)
	if !strings.Contains(emailText, "already used") {
		t.Errorf("used link: %q", emailText)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(cspViolations) != 0 {
		t.Errorf("CSP violations: %v", cspViolations)
	}
}
