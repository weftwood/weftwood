# An app in several languages

This guide builds a small app in English and German: a list of events, a page for each of
them, and a form. It uses Go's standard library and no message files. The finished app is in
[examples/languages](../examples/languages).

To build it yourself, start with a new app and remove its example pages:

```sh
go install github.com/weftwood/weftwood/cmd/weft@latest
weft new languages
cd languages
rm -r app/messages app/messages.go app/page.weft main_test.go
go tool weft add alert date-picker dialog
```

The files use each other, so the app compiles when you have all of them. Each section
below has its files in full.

## The language is in the address

| Address | Page |
| --- | --- |
| `/` | sends people to `/en` or `/de` |
| `/en`, `/de` | the list |
| `/en/events/park-concert`, `/de/events/park-concert` | one event |

So a link shows the same page to everyone who gets it, and search engines and
[caches](caching.md) see two pages instead of one that changes.

A cookie alone is enough for pages behind a login, such as `/settings`: search engines never
see them, and people do not share them. The function `langOf` [below](#the-start-page) works
for such pages too.

## Only known languages

The pages are in `app/[lang]/`. `[lang]` takes any word, so without a check `/fr` and
`/favicon.ico` would be pages in no language. Create `app/[lang]/layout.weft`. Its `load` runs
before every page and every form below it, and answers 404 for other words:

```weft
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct{ Path string }

func load(r *http.Request, p Params) (Data, error) {
	if _, ok := ParseLang(p.Lang); !ok {
		return Data{}, route.NotFound()
	}
	return Data{Path: r.URL.EscapedPath()}, nil
}

// Every page below names itself in all languages.
func metadata(_ Params, data Data) route.Metadata {
	var all []route.Alternate
	for _, lang := range Languages {
		all = append(all, route.Alternate{URL: lang.In(data.Path), Lang: string(lang)})
	}
	return route.Metadata{Alternates: all}
}

component Layout() {
	{children}
}
```

`metadata` is for [search engines](#search-engines).

`[lang]` also matches the first part of other routes. A route such as
`app/images/[id]/[width]` conflicts with `app/[lang]/events/[id]`, because both match
`/images/events/7`. `weft gen` reports it as WEFT0018. Rename or move one of them, for example
to `app/images/[id]/size/[width]`.

## The texts

All texts are in one Go struct, with a value for each language. A misspelled name does not
compile. Create `app/texts.go`. It starts with the languages and the struct:

```go
package app

import (
	"fmt"
	"time"

	"github.com/weftwood/weftwood/route"
)

// Lang is a language of the app, as it is written in the address.
type Lang string

const (
	English Lang = "en"
	German  Lang = "de"
)

// Languages lists all of them.
var Languages = []Lang{English, German}

// ParseLang returns the language that s names exactly.
func ParseLang(s string) (Lang, bool) {
	_, ok := texts[Lang(s)]
	return Lang(s), ok
}

// T returns the texts in this language.
func (l Lang) T() *Texts { return texts[l] }

// Texts has every text of the app.
type Texts struct {
	Language, App, About string

	Events, Back, Book, Booking, Name, Seats, Remind string
	Free                                             func(n int) string
	Booked                                           func(name string, n int) string

	Terms, TermsText, Close string

	Missing, MissingText, Broken, BrokenText, Home, NotSent string

	Problem func(p route.FormProblem) string
	Date    func(day time.Time) string
	Price   func(cents int) string
}
```

A text with a number in it is a function, because languages have different plurals. The
English texts come next in the same file:

```go
var texts = map[Lang]*Texts{
	English: {
		Language: "English",
		App:      "Town events",
		About:    "Walks, workshops and concerts in our town.",

		Events:  "Events",
		Back:    "All events",
		Book:    "Book",
		Booking: "Book your seats",
		Name:    "Name",
		Seats:   "Seats",
		Remind:  "Remind me on (optional)",
		Free: func(n int) string {
			if n == 1 {
				return "1 seat left"
			}
			return fmt.Sprintf("%d seats left", n)
		},
		Booked: func(name string, n int) string {
			if n == 1 {
				return "Thank you, " + name + ". Your seat is booked."
			}
			return fmt.Sprintf("Thank you, %s. Your %d seats are booked.", name, n)
		},

		Terms:     "Can I cancel?",
		TermsText: "Yes, until the day before. You get all your money back.",
		Close:     "Close",

		Missing:     "Page not found",
		MissingText: "The address may be wrong, or the page has moved.",
		Broken:      "Something went wrong",
		BrokenText:  "Please try again.",
		Home:        "Go to the events",
		NotSent:     "This may not have been sent. Please try again.",

		Problem: func(p route.FormProblem) string { return p.Message },
		Date:    func(day time.Time) string { return day.Format("Monday, January 2, 2006") },
		Price:   func(cents int) string { return "€" + decimal(cents, ",", ".") },
	},
```

Then the German ones:

```go
	German: {
		Language: "Deutsch",
		App:      "Was ist los",
		About:    "Wanderungen, Kurse und Konzerte in unserer Stadt.",

		Events:  "Veranstaltungen",
		Back:    "Alle Veranstaltungen",
		Book:    "Buchen",
		Booking: "Plätze buchen",
		Name:    "Name",
		Seats:   "Plätze",
		Remind:  "Erinnere mich am (freiwillig)",
		Free: func(n int) string {
			if n == 1 {
				return "Noch 1 Platz"
			}
			return fmt.Sprintf("Noch %d Plätze", n)
		},
		Booked: func(name string, n int) string {
			if n == 1 {
				return "Danke, " + name + ". Dein Platz ist gebucht."
			}
			return fmt.Sprintf("Danke, %s. Deine %d Plätze sind gebucht.", name, n)
		},

		Terms:     "Kann ich absagen?",
		TermsText: "Ja, bis zum Tag davor. Du bekommst dein ganzes Geld zurück.",
		Close:     "Schließen",

		Missing:     "Seite nicht gefunden",
		MissingText: "Vielleicht ist die Adresse falsch, oder die Seite ist umgezogen.",
		Broken:      "Etwas ist schiefgegangen",
		BrokenText:  "Bitte versuche es noch einmal.",
		Home:        "Zu den Veranstaltungen",
		NotSent:     "Das wurde vielleicht nicht gesendet. Bitte versuche es noch einmal.",

		Problem: germanProblem,
		Date:    germanDate,
		Price:   func(cents int) string { return decimal(cents, ".", ",") + "\u00a0€" },
	},
}
```

`Problem` is for [forms](#forms), `Date` and `Price` for [dates and numbers](#dates-and-numbers).

Go accepts a struct with missing fields, so a test looks for them. It is
`app/texts_test.go`:

```go
package app

import (
	"reflect"
	"testing"
)

func TestTextsAreComplete(t *testing.T) {
	for _, lang := range Languages {
		if lang.T() == nil {
			t.Errorf("%s has no texts", lang)
			continue
		}
		texts := reflect.ValueOf(*lang.T())
		for i := range texts.NumField() {
			if texts.Field(i).IsZero() {
				t.Errorf("%s has no %s", lang, texts.Type().Field(i).Name)
			}
		}
	}
}
```

Texts that people write, such as the name of an event, belong with the data. Here they are in
`app/events.go`. A real app has them in its database:

```go
package app

import "time"

// Event is something to book. A real app has these in its database.
type Event struct {
	ID          string
	Name        map[Lang]string
	Day         time.Time
	Cents, Free int
}

var events = []Event{
	{"lantern-walk", map[Lang]string{English: "Lantern walk", German: "Laternenwanderung"}, time.Date(2027, 3, 12, 0, 0, 0, 0, time.UTC), 450, 24},
	{"bread-workshop", map[Lang]string{English: "Bread workshop", German: "Brotbackkurs"}, time.Date(2027, 5, 8, 0, 0, 0, 0, time.UTC), 3900, 1},
	{"park-concert", map[Lang]string{English: "Concert in the park", German: "Konzert im Park"}, time.Date(2027, 7, 17, 0, 0, 0, 0, time.UTC), 1250, 180},
}

func findEvent(id string) (Event, bool) {
	for _, event := range events {
		if event.ID == id {
			return event, true
		}
	}
	return Event{}, false
}
```

A page takes the texts from its loader. This is the list, `app/[lang]/page.weft`:

```weft
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct {
	Lang   Lang
	T      *Texts
	Events []Event
}

func load(_ *http.Request, p Params) (Data, error) {
	lang := Lang(p.Lang)
	return Data{Lang: lang, T: lang.T(), Events: events}, nil
}

func metadata(_ Params, data Data) route.Metadata {
	return route.Metadata{Title: data.T.Events + " – " + data.T.App}
}

component Page(data Data) {
	<div class="grid gap-2">
		<h1 class="text-3xl font-semibold tracking-tight text-balance">{data.T.Events}</h1>
		<p class="text-pretty text-ui-muted-foreground">{data.T.About}</p>
	</div>
	<ul class="divide-y divide-ui-border border-y border-ui-border">
		for _, event := range data.Events {
			<li class="flex flex-wrap items-baseline justify-between gap-x-6 gap-y-1 py-4">
				<div>
					<a class="font-medium hover:underline" href={Path.ByLangEventsByID(string(data.Lang), event.ID)}>{event.Name[data.Lang]}</a>
					<p class="text-sm text-ui-muted-foreground">{data.T.Date(event.Day)}</p>
				</div>
				<p class="text-sm tabular-nums text-ui-muted-foreground">{data.T.Price(event.Cents)} · {data.T.Free(event.Free)}</p>
			</li>
		}
	</ul>
}
```

The layout has checked `p.Lang` already, so `Lang(p.Lang)` is always a known language.

## The start page

`/` has no language, so it sends people to one: the one that they chose before, or else the
first that their browser asks for, or else English. Create `app/lang.go`:

```go
package app

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/route"
)

const langCookie = "lang"

// langOf is the language in the address. Without one, as on the start page, it is the one
// that people chose before, or else the one that their browser asks for.
func langOf(r *http.Request) Lang {
	first, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if lang, ok := ParseLang(first); ok {
		return lang
	}
	if cookie, err := r.Cookie(langCookie); err == nil {
		if lang, ok := ParseLang(cookie.Value); ok {
			return lang
		}
	}
	return preferred(r.Header.Get("Accept-Language"))
}

// preferred reads a header such as "de-AT,de;q=0.9,en;q=0.5". The highest q wins, and the
// first one of equals. q=0 means "not this one".
func preferred(header string) Lang {
	best, bestQ := English, 0.0
	for part := range strings.SplitSeq(strings.ToLower(header), ",") {
		tag, weight, weighted := strings.Cut(part, ";")
		base, _, _ := strings.Cut(strings.TrimSpace(tag), "-")
		lang, ok := ParseLang(base)
		if !ok {
			continue
		}
		q := 1.0
		if weighted {
			value, _ := strings.CutPrefix(strings.TrimSpace(weight), "q=")
			q, _ = strconv.ParseFloat(value, 64) // 0 if it is not a number
		}
		if q > bestQ && q <= 1 {
			best, bestQ = lang, q
		}
	}
	return best
}

// In is the address of the same page in this language. Without a language in it, it stays.
func (l Lang) In(path string) string {
	first, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if _, ok := ParseLang(first); !ok {
		return path
	}
	return strings.TrimSuffix(Path.ByLang(string(l))+"/"+rest, "/")
}
```

Browsers send their languages in `Accept-Language`, each with a weight `q`. `de-AT`, the German
of Austria, counts as `de`.

Then create `app/route.weft`:

```weft
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

func GET(_ http.ResponseWriter, r *http.Request, _ Params) error {
	return route.Redirect(Path.ByLang(string(langOf(r))), http.StatusFound)
}
```

The answer is different for each visitor, so no shared cache may store it. Redirects are
`no-store` [by default](caching.md#safe-defaults), so there is nothing to add, and no `Vary` is
needed. Use 302 and not 301, which browsers keep for good.

If you show a page at `/` instead of a redirect, keep the default `private, no-cache` for it, and
never use `route.Public` there. The pages below `/en` and `/de` are the same for everyone, so
they could use it, as long as they show nothing personal.

## The language of the document

Screen readers and translation tools read `<html lang>`. It is in the root layout, which is
above `[lang]` and has no `p.Lang`. `langOf` takes the language from the address instead. Replace
`app/layout.weft`:

```weft
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
)

type Data struct {
	Lang Lang
	T    *Texts
}

func load(r *http.Request, _ Params) (Data, error) {
	lang := langOf(r)
	return Data{Lang: lang, T: lang.T()}, nil
}

func metadata(_ Params, data Data) route.Metadata {
	return route.Metadata{
		Title:    data.T.App,
		Meta:     map[string]string{"description": data.T.About},
		Property: map[string]string{"og:site_name": data.T.App},
	}
}

component Layout(data Data, head render.Children) {
	<!doctype html>
	<html lang={string(data.Lang)} data-weft-failed-text={data.T.NotSent}>
		<head>
			<meta charset="utf-8">
			<meta name="viewport" content="width=device-width, initial-scale=1">
			<link rel="icon" href="/icon.svg" type="image/svg+xml">
			{head}
		</head>
		<body class="min-h-screen bg-ui-background font-sans text-ui-foreground antialiased">
			<header class="border-b border-ui-border">
				<div class="mx-auto flex h-14 max-w-2xl items-center justify-between gap-6 px-6 text-sm">
					<a class="font-semibold tracking-tight" href={Path.ByLang(string(data.Lang))}>{data.T.App}</a>
					<form method="post" action={Path.Language()}>
						for _, lang := range Languages {
							if lang != data.Lang {
								<button class="ui-button -me-3.5" data-variant="ghost" name="lang" value={string(lang)} lang={string(lang)}>{lang.T().Language}</button>
							}
						}
					</form>
				</div>
			</header>
			<main class="mx-auto grid max-w-2xl gap-8 px-6 py-12 sm:py-16">{children}</main>
		</body>
	</html>
}
```

The 404 page can be at an address without a language, such as `/fr`. `langOf` then uses the
cookie or the browser. Replace `app/not-found.weft`:

```weft
package app

import (
	"net/http"

	"github.com/weftwood/weftwood/route"
)

type Data struct {
	Lang Lang
	T    *Texts
}

func load(r *http.Request, _ Params) (Data, error) {
	lang := langOf(r)
	return Data{Lang: lang, T: lang.T()}, nil
}

func metadata(_ Params, data Data) route.Metadata { return route.Metadata{Title: data.T.Missing} }

component NotFound(data Data) {
	<div class="grid justify-items-start gap-2">
		<h1 class="text-3xl font-semibold tracking-tight text-balance">{data.T.Missing}</h1>
		<p class="text-ui-muted-foreground">{data.T.MissingText}</p>
		<a class="ui-button mt-4" data-variant="outline" href={Path.ByLang(string(data.Lang))}>{data.T.Home}</a>
	</div>
}
```

Do the same in `app/error.weft`, with `component Error` and the texts `Broken` and `BrokenText`.

## The switch

The button in the header sends a form to `app/language/route.weft`, which remembers the
language and leads back to the same page:

```weft
package app

import (
	"net/http"
	"net/url"

	"github.com/weftwood/weftwood/route"
)

// POST remembers the language and leads to the page that people were on, in that language.
func POST(_ http.ResponseWriter, r *http.Request, _ Params) error {
	lang, ok := ParseLang(r.PostFormValue("lang"))
	if !ok {
		return route.Status(http.StatusBadRequest)
	}
	route.SetCookie(r, &http.Cookie{
		Name: langCookie, Value: string(lang), Path: "/", MaxAge: 365 * 24 * 60 * 60,
		HttpOnly: true, Secure: route.IsHTTPS(r), SameSite: http.SameSiteLaxMode,
	})
	target := Path.ByLang(string(lang))
	if from, err := url.Parse(r.Referer()); err == nil && from.Host == r.Host {
		same := lang.In(from.EscapedPath())
		if from.RawQuery != "" {
			same += "?" + from.RawQuery
		}
		if path, ok := route.LocalPath(same); ok {
			target = path
		}
	}
	return route.Redirect(target, http.StatusSeeOther)
}
```

- **It is a form, not a link.** [Enhanced navigation](navigation.md#prefetching) loads a link's
  page when the pointer rests on it, so a link that sets a cookie would do it without a click.
- **The address comes from the `Referer`**, not from a hidden field. A field with the address
  would make the header different on every page, and enhanced navigation would replace the header
  after every click. This way it stays, until the language changes.
- **`route.LocalPath`** refuses addresses that lead to another site.

Enhanced navigation needs nothing else. The texts of the root layout are others after the switch,
so the whole body is replaced, with the attributes of `<html>`. The Back button shows the English
page again, all in English: the address decides, not the cookie. The form does not need
`data-weft-nav="off"`.

Text in a half-filled form does not move to the other language.

## Search engines

Search engines want each page to name all its translations, and itself. `metadata` in
`app/[lang]/layout.weft` does it for every page below:

```weft
// Every page below names itself in all languages.
func metadata(_ Params, data Data) route.Metadata {
	var all []route.Alternate
	for _, lang := range Languages {
		all = append(all, route.Alternate{URL: lang.In(data.Path), Lang: string(lang)})
	}
	return route.Metadata{Alternates: all}
}
```

Each page then has these two lines:

```html
<link rel="alternate" href="https://example.com/en/events/park-concert" hreflang="en">
<link rel="alternate" href="https://example.com/de/events/park-concert" hreflang="de">
```

They need full addresses, so set `WEFT_BASE_URL` on your server, as for
[link previews](routing.md#link-previews-and-search-engines). `weft dev` sets it by itself.

This works because both languages use the same words in the address. If a page is missing in one
language, give `Alternates` in the pages instead.

## Forms

The address of the form has the language, so a form with errors comes back in German. The page
of an event, `app/[lang]/events/[id]/page.weft`, has one:

```weft
package app

import (
	"net/http"
	"time"

	"github.com/weftwood/weftwood/route"

	ui "languages/components"
)

type Data struct {
	Lang    Lang
	T       *Texts
	Event   Event
	Message route.FlashMessage
}

func load(r *http.Request, p Params) (Data, error) {
	event, ok := findEvent(p.ID)
	if !ok {
		return Data{}, route.NotFound()
	}
	lang := Lang(p.Lang)
	return Data{Lang: lang, T: lang.T(), Event: event, Message: route.Flashed(r)}, nil
}

func metadata(_ Params, data Data) route.Metadata {
	return route.Metadata{Title: data.Event.Name[data.Lang] + " – " + data.T.App}
}

type Form struct {
	Name   string     `required:"true" maxlength:"60"`
	Seats  int        `required:"true" min:"1" max:"8"`
	Remind *time.Time `type:"date"`
}

func action(r *http.Request, p Params, form Form, errs *route.FormErrors) error {
	event, ok := findEvent(p.ID)
	if !ok {
		return route.NotFound()
	}
	t := Lang(p.Lang).T()
	if form.Seats > event.Free {
		errs.SetField(FormFieldNames().Seats, t.Free(event.Free))
		return nil
	}
	// A real app stores the booking here.
	route.Flash(r, "success", t.Booked(form.Name, form.Seats))
	return nil // back to this page
}

component Page(data Data, form FormState) {
	<div class="grid gap-2">
		<p class="text-sm"><a class="text-ui-muted-foreground hover:text-ui-foreground" href={Path.ByLang(string(data.Lang))}>← {data.T.Back}</a></p>
		<h1 class="text-3xl font-semibold tracking-tight text-balance">{data.Event.Name[data.Lang]}</h1>
		<p class="text-ui-muted-foreground">{data.T.Date(data.Event.Day)} · {data.T.Price(data.Event.Cents)} · {data.T.Free(data.Event.Free)}</p>
	</div>
	if data.Message.Text != "" {
		<ui.Alert Kind={data.Message.Kind}>{data.Message.Text}</ui.Alert>
	}
	<ui.Card>
		<h2 class="mb-4 font-medium">{data.T.Booking}</h2>
		<form class="grid gap-4" method="post" action={form.URL}>
			<div class="grid gap-1.5">
				<ui.Label For={form.Fields.Name.ID()}>{data.T.Name}</ui.Label>
				<ui.Input Field={form.Fields.Name} Autocomplete="name" />
			</div>
			<div class="grid gap-4 sm:grid-cols-2">
				<div class="grid content-start gap-1.5">
					<ui.Label For={form.Fields.Seats.ID()}>{data.T.Seats}</ui.Label>
					<ui.Input Field={form.Fields.Seats} />
				</div>
				<div class="grid content-start gap-1.5">
					<ui.Label For={form.Fields.Remind.ID()}>{data.T.Remind}</ui.Label>
					<ui.DatePicker Field={form.Fields.Remind} Locale={calendars[data.Lang]} />
				</div>
			</div>
			<div><ui.Button Type="submit">{data.T.Book}</ui.Button></div>
		</form>
	</ui.Card>
	<div>
		<ui.Dialog ID="terms" Title={data.T.Terms} Trigger={data.T.Terms} Close={data.T.Close}>
			<p>{data.T.TermsText}</p>
		</ui.Dialog>
	</div>
}
```

Messages of your own, such as the one for too many seats, come from the texts. Those for
`required`, `min` and the other tags are [English](routing.md#error-messages-in-other-words-or-languages)
until you set `FormMessage` in `main.go`:

```go
pages := app.Routes(route.Options{
	Assets:     webassets.Build,
	Styles:     []string{"style"},
	Navigation: true,
	// The public address, such as https://example.com, for link previews.
	BaseURL:     os.Getenv("WEFT_BASE_URL"),
	FormMessage: app.FormMessage,
})
```

It calls `Problem` of the texts. Add it to the end of `app/lang.go`:

```go
// FormMessage words the checks of form fields.
func FormMessage(r *http.Request, p route.FormProblem) string {
	return langOf(r).T().Problem(p)
}
```

And add the German messages to the end of `app/texts.go`:

```go
func germanProblem(p route.FormProblem) string {
	switch p.Rule {
	case "required":
		return "Bitte ausfüllen."
	case "min":
		return "Mindestens " + p.Limit + "."
	case "max":
		return "Höchstens " + p.Limit + "."
	case "maxlength":
		return "Höchstens " + p.Limit + " Zeichen."
	}
	return "Bitte prüfen."
}
```

Most mistakes are found in the browser first, which shows its own messages in the language of the
browser.

## The words of the UI kit

Components with words of their own take them as props, such as `Close` of the Dialog above:

```weft
<ui.Dialog ID="terms" Title={data.T.Terms} Trigger={data.T.Terms} Close={data.T.Close}>
	<p>{data.T.TermsText}</p>
</ui.Dialog>
```

[The UI kit guide](ui.md#words-in-other-languages) lists them. The DatePicker takes a `Locale`,
which is in the next section. The field itself shows a date in the format of the browser.

`data-weft-failed-text` on `<html>` is the text at a form that
[could not be sent](navigation.md#failures-and-fallbacks).

The pages and emails of `weft add auth` and `weft add email` are files of your app. Edit their
texts there, in the same way as those of your own pages.

## Dates and numbers

Go's standard library writes names of months and days in English only. For a few languages, a
small function for each format is enough. Create `app/format.go`:

```go
package app

import (
	"fmt"
	"strconv"
	"time"

	ui "languages/components"
)

// calendars has the words of the date picker. It speaks English without any.
var calendars = map[Lang]ui.DateLocale{
	German: {
		Months:        []string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
		Weekdays:      []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
		Choose:        "Datum wählen",
		PreviousMonth: "Voriger Monat",
		NextMonth:     "Nächster Monat",
	},
}

// germanDate writes a day such as "Samstag, 17. Juli 2027".
func germanDate(day time.Time) string {
	words := calendars[German]
	return fmt.Sprintf("%s, %d. %s %d", words.Weekdays[day.Weekday()], day.Day(), words.Months[day.Month()-1], day.Year())
}

// decimal writes an amount of cents that is not negative: 123450 as 1,234.50 or 1.234,50.
func decimal(cents int, thousands, point string) string {
	whole := strconv.Itoa(cents / 100)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + thousands + whole[i:]
	}
	return fmt.Sprintf("%s%s%02d", whole, point, cents%100)
}
```

For many languages, [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) formats numbers
and knows the plural rules. It does not format dates.

## Test it

Create `main_test.go`:

```go
package main

import (
	"strings"
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestSwitchAndBack(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	page.At("/en")
	page.Click("Concert in the park")
	page.Click("Deutsch")
	page.At("/de/events/park-concert")
	page.See("Was ist los")
	page.See("Konzert im Park")
	page.See("Samstag, 17. Juli 2027")
	if !strings.Contains(page.HTML(), `<html lang="de"`) {
		t.Error("the German page does not say that it is German")
	}

	page.Back()
	page.At("/en/events/park-concert")
	page.See("Town events")
	page.See("Concert in the park")
	if !strings.Contains(page.HTML(), `<html lang="en"`) {
		t.Error("the English page does not say that it is English")
	}

	page.Open("/") // the choice stays
	page.At("/de")
}

func TestBook(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/de/events/park-concert")
	page.SkipBrowserChecks()
	page.Fill("Plätze", "2")
	page.Click("Buchen")
	page.Status(422)
	page.See("Bitte ausfüllen.")

	page.Fill("Name", "Ada")
	page.Click("Buchen")
	page.At("/de/events/park-concert")
	page.See("Danke, Ada. Deine 2 Plätze sind gebucht.")
}
```

```sh
go tool weft check
go tool weft test
```

`go tool weft dev` starts the app at `http://127.0.0.1:3000`.

To add a language, add it to `Languages` and `texts`. The test names each text that is missing.
