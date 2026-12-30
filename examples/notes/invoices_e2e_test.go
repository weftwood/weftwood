package main

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/examples/notes/app"
)

func TestE2EChromeInvoicesWithJS(t *testing.T) {
	if testing.Short() || os.Getenv("CHROME_PATH") == "" {
		t.Skip("set CHROME_PATH and run without -short for the invoices Chrome E2E")
	}
	_, server, b, _ := startNav(t)
	b.Load(server.URL + app.Path.Invoices())
	b.Mark()

	// Fill customer and row 1, then add row 2.
	b.Run(
		chromedp.SendKeys(`input[name="customer"]`, "Acme Co", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.0.name"]`, "Bolts", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.0.qty"]`, "4", chromedp.ByQuery),
		chromedp.Click(`button[value="add:lines"]`, chromedp.ByQuery),
	)
	b.WaitJS(`document.querySelectorAll(".invoice-row").length === 2 && !document.documentElement.hasAttribute("data-weft-pending")`)
	var active string
	b.Eval(`document.activeElement?.getAttribute("name") || ""`, &active)
	if !b.Marked() || active != "lines.1.name" {
		t.Fatalf("after add row 2: marked=%v active=%q, want lines.1.name", b.Marked(), active)
	}

	// Fill row 2 and add row 3.
	b.Run(
		chromedp.SendKeys(`input[name="lines.1.name"]`, "Temp", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.1.qty"]`, "2", chromedp.ByQuery),
		chromedp.Click(`button[value="add:lines"]`, chromedp.ByQuery),
	)
	b.WaitJS(`document.querySelectorAll(".invoice-row").length === 3 && !document.documentElement.hasAttribute("data-weft-pending")`)
	b.Eval(`document.activeElement?.getAttribute("name") || ""`, &active)
	if active != "lines.2.name" {
		t.Fatalf("after add row 3: active=%q, want lines.2.name", active)
	}

	// Fill row 3 with "sold out", check paid on row 3 (row 1 stays unchecked), then remove middle row (row 2).
	b.Run(
		chromedp.SendKeys(`input[name="lines.2.name"]`, "sold out", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.2.qty"]`, "7", chromedp.ByQuery),
		chromedp.Click(`input[name="lines.2.paid"]`, chromedp.ByQuery),
		chromedp.Click(`button[value="remove:lines:1"]`, chromedp.ByQuery),
	)
	b.WaitJS(`document.querySelectorAll(".invoice-row").length === 2 && !document.documentElement.hasAttribute("data-weft-pending")`)

	var state struct {
		Active string `json:"active"`
		Name1  string `json:"name1"`
		Qty1   string `json:"qty1"`
		Paid0  bool   `json:"paid0"`
		Paid1  bool   `json:"paid1"`
	}
	b.Eval(`({
		active: document.activeElement?.getAttribute("name") || "",
		name1: document.querySelector('input[name="lines.1.name"]')?.value || "",
		qty1: document.querySelector('input[name="lines.1.qty"]')?.value || "",
		paid0: !!document.querySelector('input[name="lines.0.paid"]')?.checked,
		paid1: !!document.querySelector('input[name="lines.1.paid"]')?.checked
	})`, &state)
	if !b.Marked() || state.Active != "lines.1.name" || state.Name1 != "sold out" || state.Qty1 != "7" || state.Paid0 || !state.Paid1 {
		t.Fatalf("after remove middle: marked=%v state=%+v", b.Marked(), state)
	}

	// Submit triggers 422 with per-cell error on lines.1.name and moves focus there.
	b.Run(chromedp.Click(`#new-invoice button[type="submit"]:not([hidden]):not([name="_weft_row"])`, chromedp.ByQuery))
	b.WaitJS(`document.querySelector('input[name="lines.1.name"]')?.getAttribute("aria-invalid") === "true" && !document.documentElement.hasAttribute("data-weft-pending")`)
	var errState struct {
		Active      string `json:"active"`
		DescribedBy string `json:"describedBy"`
		ErrText     string `json:"errText"`
		Row0Invalid string `json:"row0Invalid"`
	}
	b.Eval(`(() => {
		const el = document.querySelector('input[name="lines.1.name"]');
		const id = el?.getAttribute("aria-describedby") || "";
		return {
			active: document.activeElement?.getAttribute("name") || "",
			describedBy: id,
			errText: (id && document.getElementById(id)?.textContent) || "",
			row0Invalid: document.querySelector('input[name="lines.0.name"]')?.getAttribute("aria-invalid") || ""
		};
	})()`, &errState)
	if !b.Marked() || errState.Active != "lines.1.name" || errState.ErrText != "This product is sold out." || errState.Row0Invalid != "" {
		t.Fatalf("422 cell error: marked=%v errState=%+v", b.Marked(), errState)
	}

	// Fix row 2, focus row 1 item, and press Enter: MUST save invoice, NOT remove row 1!
	b.Run(
		chromedp.SetValue(`input[name="lines.1.name"]`, "Washers", chromedp.ByQuery),
		chromedp.Focus(`input[name="lines.0.name"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.0.name"]`, "\r", chromedp.ByQuery),
	)
	b.WaitJS(`!!document.querySelector("#invoices-list") && !document.documentElement.hasAttribute("data-weft-pending")`)
	var savedText string
	b.Eval(`document.querySelector("main").innerText`, &savedText)
	if !b.Marked() || !strings.Contains(savedText, "Invoice saved.") || !strings.Contains(savedText, "Acme Co") ||
		!strings.Contains(savedText, "Bolts × 4") || !strings.Contains(savedText, "Washers × 7 (paid)") {
		t.Fatalf("saved invoice with JS: marked=%v text=%q", b.Marked(), savedText)
	}

	// Rapid double click on Add line only adds one row (busy guard).
	b.Eval(`(() => {
		const btn = document.querySelector('button[value="add:lines"]');
		btn.click();
		btn.click();
	})()`, nil)
	b.WaitJS(`document.querySelectorAll(".invoice-row").length === 2 && !document.documentElement.hasAttribute("data-weft-pending")`)
	var count int
	b.Eval(`document.querySelectorAll(".invoice-row").length`, &count)
	if count != 2 {
		t.Fatalf("double-click Add line produced %d rows, want 2", count)
	}

	// Going back does not duplicate saved invoices.
	b.Eval(`history.back()`, nil)
	b.WaitJS(`!document.documentElement.hasAttribute("data-weft-pending")`)
	var invoiceCount int
	b.Eval(`document.querySelectorAll("#invoices-list > li").length`, &invoiceCount)
	if invoiceCount != 1 {
		t.Fatalf("after Back: %d saved invoices, want 1", invoiceCount)
	}
	noProblems(t, b, "invoices with JS")
}

func TestE2EChromeInvoicesNoJS(t *testing.T) {
	chrome := os.Getenv("CHROME_PATH")
	if testing.Short() || chrome == "" {
		t.Skip("set CHROME_PATH and run without -short for the invoices no-JS Chrome E2E")
	}
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome), chromedp.Flag("force-prefers-reduced-motion", true))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	t.Cleanup(cancel)

	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	run(emulation.SetScriptExecutionDisabled(true))
	run(
		chromedp.Navigate(server.URL+app.Path.Invoices()),
		chromedp.WaitVisible(`#new-invoice`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="customer"]`, "NoJS Corp", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.0.name"]`, "Nails", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.0.qty"]`, "3", chromedp.ByQuery),
		chromedp.Click(`button[value="add:lines"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="lines.1.name"]`, chromedp.ByQuery),
	)
	var active string
	run(chromedp.Evaluate(`document.activeElement?.getAttribute("name") || ""`, &active))
	if active != "lines.1.name" {
		t.Fatalf("no-JS focus after add = %q, want lines.1.name", active)
	}

	run(
		chromedp.SendKeys(`input[name="lines.1.name"]`, "RemoveMe", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.1.qty"]`, "1", chromedp.ByQuery),
		chromedp.Click(`button[value="add:lines"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="lines.2.name"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.2.name"]`, "sold out", chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.2.qty"]`, "5", chromedp.ByQuery),
		chromedp.Click(`input[name="lines.2.paid"]`, chromedp.ByQuery),
		chromedp.Click(`button[value="remove:lines:1"]`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`input[name="lines.2.name"]`, chromedp.ByQuery),
	)
	var afterRemove struct {
		Active string `json:"active"`
		Name1  string `json:"name1"`
		Paid0  bool   `json:"paid0"`
		Paid1  bool   `json:"paid1"`
	}
	run(chromedp.Evaluate(`({
		active: document.activeElement?.getAttribute("name") || "",
		name1: document.querySelector('input[name="lines.1.name"]')?.value || "",
		paid0: !!document.querySelector('input[name="lines.0.paid"]')?.checked,
		paid1: !!document.querySelector('input[name="lines.1.paid"]')?.checked
	})`, &afterRemove))
	if afterRemove.Active != "lines.1.name" || afterRemove.Name1 != "sold out" || afterRemove.Paid0 || !afterRemove.Paid1 {
		t.Fatalf("no-JS after remove: %+v", afterRemove)
	}

	// Submit triggers 422 cell error on lines.1.name.
	run(
		chromedp.Click(`#new-invoice button[type="submit"]:not([hidden]):not([name="_weft_row"])`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="lines.1.name"][aria-invalid="true"]`, chromedp.ByQuery),
	)
	var errText string
	run(chromedp.Evaluate(`(() => {
		const id = document.querySelector('input[name="lines.1.name"]').getAttribute("aria-describedby");
		return document.getElementById(id)?.textContent || "";
	})()`, &errText))
	if errText != "This product is sold out." {
		t.Fatalf("no-JS error text = %q", errText)
	}

	// Fix row 2 and press Enter inside row 1 item -> submits Save (NOT Remove line 1!).
	run(
		chromedp.SetValue(`input[name="lines.1.name"]`, "Screws", chromedp.ByQuery),
		chromedp.Focus(`input[name="lines.0.name"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="lines.0.name"]`, "\r", chromedp.ByQuery),
		chromedp.WaitVisible(`#invoices-list`, chromedp.ByQuery),
	)
	var savedText string
	run(chromedp.Text(`main`, &savedText, chromedp.ByQuery))
	if !strings.Contains(savedText, "Invoice saved.") || !strings.Contains(savedText, "NoJS Corp") ||
		!strings.Contains(savedText, "Nails × 3") || !strings.Contains(savedText, "Screws × 5 (paid)") {
		t.Fatalf("no-JS saved text: %q", savedText)
	}
}
