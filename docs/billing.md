# Billing

The `billing` package sells subscriptions through [Stripe](https://stripe.com) or
[Dodo Payments](https://dodopayments.com). Customers pay on the provider's
page, so your app never sees a card. There is no SDK to install.

For development there is a third provider, `billing.NewTest`, that needs no
account and moves no money.

`weft new -saas` creates an app with all of this in place: plans, a billing page,
the webhook and tests.

## Set up

```go
var pay billing.Provider
var err error
switch {
case os.Getenv("STRIPE_KEY") != "":
    pay, err = billing.NewStripe(billing.StripeOptions{
        Key:           os.Getenv("STRIPE_KEY"),
        WebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
    })
case os.Getenv("DODO_KEY") != "":
    pay, err = billing.NewDodo(billing.DodoOptions{
        Key:           os.Getenv("DODO_KEY"),
        WebhookSecret: os.Getenv("DODO_WEBHOOK_SECRET"),
        Live:          os.Getenv("DODO_LIVE") == "true",
    })
default:
    test, testErr := billing.NewTest(baseURL, saveSubscription)
    mux.Handle(billing.TestPath, test)
    pay, err = test, testErr
}
mux.Handle("POST /webhooks/billing", billing.Webhook(pay, saveSubscription, nil))
```

`NewTest` returns an error unless `baseURL` is on your own computer, so a server
without keys can't give everything away.

At the provider:

1. Create a product with a recurring price. Its ID (`price_...` at Stripe,
   `pdt_...` at Dodo Payments) goes into `CheckoutOptions.Price`.
2. Add a webhook endpoint for `https://example.com/webhooks/billing` with all
   subscription events: `customer.subscription.*` at Stripe, `subscription.*` at
   Dodo Payments.
3. Stripe only: save the settings of the
   [customer portal](https://dashboard.stripe.com/settings/billing/portal) once.

Test mode and live mode have separate keys, products and webhook secrets.

## Sell

Send the customer to the checkout from a form action:

```go
link, err := pay.Checkout(r.Context(), billing.CheckoutOptions{
    Price:      "price_123",
    Reference:  team.ID, // comes back with the subscription
    Email:      user.Email,
    SuccessURL: baseURL + "/billing",
    CancelURL:  baseURL + "/billing",
})
if err != nil {
    return err
}
return route.Redirect(link, http.StatusSeeOther)
```

A page's Content-Security-Policy with `form-action 'self'` stops a form that ends
at another site. Allow the provider: `form-action 'self' https://checkout.stripe.com
https://billing.stripe.com`, or `https://*.dodopayments.com`.

`Portal` returns the page where a customer changes the card, cancels or gets
invoices. It takes the `CustomerID` of the subscription.

## Store the subscription

`Webhook` checks the signature, asks the provider for the subscription's current
state, and passes that to your function:

```go
var saveSQL = query.NewCommand(`
    UPDATE teams SET subscription_id = $1, customer_id = $2, price = $3, status = $4, period_end = $5, billing_as_of = $6
    WHERE id = $7 AND billing_as_of <= $6
        AND (subscription_id = $1 OR $4 <> 'ended')`)

func saveSubscription(ctx context.Context, s billing.Subscription) error {
    _, err := saveSQL.Run(ctx, db, s.ID, s.CustomerID, s.Price, string(s.Status), s.PeriodEnd, s.AsOf, s.Reference)
    return err
}
```

- Events arrive late, twice and in any order. The function gets the state of this
  moment, not of the event, so running it again does no harm.
- Two events can be handled at once. The condition on `AsOf` keeps the newer
  state.
- A customer can buy again after a subscription ended. The last condition keeps a
  late event about the old one from ending the new one.
- If the function returns an error, the provider sends the event again later.
- `Reference` is empty for a subscription that was not made by `Checkout`, such as
  one you add in the provider's dashboard.

A customer who comes back from the checkout can be faster than the webhook. Look
the subscription up on that page:

```go
if id, err := pay.Returned(r); err == nil && id != "" {
    s, err := pay.Subscription(r.Context(), id)
    if err == nil {
        err = saveSubscription(r.Context(), s)
    }
}
```

Anyone can write such an address, with someone else's subscription in it. That does
no harm here, because `saveSubscription` stores it for its own `Reference`, not for
the visitor.

## Who may use what

`s.Status.Paid()` is true for these states:

| Status | Meaning | Paid |
| --- | --- | --- |
| `Active` | Paid. With `Cancels`, it ends at `PeriodEnd`. | yes |
| `Trialing` | In a free trial. Dodo Payments reports `Active`. | yes |
| `PastDue` | A payment failed, and the provider tries again. Ask for another card. | yes |
| `Suspended` | Unpaid or paused. The portal can bring it back. | no |
| `Ended` | Over. A new one needs a new checkout. | no |

Read the state from your database on each request. Don't ask the provider.

A customer with two open checkout pages can buy twice. Hide the button for paying
customers, and at Stripe turn on
[one subscription per customer](https://docs.stripe.com/payments/checkout/limit-subscriptions).

## Test webhooks

With Stripe's command line tool, events from test mode reach your computer:

```sh
stripe listen --forward-to 127.0.0.1:3000/webhooks/billing
```

It prints the `whsec_...` secret to use. In your own tests, use `billing.NewTest`:
its `Set` changes a subscription as the provider would.
