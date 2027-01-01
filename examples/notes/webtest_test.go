package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestNotes(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/notes")
	page.Click("Tally")
	page.Within(".tally").See("1")
	page.Fill("Title", "Groceries")
	page.Fill("Text", "Milk & <eggs>")
	page.Click("Create note")
	page.See("Milk & <eggs>")
	page.Click("Like")
	page.Within("article").See("1")
	page.Fill("Title", "x")
	page.SkipBrowserChecks()
	page.Click("Save note")
	page.Status(422)
	page.Fill("Title", "Shopping")
	page.Click("Save note")
	page.See("Your changes are saved.")
	page.Click("Notebook index")
	page.Click("Shopping")
	page.Within("article").See("Milk")
	page.DontSee("Your changes are saved.")
	page.Click("Delete note")
	page.At("/notes")
	page.DontSee("Shopping")

	// Another visitor.
	webtest.Open(t, newHandler(), "/nowhere").Status(404)
}

func TestAttachment(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/attachments")
	png := []byte("\x89PNG\r\n\x1a\n0123456789")
	page.Fill("Caption", "A cat")
	page.Attach("Image (PNG or JPEG, up to 2 MB)", "cat.png", png)
	page.Click("Attach image")
	page.See("A cat — cat.png (image/png, 18 bytes)")
}

func TestDownload(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/notes")
	page.Click("Download all notes")
	if got := string(page.Body()); !strings.HasPrefix(got, "id,title,text\nrouting,Routing,") {
		t.Errorf("the file is %q", got)
	}
	if got := page.Header("Content-Disposition"); got != `attachment; filename="notes.csv"` {
		t.Errorf("Content-Disposition: %s", got)
	}
}

func TestInvoices(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/invoices")
	page.Fill("Customer", "Acme Co")
	page.Fill("Line 1 item", "Bolts")
	page.Fill("Line 1 qty", "4")
	page.Click("Add line")
	page.Status(200)
	page.Fill("Line 2 item", "Temp")
	page.Fill("Line 2 qty", "2")
	page.Click("Add line")
	page.Fill("Line 3 item", "sold out")
	page.Fill("Line 3 qty", "7")
	page.Check("Line 3 paid")
	page.Click("Remove line 2")
	page.Status(200)

	// Row 3 slid to row 2 with its paid checkbox intact; row 1 stayed unchecked.
	if got := page.Value("Line 2 item"); got != "sold out" {
		t.Fatalf("Line 2 item = %q, want sold out", got)
	}
	if got := page.Value("Line 2 paid"); got != "true" {
		t.Fatalf("Line 2 paid = %q, want true", got)
	}
	if got := page.Value("Line 1 paid"); got != "false" {
		t.Fatalf("Line 1 paid = %q, want false", got)
	}

	// Submit triggers per-cell error on row 2.
	page.Click("Save invoice")
	page.Status(422)
	page.See("This product is sold out.")

	// Fix row 2, press Enter in row 1 -> submits Save (not Remove line 1!).
	page.Fill("Line 2 item", "Washers")
	page.Fill("Line 1 item", "Bolts")
	page.Press("Enter")
	page.See("Invoice saved.")
	page.Within("#invoices-list").See("Acme Co")
	page.Within("#invoices-list").See("Bolts")
	page.Within("#invoices-list").See("Washers")
	page.Within("#invoices-list").See("paid")
}

// The ID of a line is in a hidden field, which a visitor can change.
func TestEditInvoice(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/invoices")
	page.Fill("Customer", "Acme")
	page.Fill("Line 1 item", "Bolts")
	page.Fill("Line 1 qty", "4")
	page.Click("Add line")
	page.Fill("Line 2 item", "Nuts")
	page.Fill("Line 2 qty", "2")
	page.Click("Save invoice")
	page.Click("Acme")

	page.SkipBrowserChecks()
	page.Click("Save changes")
	if text := page.Text(); strings.Count(text, "This field is required.") != 1 {
		t.Fatalf("no delivery: %s", text)
	}
	page.Check("Pickup")
	page.Click("Remove line 1")
	page.Click("Add line")
	page.Fill("Line 2 item", "Gears")
	page.Fill("Line 2 qty", "1")
	page.Click("Save changes")
	page.See("Your changes are saved.")
	if name, delivery := page.Value("lines.0.name"), page.Value("Pickup"); name != "Nuts" || delivery != "true" {
		t.Errorf("name %q, delivery %q", name, delivery)
	}
	_, first, _ := strings.Cut(page.HTML(), `name="lines.0.id"`)
	first, second, _ := strings.Cut(first, `name="lines.1.id"`)
	if !strings.Contains(first, `type="hidden" value="line-2"`) || !strings.Contains(second, `type="hidden" value="line-3"`) {
		t.Errorf("no line-2 and line-3 in %s", page.HTML())
	}
}

func TestInvoiceLineOfAnother(t *testing.T) {
	handler := newHandler()
	send := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, name := range []string{"Ada", "Ben"} {
		if w := send("POST", "/invoices", url.Values{"customer": {name}, "lines.0.name": {"Bolts"}, "lines.0.qty": {"1"}}); w.Code != 303 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	edit := url.Values{"customer": {"Ben"}, "delivery": {"post"},
		"lines.0.id": {"line-2"}, "lines.0.name": {"Bolts"}, "lines.0.qty": {"1"},
		"lines.1.id": {"line-1"}, "lines.1.name": {"Nuts"}, "lines.1.qty": {"1"}}
	w := send("POST", "/invoices/invoice-2", edit)
	if body := w.Body.String(); w.Code != 422 || strings.Count(body, "This line is not in the invoice any more.") != 1 {
		t.Errorf("a line of another invoice: %d %s", w.Code, body)
	}
	edit.Set("lines.1.id", "line-2")
	if w := send("POST", "/invoices/invoice-2", edit); w.Code != 422 {
		t.Errorf("one line twice: %d", w.Code)
	}
	edit.Set("lines.1.id", "")
	if w := send("POST", "/invoices/invoice-2", edit); w.Code != 303 {
		t.Errorf("its own line and a new one: %d %s", w.Code, w.Body)
	}
}

// The total follows what people type, before the page asks the server.
func TestInvoicesTotal(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/invoices")
	page.Within("#total-quantity").See("0")
	page.Fill("Line 1 qty", "4")
	page.Within("#total-quantity").See("4")
	page.Click("Add line")
	page.Fill("Line 2 qty", "38")
	page.Within("#total-quantity").See("42")
	page.Click("Remove line 1")
	page.Within("#total-quantity").See("38")
}

// The page has a blank row for the browser, which is not one that people see.
func TestInvoicesBlankRow(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/invoices")
	page.Click("Add line")
	if n := strings.Count(page.HTML(), "<template data-weft-rows"); n != 1 {
		t.Fatalf("%d templates", n)
	}
	page.Fill("Line 2 item", "Nuts")
	if got := page.Value("lines.1.name"); got != "Nuts" {
		t.Errorf("lines.1.name = %q", got)
	}
	if text := page.Text(); strings.Contains(text, "20000000") || strings.Count(text, "Remove line") != 2 {
		t.Errorf("text %q", text)
	}
}
