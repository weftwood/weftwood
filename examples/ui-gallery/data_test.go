package main

import (
	"html"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/examples/ui-gallery/components"
	"github.com/weftwood/weftwood/render"
	"github.com/weftwood/weftwood/route"
)

func query(t *testing.T, raw string) url.Values {
	t.Helper()
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestTableSort(t *testing.T) {
	for raw, want := range map[string]components.TableSorting{
		"":                         {Column: "id"},
		"sort=amount":              {Column: "amount"},
		"sort=amount&dir=desc":     {Column: "amount", Desc: true},
		"sort=amount&dir=sideways": {Column: "amount"},
		"sort=password&dir=desc":   {Column: "id", Desc: true},
		"dir=desc":                 {Column: "id", Desc: true}, // route.QueryValues leaves out the default column
	} {
		if got := components.TableSort(query(t, raw), "id", "amount"); got.Column != want.Column || got.Desc != want.Desc {
			t.Errorf("TableSort(%q) = %q, %v, want %q, %v", raw, got.Column, got.Desc, want.Column, want.Desc)
		}
	}
}

func TestTableSortDesc(t *testing.T) {
	for raw, want := range map[string]components.TableSorting{
		"":                         {Column: "id", Desc: true},
		"dir=asc":                  {Column: "id"},
		"dir=desc":                 {Column: "id", Desc: true},
		"sort=amount":              {Column: "amount", Desc: true}, // route.QueryValues leaves out the default direction
		"sort=amount&dir=asc":      {Column: "amount"},
		"sort=amount&dir=sideways": {Column: "amount", Desc: true},
		"sort=password&dir=asc":    {Column: "id"},
	} {
		if got := components.TableSortDesc(query(t, raw), "id", "amount"); got.Column != want.Column || got.Desc != want.Desc {
			t.Errorf("TableSortDesc(%q) = %q, %v, want %q, %v", raw, got.Column, got.Desc, want.Column, want.Desc)
		}
	}
}

type ascQuery struct {
	Q    string
	Sort string `default:"date" oneof:"date customer amount"`
	Dir  string `oneof:"desc"`
	Page int    `default:"1" min:"1"`
}

type descQuery struct {
	Q    string
	Sort string `default:"date" oneof:"date customer amount"`
	Dir  string `default:"desc" oneof:"asc desc"`
	Page int    `default:"1" min:"1"`
}

// The order of the rows, aria-sort and the next click on each header agree at every address
// that people can type, and at all those that clicks lead to from there.
func TestSortClicks(t *testing.T) {
	columns := []string{"date", "customer", "amount"}
	type order struct {
		column string
		desc   bool
	}
	// Each load returns the order that the loader sorts by, and the Sort for the headers.
	plain := func(sort func(url.Values, ...string) components.TableSorting) func(string) (order, components.TableSorting) {
		return func(address string) (order, components.TableSorting) {
			s := sort(httptest.NewRequest("GET", address, nil).URL.Query(), columns...)
			return order{s.Column, s.Desc}, s
		}
	}
	for _, test := range []struct {
		name  string
		start order
		load  func(address string) (order, components.TableSorting)
	}{
		{"TableSort, plain", order{"date", false}, plain(components.TableSort)},
		{"TableSort, typed", order{"date", false}, func(address string) (order, components.TableSorting) {
			q := route.ReadQuery[ascQuery](httptest.NewRequest("GET", address, nil))
			return order{q.Sort, q.Dir == "desc"}, components.TableSort(route.QueryValues(q), columns...)
		}},
		{"TableSortDesc, plain", order{"date", true}, plain(components.TableSortDesc)},
		{"TableSortDesc, typed", order{"date", true}, func(address string) (order, components.TableSorting) {
			q := route.ReadQuery[descQuery](httptest.NewRequest("GET", address, nil))
			return order{q.Sort, q.Dir == "desc"}, components.TableSortDesc(route.QueryValues(q), columns...)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got, _ := test.load("/?q=a"); got != test.start {
				t.Errorf("starts with %v, want %v", got, test.start)
			}
			var addresses []string
			for _, sort := range []string{"", "&sort=", "&sort=date", "&sort=customer", "&sort=amount", "&sort=password"} {
				for _, dir := range []string{"", "&dir=", "&dir=asc", "&dir=desc", "&dir=DESC", "&dir=sideways", "&dir=asc&dir=desc"} {
					addresses = append(addresses, "/?q=a&page=3"+sort+dir)
				}
			}
			seen := map[string]bool{}
			for len(addresses) > 0 {
				address := addresses[0]
				addresses = addresses[1:]
				if seen[address] {
					continue
				}
				seen[address] = true
				rows, sort := test.load(address)
				for _, column := range columns {
					var b strings.Builder
					if err := components.SortHeader(&b, components.SortHeaderProps{Column: column, Sort: sort}, nil); err != nil {
						t.Fatal(err)
					}
					state, after := "none", order{column, false}
					if column == rows.column {
						state, after.desc = "ascending", !rows.desc
						if rows.desc {
							state = "descending"
						}
					}
					if !strings.Contains(b.String(), `aria-sort="`+state+`"`) {
						t.Errorf("%s: rows by %v, want %s for %s: %s", address, rows, state, column, b.String())
					}
					_, href, _ := strings.Cut(b.String(), `href="`)
					href, _, _ = strings.Cut(href, `"`)
					next := "/" + html.UnescapeString(href)
					if got, _ := test.load(next); got != after {
						t.Errorf("%s: a click on %s leads to %s with rows by %v, want %v", address, column, next, got, after)
					}
					if q := query(t, next[2:]); q.Get("q") != "a" || q.Has("page") {
						t.Errorf("%s: a click on %s leads to %s, want the filter and no page", address, column, next)
					}
					addresses = append(addresses, next)
				}
			}
		})
	}
}

func TestSortHeader(t *testing.T) {
	for _, test := range []struct{ query, column, want string }{
		{"", "amount", `<th scope="col" class="" aria-sort="none"><a class="ui-sort" href="?sort=amount" data-weft-scroll="off">Head</a></th>`},
		{"", "id", `<th scope="col" class="" aria-sort="ascending"><a class="ui-sort" href="?dir=desc&amp;sort=id" data-weft-scroll="off">Head</a></th>`},
		{"sort=amount", "amount", `<th scope="col" class="" aria-sort="ascending"><a class="ui-sort" href="?dir=desc&amp;sort=amount" data-weft-scroll="off">Head</a></th>`},
		{"sort=amount&dir=desc", "amount", `<th scope="col" class="" aria-sort="descending"><a class="ui-sort" href="?sort=amount" data-weft-scroll="off">Head</a></th>`},
		{"sort=amount&dir=desc", "id", `<th scope="col" class="" aria-sort="none"><a class="ui-sort" href="?sort=id" data-weft-scroll="off">Head</a></th>`},
		{"dir=desc", "id", `<th scope="col" class="" aria-sort="descending"><a class="ui-sort" href="?sort=id" data-weft-scroll="off">Head</a></th>`},
		// Filters stay. The page, and the action of a form with errors, do not.
		{"q=caf%C3%A9+%26+%22co%22&tag=a&tag=b&page=4&action=date", "amount",
			`<th scope="col" class="" aria-sort="none"><a class="ui-sort" href="?q=caf%C3%A9+%26+%22co%22&amp;sort=amount&amp;tag=a&amp;tag=b" data-weft-scroll="off">Head</a></th>`},
	} {
		q := query(t, test.query)
		var b strings.Builder
		err := components.SortHeader(&b, components.SortHeaderProps{Column: test.column, Sort: components.TableSort(q, "id", "amount")},
			func(w io.Writer) error { return render.Text(w, "Head") })
		if err != nil || b.String() != test.want {
			t.Errorf("%q by %s:\n got %s, %v\nwant %s", test.query, test.column, b.String(), err, test.want)
		}
		if q.Encode() != query(t, test.query).Encode() {
			t.Errorf("%q: the query of the request changed to %q", test.query, q.Encode())
		}
	}
}

// "?" would stay in the address, and an empty link would keep the page number.
func TestPaginationFirstPage(t *testing.T) {
	for address, want := range map[string]string{
		"page=2":                 "?page=1",
		"page=2&action=edit":     "?page=1", // the page of a form with errors
		"page=2&sort=amount&q=a": "?q=a&amp;sort=amount",
	} {
		var b strings.Builder
		if err := components.Pagination(&b, components.PaginationProps{Page: 2, Pages: 2, Query: query(t, address)}, nil); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(b.String(), `href="`+want+`"`); n != 2 {
			t.Errorf("%s: %d links to %s, want 2 (Previous and 1): %s", address, n, want, b.String())
		}
	}
}

func TestPagination(t *testing.T) {
	for _, test := range []struct {
		page        string
		pages       int
		want, links string
	}{
		{"", 0, "", ""},
		{"", 1, "", ""},
		{"", 2, "Previous [1] 2 Next", "?q=a ?page=2&q=a ?page=2&q=a"},
		{"2", 2, "Previous 1 [2] Next", "?q=a ?q=a ?page=2&q=a"},
		{"1", 4, "Previous [1] 2 3 4 Next", ""},
		{"1", 20, "Previous [1] 2 … 20 Next", ""},
		{"4", 20, "Previous 1 2 3 [4] 5 … 20 Next", ""},
		{"5", 20, "Previous 1 … 4 [5] 6 … 20 Next", ""},
		{"17", 20, "Previous 1 … 16 [17] 18 19 20 Next", ""},
		{"20", 20, "Previous 1 … 19 [20] Next", ""},
		{"0", 20, "Previous [1] 2 … 20 Next", ""},
		{"-3", 20, "Previous [1] 2 … 20 Next", ""},
		{"abc", 20, "Previous [1] 2 … 20 Next", ""},
		{"99", 20, "Previous 1 … 19 [20] Next", ""},
	} {
		q := url.Values{"q": {"a"}, "page": {test.page}}
		var b strings.Builder
		props := components.PaginationProps{Page: components.TablePage(q, test.pages), Pages: test.pages, Query: q, Label: "Pages"}
		if err := components.Pagination(&b, props, nil); err != nil {
			t.Fatal(err)
		}
		var words, links []string
		for _, tag := range strings.Split(b.String(), "<")[1:] {
			name, text, _ := strings.Cut(tag, ">")
			if strings.Contains(name, `aria-current="page"`) {
				text = "[" + text + "]"
			}
			if strings.TrimSpace(text) != "" {
				words = append(words, text)
			}
			if _, href, ok := strings.Cut(name, `href="`); ok {
				href, _, _ = strings.Cut(href, `"`)
				links = append(links, strings.ReplaceAll(href, "&amp;", "&"))
			}
		}
		if got := strings.Join(words, " "); got != test.want {
			t.Errorf("page %q of %d = %s, want %s", test.page, test.pages, got, test.want)
		}
		if got := strings.Join(links, " "); test.links != "" && got != test.links {
			t.Errorf("page %q of %d links to %s, want %s", test.page, test.pages, got, test.links)
		}
	}
}
