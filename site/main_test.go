package main

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/site/app"
	"github.com/weftwood/weftwood/site/bench"
	"github.com/weftwood/weftwood/site/guides"
	"github.com/weftwood/weftwood/webtest"
)

func TestOrder(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	page.See("Total 72 €")
	page.Click("More")
	page.See("Total 96 €")
	for range 6 {
		page.Click("More")
	}
	page.Within(".fabric").See("Shipping is free")
}

// The home page shows the test above.
func TestSourceIsThisFile(t *testing.T) {
	file, err := os.ReadFile("main_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(file), "\n"+app.TestSource+"\n") {
		t.Error("the test on the home page is not the one in this file")
	}
}

func TestLoom(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	pressed := func() (pattern string) {
		for _, m := range regexp.MustCompile(`class="draft-cell"[^>]*aria-pressed="(true|false)"`).FindAllStringSubmatch(page.HTML(), -1) {
			pattern += map[string]string{"true": "#", "false": "."}[m[1]]
		}
		return pattern
	}
	check := func(want string) {
		t.Helper()
		if got := pressed(); got != want {
			t.Errorf("pattern %q, want %q", got, want)
		}
	}
	check("##..#..#..##.##.")
	page.Click("Row 1, thread 3")
	check("###.#..#..##.##.")
	page.Click("Plain")
	check("#.#..#.##.#..#.#")
	page.Click("Basket")
	check("##..##....##..##")
	page.Click("Twill")
	check("##..#..#..##.##.")
}

func TestSearch(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	page.Press("/")
	page.Fill("Search the guides", "health checks for the weather")
	page.See("No guide mentions “health checks for the weather”.")
	page.Fill("Search the guides", "migrations")
	page.Within("dialog").DontSee("No guide mentions")
	page.Within("dialog").See("Database")
	page.Press("Enter")
	page.See("On this page")
	if !strings.HasPrefix(page.URL(), "/docs/database#") {
		t.Errorf("Enter went to %s", page.URL())
	}
}

func TestSearchPage(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/search?q=migrations")
	page.Within(".results").See("Database")
	page.Open("/search?q=%3Cb%3Ezzz")
	page.See("No guide mentions “<b>zzz”.")
	page.Open("/search")
	page.DontSee("No guide mentions")
}

func TestGuides(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/docs")
	for i, g := range guides.All {
		page.Open("/docs/" + g.Name)
		page.Status(200)
		page.Within("h1").See(g.Title)
		if n := len(regexp.MustCompile(`<a [^>]*aria-current="page"`).FindAllString(page.HTML(), -1)); n != 2 { // the two menus
			t.Errorf("%s: %d links are current", g.Name, n)
		}
		if i+1 < len(guides.All) {
			page.Within(".turn").Click("Next " + guides.All[i+1].Title)
			page.At("/docs/" + guides.All[i+1].Name)
		}
	}
	page.Open("/docs/nothing")
	page.Status(404)
	page.See("There is no page here")
}

func TestSitemap(t *testing.T) {
	h := newHandler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://example.com/sitemap.xml", nil))
	var set struct {
		URLs []string `xml:"url>loc"`
	}
	if err := xml.Unmarshal(w.Body.Bytes(), &set); err != nil {
		t.Fatal(err)
	}
	if len(set.URLs) != len(guides.All)+3 {
		t.Errorf("%d addresses", len(set.URLs))
	}
	for _, u := range set.URLs {
		path, ok := strings.CutPrefix(u, "http://example.com")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if !ok || w.Code != 200 {
			t.Errorf("%s: %d", u, w.Code)
		}
		if got := w.Header().Get("Cache-Control"); !strings.HasPrefix(got, "public") {
			t.Errorf("%s: Cache-Control %q", u, got)
		}
	}
}

// Every page in the sitemap names the address listed there and a picture that exists.
func TestLinkPreviews(t *testing.T) {
	t.Setenv("WEFT_BASE_URL", "https://example.com")
	h := newHandler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	urls := regexp.MustCompile(`<loc>([^<]*)</loc>`).FindAllStringSubmatch(get("/sitemap.xml").Body.String(), -1)
	if len(urls) == 0 {
		t.Fatal("empty sitemap")
	}
	image := regexp.MustCompile(`property="og:image" content="https://example\.com([^"]*)"`)
	for _, u := range urls {
		body := get(strings.TrimPrefix(u[1], "https://example.com")).Body.String()
		if !strings.Contains(body, `<link rel="canonical" href="`+u[1]+`">`) {
			t.Errorf("%s names another address", u[1])
		}
		if m := image.FindStringSubmatch(body); m == nil {
			t.Errorf("%s has no picture", u[1])
		} else if w := get(m[1]); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
			t.Errorf("%s: %d %s", m[1], w.Code, w.Header().Get("Content-Type"))
		}
	}
}

func TestBenchmarks(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/benchmarks")
	page.Status(200)
	for _, chart := range bench.Charts {
		section := page.Within("section", chart.Title)
		for _, bar := range chart.Bars {
			section.See(bar.Name + " " + bar.Value)
		}
		if len(chart.Bars) != 4 {
			t.Errorf("%s has %d apps", chart.Title, len(chart.Bars))
		}
	}
}

func TestWeight(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	if strings.Contains(page.HTML(), "<dd>0.0 KB") || strings.Contains(page.HTML(), "<dd>…") {
		t.Error("the page does not know its weight")
	}
}

// Online, the site is behind a proxy that has the certificate.
func TestBehindAProxy(t *testing.T) {
	hsts := func(proto string) string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Forwarded-Proto", proto)
		res := httptest.NewRecorder()
		newHandler().ServeHTTP(res, req)
		return res.Header().Get("Strict-Transport-Security")
	}
	if got := hsts("https"); got != "" {
		t.Errorf("without an address, the site believes the header: %q", got)
	}
	t.Setenv("WEFT_BASE_URL", "https://example.com")
	if hsts("https") == "" || hsts("http") != "" {
		t.Errorf("Strict-Transport-Security is %q with HTTPS, %q without", hsts("https"), hsts("http"))
	}
}

func TestWWW(t *testing.T) {
	t.Setenv("WEFT_BASE_URL", "https://example.com/")
	for target, want := range map[string]string{
		"https://www.example.com/docs/routing?a=b%20c": "https://example.com/docs/routing?a=b%20c",
		"https://www.example.com/sitemap.xml":          "https://example.com/sitemap.xml",
		"https://www.example.com/":                     "https://example.com/",
		"https://example.com/docs":                     "",
	} {
		res := httptest.NewRecorder()
		newHandler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, target, nil))
		if got := res.Header().Get("Location"); got != want || want != "" && res.Code != http.StatusMovedPermanently {
			t.Errorf("%s: status %d, to %q, want %q", target, res.Code, got, want)
		}
	}
}
