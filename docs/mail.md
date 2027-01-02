# Mail

Write an email as a `.weft` component, send it by SMTP, and read it in the
browser while developing. The `mail` package uses the Go standard library only.

## Quick start

```sh
weft add email
weft gen
```

This copies `emails/layout.weft`, `emails/button.weft` and a sample,
`emails/welcome.weft`. They are yours to edit. `weft diff` and `weft update`
work as for the [UI kit](ui.md).

```go
sender, err := mail.NewSMTP(mail.SMTPOptions{
    Addr:     os.Getenv("SMTP_ADDR"), // smtp.example.com:587
    Username: os.Getenv("SMTP_USERNAME"),
    Password: os.Getenv("SMTP_PASSWORD"),
    From:     mail.Address{Name: "Acme", Address: "hello@example.com"},
})

msg, err := mail.New(emails.Welcome, emails.WelcomeProps{Name: user.Name, URL: baseURL + "/start"})
if err != nil {
    return err
}
msg.To = []mail.Address{{Name: user.Name, Address: user.Email}}
err = sender.Send(ctx, msg)
```

`mail.New` takes the subject from the component's `<title>` and writes the
plain text alternative from its content. Change `msg.Subject` or `msg.Text` if
you want something else. Props are checked by the Go compiler.

## Development inbox

Under `weft dev`, SMTP sends nothing. Messages go to
`http://127.0.0.1:3000/__weft/mail`, and the terminal prints a link for each.
A message page shows the HTML in a sandboxed frame, the plain text, Bcc
recipients, attachments and the source as a mail server would receive it.

The SMTP options may stay empty there. An invalid message fails as it does in
production. The inbox keeps the newest 200 messages and is deleted when
`weft dev` exits. Production builds do not contain the code that writes to it.

## What an email may contain

`mail.New` returns an error for markup that mail clients drop or break:

- scripts, forms and their controls, frames, SVG, audio, video, external
  stylesheets, islands, and `on…` attributes
- a relative link or image URL, since an email has no page to resolve it
  against, and a URL the sanitizer replaced. `cid:` works for
  [images in the message](#images-in-the-message)
- markup that is not well formed, which only handwritten components can produce

Use tables with `role="presentation"` for layout and static `style` attributes
for styling, as the copied layout does. Some clients ignore `<style>`, so keep
it for extras such as dark mode.

## Plain text

| HTML | Text |
| --- | --- |
| Paragraphs, headings, lists, tables | A blank line around them |
| `<a href="https://example.com">Docs</a>` | `Docs (https://example.com)` |
| A link whose text is its URL or address | Printed once |
| `<ul>`, `<ol>` | `- item`, `1. item` |
| `<img>` | Its `alt` text |
| `<table>` | One line per row, cells joined with a vertical bar |
| `<table role="presentation">` | Each cell on its own |
| `hidden` or an inline `display: none` | Left out |

## SMTP

| Option | Meaning |
| --- | --- |
| `Addr` | `host:port`. Required. |
| `Username`, `Password` | PLAIN login. Set both or neither. |
| `From` | Used for messages without their own `From`. |
| `TLS` | `TLSAuto` uses TLS from the start on port 465 and requires STARTTLS on every other port. `TLSImplicit` and `TLSStartTLS` force one of them. `TLSNone` is for a local relay and refuses credentials. |
| `TLSConfig` | Optional. TLS 1.2 is the minimum either way. |
| `LocalName` | The name sent with EHLO. |
| `Timeout` | For one whole send. 30 seconds by default. |
| `MaxIdle` | How many connections stay open for the next messages. By default none does. |
| `IdleTimeout` | How long a connection may be unused and still be used again. 30 seconds by default. |

A server that does not offer STARTTLS gets neither the credentials nor the
message. If it refuses one recipient, nobody gets the message. Cancelling the
context stops a send that is waiting on the network.

Logging in for each message is slow if you send many. With `MaxIdle: 2`, two connections stay
open and the next messages use them. If the server has closed one in the meantime, `Send`
connects again. Call `sender.Close()` when the app stops, after the jobs that send mail.

Send mail from a [background job](jobs.md) to retry failures without making the
user wait.

`mail.IsPermanent(err)` is true when sending the same message again cannot
work: the message is invalid or the server refused it with a 5xx reply.
Network, login and 4xx failures are worth a retry. If the connection breaks
while the server confirms a message, it may have been accepted, so a retry can
deliver it twice. Set `msg.ID` once and reuse it, which lets many systems spot
the duplicate.

Anything with `Send(context.Context, *mail.Message) error` is a `mail.Sender`,
so a provider's HTTP API can stand in for SMTP.

## Tests

```go
var sent mail.Recorder
signUp(ctx, &sent, "ada@example.com")
if got := sent.Messages(); len(got) != 1 || got[0].Subject != "Welcome, Ada" {
    t.Fatalf("sent %v", got)
}
```

`Recorder` applies the same checks as SMTP and keeps copies of the messages.

## Security

- Build links from a configured base URL, never from `r.Host`. An attacker
  controls that header and could point a password reset link at their own site.
- Send one message per person. Everyone in `To` and `Cc` sees the others. Bcc
  recipients never appear in the message.
- User text is safe in components, subjects and names. A line break in a header
  or an address is an error, so nobody can add recipients through a form field.
- Errors leave out passwords, link targets, subjects and bodies. A server's
  reply is included and may name the recipient.

## Images in the message

Most emails link to an image on a server. To send the image itself, attach it with a
`ContentID`, and use this ID in the component: `<img src="cid:logo" alt="Acme">`.

```go
m, err := mail.New(emails.Welcome, props)
if err != nil {
    return err
}
m.Attachments = append(m.Attachments, mail.Attachment{
    Name: "logo.png", ContentType: "image/png", Data: logo, ContentID: "logo",
})
```

An ID has ASCII letters, digits and signs such as `-`, `.` and `@`. `Send` returns an error
if an image has no attachment with exactly its ID. The development inbox shows these images
in its preview, and lists every file that the preview does not show as an attachment.

## Limits

- No CSS inliner. Write inline styles.
- No DKIM signing. Your provider signs, and your domain needs the SPF and DKIM
  records it asks for.
- One message at a time per connection. For bulk mail use a provider's API.
- ASCII email addresses only. Names and subjects can use any script.
- `Send` blocks until the server answers, which can take seconds.
