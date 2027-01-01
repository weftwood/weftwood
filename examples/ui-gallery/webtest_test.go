package main

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/examples/ui-gallery/components"
	"github.com/weftwood/weftwood/examples/ui-gallery/webassets"
	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/webtest"
)

func TestGallery(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	light := page.Within("section", "Light")

	light.Click("Preview dialog")
	page.Within("dialog").See("Close")
	page.Press("Escape")
	page.DontSee("Close")

	light.See("go install")
	light.DontSee("docker pull")
	light.Click("Docker")
	light.See("docker pull")
	light.DontSee("go install")

	preferences := page.Within("section", "Preferences")
	preferences.Click("About the language")
	page.See("The digest is written in this language.")
	page.Press("Escape")
	page.DontSee("The digest is written in this language.")
	preferences.Fill("Display name", "Ada")
	preferences.Choose("Language", "日本語")

	light.Fill("Assignee", "a")
	page.Press("ArrowDown")
	page.Press("Enter")
	if got := light.Value("Assignee"); got != "Ava" {
		t.Errorf("assignee = %q", got)
	}
	light.Check("Weekly digest")
	if got := light.Value("Weekly digest"); got != "true" {
		t.Errorf("weekly digest = %q", got)
	}
	light.Choose("Plan", "Solo")
	light.Choose("Next plan", "Team")
	light.See("Choose a plan.")
	for group, chosen := range map[string]string{"plan": "Solo", "next-plan": "Team"} {
		if got := light.Within("fieldset:has([name=light-" + group + "])").Value(chosen); got != "true" {
			t.Errorf("%s: %s = %q", group, chosen, got)
		}
	}
	if got := page.Within("fieldset:has([name=dark-plan])").Value("Team"); got != "true" {
		t.Errorf("the plan of the dark section = %q", got)
	}
	page.Within("body > header").Click("Dark")
	if !strings.Contains(page.HTML(), `data-theme="dark"`) {
		t.Error("the page is not dark")
	}
}

func TestOverlays(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	overlays := page.Within("section", "Menus, side panels and toasts")

	// Menu opens, closes with Escape, and submits a native POST action that flashes a toast.
	overlays.DontSee("Turn updates on")
	overlays.Click("Row actions")
	overlays.See("Turn updates on")
	overlays.See("Duplicate")
	page.Press("Escape")
	overlays.DontSee("Turn updates on")

	overlays.Click("Row actions")
	overlays.Click("Duplicate")
	page.See("Entry duplicated.")
	page.Within("dialog[open]").Click("Dismiss")
	page.DontSee("Entry duplicated.")

	// Destructive menu action posts and flashes an error toast.
	overlays = page.Within("section", "Menus, side panels and toasts")
	overlays.Click("Row actions")
	overlays.Click("Delete")
	page.See("Could not delete a protected item.")
	page.Within("dialog[open]").Click("Dismiss")
	page.DontSee("Could not delete a protected item.")

	// Sheet opens as a dialog and closes with Escape and its Close button.
	overlays = page.Within("section", "Menus, side panels and toasts")
	overlays.DontSee("Include archived")
	overlays.Click("Open sheet")
	page.Within("dialog").See("Include archived")
	page.Press("Escape")
	page.DontSee("Include archived")

	overlays.Click("Open sheet")
	page.Within("dialog").Click("Close")
	page.DontSee("Include archived")
}

func TestTableAndDatePickerWebtest(t *testing.T) {
	t.Run("table sorts, pages, and keeps filters", func(t *testing.T) {
		page := webtest.Open(t, newHandler(), "/")
		invoices := page.Within("section", "Invoices")
		invoices.See("INV-1001")
		invoices.DontSee("INV-1006")

		// Jump to page 5 to check both ellipsis gaps: 1 … 4 5 6 … 9.
		page.Open("/?page=5")
		nav := page.Within("nav", "Previous")
		nav.See("1")
		nav.See("4")
		nav.See("5")
		nav.See("6")
		nav.See("9")
		if !strings.Contains(nav.HTML(), `aria-current="page"`) || !strings.Contains(nav.HTML(), `href="?page=5"`) {
			t.Errorf("expected aria-current on page 5:\n%s", nav.HTML())
		}
		if strings.Count(nav.HTML(), `ui-page-gap`) != 2 {
			t.Errorf("expected 2 gaps on page 5:\n%s", nav.HTML())
		}

		// Filter + sort preserves filter and resets page to 1.
		page.Open("/?status=Paid&page=2")
		invoices = page.Within("section", "Invoices")
		invoices.Click("Amount")
		if got := page.URL(); !strings.Contains(got, "status=Paid") || !strings.Contains(got, "sort=amount") || strings.Contains(got, "dir=") || strings.Contains(got, "page=") {
			t.Errorf("URL after sort = %q", got)
		}
		// Clicking the active sort header flips asc -> desc.
		page.Within("section", "Invoices").Click("Amount")
		if got := page.URL(); !strings.Contains(got, "status=Paid") || !strings.Contains(got, "dir=desc") {
			t.Errorf("URL after reverse sort = %q", got)
		}

		// Empty state when no rows match.
		page.Open("/?q=zzzz-no-match")
		page.Within("section", "Invoices").See("No invoices match this filter.")
	})

	t.Run("date picker keyboard math, min/max, and form submission", func(t *testing.T) {
		page := webtest.Open(t, newHandler(), "/?due=2026-01-31")
		schedule := page.Within("section", "Schedule")

		// First click activates the lazy interaction island and opens the calendar.
		schedule.Click("Choose date")
		page.See("January 2026")

		// PageDown from 31 January 2026 clamps to 28 February 2026.
		page.Press("PageDown")
		page.See("February 2026")
		page.Press("Enter")
		if got := schedule.Value("Due date"); got != "2026-02-28" {
			t.Fatalf("after PageDown from Jan 31 = %q, want 2026-02-28", got)
		}

		// Open again, move to March 1 (ArrowRight), Home (Monday Feb 23), End (Sunday Mar 1), Escape keeps Feb 28.
		schedule.Click("Choose date")
		page.Press("ArrowRight")
		page.See("March 2026")
		page.Press("Home")
		page.See("February 2026")
		page.Press("End")
		page.See("March 2026")
		page.Press("Escape")
		if got := schedule.Value("Due date"); got != "2026-02-28" {
			t.Fatalf("after Escape = %q, want 2026-02-28", got)
		}

		// Shift+PageDown moves a year forward to 2027-02-28 (past max 2026-12-31): Enter must not select it.
		schedule.Click("Choose date")
		page.Press("Shift+PageDown")
		page.See("February 2027")
		page.Press("Enter")
		if got := schedule.Value("Due date"); got != "2026-02-28" {
			t.Fatalf("out-of-range max date was chosen: %q", got)
		}
		// Shift+PageUp returns to 2026-02-28, ArrowDown moves +7 days to 2026-03-07, Enter selects it.
		page.Press("Shift+PageUp")
		page.See("February 2026")
		page.Press("ArrowDown")
		page.Press("Enter")
		if got := schedule.Value("Due date"); got != "2026-03-07" {
			t.Fatalf("after Shift+PageUp + ArrowDown = %q, want 2026-03-07", got)
		}
		schedule.Click("Save date")
		page.See("Scheduled for 2026-03-07.")

		// Server validates min/max on 422 when browser checks are skipped.
		page.SkipBrowserChecks()
		schedule = page.Within("section", "Schedule")
		schedule.Fill("Due date", "2025-12-31")
		schedule.Click("Save date")
		page.Status(422)
		page.See("Enter a later date.")
	})

	t.Run("date picker leap years, year change, and custom locale", func(t *testing.T) {
		handler := webassets.Build.Mount(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var buf bytes.Buffer
			buf.WriteString(`<!doctype html><html lang="de"><head><meta charset="utf-8">`)
			buf.WriteString(`<link rel="stylesheet" href="` + webassets.Build.URL("style") + `">`)
			buf.WriteString(`<script type="module" src="` + webassets.Build.URL("weft-route-ed57407ef0415afb") + `"></script>`)
			buf.WriteString(`<script type="module" src="` + webassets.Build.URL("weft-route-start") + `"></script>`)
			buf.WriteString(`</head><body><label for="leap">Datum</label>`)
			field := render.InitialFormField(&render.FormFieldSpec{ID: "leap", Name: "leap", Type: "date"}, r.URL.Query().Get("v"))
			locale := components.DateLocale{
				Months:        []string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
				Weekdays:      []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
				WeekdaysShort: []string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"},
				FirstDay:      7, // Sunday first
				Choose:        "Datum wählen",
				PreviousMonth: "Vorheriger Monat",
				NextMonth:     "Nächster Monat",
			}
			if err := components.DatePicker(&buf, components.DatePickerProps{Field: field, Locale: locale}, render.NoChildren()); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			buf.WriteString(`</body></html>`)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(buf.Bytes())
		}))

		// Leap year: Jan 31, 2024 -> PageDown -> Feb 29, 2024 -> Shift+PageDown -> Feb 28, 2025.
		page := webtest.Open(t, handler, "/?v=2024-01-31")
		page.Click("Datum wählen")
		page.See("Januar 2024")
		if !strings.Contains(page.HTML(), `<th scope="col" abbr="Sonntag">So</th>`) {
			t.Fatalf("expected Sunday-first German header:\n%s", page.HTML())
		}
		page.Press("PageDown")
		page.See("Februar 2024")
		page.Press("Enter")
		if got := page.Value("Datum"); got != "2024-02-29" {
			t.Fatalf("leap year PageDown from 2024-01-31 = %q, want 2024-02-29", got)
		}

		// Shift+PageDown from Feb 29, 2024 -> Feb 28, 2025.
		page.Click("Datum wählen")
		page.Press("Shift+PageDown")
		page.See("Februar 2025")
		page.Press("Enter")
		if got := page.Value("Datum"); got != "2025-02-28" {
			t.Fatalf("Shift+PageDown from 2024-02-29 = %q, want 2025-02-28", got)
		}

		// Year change forward: Dec 31, 2026 -> ArrowRight -> Jan 1, 2027.
		page.Open("/?v=2026-12-31")
		page.Click("Datum wählen")
		page.See("Dezember 2026")
		page.Press("ArrowRight")
		page.See("Januar 2027")
		page.Press("Enter")
		if got := page.Value("Datum"); got != "2027-01-01" {
			t.Fatalf("year change forward = %q, want 2027-01-01", got)
		}

		// Year change backward: Jan 1, 2026 -> ArrowLeft -> Dec 31, 2025; Home goes to Sunday Dec 28.
		page.Open("/?v=2026-01-01")
		page.Click("Datum wählen")
		page.Press("ArrowLeft")
		page.See("Dezember 2025")
		page.Press("Home")
		page.Press("Enter")
		if got := page.Value("Datum"); got != "2025-12-28" {
			t.Fatalf("Sunday-first Home on 2025-12-31 = %q, want 2025-12-28", got)
		}
	})
}
