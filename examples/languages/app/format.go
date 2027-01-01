package app

import (
	"fmt"
	"strconv"
	"time"

	ui "github.com/weftwood/weftwood/examples/languages/components"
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
