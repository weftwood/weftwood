package main

import (
	"bytes"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/examples/ui-gallery/components"
	"github.com/weftwood/weftwood/render"
)

func TestTableURLHelpers(t *testing.T) {
	t.Run("sort parsing and unknown columns", func(t *testing.T) {
		cases := []struct {
			name    string
			raw     string
			def     string
			allowed []string
			wantCol string
			wantDir string
		}{
			{"empty falls back to default", "", "id", []string{"id", "amount"}, "id", "asc"},
			{"valid desc", "sort=amount&dir=desc", "id", []string{"id", "amount"}, "amount", "desc"},
			{"invalid dir becomes asc", "sort=amount&dir=sideways", "id", []string{"id", "amount"}, "amount", "asc"},
			{"unknown sort column falls back and resets dir", "sort=drop_table&dir=desc", "id", []string{"id", "amount"}, "id", "asc"},
			{"unknown sort with empty default", "sort=bogus&dir=desc", "", []string{"id"}, "", ""},
			{"no allowlist accepts column", "sort=custom&dir=desc", "id", nil, "custom", "desc"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				q, _ := url.ParseQuery(tc.raw)
				col, dir := components.TableSort(q, tc.def, tc.allowed...)
				if col != tc.wantCol || dir != tc.wantDir {
					t.Errorf("TableSort(%q) = (%q, %q), want (%q, %q)", tc.raw, col, dir, tc.wantCol, tc.wantDir)
				}
			})
		}
	})

	t.Run("page parsing clamps odd values", func(t *testing.T) {
		cases := []struct {
			raw   string
			total int
			want  int
		}{
			{"", 5, 1},
			{"page=0", 5, 1},
			{"page=-3", 5, 1},
			{"page=abc", 5, 1},
			{"page=99", 5, 5},
			{"page=3", 5, 3},
			{"page=2", 0, 1},
			{"page=2", -1, 1},
		}
		for _, tc := range cases {
			q, _ := url.ParseQuery(tc.raw)
			if got := components.TablePage(q, tc.total); got != tc.want {
				t.Errorf("TablePage(%q, %d) = %d, want %d", tc.raw, tc.total, got, tc.want)
			}
		}
	})

	t.Run("sort URL toggles direction, resets page, keeps filters and escapes special chars", func(t *testing.T) {
		orig := url.Values{
			"q":    {"a&b=c café/100% + #"},
			"tag":  {"urgent", "eu"},
			"page": {"4"},
			"sort": {"amount"},
			"dir":  {"asc"},
		}
		got := components.TableSortURL("/orders", orig, "amount", "amount", "asc")
		u, err := url.Parse(got)
		if err != nil {
			t.Fatalf("parse %q: %v", got, err)
		}
		if u.Path != "/orders" {
			t.Fatalf("path = %q", u.Path)
		}
		q := u.Query()
		if q.Get("sort") != "amount" || q.Get("dir") != "desc" {
			t.Errorf("sort/dir = %q/%q, want amount/desc", q.Get("sort"), q.Get("dir"))
		}
		if q.Has("page") {
			t.Errorf("page was not reset: %q", got)
		}
		if q.Get("q") != "a&b=c café/100% + #" {
			t.Errorf("q = %q, lost special characters", q.Get("q"))
		}
		if len(q["tag"]) != 2 || q["tag"][0] != "urgent" || q["tag"][1] != "eu" {
			t.Errorf("tag = %v, want [urgent eu]", q["tag"])
		}
		if orig.Get("page") != "4" {
			t.Errorf("input query map was mutated")
		}

		// Flipping from desc goes back to asc.
		flipped := components.TableSortURL("/orders", orig, "amount", "amount", "desc")
		if u2, _ := url.Parse(flipped); u2.Query().Get("dir") != "asc" {
			t.Errorf("flip desc -> %q, want dir=asc", flipped)
		}
		// Clicking a different column starts at asc.
		other := components.TableSortURL("/orders", orig, "customer", "amount", "desc")
		if u3, _ := url.Parse(other); u3.Query().Get("sort") != "customer" || u3.Query().Get("dir") != "asc" {
			t.Errorf("other col -> %q", other)
		}
	})

	t.Run("page URL handles page 0, above last, no pages, and special chars", func(t *testing.T) {
		q := url.Values{"q": {"café & co"}, "sort": {"amount"}, "dir": {"desc"}}
		if got := components.TablePageURL("/orders", q, 1, 0); got != "" {
			t.Errorf("no pages URL = %q, want empty", got)
		}
		if got := components.TablePageURL("/orders", q, 0, 5); strings.Contains(got, "page=") || !strings.Contains(got, "caf%C3%A9") {
			t.Errorf("page 0 URL = %q, want page 1 without page param and escaped q", got)
		}
		if got := components.TablePageURL("/orders", q, 99, 5); !strings.Contains(got, "page=5") {
			t.Errorf("page 99/5 URL = %q, want clamped page=5", got)
		}
	})
}

func TestPaginationAndSortHeaderMarkup(t *testing.T) {
	renderPage := func(page, total int, q url.Values) string {
		t.Helper()
		var buf bytes.Buffer
		if err := components.Pagination(&buf, components.PaginationProps{
			Page: page, Total: total, Base: "/items", Query: q, Label: "Items pages",
		}, render.NoChildren()); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}

	if got := renderPage(1, 0, nil); got != "" {
		t.Errorf("total=0 rendered %q, want empty", got)
	}
	if got := renderPage(1, 1, nil); got != "" {
		t.Errorf("total=1 rendered %q, want empty", got)
	}

	// "1 … 4 5 6 … 20" with aria-current="page" and nav label.
	mid := renderPage(5, 20, url.Values{"status": {"open"}})
	for _, want := range []string{
		`<nav class="ui-pagination" aria-label="Items pages">`,
		`rel="prev"`, `rel="next"`,
		`aria-current="page">5</a>`,
		`>1</a>`, `>4</a>`, `>6</a>`, `>20</a>`,
		`status=open`,
	} {
		if !strings.Contains(mid, want) {
			t.Errorf("mid pagination missing %q in:\n%s", want, mid)
		}
	}
	if got := strings.Count(mid, `class="ui-page-gap"`); got != 2 {
		t.Errorf("gaps = %d, want 2 in:\n%s", got, mid)
	}

	// Page 1 has no Previous link (span with aria-disabled).
	first := renderPage(0, 20, nil)
	if strings.Contains(first, `rel="prev"`) || !strings.Contains(first, `<span class="ui-page" aria-disabled="true">Previous</span>`) {
		t.Errorf("page 1 should have non-link Previous:\n%s", first)
	}

	// Last page (or above last) has no Next link.
	last := renderPage(99, 20, nil)
	if strings.Contains(last, `rel="next"`) || !strings.Contains(last, `<span class="ui-page" aria-disabled="true">Next</span>`) {
		t.Errorf("last page should have non-link Next:\n%s", last)
	}

	// SortHeader emits <th scope="col">, class="ui-num", aria-sort, and escaped href.
	var th bytes.Buffer
	err := components.SortHeader(&th, components.SortHeaderProps{
		Column: "amount", Sort: "amount", Dir: "asc", Base: "/items",
		Query: url.Values{"q": {"a&b"}, "page": {"3"}}, Numeric: true,
	}, func(w io.Writer) error {
		return render.Text(w, "Amount")
	})
	if err != nil {
		t.Fatal(err)
	}
	got := th.String()
	for _, want := range []string{
		`<th scope="col" class="ui-num" aria-sort="ascending">`,
		`dir=desc`, `sort=amount`, `q=a%26b`, `>Amount</a></th>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("SortHeader missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "page=") {
		t.Errorf("SortHeader kept page param: %q", got)
	}
}
