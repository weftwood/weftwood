package main

import (
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/examples/ui-gallery/components"
	"github.com/weftwood/weftwood/render"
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
