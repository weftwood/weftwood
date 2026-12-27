package billing

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSandbox(t *testing.T) {
	store := func(context.Context, Subscription) error { return nil }
	for _, base := range []string{"https://example.com", "http://192.168.1.5:3000", "http://localhost.example.com", ""} {
		if _, err := NewTest(base, store); err == nil {
			t.Errorf("accepted %q", base)
		}
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	var last Subscription
	p, err := NewTest(srv.URL, func(_ context.Context, s Subscription) error { last = s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle(TestPath, p)
	var returned string
	mux.HandleFunc("/billing", func(w http.ResponseWriter, r *http.Request) { returned, _ = p.Returned(r) })

	opts := CheckoutOptions{Price: "pro", Quantity: 2, Reference: "team <1>", SuccessURL: srv.URL + "/billing?x=1", CancelURL: srv.URL + "/billing"}
	link, err := p.Checkout(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	do := func(link, action string) (int, string) {
		t.Helper()
		res, err := http.Get(link)
		if action != "" {
			res, err = http.PostForm(link, url.Values{"do": {action}})
		}
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if _, body := do(link, ""); !strings.Contains(body, "team &lt;1&gt;") || last.ID != "" {
		t.Fatalf("%s\n%+v", body, last)
	}
	do(link, "pay")
	if last.Status != Active || last.Reference != "team <1>" || last.Quantity != 2 || last.Price != "pro" || returned != last.ID {
		t.Fatalf("%+v, returned %q", last, returned)
	}
	portal, err := p.Portal(t.Context(), last.CustomerID, srv.URL+"/billing")
	if err != nil {
		t.Fatal(err)
	}
	for action, want := range map[string]Status{"fail": PastDue, "suspend": Suspended, "resume": Active, "end": Ended} {
		if _, body := do(portal, action); last.Status != want || !strings.Contains(body, string(want)) {
			t.Errorf("%s: %+v", action, last)
		}
	}
	// After a restart, the IDs in the database still work.
	fresh, _ := NewTest(srv.URL, store)
	if s, err := fresh.Subscription(t.Context(), last.ID); err != nil || s.Reference != "team <1>" || s.CustomerID != last.CustomerID {
		t.Errorf("%+v %v", s, err)
	}
	if code, _ := do(strings.Replace(link, url.QueryEscape(srv.URL), url.QueryEscape("https://evil.example"), 1), "pay"); code != 400 {
		t.Errorf("a return to another site: %d", code)
	}
	if code, _ := do(link, "other"); code != 400 {
		t.Errorf("an unknown action: %d", code)
	}
}
