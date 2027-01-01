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
