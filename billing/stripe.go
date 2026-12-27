package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// StripeOptions configures Stripe.
type StripeOptions struct {
	// Key is a secret key (sk_...) or a restricted key (rk_...) that may write
	// checkout sessions and portal sessions and read subscriptions.
	Key string
	// WebhookSecret is the signing secret of the webhook endpoint (whsec_...).
	WebhookSecret string
	// Checkout has more parameters for each checkout session, such as
	// {"automatic_tax[enabled]": {"true"}}. Optional.
	Checkout url.Values
	// Client makes the requests. The default has a timeout of 15 seconds.
	Client *http.Client

	baseURL string
	now     func() time.Time
}

// Stripe sells through Stripe Checkout and Stripe's customer portal.
type Stripe struct {
	api    api
	secret string
	extra  url.Values
	now    func() time.Time
}

// The shape of responses depends on the version, so it is fixed here.
const stripeVersion = "2026-12-16.endive"

// NewStripe returns a Provider for Stripe.
func NewStripe(opts StripeOptions) (*Stripe, error) {
	if !strings.HasPrefix(opts.Key, "sk_") && !strings.HasPrefix(opts.Key, "rk_") {
		return nil, errors.New("billing: StripeOptions.Key must start with sk_ or rk_")
	}
	if !strings.HasPrefix(opts.WebhookSecret, "whsec_") {
		return nil, errors.New("billing: StripeOptions.WebhookSecret must start with whsec_")
	}
	if opts.baseURL == "" {
		opts.baseURL = "https://api.stripe.com"
	}
	if opts.now == nil {
		opts.now = time.Now
	}
	s := &Stripe{newAPI("stripe", opts.baseURL, opts.Client), opts.WebhookSecret, maps.Clone(opts.Checkout), opts.now}
	s.api.header.Set("Authorization", "Bearer "+opts.Key)
	s.api.header.Set("Stripe-Version", stripeVersion)
	return s, nil
}

// Checkout implements Provider.
func (s *Stripe) Checkout(ctx context.Context, opts CheckoutOptions) (string, error) {
	if err := opts.check(); err != nil {
		return "", err
	}
	// Stripe replaces the braces, which must not be escaped in the address.
	success := opts.SuccessURL + "?"
	if strings.Contains(opts.SuccessURL, "?") {
		success = opts.SuccessURL + "&"
	}
	form := url.Values{
		"mode":                                   {"subscription"},
		"line_items[0][price]":                   {opts.Price},
		"line_items[0][quantity]":                {strconv.Itoa(max(opts.Quantity, 1))},
		"client_reference_id":                    {opts.Reference},
		"subscription_data[metadata][reference]": {opts.Reference},
		"success_url":                            {success + "session_id={CHECKOUT_SESSION_ID}"},
		"cancel_url":                             {opts.CancelURL},
	}
	if opts.CustomerID != "" {
		form.Set("customer", opts.CustomerID)
	} else if opts.Email != "" {
		form.Set("customer_email", opts.Email)
	}
	if opts.TrialDays > 0 {
		form.Set("subscription_data[trial_period_days]", strconv.Itoa(opts.TrialDays))
	}
	maps.Copy(form, s.extra)
	return s.link(ctx, "/v1/checkout/sessions", form)
}

// Portal implements Provider.
func (s *Stripe) Portal(ctx context.Context, customerID, returnURL string) (string, error) {
	if customerID == "" {
		return "", errors.New("billing: the customer ID is empty")
	}
	return s.link(ctx, "/v1/billing_portal/sessions", url.Values{"customer": {customerID}, "return_url": {returnURL}})
}

func (s *Stripe) link(ctx context.Context, path string, form url.Values) (string, error) {
	var session struct{ URL string }
	err := s.api.call(ctx, "POST", path, "application/x-www-form-urlencoded", []byte(form.Encode()), &session)
	if err == nil && session.URL == "" {
		err = errors.New("stripe: " + path + ": the response has no url")
	}
	return session.URL, err
}

// Subscription implements Provider.
func (s *Stripe) Subscription(ctx context.Context, id string) (Subscription, error) {
	asOf := s.now()
	var got struct {
		ID, Customer, Status string
		Metadata             map[string]string
		CancelAtPeriodEnd    bool  `json:"cancel_at_period_end"`
		CancelAt             int64 `json:"cancel_at"`
		Items                struct {
			Data []struct {
				Price            struct{ ID string }
				Quantity         int
				CurrentPeriodEnd int64 `json:"current_period_end"`
			}
		}
	}
	if err := s.api.call(ctx, "GET", "/v1/subscriptions/"+url.PathEscape(id), "", nil, &got); err != nil {
		return Subscription{}, err
	}
	sub := Subscription{ID: got.ID, CustomerID: got.Customer, Reference: got.Metadata["reference"], AsOf: asOf,
		Cancels: got.CancelAtPeriodEnd || got.CancelAt != 0}
	if len(got.Items.Data) > 0 {
		item := got.Items.Data[0]
		sub.Price, sub.Quantity = item.Price.ID, item.Quantity
		sub.PeriodEnd = time.Unix(item.CurrentPeriodEnd, 0)
	}
	if got.CancelAt != 0 {
		sub.PeriodEnd = time.Unix(got.CancelAt, 0)
	}
	switch got.Status {
	case "active":
		sub.Status = Active
	case "trialing":
		sub.Status = Trialing
	case "past_due":
		sub.Status = PastDue
	case "canceled", "incomplete_expired":
		sub.Status = Ended
	default: // incomplete, unpaid, paused
		sub.Status = Suspended
	}
	return sub, nil
}

// Returned implements Provider.
func (s *Stripe) Returned(r *http.Request) (string, error) {
	id := r.URL.Query().Get("session_id")
	if !strings.HasPrefix(id, "cs_") {
		return "", nil
	}
	var session struct{ Subscription string }
	err := s.api.call(r.Context(), "GET", "/v1/checkout/sessions/"+url.PathEscape(id), "", nil, &session)
	return session.Subscription, err
}

// Event implements Provider.
func (s *Stripe) Event(header http.Header, body []byte) (string, error) {
	var stamp string
	var signatures []string
	for part := range strings.SplitSeq(header.Get("Stripe-Signature"), ",") {
		switch key, value, _ := strings.Cut(strings.TrimSpace(part), "="); key {
		case "t":
			stamp = value
		case "v1":
			signatures = append(signatures, value)
		}
	}
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	valid := false
	for _, signature := range signatures {
		got, err := hex.DecodeString(signature)
		valid = valid || err == nil && hmac.Equal(got, want)
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if !valid || err != nil || !fresh(seconds, s.now()) {
		return "", ErrSignature
	}
	// A thin event has only a related object.
	type object struct{ ID string }
	var event struct {
		Data    struct{ Object object }
		Related object `json:"related_object"`
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return "", err
	}
	for _, id := range []string{event.Data.Object.ID, event.Related.ID} {
		if strings.HasPrefix(id, "sub_") {
			return id, nil
		}
	}
	return "", nil
}
