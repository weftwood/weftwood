// Package billing sells subscriptions through Stripe or Dodo Payments: hosted
// checkout, the customer portal and verified webhooks, without an SDK. It never
// sees card data.
package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Provider is a payment provider: Stripe, Dodo or Test.
type Provider interface {
	// Checkout returns the address of a page where the customer pays.
	Checkout(ctx context.Context, opts CheckoutOptions) (url string, err error)

	// Portal returns the address of a page where the customer changes the
	// card, cancels or downloads invoices. A link back leads to returnURL.
	Portal(ctx context.Context, customerID, returnURL string) (url string, err error)

	// Subscription asks the provider for the current state.
	Subscription(ctx context.Context, id string) (Subscription, error)

	// Returned gives the ID of the subscription that a customer who comes back
	// from Checkout to SuccessURL has bought, or "". Anyone can write such an
	// address, so compare the subscription's Reference with the customer.
	Returned(r *http.Request) (subscriptionID string, err error)

	// Event checks that a webhook request comes from the provider, and gives the
	// ID of the subscription that it is about, or "". Webhook calls it.
	Event(header http.Header, body []byte) (subscriptionID string, err error)
}

// CheckoutOptions is what a customer buys.
type CheckoutOptions struct {
	// Price is the ID of a recurring price at Stripe (price_...) or of a
	// subscription product at Dodo Payments (pdt_...).
	Price string
	// Quantity is the number of seats, 1 by default.
	Quantity int
	// Reference is your own ID of who buys, such as a team. The subscription
	// keeps it.
	Reference string
	// CustomerID is the Subscription.CustomerID of an earlier subscription of
	// the same buyer. Without one, the provider creates a customer.
	CustomerID string
	// Email fills in the form of a new customer.
	Email string
	// TrialDays is the length of a free trial. Zero leaves it to the provider's
	// settings.
	TrialDays int
	// SuccessURL and CancelURL are pages of the app, starting with https://.
	SuccessURL, CancelURL string
}

// Status says how a subscription is doing, in the same words for each provider.
type Status string

const (
	Active    Status = "active"
	Trialing  Status = "trialing"  // Dodo Payments reports active instead
	PastDue   Status = "past_due"  // a payment failed, and the provider tries again
	Suspended Status = "suspended" // unpaid or paused; the portal can bring it back
	Ended     Status = "ended"     // a new one needs a new checkout
)

// Subscription is the state of a subscription at the provider.
type Subscription struct {
	ID         string
	CustomerID string
	Reference  string // from CheckoutOptions, or "" if it was not made by Checkout
	Price      string
	Quantity   int
	Status     Status
	PeriodEnd  time.Time // the next payment, or the end if Cancels
	Cancels    bool      // the customer cancelled, and it ends later

	// AsOf is when the provider was asked. Webhooks can overlap, so store a
	// subscription only if its AsOf is later than that of the stored one.
	AsOf time.Time
}

// Paid reports whether the customer may use what they bought. It includes trials
// and customers whose last payment failed while the provider tries again.
func (s Subscription) Paid() bool { return s.Status.Paid() }

// Paid is Subscription.Paid.
func (s Status) Paid() bool { return s == Active || s == Trialing || s == PastDue }

var (
	// ErrSignature means that a webhook request does not come from the provider,
	// or that the webhook secret is wrong.
	ErrSignature = errors.New("the signature is not valid")
	// ErrNotFound means that the provider does not know an ID. IDs of test mode
	// do not exist in live mode.
	ErrNotFound = errors.New("not found")
)

const (
	maxEvent  = 1 << 20
	tolerance = 5 * time.Minute
)

// Webhook handles the provider's webhook requests. For each event about a
// subscription, it asks the provider for the current state and passes that to
// store. Events can arrive late, twice and in any order, so what an event says
// is not used. If store returns an error, the provider sends the event again.
//
// The request must reach the handler with its body unchanged.
func Webhook(p Provider, store func(context.Context, Subscription) error, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		fail := func(status int, err error) {
			log.WarnContext(r.Context(), "billing webhook failed", "status", status, "error", err)
			http.Error(w, http.StatusText(status), status)
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEvent))
		if err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		id, err := p.Event(r.Header, body)
		if err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		if id != "" {
			s, err := p.Subscription(r.Context(), id)
			if err == nil {
				err = store(r.Context(), s)
			}
			if err != nil {
				fail(http.StatusInternalServerError, fmt.Errorf("subscription %s: %w", id, err))
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (o CheckoutOptions) check() error {
	switch {
	case o.Price == "":
		return errors.New("billing: CheckoutOptions.Price is empty")
	case o.Reference == "":
		return errors.New("billing: CheckoutOptions.Reference is empty")
	case o.SuccessURL == "" || o.CancelURL == "":
		return errors.New("billing: CheckoutOptions.SuccessURL and CancelURL are required")
	case o.Quantity < 0 || o.TrialDays < 0:
		return errors.New("billing: CheckoutOptions.Quantity and TrialDays cannot be negative")
	}
	return nil
}

// api calls a provider's JSON API.
type api struct {
	name, base string
	header     http.Header
	client     *http.Client
}

func newAPI(name, base string, client *http.Client) api {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return api{name, strings.TrimSuffix(base, "/"), http.Header{}, client}
}

func (a api) call(ctx context.Context, method, path, contentType string, body []byte, result any) error {
	fail := func(err error) error { return fmt.Errorf("%s: %s %s: %w", a.name, method, path, err) }
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(body))
	if err != nil {
		return fail(err)
	}
	req.Header = a.header.Clone()
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fail(err)
	}
	if res.StatusCode == http.StatusNotFound {
		return fail(ErrNotFound)
	}
	if res.StatusCode/100 != 2 {
		// Stripe nests what Dodo Payments has at the top.
		var problem struct {
			Message string
			Error   json.RawMessage
		}
		_ = json.Unmarshal(data, &problem)
		if problem.Message == "" {
			_ = json.Unmarshal(problem.Error, &problem)
		}
		return fail(fmt.Errorf("%s: %s", res.Status, problem.Message))
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fail(err)
	}
	return nil
}

func fresh(seconds int64, now time.Time) bool {
	return now.Sub(time.Unix(seconds, 0)).Abs() <= tolerance
}
