package app

import (
	"strings"
	"testing"
	"time"
)

var headers = map[string]Lang{
	"":                            English,
	"*":                           English,
	"fr":                          English,
	"de":                          German,
	"DE-at":                       German,
	"de-AT,en;q=0.5":              German,
	"en;q=0.1,de;q=0.9":           German,
	"en;q=0.9, de;q=0.1":          English,
	"de ; q=0.8 , en ; Q=0.9":     English,
	"de;q=0":                      English,
	"de-AT;q=0,en;q=0.1":          English,
	"fr,de;q=0.2":                 German,
	"en,de":                       English,
	"de,en":                       German,
	"de;q=x":                      English,
	"de;q=NaN":                    English,
	"de;q=5,en;q=0.1":             English,
	"de;q=-1":                     English,
	"den,deutsch":                 English,
	strings.Repeat("x;q=,", 2000): English,
	strings.Repeat("\x00é;-", 2000) + ",de;q=0.3": German,
}

func TestPreferred(t *testing.T) {
	for header, want := range headers {
		if got := preferred(header); got != want {
			t.Errorf("preferred(%.60q) = %s, want %s", header, got, want)
		}
	}
}

func FuzzPreferred(f *testing.F) {
	for header := range headers {
		f.Add(header)
	}
	f.Fuzz(func(t *testing.T, header string) {
		got := preferred(header)
		if _, ok := ParseLang(string(got)); !ok {
			t.Fatalf("preferred(%q) = %q", header, got)
		}
		if got != English && !strings.Contains(strings.ToLower(header), string(got)) {
			t.Fatalf("preferred(%q) = %q, which it does not name", header, got)
		}
	})
}

func TestFormat(t *testing.T) {
	day := time.Date(2027, 7, 17, 0, 0, 0, 0, time.UTC)
	for _, test := range []struct{ got, want string }{
		{English.T().Date(day), "Saturday, July 17, 2027"},
		{German.T().Date(day), "Samstag, 17. Juli 2027"},
		{English.T().Price(5), "€0.05"},
		{English.T().Price(123450), "€1,234.50"},
		{German.T().Price(123456789), "1.234.567,89\u00a0€"},
		{German.T().Price(99999), "999,99\u00a0€"},
		{English.T().Free(1), "1 seat left"},
		{German.T().Free(2), "Noch 2 Plätze"},
	} {
		if test.got != test.want {
			t.Errorf("%q, want %q", test.got, test.want)
		}
	}
}

func TestIn(t *testing.T) {
	for path, want := range map[string]string{
		"/en": "/de", "/en/": "/de", "/en/events/a%2Fb": "/de/events/a%2Fb", "/de/events/x": "/de/events/x",
		"/": "/", "/fr/events/x": "/fr/events/x", "/english": "/english", "//evil.example/en": "//evil.example/en",
	} {
		if got := German.In(path); got != want {
			t.Errorf("In(%q) = %q, want %q", path, got, want)
		}
	}
}
