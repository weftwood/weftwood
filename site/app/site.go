package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/weftwood/weftwood/route"
	ui "github.com/weftwood/weftwood/site/components"
	"github.com/weftwood/weftwood/site/guides"
)

// Weight is what the home page says about itself.
type Weight struct {
	HTML, Scripts, Styles, Fonts, Render string
}

var weight atomic.Pointer[Weight]

func init() {
	weight.Store(&Weight{HTML: "…", Scripts: "…", Styles: "…", Fonts: "…", Render: "…"})
}

// SetWeight changes what the home page says about itself.
func SetWeight(w Weight) { weight.Store(&w) }

var (
	loom        = ui.Twill()
	installCode = guides.Highlight("sh", "go install github.com/weftwood/weftwood/cmd/weft@latest\nweft new shop\ncd shop && go tool weft dev")
	testCode    = guides.Highlight("go", TestSource)
)

// TestSource is the test on the home page. main_test.go has the same lines.
const TestSource = `func TestOrder(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	page.See("Total 72 €")
	page.Click("More")
	page.See("Total 96 €")
	for range 6 {
		page.Click("More")
	}
	page.Within(".fabric").See("Shipping is free")
}`

// cachePublic lets browsers and proxies keep a page for a while, since it is
// the same for everyone.
func cachePublic(r *http.Request) {
	route.CacheControl(r, route.Public(5*time.Minute, 0))
}

// sentence starts s with a capital letter, unless it starts with a name.
func sentence(s string) string {
	first, _, _ := strings.Cut(s, " ")
	if first == "weft" || first == "npm" || strings.Contains(first, ".") {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

const maxHits = 8

// SearchJSON answers the search box.
func SearchJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", route.Public(5*time.Minute, 0))
	hits := guides.Search(r.URL.Query().Get("q"), maxHits)
	if hits == nil {
		hits = []guides.Hit{}
	}
	_ = json.NewEncoder(w).Encode(hits)
}
