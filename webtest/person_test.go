package webtest_test

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/webtest"
)

// Each step clicks something, by its name here and its selector in Chrome, or
// presses a key.
var personSteps = []struct{ click, selector, key, chrome string }{
	{click: "Plain", selector: "#plain"},
	{click: "Keep focus", selector: "#nofocus"},
	{key: "Enter", chrome: kb.Enter},
	{key: "Space", chrome: " "},
	{click: "Send", selector: "#send"},
	{key: "h", chrome: "h"},
	{key: "i", chrome: "i"},
	{key: "Backspace", chrome: kb.Backspace},
	{key: "Enter", chrome: kb.Enter},
	{key: "Tab", chrome: kb.Tab},
	{key: "Space", chrome: " "},
	{click: "I agree", selector: "#agree"},
	{click: "Second", selector: "#r2"},
	{key: "ArrowUp", chrome: kb.ArrowUp},
	{key: "Tab", chrome: kb.Tab},
	{key: "x", chrome: "x"},
	{key: "Enter", chrome: kb.Enter},
	{click: "Send", selector: "#send"},
	{click: "More", selector: "#sum"},
	{key: "Enter", chrome: kb.Enter},
	{click: "Jump", selector: "#frag"},
	{click: "Open", selector: "#open"},
	{click: "Inside", selector: "#inside"},
	{key: "Escape", chrome: kb.Escape},
	{click: "Menu", selector: "#pop"},
	{click: "Item", selector: "#item"},
	{click: "Tab one", selector: "#tabs"},
	{key: "Tab", chrome: kb.Tab},
	{key: "o", chrome: "o"},
	{key: "Enter", chrome: kb.Enter},
	{key: "Enter", chrome: kb.Enter},
	{key: "k", chrome: "k"},
	{click: "Menu", selector: "#pop"},
	{key: "Escape", chrome: kb.Escape},
}

func personApp() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "testdata/person.html") })
	mux.HandleFunc("GET /person.js", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "testdata/person.js") })
	mux.HandleFunc("GET /favicon.ico", func(http.ResponseWriter, *http.Request) {})
	return mux
}

// steady puts the close events of dialogs and then the toggle events last. Chrome
// queues both, so whether they come before the key is up again depends on how long
// it is held.
func steady(events []string) string {
	queued := func(event string) int {
		switch {
		case strings.HasPrefix(event, "toggle "):
			return 2
		case strings.HasPrefix(event, "close "):
			return 1
		}
		return 0
	}
	events = slices.Clone(events)
	slices.SortStableFunc(events, func(a, b string) int { return cmp.Compare(queued(a), queued(b)) })
	return strings.Join(events, "\n    ")
}

func personAnswers(t *testing.T) [][]string {
	t.Helper()
	data, err := os.ReadFile("testdata/person.json")
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != len(personSteps) {
		t.Fatalf("%d answers for %d steps; run TestE2EPerson with -update", len(out), len(personSteps))
	}
	return out
}

func stepName(i int) string { return personSteps[i].click + personSteps[i].key }

// TestPerson checks that clicks and keys send the events that they send in
// Chrome, as recorded in testdata/person.json.
func TestPerson(t *testing.T) {
	want := personAnswers(t)
	page := webtest.Open(t, personApp(), "/")
	page.SkipFormReport()
	for i, s := range personSteps {
		page.Eval("seen.length = 0")
		if s.click != "" {
			page.Click(s.click)
		} else {
			page.Press(s.key)
		}
		var got []string
		if err := json.Unmarshal([]byte(page.Eval("JSON.stringify(seen)")), &got); err != nil {
			t.Fatal(err)
		}
		if g, w := steady(got), steady(want[i]); g != w {
			t.Errorf("step %d, %s:\n  got\n    %s\n  Chrome\n    %s", i, stepName(i), g, w)
		}
	}
}

func TestE2EPerson(t *testing.T) {
	b := navtest.New(t, time.Minute)
	srv := httptest.NewServer(personApp())
	t.Cleanup(srv.Close)
	b.Load(srv.URL + "/")
	b.WaitJS("!!window.seen")
	var all [][]string
	for _, s := range personSteps {
		b.Eval("seen.length = 0", nil)
		if s.click != "" {
			b.Run(chromedp.Click(s.selector, chromedp.ByQuery))
		} else {
			b.Run(chromedp.KeyEvent(s.chrome))
		}
		var got []string
		b.Eval("new Promise((r) => setTimeout(() => r(seen), 80))", &got)
		all = append(all, got)
	}
	if *update {
		data, _ := json.MarshalIndent(all, "", " ")
		if err := os.WriteFile("testdata/person.json", append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for i, want := range personAnswers(t) {
		if g, w := steady(all[i]), steady(want); g != w {
			t.Errorf("step %d, %s: Chrome now sends\n    %s\n  instead of\n    %s", i, stepName(i), g, w)
		}
	}
}
