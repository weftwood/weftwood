package dev

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestDevEditLatency benchmarks a previously built CLI against throwaway app
// sources. The shorter and longer save intervals exercise both continuous
// editing and edits near the beginning of Tailwind's quiet-period check.
func TestDevEditLatency(t *testing.T) {
	binary, chrome := os.Getenv("WEFT_DEV_LATENCY_CLI"), os.Getenv("CHROME_PATH")
	if testing.Short() || binary == "" || chrome == "" {
		t.Skip("set WEFT_DEV_LATENCY_CLI and CHROME_PATH to run the latency harness")
	}
	example := os.Getenv("WEFT_DEV_LATENCY_APP")
	var template, original, selector, entry string
	switch example {
	case "", "notes":
		example = "notes"
		template, original, selector = "app/page.weft", "Notebook", "h1"
	case "workbench":
		template, original, selector = "board.weft", "Sort by priority", "[data-island=Sort] button"
		entry = "client/entry.js"
	case "counter-weft":
		template, original, selector = "counter.weft", "Counter", "#counter-heading"
		entry = "entry.js"
	default:
		t.Fatalf("unknown latency app %q", example)
	}

	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	// Keep generated files and all benchmark edits outside the checkout.
	for _, path := range []string{"assets", "render", "route", "serve", "internal/address", "internal/negotiate", "internal/timing", "client/src", "examples/" + example} {
		if err := os.CopyFS(filepath.Join(work, path), os.DirFS(filepath.Join(root, path))); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(path, source string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		write(filepath.Join(work, name), read(filepath.Join(root, name)))
	}
	dir := filepath.Join(work, "examples", example)
	main, view := filepath.Join(dir, "main.go"), filepath.Join(dir, template)
	config, css := filepath.Join(dir, "weft.json"), filepath.Join(dir, "app.css")
	originalMain, originalView, originalCSS := read(main), read(view), read(css)
	// A header lets the browser distinguish Go generations without altering
	// the original app's markup or polling a second URL.
	if latencyGoEdit(originalMain, "") == originalMain ||
		!strings.Contains(originalView, ">"+original+"<") {
		t.Fatal("fixture edit targets changed")
	}
	if example != "counter-weft" {
		write(config, strings.Replace(read(config), `"path": "app.css"`, `"path": "app.css", "tailwind": true`, 1))
		originalCSS = "@tailwind utilities;\n" + originalCSS
		write(css, originalCSS)
	}

	address, log, stop := startDevCLI(t, binary, "127.0.0.1:0", dir)
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chrome), chromedp.WindowSize(1200, 900))
	alloc, cancelAlloc := chromedp.NewExecAllocator(t.Context(), options...)
	defer cancelAlloc()
	browser, cancelBrowser := chromedp.NewContext(alloc)
	defer cancelBrowser()
	// Cross-check the marker against the original document on reloads.
	waitFor := func(expression string) time.Time {
		t.Helper()
		ctx, cancel := context.WithTimeout(browser, 10*time.Second)
		defer cancel()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			var ok bool
			if err := chromedp.Run(ctx, chromedp.Evaluate(expression, &ok)); err == nil && ok {
				return time.Now()
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", expression, ctx.Err())
			case <-tick.C:
			}
		}
	}
	marker := func() {
		t.Helper()
		if err := chromedp.Run(browser, chromedp.Evaluate("window.weftLatencyPage = true", nil)); err != nil {
			t.Fatal(err)
		}
	}
	if err := chromedp.Run(browser, chromedp.Navigate("http://"+address)); err != nil {
		t.Fatal(err)
	}
	waitFor(fmt.Sprintf(`document.querySelector(%q)?.textContent === %q && !!document.querySelector('link[rel=stylesheet]')?.sheet`, selector, original))

	type edit struct {
		label string
		path  string
		make  func(int) (string, string)
	}
	goEdit := edit{"Go", main, func(i int) (string, string) {
		// document.cookie records this navigation's response header.
		value := fmt.Sprintf("weft-latency=%d", i)
		source := latencyGoEdit(originalMain, value+"; Path=/")
		return source, fmt.Sprintf("document.cookie.split('; ').includes(%q) && !window.weftLatencyPage", value)
	}}
	weftEdit := edit{".weft", view, func(i int) (string, string) {
		value := fmt.Sprintf("%s %d", original, i)
		return strings.Replace(originalView, ">"+original+"<", ">"+value+"<", 1),
			fmt.Sprintf("document.querySelector(%q)?.textContent === %q && !window.weftLatencyPage", selector, value)
	}}
	// Every other edit adds an element and the next one removes it.
	structureEdit := edit{"structure", view, func(i int) (string, string) {
		value := fmt.Sprintf("%s %d", original, i)
		return strings.Replace(originalView, ">"+original+"<", ">"+value+strings.Repeat("<b></b>", i&1)+"<", 1),
			fmt.Sprintf("document.querySelector(%q)?.textContent === %q && !window.weftLatencyPage", selector, value)
	}}
	const samples = 30
	measure := func(probe edit, warmups, count int, cadence bool) {
		t.Helper()
		results := make([]time.Duration, 0, count)
		for i := -warmups; i < count; i++ {
			// The longer interval puts source detection near the one-second
			// quiet timer. The small deterministic offset varies poll phase.
			offset := time.Duration((i+warmups)*17%65) * time.Millisecond
			idle := 70 * time.Millisecond
			if cadence && i%2 == 1 {
				idle = 935 * time.Millisecond
			}
			time.Sleep(idle + offset)
			source, expression := probe.make(i)
			marker()
			start := time.Now()
			write(probe.path, source)
			end := waitFor(expression)
			if i >= 0 {
				results = append(results, end.Sub(start))
				t.Logf("%s %02d %.3f ms save=%d seen=%d idle=%s", probe.label, i,
					float64(end.Sub(start))/float64(time.Millisecond), start.UnixNano(), end.UnixNano(), idle+offset)
			}
		}
		slices.Sort(results)
		ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
		median := (results[(count-1)/2] + results[count/2]) / 2
		t.Logf("%s n=%d p50=%.1f p90=%.1f max=%.1f ms", probe.label, count, ms(median),
			ms(results[(90*count+99)/100-1]), ms(results[count-1]))
	}

	measure(goEdit, 3, samples, true)
	measure(weftEdit, 3, samples, true)
	measure(structureEdit, 3, samples, true)
	if os.Getenv("WEFT_DEV_LATENCY_HOT_PATHS") != "" {
		measure(edit{"CSS", css, func(i int) (string, string) {
			value := fmt.Sprintf("rgb(%d, 44, 95)", i+100)
			return originalCSS + "\nbody { background-color: " + value + " !important; }\n",
				fmt.Sprintf("getComputedStyle(document.body).backgroundColor === %q && window.weftLatencyPage", value)
		}}, 3, samples, false)
		if entry != "" {
			js := filepath.Join(dir, entry)
			originalJS := read(js)
			measure(edit{"JavaScript", js, func(i int) (string, string) {
				return originalJS + fmt.Sprintf("\nwindow.weftLatencyJS = %d;\n", i),
					fmt.Sprintf("window.weftLatencyJS === %d && !window.weftLatencyPage", i)
			}}, 3, samples, false)
		}
	}
	stop()
	if path := os.Getenv("WEFT_DEV_LATENCY_LOG"); path != "" {
		write(path, log.String())
	}
}

// latencyGoEdit makes main.go set a Set-Cookie response header, so the browser
// can tell Go generations apart. It supports apps that set their CSP inline
// and apps that wrap their handler with route.SecureHeaders. It returns source
// unchanged when neither anchor is present.
func latencyGoEdit(source, cookie string) string {
	const inline = `w.Header().Set("Content-Security-Policy",`
	if strings.Contains(source, inline) {
		return strings.Replace(source, inline,
			fmt.Sprintf("w.Header().Set(\"Set-Cookie\", %q)\n\t\t%s", cookie, inline), 1)
	}
	const wrapped = "return route.SecureHeaders(handler,"
	if strings.Contains(source, wrapped) {
		return strings.Replace(source, wrapped, fmt.Sprintf(
			"latencyInner := handler\n\thandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {\n\t\tw.Header().Set(\"Set-Cookie\", %q)\n\t\tlatencyInner.ServeHTTP(w, r)\n\t})\n\t%s",
			cookie, wrapped), 1)
	}
	return source
}
