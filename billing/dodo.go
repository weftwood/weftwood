package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DodoOptions configures Dodo Payments.
type DodoOptions struct {
	// Key is an API key.
	Key string
	// WebhookSecret is the signing key of the webhook endpoint (whsec_...).
	WebhookSecret string
	// Live charges real money. Test mode has its own keys and products.
	Live bool
	// Checkout has more fields for each checkout session, such as
	// {"discount_codes": []string{"LAUNCH"}}. Optional.
	Checkout map[string]any
	// Client makes the requests. The default has a timeout of 15 seconds.
	Client *http.Client

	baseURL string
	now     func() time.Time
}

// Dodo sells through Dodo Payments, which also handles sales tax as the seller.
type Dodo struct {
	api    api
	secret []byte
	extra  map[string]any
	now    func() time.Time
}

// NewDodo returns a Provider for Dodo Payments.
func NewDodo(opts DodoOptions) (*Dodo, error) {
	if opts.Key == "" {
		return nil, errors.New("billing: DodoOptions.Key is empty")
	}
	secret, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(opts.WebhookSecret, "whsec_"))
	if err != nil || len(secret) == 0 {
		return nil, errors.New("billing: DodoOptions.WebhookSecret must be whsec_ and base64")
	}
	if opts.baseURL == "" {
		opts.baseURL = "https://test.dodopayments.com"
		if opts.Live {
			opts.baseURL = "https://live.dodopayments.com"
		}
	}
	if opts.now == nil {
		opts.now = time.Now
	}
	d := &Dodo{newAPI("dodo payments", opts.baseURL, opts.Client), secret, maps.Clone(opts.Checkout), opts.now}
	d.api.header.Set("Authorization", "Bearer "+opts.Key)
	return d, nil
}

// Checkout implements Provider.
func (d *Dodo) Checkout(ctx context.Context, opts CheckoutOptions) (string, error) {
	if err := opts.check(); err != nil {
		return "", err
	}
	session := map[string]any{
		"product_cart": []any{map[string]any{"product_id": opts.Price, "quantity": max(opts.Quantity, 1)}},
		"metadata":     map[string]string{"reference": opts.Reference},
		"return_url":   opts.SuccessURL,
		"cancel_url":   opts.CancelURL,
	}
	if opts.CustomerID != "" {
		session["customer"] = map[string]string{"customer_id": opts.CustomerID}
	} else if opts.Email != "" {
		session["customer"] = map[string]string{"email": opts.Email}
	}
	if opts.TrialDays > 0 {
		session["subscription_data"] = map[string]int{"trial_period_days": opts.TrialDays}
	}
	maps.Copy(session, d.extra)
	body, err := json.Marshal(session)
	if err != nil {
		return "", err
	}
	var got struct {
		URL string `json:"checkout_url"`
	}
	err = d.api.call(ctx, "POST", "/checkouts", "application/json", body, &got)
	if err == nil && got.URL == "" {
		err = errors.New("dodo payments: the checkout session has no address")
	}
	return got.URL, err
}

// Portal implements Provider.
func (d *Dodo) Portal(ctx context.Context, customerID, returnURL string) (string, error) {
	if customerID == "" {
		return "", errors.New("billing: the customer ID is empty")
	}
	var got struct{ Link string }
	path := "/customers/" + url.PathEscape(customerID) + "/customer-portal/session?return_url=" + url.QueryEscape(returnURL)
	err := d.api.call(ctx, "POST", path, "", nil, &got)
	if err == nil && got.Link == "" {
		err = errors.New("dodo payments: the portal session has no link")
	}
	return got.Link, err
}

// Subscription implements Provider.
func (d *Dodo) Subscription(ctx context.Context, id string) (Subscription, error) {
	asOf := d.now()
	var got struct {
		ID       string `json:"subscription_id"`
		Status   string
		Customer struct {
			ID string `json:"customer_id"`
		}
		Metadata map[string]any
		Product  string `json:"product_id"`
		Quantity int
		Next     time.Time `json:"next_billing_date"`
		Cancels  bool      `json:"cancel_at_next_billing_date"`
	}
	if err := d.api.call(ctx, "GET", "/subscriptions/"+url.PathEscape(id), "", nil, &got); err != nil {
		return Subscription{}, err
	}
	reference, _ := got.Metadata["reference"].(string)
	sub := Subscription{ID: got.ID, CustomerID: got.Customer.ID, Reference: reference, Price: got.Product,
		Quantity: got.Quantity, PeriodEnd: got.Next, Cancels: got.Cancels, AsOf: asOf}
	switch got.Status {
	case "active":
		sub.Status = Active
	case "past_due":
		sub.Status = PastDue
	case "cancelled", "failed", "expired":
		sub.Status = Ended
	default: // pending, on_hold, paused
		sub.Status = Suspended
	}
	return sub, nil
}

// Returned implements Provider.
func (d *Dodo) Returned(r *http.Request) (string, error) {
	return r.URL.Query().Get("subscription_id"), nil
}

// Event implements Provider with the signatures of standardwebhooks.com.
func (d *Dodo) Event(header http.Header, body []byte) (string, error) {
	stamp := header.Get("Webhook-Timestamp")
	mac := hmac.New(sha256.New, d.secret)
	mac.Write([]byte(header.Get("Webhook-Id") + "." + stamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	valid := false
	for signature := range strings.FieldsSeq(header.Get("Webhook-Signature")) {
		encoded, ok := strings.CutPrefix(signature, "v1,")
		got, err := base64.StdEncoding.DecodeString(encoded)
		valid = valid || ok && err == nil && hmac.Equal(got, want)
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if !valid || err != nil || !fresh(seconds, d.now()) {
		return "", ErrSignature
	}
	var event struct {
		Type string
		Data struct {
			ID string `json:"subscription_id"`
		}
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return "", err
	}
	if !strings.HasPrefix(event.Type, "subscription.") {
		return "", nil
	}
	return event.Data.ID, nil
}
