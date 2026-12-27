package billing

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// TestPath is where the pages of Test are.
const TestPath = "/_billing/"

//go:embed sandbox.html
var testHTML string

var testPage = template.Must(template.New("").Parse(testHTML))

// Test is a Provider for development and tests, without an account and without
// money. Its checkout and portal are two plain pages, which it serves as an
// http.Handler for TestPath.
//
// It keeps changes in memory. After a restart it takes subscriptions for active.
type Test struct {
	base  string
	store func(context.Context, Subscription) error

	mu   sync.Mutex
	subs map[string]Subscription // by ID, those that changed
}

// NewTest returns a Test for an app at baseURL, such as http://127.0.0.1:3000.
// It passes changes to store, as Webhook does for other providers.
//
// Everyone who can open the app can pay with it, so it refuses a baseURL that
// is not on this computer.
func NewTest(baseURL string, store func(context.Context, Subscription) error) (*Test, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("billing: %w", err)
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("billing: test payments work only on this computer, not at %s", baseURL)
	}
	if store == nil {
		return nil, errors.New("billing: store is nil")
	}
	return &Test{base: strings.TrimSuffix(baseURL, "/"), store: store, subs: make(map[string]Subscription)}, nil
}

// purchase is inside the IDs, so that they still mean something after a restart.
type purchase struct {
	Price, Reference, Nonce string
	Quantity, Trial         int
}

func (p purchase) encode() string {
	data, _ := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(data)
}

// Checkout implements Provider.
func (t *Test) Checkout(_ context.Context, opts CheckoutOptions) (string, error) {
	if err := opts.check(); err != nil {
		return "", err
	}
	code := purchase{opts.Price, opts.Reference, rand.Text(), max(opts.Quantity, 1), opts.TrialDays}.encode()
	return t.base + TestPath + "checkout?" + url.Values{"id": {code}, "success": {opts.SuccessURL}, "cancel": {opts.CancelURL}}.Encode(), nil
}

// Portal implements Provider.
func (t *Test) Portal(_ context.Context, customerID, returnURL string) (string, error) {
	code, ok := strings.CutPrefix(customerID, "test_cus_")
	if !ok {
		return "", fmt.Errorf("test payments: customer %s: %w", customerID, ErrNotFound)
	}
	return t.base + TestPath + "portal?" + url.Values{"id": {code}, "cancel": {returnURL}}.Encode(), nil
}

// Subscription implements Provider.
func (t *Test) Subscription(_ context.Context, id string) (Subscription, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.get(id)
}

func (t *Test) get(id string) (Subscription, error) {
	if sub, ok := t.subs[id]; ok {
		sub.AsOf = time.Now()
		return sub, nil
	}
	code, ok := strings.CutPrefix(id, "test_sub_")
	data, err := base64.RawURLEncoding.DecodeString(code)
	var p purchase
	if !ok || err != nil || json.Unmarshal(data, &p) != nil {
		return Subscription{}, fmt.Errorf("test payments: subscription %s: %w", id, ErrNotFound)
	}
	sub := Subscription{ID: id, CustomerID: "test_cus_" + code, Reference: p.Reference, Price: p.Price, Quantity: p.Quantity,
		Status: Active, PeriodEnd: time.Now().AddDate(0, 1, 0), AsOf: time.Now()}
	if p.Trial > 0 {
		sub.Status, sub.PeriodEnd = Trialing, time.Now().AddDate(0, 0, p.Trial)
	}
	return sub, nil
}

// Set changes a subscription, as the provider would, and passes it to store.
func (t *Test) Set(ctx context.Context, id string, change func(*Subscription)) error {
	t.mu.Lock()
	sub, err := t.get(id)
	if err == nil {
		change(&sub)
		t.subs[id] = sub
	}
	t.mu.Unlock()
	if err != nil {
		return err
	}
	return t.store(ctx, sub)
}

// Returned implements Provider.
func (t *Test) Returned(r *http.Request) (string, error) {
	return r.URL.Query().Get("subscription_id"), nil
}

// Event implements Provider. Test sends no webhooks, so no event is valid.
func (t *Test) Event(http.Header, []byte) (string, error) { return "", ErrSignature }

type testAction struct {
	Name, Label string
	change      func(*Subscription)
}

var testActions = []testAction{
	{"cancel", "Cancel at the end of the period", func(s *Subscription) { s.Cancels = true }},
	{"resume", "Resume and pay", func(s *Subscription) { s.Cancels, s.Status = false, Active }},
	{"fail", "Let a payment fail", func(s *Subscription) { s.Status = PastDue }},
	{"suspend", "Suspend", func(s *Subscription) { s.Status = Suspended }},
	{"end", "End now", func(s *Subscription) { s.Status, s.PeriodEnd = Ended, time.Now() }},
}

// ServeHTTP serves the checkout and portal pages.
func (t *Test) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id := "test_sub_" + query.Get("id")
	sub, err := t.Subscription(r.Context(), id)
	page := strings.TrimPrefix(r.URL.Path, TestPath)
	if err != nil || page != "checkout" && page != "portal" {
		http.NotFound(w, r)
		return
	}
	for _, name := range []string{"success", "cancel"} {
		if to := query.Get(name); to != "" && !strings.HasPrefix(to, t.base+"/") {
			http.Error(w, "the "+name+" address is not in this app", http.StatusBadRequest)
			return
		}
	}
	actions := testActions
	if page == "checkout" {
		actions = []testAction{{"pay", "Pay", func(*Subscription) {}}}
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = testPage.Execute(w, map[string]any{"Sub": sub, "Portal": page == "portal", "Actions": actions, "Back": query.Get("cancel")})
		return
	}
	for _, action := range actions {
		if action.Name != r.PostFormValue("do") {
			continue
		}
		if err := t.Set(r.Context(), id, action.change); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		to := r.URL.RequestURI()
		if page == "checkout" {
			to = query.Get("success")
			separator := "?"
			if strings.Contains(to, "?") {
				separator = "&"
			}
			to += separator + "subscription_id=" + url.QueryEscape(id)
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	http.Error(w, "unknown action", http.StatusBadRequest)
}
