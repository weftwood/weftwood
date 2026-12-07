package session

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
)

type testData struct {
	UserID  string `json:"u"`
	Version int    `json:"v"`
	Note    string `json:"n,omitempty"`
}

func testKey(seed byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = seed + byte(i)
	}
	return k
}

func TestRoundTripPlainHandler(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	store, err := New[testData](Options{
		Name: "sid",
		Keys: [][]byte{testKey(1)},
		Now:  func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	req := httptest.NewRequest("POST", "https://app.example/login", nil)
	rec := httptest.NewRecorder()
	want := testData{UserID: "user-42", Version: 3}
	if err := store.SaveResponse(rec, req, want); err != nil {
		t.Fatalf("SaveResponse: %v", err)
	}

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != "__Host-sid" || !c.HttpOnly || !c.Secure || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode || c.MaxAge <= 0 {
		t.Fatalf("unexpected cookie attributes: %+v", c)
	}

	readReq := httptest.NewRequest("GET", "https://app.example/dashboard", nil)
	readReq.AddCookie(c)
	got, meta, ok := store.GetMeta(readReq)
	if !ok || got != want {
		t.Fatalf("GetMeta = (%+v, %+v, %v), want (%+v, _, true)", got, meta, ok, want)
	}
	if len(meta.ID) != 32 {
		t.Errorf("session ID len = %d, want 32 hex chars", len(meta.ID))
	}
	if !meta.IssuedAt.Equal(now) || !meta.ExpiresAt.Equal(now.Add(DefaultMaxAge)) {
		t.Errorf("timestamps: iat=%v exp=%v", meta.IssuedAt, meta.ExpiresAt)
	}

	clearRec := httptest.NewRecorder()
	store.ClearResponse(clearRec, readReq)
	cleared := clearRec.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != "__Host-sid" || cleared[0].MaxAge != -1 || cleared[0].Value != "" || !cleared[0].Secure || !cleared[0].HttpOnly {
		t.Fatalf("unexpected clear cookie: %+v", cleared)
	}
}

func TestRoundTripRoutedHandler(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	store, err := New[testData](Options{
		Keys: [][]byte{testKey(10)},
		Now:  func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var gotUser testData
	var gotOK bool
	noopView := route.View{Render: func(w io.Writer, _ render.Children) error {
		_, err := io.WriteString(w, "ok")
		return err
	}}
	h := route.New(route.Options{}, []route.Endpoint{
		{
			Pattern: "/login",
			Page: route.Stage{Prepare: func(r *http.Request, _ *route.Document) (route.View, error) {
				if err := store.Renew(r, testData{UserID: "u1", Version: 1}); err != nil {
					return route.View{}, err
				}
				return noopView, nil
			}},
		},
		{
			Pattern: "/me",
			Page: route.Stage{Prepare: func(r *http.Request, _ *route.Document) (route.View, error) {
				gotUser, gotOK = store.Get(r)
				return noopView, nil
			}},
		},
		{
			Pattern: "/logout",
			Page: route.Stage{Prepare: func(r *http.Request, _ *route.Document) (route.View, error) {
				store.Clear(r)
				return route.View{}, route.Redirect("/login", http.StatusSeeOther)
			}},
		},
	}, route.Endpoint{})

	// Login via routed loader sets cookie via route.SetCookie.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "https://app.example/login", nil))
	cookies := rec.Result().Cookies()
	if rec.Code != 200 || len(cookies) != 1 || cookies[0].Name != "__Host-weft_session" {
		t.Fatalf("login: status=%d cookies=%+v", rec.Code, cookies)
	}

	// Read session in /me loader.
	meReq := httptest.NewRequest("GET", "https://app.example/me", nil)
	meReq.AddCookie(cookies[0])
	meRec := httptest.NewRecorder()
	h.ServeHTTP(meRec, meReq)
	if !gotOK || gotUser != (testData{UserID: "u1", Version: 1}) {
		t.Fatalf("/me got (%+v, %v)", gotUser, gotOK)
	}

	// Clear on redirect preserves Set-Cookie.
	outReq := httptest.NewRequest("GET", "https://app.example/logout", nil)
	outReq.AddCookie(cookies[0])
	outRec := httptest.NewRecorder()
	h.ServeHTTP(outRec, outReq)
	outCookies := outRec.Result().Cookies()
	if outRec.Code != 303 || len(outCookies) != 1 || outCookies[0].MaxAge != -1 {
		t.Fatalf("logout: status=%d cookies=%+v", outRec.Code, outCookies)
	}
}

func TestTamperEveryByte(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	store, err := New[testData](Options{
		Keys: [][]byte{testKey(2)},
		Now:  func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("POST", "https://app.example/", nil)
	rec := httptest.NewRecorder()
	if err := store.SaveResponse(rec, req, testData{UserID: "alice", Version: 1}); err != nil {
		t.Fatal(err)
	}
	cookie := rec.Result().Cookies()[0]

	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	// Flip every single byte in the binary payload (version, nonce, ciphertext, tag).
	for i := range raw {
		mut := append([]byte(nil), raw...)
		mut[i] ^= 0x01
		tamperedVal := base64.RawURLEncoding.EncodeToString(mut)
		r := httptest.NewRequest("GET", "https://app.example/", nil)
		r.AddCookie(&http.Cookie{Name: cookie.Name, Value: tamperedVal})
		if _, ok := store.Get(r); ok {
			t.Fatalf("tampered byte %d was accepted", i)
		}
	}

	// Also flip every character in the base64 cookie string.
	for i := range len(cookie.Value) {
		b := []byte(cookie.Value)
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		r := httptest.NewRequest("GET", "https://app.example/", nil)
		r.AddCookie(&http.Cookie{Name: cookie.Name, Value: string(b)})
		if _, ok := store.Get(r); ok {
			t.Fatalf("tampered base64 char %d was accepted", i)
		}
	}
}

func TestWrongKeyAndKeyRotation(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	key1 := testKey(1)
	key2 := testKey(2)
	key3 := testKey(3)

	s1, err := New[testData](Options{Keys: [][]byte{key1}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := s1.SaveResponse(rec, httptest.NewRequest("POST", "https://app.example/", nil), testData{UserID: "u1", Version: 1}); err != nil {
		t.Fatal(err)
	}
	c1 := rec.Result().Cookies()[0]

	// Wrong key rejects cookie.
	sWrong, err := New[testData](Options{Keys: [][]byte{key3}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "https://app.example/", nil)
	r.AddCookie(c1)
	if _, ok := sWrong.Get(r); ok {
		t.Fatal("cookie accepted under wrong key")
	}

	// Rotation: [key2, key1] reads cookie encrypted with key1, and writes with key2.
	sRotated, err := New[testData](Options{Keys: [][]byte{key2, key1}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := sRotated.Get(r)
	if !ok || got.UserID != "u1" {
		t.Fatalf("rotated store failed to decrypt old key cookie: %+v, %v", got, ok)
	}

	rec2 := httptest.NewRecorder()
	if err := sRotated.SaveResponse(rec2, r, testData{UserID: "u1", Version: 2}); err != nil {
		t.Fatal(err)
	}
	c2 := rec2.Result().Cookies()[0]

	// New cookie must be encrypted with key2 (readable by [key2], NOT by [key1]).
	sOnly2, err := New[testData](Options{Keys: [][]byte{key2}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	r2 := httptest.NewRequest("GET", "https://app.example/", nil)
	r2.AddCookie(c2)
	if got, ok := sOnly2.Get(r2); !ok || got.Version != 2 {
		t.Fatalf("key2-only store failed to read rotated write: %+v, %v", got, ok)
	}
	if _, ok := s1.Get(r2); ok {
		t.Fatal("key1-only store should not decrypt cookie written after rotation to key2")
	}
	// Once key1 is retired, c1 is rejected.
	if _, ok := sOnly2.Get(r); ok {
		t.Fatal("retired key1 cookie should be rejected by key2-only store")
	}
}

func TestExpiryAndIdleTimeout(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	store, err := New[testData](Options{
		Keys:        [][]byte{testKey(5)},
		MaxAge:      time.Hour,
		IdleTimeout: 10 * time.Minute,
		Now:         clock,
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	if err := store.SaveResponse(rec, httptest.NewRequest("POST", "https://app.example/", nil), testData{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	c0 := rec.Result().Cookies()[0]

	// Advance 6 minutes (within 10m idle timeout) -> valid and sliding refresh emits a new cookie.
	now = now.Add(6 * time.Minute)
	r1 := httptest.NewRequest("GET", "https://app.example/", nil)
	r1.AddCookie(c0)
	rec1 := httptest.NewRecorder()
	got, ok := store.GetResponse(rec1, r1)
	if !ok || got.UserID != "u1" {
		t.Fatalf("at +6m: got (%+v, %v), want valid", got, ok)
	}
	refreshed := rec1.Result().Cookies()
	if len(refreshed) != 1 {
		t.Fatalf("expected sliding refresh cookie at +6m, got %d cookies", len(refreshed))
	}
	c1 := refreshed[0]

	// Advance another 6 minutes (total +12m: past c0's 10m idle, within c1's 16m idle).
	now = now.Add(6 * time.Minute)
	rOld := httptest.NewRequest("GET", "https://app.example/", nil)
	rOld.AddCookie(c0)
	if _, ok := store.Get(rOld); ok {
		t.Fatal("un-refreshed cookie c0 should have expired after idle timeout")
	}

	rNew := httptest.NewRequest("GET", "https://app.example/", nil)
	rNew.AddCookie(c1)
	rec2 := httptest.NewRecorder()
	if _, ok := store.GetResponse(rec2, rNew); !ok {
		t.Fatal("refreshed cookie c1 should still be valid at +12m")
	}
	cur := rec2.Result().Cookies()[0]

	// Keep refreshing until we pass absolute MaxAge (60m from start): must expire at 60m.
	for i := 0; i < 7; i++ {
		now = now.Add(8 * time.Minute)
		req := httptest.NewRequest("GET", "https://app.example/", nil)
		req.AddCookie(cur)
		w := httptest.NewRecorder()
		_, ok := store.GetResponse(w, req)
		if now.Before(time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC)) {
			if !ok {
				t.Fatalf("step %d at %v: unexpectedly expired before MaxAge", i, now)
			}
			if cs := w.Result().Cookies(); len(cs) == 1 {
				cur = cs[0]
			}
		} else {
			if ok {
				t.Fatalf("at %v: session should have expired at absolute MaxAge", now)
			}
		}
	}

	// Verify routed Get refreshes via route.SetCookie at most once per request.
	now = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	noopView := route.View{Render: func(w io.Writer, _ render.Children) error {
		_, err := io.WriteString(w, "ok")
		return err
	}}
	h := route.New(route.Options{}, []route.Endpoint{
		{
			Pattern: "/check",
			Page: route.Stage{Prepare: func(r *http.Request, _ *route.Document) (route.View, error) {
				if _, ok := store.Get(r); !ok {
					return route.View{}, route.Status(http.StatusUnauthorized)
				}
				// Second Get in the same request must not emit a duplicate Set-Cookie.
				if _, ok := store.Get(r); !ok {
					return route.View{}, route.Status(http.StatusUnauthorized)
				}
				return noopView, nil
			}},
		},
	}, route.Endpoint{})

	now = now.Add(5 * time.Minute)
	routedReq := httptest.NewRequest("GET", "https://app.example/check", nil)
	routedReq.AddCookie(c0)
	routedRec := httptest.NewRecorder()
	h.ServeHTTP(routedRec, routedReq)
	if routedRec.Code != 200 || len(routedRec.Result().Cookies()) != 1 {
		t.Fatalf("routed sliding refresh: status=%d cookies=%d, want 200 and 1 cookie", routedRec.Code, len(routedRec.Result().Cookies()))
	}
}

func TestOversizeCookie(t *testing.T) {
	store, err := New[testData](Options{Keys: [][]byte{testKey(7)}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	err = store.SaveResponse(rec, httptest.NewRequest("POST", "https://app.example/", nil), testData{
		UserID: "u1",
		Note:   strings.Repeat("x", 3500),
	})
	if !errors.Is(err, ErrCookieTooLarge) {
		t.Fatalf("SaveResponse oversize err = %v, want ErrCookieTooLarge", err)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("oversize Save must not write Set-Cookie")
	}

	// Incoming oversized cookie reads cleanly as no session.
	req := httptest.NewRequest("GET", "https://app.example/", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-weft_session", Value: strings.Repeat("A", 5000)})
	if _, ok := store.Get(req); ok {
		t.Fatal("oversized incoming cookie must be rejected")
	}
}

func TestNameSwapAAD(t *testing.T) {
	key := testKey(8)
	sA, err := New[testData](Options{Name: "cookie_a", Keys: [][]byte{key}})
	if err != nil {
		t.Fatal(err)
	}
	sB, err := New[testData](Options{Name: "cookie_b", Keys: [][]byte{key}})
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	if err := sA.SaveResponse(rec, httptest.NewRequest("POST", "https://app.example/", nil), testData{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	cA := rec.Result().Cookies()[0]

	// Copy cA's value into cookie_b -> AAD mismatch must reject.
	reqB := httptest.NewRequest("GET", "https://app.example/", nil)
	reqB.AddCookie(&http.Cookie{Name: "__Host-cookie_b", Value: cA.Value})
	if _, ok := sB.Get(reqB); ok {
		t.Fatal("value swapped from cookie_a to cookie_b was accepted")
	}

	// Copy plain-HTTP cookie value into HTTPS __Host- cookie -> AAD mismatch must reject.
	recHTTP := httptest.NewRecorder()
	if err := sA.SaveResponse(recHTTP, httptest.NewRequest("POST", "http://app.example/", nil), testData{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	cHTTP := recHTTP.Result().Cookies()[0]
	if cHTTP.Name != "cookie_a" {
		t.Fatalf("HTTP cookie name = %q, want cookie_a", cHTTP.Name)
	}
	reqHTTPS := httptest.NewRequest("GET", "https://app.example/", nil)
	reqHTTPS.AddCookie(&http.Cookie{Name: "__Host-cookie_a", Value: cHTTP.Value})
	if _, ok := sA.Get(reqHTTPS); ok {
		t.Fatal("HTTP cookie value swapped into HTTPS __Host- cookie was accepted")
	}
}

func TestSecureAndHostPrefixSelection(t *testing.T) {
	store, err := New[testData](Options{Name: "sid", Keys: [][]byte{testKey(9)}})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		target     string
		trustProxy bool
		xfp        string
		wantName   string
		wantSecure bool
	}{
		{"plain HTTP", "http://app.example/", false, "", "sid", false},
		{"untrusted X-Forwarded-Proto", "http://app.example/", false, "https", "sid", false},
		{"direct HTTPS", "https://app.example/", false, "", "__Host-sid", true},
		{"trusted proxy HTTPS", "http://app.example/", true, "https", "__Host-sid", true},
		{"trusted proxy HTTP", "http://app.example/", true, "http", "sid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := store.SaveResponse(w, r, testData{UserID: "u1"}); err != nil {
					t.Errorf("SaveResponse: %v", err)
				}
			})
			if tc.trustProxy {
				h = route.TrustProxyProto(h)
			}
			req := httptest.NewRequest("POST", tc.target, nil)
			if tc.xfp != "" {
				req.Header.Set("X-Forwarded-Proto", tc.xfp)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			cs := rec.Result().Cookies()
			if len(cs) != 1 {
				t.Fatalf("got %d cookies, want 1", len(cs))
			}
			if cs[0].Name != tc.wantName || cs[0].Secure != tc.wantSecure {
				t.Errorf("cookie = (name=%q, secure=%v), want (%q, %v)", cs[0].Name, cs[0].Secure, tc.wantName, tc.wantSecure)
			}
		})
	}

	// Setting Domain or non-root Path disables automatic __Host- prefix.
	withDomain, err := New[testData](Options{Name: "sid", Domain: "app.example", Keys: [][]byte{testKey(9)}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := withDomain.SaveResponse(rec, httptest.NewRequest("POST", "https://app.example/", nil), testData{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	c := rec.Result().Cookies()[0]
	if c.Name != "sid" || !c.Secure || c.Domain != "app.example" {
		t.Errorf("withDomain cookie = %+v", c)
	}
}

func TestRenewVsSaveSessionID(t *testing.T) {
	store, err := New[testData](Options{Keys: [][]byte{testKey(11)}})
	if err != nil {
		t.Fatal(err)
	}

	rec1 := httptest.NewRecorder()
	if err := store.SaveResponse(rec1, httptest.NewRequest("POST", "https://app.example/", nil), testData{UserID: "u1", Version: 1}); err != nil {
		t.Fatal(err)
	}
	c1 := rec1.Result().Cookies()[0]

	req1 := httptest.NewRequest("GET", "https://app.example/", nil)
	req1.AddCookie(c1)
	_, meta1, ok := store.GetMeta(req1)
	if !ok {
		t.Fatal("failed to read c1")
	}

	// Save preserves the existing session ID.
	rec2 := httptest.NewRecorder()
	if err := store.SaveResponse(rec2, req1, testData{UserID: "u1", Version: 2}); err != nil {
		t.Fatal(err)
	}
	req2 := httptest.NewRequest("GET", "https://app.example/", nil)
	req2.AddCookie(rec2.Result().Cookies()[0])
	_, meta2, ok := store.GetMeta(req2)
	if !ok || meta2.ID != meta1.ID {
		t.Fatalf("Save changed ID: got %q, want %q", meta2.ID, meta1.ID)
	}

	// Renew always issues a fresh 128-bit ID.
	rec3 := httptest.NewRecorder()
	if err := store.RenewResponse(rec3, req2, testData{UserID: "u1", Version: 2}); err != nil {
		t.Fatal(err)
	}
	req3 := httptest.NewRequest("GET", "https://app.example/", nil)
	req3.AddCookie(rec3.Result().Cookies()[0])
	_, meta3, ok := store.GetMeta(req3)
	if !ok || meta3.ID == meta1.ID || len(meta3.ID) != 32 {
		t.Fatalf("Renew did not generate fresh ID: old=%q new=%q ok=%v", meta1.ID, meta3.ID, ok)
	}
}

func TestOptionsValidation(t *testing.T) {
	validKey := testKey(1)
	cases := []struct {
		name string
		opts Options
	}{
		{"no keys", Options{}},
		{"empty key", Options{Keys: [][]byte{nil}}},
		{"short key", Options{Keys: [][]byte{make([]byte, 31)}}},
		{"all-zero key", Options{Keys: [][]byte{make([]byte, 32)}}},
		{"all-identical key", Options{Keys: [][]byte{[]byte(strings.Repeat("a", 32))}}},
		{"second key weak", Options{Keys: [][]byte{validKey, make([]byte, 32)}}},
		{"__Host- with Domain", Options{Name: "__Host-sid", Domain: "example.com", Keys: [][]byte{validKey}}},
		{"__Host- with non-root Path", Options{Name: "__Host-sid", Path: "/app", Keys: [][]byte{validKey}}},
		{"__Host- without suffix", Options{Name: "__Host-", Keys: [][]byte{validKey}}},
		{"__Secure- without suffix", Options{Name: "__Secure-", Keys: [][]byte{validKey}}},
		{"invalid cookie name space", Options{Name: "bad name", Keys: [][]byte{validKey}}},
		{"invalid cookie name semicolon", Options{Name: "bad;name", Keys: [][]byte{validKey}}},
		{"invalid domain", Options{Domain: "bad;domain", Keys: [][]byte{validKey}}},
		{"invalid domain double dot", Options{Domain: "a..b.com", Keys: [][]byte{validKey}}},
		{"invalid domain port", Options{Domain: "example.com:443", Keys: [][]byte{validKey}}},
		{"invalid path no slash", Options{Path: "app", Keys: [][]byte{validKey}}},
		{"invalid path semicolon", Options{Path: "/app;evil", Keys: [][]byte{validKey}}},
		{"negative MaxAge", Options{MaxAge: -time.Second, Keys: [][]byte{validKey}}},
		{"negative IdleTimeout", Options{IdleTimeout: -time.Second, Keys: [][]byte{validKey}}},
		{"invalid SameSite", Options{SameSite: http.SameSiteDefaultMode, Keys: [][]byte{validKey}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New[testData](tc.opts); err == nil {
				t.Errorf("New(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestConcurrentUse(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	store, err := New[testData](Options{
		Keys:        [][]byte{key},
		IdleTimeout: 5 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("POST", "https://app.example/", nil)
				want := testData{UserID: "u", Version: id*100 + i}
				if err := store.RenewResponse(rec, req, want); err != nil {
					t.Errorf("RenewResponse: %v", err)
					return
				}
				r2 := httptest.NewRequest("GET", "https://app.example/", nil)
				r2.AddCookie(rec.Result().Cookies()[0])
				got, ok := store.Get(r2)
				if !ok || got != want {
					t.Errorf("Get = (%+v, %v), want (%+v, true)", got, ok, want)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func FuzzDecode(f *testing.F) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	store, err := New[testData](Options{
		Keys: [][]byte{testKey(1), testKey(2)},
		Now:  func() time.Time { return now },
	})
	if err != nil {
		f.Fatal(err)
	}

	rec := httptest.NewRecorder()
	if err := store.SaveResponse(rec, httptest.NewRequest("POST", "https://app.example/", nil), testData{UserID: "seed", Version: 1}); err != nil {
		f.Fatal(err)
	}
	validCookie := rec.Result().Cookies()[0]

	f.Add(validCookie.Name, validCookie.Value)
	f.Add("weft_session", "")
	f.Add("__Host-weft_session", "not-valid-base64!!!")
	f.Add("__Host-weft_session", base64.RawURLEncoding.EncodeToString([]byte{1, 2, 3, 4}))
	f.Add("__Host-weft_session", strings.Repeat("A", 5000))

	f.Fuzz(func(t *testing.T, cookieName, cookieValue string) {
		env, ok := store.decode(cookieName, cookieValue, now)
		if ok && (env.ID == "" || env.EXP <= now.UnixMilli()) {
			t.Fatalf("decoder accepted invalid envelope: %+v", env)
		}
	})
}

func BenchmarkSave(b *testing.B) {
	store, err := New[testData](Options{Keys: [][]byte{testKey(1)}})
	if err != nil {
		b.Fatal(err)
	}
	req := httptest.NewRequest("POST", "https://app.example/", nil)
	val := testData{UserID: "user-12345", Version: 1}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := httptest.NewRecorder()
		if err := store.RenewResponse(rec, req, val); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGet(b *testing.B) {
	store, err := New[testData](Options{Keys: [][]byte{testKey(1)}})
	if err != nil {
		b.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := store.SaveResponse(rec, httptest.NewRequest("POST", "https://app.example/", nil), testData{UserID: "user-12345", Version: 1}); err != nil {
		b.Fatal(err)
	}
	req := httptest.NewRequest("GET", "https://app.example/", nil)
	req.AddCookie(rec.Result().Cookies()[0])
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := store.Get(req); !ok {
			b.Fatal("Get failed")
		}
	}
}

func TestShadowedCookieAndRefreshThrottle(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store, err := New[string](Options{
		Keys:        [][]byte{[]byte("0123456789abcdef0123456789abcdef")},
		IdleTimeout: 10 * time.Minute,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := store.SaveResponse(rec, httptest.NewRequest(http.MethodGet, "/", nil), "alice"); err != nil {
		t.Fatal(err)
	}
	good := rec.Result().Cookies()[0]

	// A junk cookie with the same name placed first must not hide the real one.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Cookie", good.Name+"=junk; "+good.Name+"="+good.Value)
	if v, ok := store.GetResponse(httptest.NewRecorder(), r); !ok || v != "alice" {
		t.Fatalf("shadowed session = %q, %v", v, ok)
	}

	// Within a tenth of the idle window no new cookie is sent; after it, one is.
	for _, tc := range []struct {
		advance time.Duration
		refresh bool
	}{{30 * time.Second, false}, {2 * time.Minute, true}} {
		now = time.Unix(1_700_000_000, 0).Add(tc.advance)
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(good)
		rec := httptest.NewRecorder()
		if _, ok := store.GetResponse(rec, r); !ok {
			t.Fatalf("+%v: session rejected", tc.advance)
		}
		if got := len(rec.Result().Cookies()) == 1; got != tc.refresh {
			t.Fatalf("+%v: refreshed=%v, want %v", tc.advance, got, tc.refresh)
		}
	}
}
