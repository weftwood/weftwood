package billing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fake answers like a provider and keeps the last request.
type fake struct {
	*httptest.Server
	method, path, body string
	header             http.Header
	status             int
	answer             string
}

func newFake(t *testing.T) *fake {
	f := &fake{status: 200}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.method, f.path, f.body, f.header = r.Method, r.URL.RequestURI(), string(body), r.Header
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.answer)
	}))
	t.Cleanup(f.Close)
	return f
}

var signedAt = time.Unix(1798765432, 0)

func newStripe(t *testing.T, f *fake, opts StripeOptions) *Stripe {
	t.Helper()
	opts.Key, opts.WebhookSecret, opts.baseURL = "sk_test_1", "whsec_test", f.URL
	opts.now = func() time.Time { return signedAt.Add(time.Minute) }
	s, err := NewStripe(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newDodo(t *testing.T, f *fake, opts DodoOptions, now time.Time) *Dodo {
	t.Helper()
	opts.Key, opts.WebhookSecret, opts.baseURL = "key", "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", f.URL
	opts.now = func() time.Time { return now }
	d, err := NewDodo(opts)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

var order = CheckoutOptions{Price: "price_1", Quantity: 3, Reference: "team 1", Email: "a@example.com", TrialDays: 14,
	SuccessURL: "https://app.example/billing?x=1", CancelURL: "https://app.example/billing"}

func TestStripeRequests(t *testing.T) {
	f := newFake(t)
	s := newStripe(t, f, StripeOptions{Checkout: url.Values{"automatic_tax[enabled]": {"true"}}})
	f.answer = `{"id":"cs_1","url":"https://checkout.stripe.com/c/1"}`
	link, err := s.Checkout(t.Context(), order)
	if err != nil || link != "https://checkout.stripe.com/c/1" {
		t.Fatal(link, err)
	}
	form, err := url.ParseQuery(f.body)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"mode": "subscription", "line_items[0][price]": "price_1", "line_items[0][quantity]": "3",
		"client_reference_id": "team 1", "subscription_data[metadata][reference]": "team 1", "customer_email": "a@example.com", "customer": "",
		"subscription_data[trial_period_days]": "14", "automatic_tax[enabled]": "true", "cancel_url": "https://app.example/billing",
		"success_url": "https://app.example/billing?x=1&session_id={CHECKOUT_SESSION_ID}"} {
		if got := form.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if f.method != "POST" || f.path != "/v1/checkout/sessions" || f.header.Get("Authorization") != "Bearer sk_test_1" ||
		f.header.Get("Stripe-Version") != stripeVersion || f.header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Errorf("%s %s %v", f.method, f.path, f.header)
	}
	known := order
	known.CustomerID = "cus_1"
	if _, err := s.Checkout(t.Context(), known); err != nil || !strings.Contains(f.body, "customer=cus_1") || strings.Contains(f.body, "customer_email") {
		t.Errorf("%v %s", err, f.body) // Stripe refuses both together
	}

	f.answer = `{"url":"https://billing.stripe.com/p/1"}`
	if link, err := s.Portal(t.Context(), "cus_1", "https://app.example/billing"); err != nil || link != "https://billing.stripe.com/p/1" ||
		f.path != "/v1/billing_portal/sessions" || f.body != "customer=cus_1&return_url=https%3A%2F%2Fapp.example%2Fbilling" {
		t.Error(link, err, f.path, f.body)
	}

	f.answer = `{"id":"cs_1","subscription":"sub_1"}`
	r := httptest.NewRequest("GET", "/billing?x=1&session_id=cs_1", nil)
	if id, err := s.Returned(r); id != "sub_1" || err != nil || f.path != "/v1/checkout/sessions/cs_1" {
		t.Error(id, err, f.path)
	}
	f.path = ""
	if id, err := s.Returned(httptest.NewRequest("GET", "/billing", nil)); id != "" || err != nil || f.path != "" {
		t.Error(id, err, f.path)
	}
}

func TestStripeSubscription(t *testing.T) {
	f := newFake(t)
	s := newStripe(t, f, StripeOptions{})
	for status, want := range map[string]Status{"active": Active, "trialing": Trialing, "past_due": PastDue, "canceled": Ended,
		"incomplete_expired": Ended, "incomplete": Suspended, "unpaid": Suspended, "paused": Suspended, "new_one": Suspended} {
		f.answer = `{"id":"sub_1","customer":"cus_1","status":"` + status + `","metadata":{"reference":"team 1"},"cancel_at":null,"cancel_at_period_end":true,
			"items":{"object":"list","data":[{"quantity":3,"current_period_end":1682288167,"price":{"id":"price_1","metadata":{}}}]}}`
		got, err := s.Subscription(t.Context(), "sub_1")
		if err != nil || got != (Subscription{"sub_1", "cus_1", "team 1", "price_1", 3, want, time.Unix(1682288167, 0), true, signedAt.Add(time.Minute)}) {
			t.Errorf("%s: %+v %v", status, got, err)
		}
		if paid := want == Active || want == Trialing || want == PastDue; got.Paid() != paid {
			t.Errorf("%s: Paid = %v", status, got.Paid())
		}
	}
	// The portal can set a date instead of cancel_at_period_end.
	f.answer = `{"id":"sub_1","status":"active","cancel_at":1700000000,"items":{"data":[{"current_period_end":1682288167}]}}`
	if got, _ := s.Subscription(t.Context(), "sub_1"); !got.Cancels || got.PeriodEnd.Unix() != 1700000000 {
		t.Errorf("%+v", got)
	}

	f.status, f.answer = 400, `{"error":{"type":"invalid_request_error","message":"No such price: 'x'"}}`
	if _, err := s.Subscription(t.Context(), "a/../b"); err == nil || !strings.Contains(err.Error(), "No such price: 'x'") || f.path != "/v1/subscriptions/a%2F..%2Fb" {
		t.Error(err, f.path)
	}
	f.status = 404
	if _, err := s.Subscription(t.Context(), "sub_2"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}

func TestStripeEvent(t *testing.T) {
	s := newStripe(t, newFake(t), StripeOptions{})
	body := `{"data":{"object":{"id":"sub_1"}}}`
	// From: printf '1798765432.BODY' | openssl dgst -sha256 -hmac whsec_test
	good := "v1=d0da9e42cc0fe0614cd9eaaf22805e3983d0e7642efead3994c7f5d3e40e7c52"
	event := func(signature, body string) (string, error) {
		return s.Event(http.Header{"Stripe-Signature": {signature}}, []byte(body))
	}
	for _, signature := range []string{"t=1798765432," + good, "t=1798765432, v1=00, " + good + ", v0=11, payload=x"} {
		if id, err := event(signature, body); id != "sub_1" || err != nil {
			t.Errorf("%s: %s %v", signature, id, err)
		}
	}
	for name, signature := range map[string]string{"none": "", "no time": good, "other time": "t=1798765433," + good, "old scheme": "t=1798765432,v0=" + good[3:],
		"empty": "t=1798765432,v1=", "no signature": "t=1798765432", "not hex": "t=1798765432,v1=zz"} {
		if _, err := event(signature, body); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := event("t=1798765432,"+good, body+" "); !errors.Is(err, ErrSignature) {
		t.Error("a changed body was accepted")
	}
	for _, late := range []time.Duration{6 * time.Minute, -6 * time.Minute} {
		s.now = func() time.Time { return signedAt.Add(late) }
		if _, err := event("t=1798765432,"+good, body); !errors.Is(err, ErrSignature) {
			t.Errorf("accepted %v later", late)
		}
	}
}

func TestDodoRequests(t *testing.T) {
	f := newFake(t)
	d := newDodo(t, f, DodoOptions{Checkout: map[string]any{"force_3ds": true}}, signedAt)
	f.answer = `{"session_id":"cks_1","checkout_url":"https://test.checkout.dodopayments.com/session/1"}`
	link, err := d.Checkout(t.Context(), order)
	if err != nil || link != "https://test.checkout.dodopayments.com/session/1" {
		t.Fatal(link, err)
	}
	var got, want any
	_ = json.Unmarshal([]byte(f.body), &got)
	_ = json.Unmarshal([]byte(`{"product_cart":[{"product_id":"price_1","quantity":3}],"metadata":{"reference":"team 1"},"customer":{"email":"a@example.com"},
		"subscription_data":{"trial_period_days":14},"return_url":"https://app.example/billing?x=1","cancel_url":"https://app.example/billing","force_3ds":true}`), &want)
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) || f.method != "POST" || f.path != "/checkouts" || f.header.Get("Authorization") != "Bearer key" || f.header.Get("Content-Type") != "application/json" {
		t.Errorf("%s %s %v\n%s\n%s", f.method, f.path, f.header, a, b)
	}
	f.answer = `{"link":"https://test.customer.dodopayments.com/1"}`
	if link, err := d.Portal(t.Context(), "cus_1", "https://app.example/b?c=1"); err != nil || link != "https://test.customer.dodopayments.com/1" ||
		f.method != "POST" || f.path != "/customers/cus_1/customer-portal/session?return_url=https%3A%2F%2Fapp.example%2Fb%3Fc%3D1" {
		t.Error(link, err, f.path)
	}
	for status, want := range map[string]Status{"active": Active, "past_due": PastDue, "on_hold": Suspended, "paused": Suspended, "pending": Suspended,
		"cancelled": Ended, "failed": Ended, "expired": Ended} {
		f.answer = `{"subscription_id":"sub_1","customer":{"customer_id":"cus_1","email":"a@example.com"},"status":"` + status + `","metadata":{"reference":"team 1","n":2},
			"product_id":"pdt_1","quantity":3,"next_billing_date":"2026-12-27T08:00:00Z","cancel_at_next_billing_date":true}`
		got, err := d.Subscription(t.Context(), "sub_1")
		if err != nil || got != (Subscription{"sub_1", "cus_1", "team 1", "pdt_1", 3, want, time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC), true, signedAt}) {
			t.Errorf("%s: %+v %v", status, got, err)
		}
	}
	f.status, f.answer = 422, `{"code":"UNSUPPORTED_COUNTRY","message":"Country AI currently not supported"}`
	if _, err := d.Checkout(t.Context(), order); err == nil || !strings.Contains(err.Error(), "Country AI") {
		t.Error(err)
	}
}

func TestDodoEvent(t *testing.T) {
	// The example of the Standard Webhooks libraries.
	at := time.Unix(1614265330, 0)
	d := newDodo(t, newFake(t), DodoOptions{}, at)
	event := func(id, stamp, signature, body string) (string, error) {
		return d.Event(http.Header{"Webhook-Id": {id}, "Webhook-Timestamp": {stamp}, "Webhook-Signature": {signature}}, []byte(body))
	}
	const id, stamp, body, good = "msg_p5jXN8AQM9LWM0D4loKWxJek", "1614265330", `{"test": 2432232314}`, "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
	for _, signature := range []string{good, "v1a,xx v1,AAAA " + good} {
		if got, err := event(id, stamp, signature, body); err != nil || got != "" {
			t.Error(got, err)
		}
	}
	for name, args := range map[string][4]string{"id": {"msg_2", stamp, good, body}, "time": {id, "1614265331", good, body}, "body": {id, stamp, good, body + " "},
		"no signature": {id, stamp, "", body}, "empty": {id, stamp, "v1,", body}, "scheme": {id, stamp, "v2" + good[2:], body}} {
		if _, err := event(args[0], args[1], args[2], args[3]); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d.now = func() time.Time { return at.Add(6 * time.Minute) }
	if _, err := event(id, stamp, good, body); !errors.Is(err, ErrSignature) {
		t.Error("accepted an old request")
	}
}

type events struct {
	Provider
	id  string
	err error
	sub error
}

func (e events) Event(http.Header, []byte) (string, error) { return e.id, e.err }
func (e events) Subscription(_ context.Context, id string) (Subscription, error) {
	return Subscription{ID: id}, e.sub
}

func TestWebhook(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	for name, test := range map[string]struct {
		p      events
		method string
		store  error
		status int
		stored string
	}{
		"a subscription":  {events{id: "sub_1"}, "POST", nil, 204, "sub_1"},
		"something else":  {events{}, "POST", nil, 204, ""},
		"a bad signature": {events{err: ErrSignature}, "POST", nil, 400, ""},
		"provider down":   {events{id: "sub_1", sub: errors.New("down")}, "POST", nil, 500, ""},
		"database down":   {events{id: "sub_1"}, "POST", errors.New("down"), 500, "sub_1"},
		"a GET":           {events{id: "sub_1"}, "GET", nil, 405, ""},
	} {
		stored := ""
		h := Webhook(test.p, func(_ context.Context, s Subscription) error { stored = s.ID; return test.store }, quiet)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(test.method, "/", strings.NewReader("{}")))
		if w.Code != test.status || stored != test.stored {
			t.Errorf("%s: %d, stored %q", name, w.Code, stored)
		}
	}
	w := httptest.NewRecorder()
	Webhook(events{}, nil, quiet).ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", maxEvent+1))))
	if w.Code != 400 {
		t.Errorf("a huge request: %d", w.Code)
	}
}

func TestOptions(t *testing.T) {
	if _, err := NewStripe(StripeOptions{Key: "pk_1", WebhookSecret: "whsec_1"}); err == nil {
		t.Error("accepted a publishable key")
	}
	if _, err := NewStripe(StripeOptions{Key: "sk_1"}); err == nil {
		t.Error("accepted no webhook secret") // everyone could sign
	}
	for _, secret := range []string{"", "whsec_", "whsec_?"} {
		if _, err := NewDodo(DodoOptions{Key: "k", WebhookSecret: secret}); err == nil {
			t.Errorf("accepted the webhook secret %q", secret)
		}
	}
	for live, host := range map[bool]string{false: "https://test.dodopayments.com", true: "https://live.dodopayments.com"} {
		if d, err := NewDodo(DodoOptions{Key: "k", WebhookSecret: "whsec_AAAA", Live: live}); err != nil || d.api.base != host {
			t.Errorf("live %v: %v", live, err)
		}
	}
}
