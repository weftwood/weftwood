package labels

import (
	"math"
	"strconv"
	"strings"
)

const perEuro = 100

// Cents rounds an amount in euros.
//
//weft:shared
func Cents(euros float64) int64 { return int64(math.Round(euros * perEuro)) }

// Format writes cents as 1.05 with a unit.
//
//weft:shared
func Format(cents int64, unit string) string {
	sign, rest := "", cents
	if cents < 0 {
		sign, rest = "-", -cents
	}
	digits := strconv.Itoa(int(rest % perEuro))
	if len(digits) == 1 {
		digits = "0" + digits
	}
	return sign + strconv.Itoa(int(rest/perEuro)) + "." + digits + " " + unit
}

// Fold prepares a text for a search.
//
//weft:shared
func Fold(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Matches reports whether text contains every search, which Fold returned.
//
//weft:shared
func Matches(text, search string) bool { return strings.Contains(Fold(text), search) }
