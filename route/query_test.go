package route

import (
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

type listQuery struct {
	Text   string `name:"q"`
	Status string `oneof:"open paid"`
	Sort   string `default:"due" oneof:"due customer"`
	Desc   bool
	Page   int     `default:"1" min:"1"`
	Size   int64   `max:"100"`
	Rate   float64 `min:"-1.5" max:"5"`
	Since  time.Time
	Tags   []string `oneof:"vip rush"`
}

func read(address string) listQuery {
	return ReadQuery[listQuery](&http.Request{URL: &url.URL{RawQuery: address}})
}

func TestQuery(t *testing.T) {
	normal := listQuery{Sort: "due", Page: 1}
	with := func(change func(*listQuery)) listQuery { q := normal; change(&q); return q }
	for _, test := range []struct {
		address string
		want    listQuery
		link    string // of what was read
	}{
		{"", normal, "/x"},
		{"q=&status=&sort=&desc=&page=&size=&rate=&since=&tags=", normal, "/x"},
		{"status=nope&sort=Due&desc=maybe&page=abc&size=101&rate=NaN&since=2026-02-30&tags=x", normal, "/x"},
		{"page=0&size=0&rate=-0&desc=false&since=0001-01-01", normal, "/x"},
		{"page=-1&size=99999999999999999999&rate=1e999&unknown=1", normal, "/x"},
		{"page=1&sort=due", normal, "/x"},
		{"%zz&page=2", with(func(q *listQuery) { q.Page = 2 }), "/x?page=2"},
		{"desc=on&page=%2B7&page=8&rate=2.50", with(func(q *listQuery) { q.Desc, q.Page, q.Rate = true, 7, 2.5 }), "/x?desc=true&page=7&rate=2.5"},
		{"tags=rush&tags=no&tags=vip&size=-3", with(func(q *listQuery) { q.Tags, q.Size = []string{"rush", "vip"}, -3 }), "/x?size=-3&tags=rush&tags=vip"},
		{"since=2026-12-31&sort=customer&status=paid&q=a%26b+%22%C3%A9", with(func(q *listQuery) {
			q.Since, q.Sort, q.Status, q.Text = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), "customer", "paid", `a&b "é`
		}), "/x?q=a%26b+%22%C3%A9&status=paid&sort=customer&since=2026-12-31"},
	} {
		got := read(test.address)
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: read %+v, want %+v", test.address, got, test.want)
		}
		if link := QueryLink("/x", got); link != test.link {
			t.Errorf("%s: link %s, want %s", test.address, link, test.link)
		}
	}

	// What the fields cannot have stays out of links, and so do zero values.
	for _, q := range []listQuery{{}, {Status: "nope", Page: -1, Rate: math.Inf(1), Size: 101, Tags: []string{"", "x"}}} {
		if link := QueryLink("/x", q); link != "/x" {
			t.Errorf("%+v: %s", q, link)
		}
	}
	if link := QueryLink("", listQuery{Page: 2}); link != "" {
		t.Errorf("without a path: %s", link)
	}
	if v := QueryValues(listQuery{Page: 2, Sort: "due", Tags: []string{"vip", "rush"}}); v.Encode() != "page=2&tags=vip&tags=rush" {
		t.Errorf("values %v", v)
	}
	late := time.Date(2026, 12, 31, 23, 59, 0, 0, time.FixedZone("", -8*3600))
	if link := QueryLink("/x", listQuery{Since: late}); link != "/x?since=2026-12-31" {
		t.Errorf("a time in a zone: %s", link)
	}

	defer func() {
		if err, _ := recover().(string); !strings.Contains(err, "field Page of the query") {
			t.Errorf("a bad tag: %s", err)
		}
	}()
	ReadQuery[struct {
		Page int `defualt:"1"`
	}](httptest.NewRequest("GET", "/", nil))
}

// Any address gives a query whose link leads to the same query.
func FuzzQuery(f *testing.F) {
	f.Add("q=a&page=2&desc=1&tags=vip&tags=rush")
	f.Add("rate=0.1&size=9007199254740993&since=9999-12-31&q=%ff%00")
	f.Fuzz(func(t *testing.T, address string) {
		q := read(address)
		link := QueryLink("/x", q)
		_, rest, found := strings.Cut(link, "?")
		if found && rest == "" {
			t.Errorf("a bare ? in %s", link)
		}
		if again := read(rest); !reflect.DeepEqual(again, q) {
			t.Errorf("%q: %+v, then %+v by %s", address, q, again, link)
		}
		if values, _ := url.ParseQuery(rest); !reflect.DeepEqual(values, QueryValues(q)) {
			t.Errorf("%s has other values than %v", link, QueryValues(q))
		}
		if q.Page < 1 || q.Size > 100 || q.Sort != "due" && q.Sort != "customer" {
			t.Errorf("%q: %+v", address, q)
		}
	})
}

func BenchmarkReadQuery(b *testing.B) {
	r := httptest.NewRequest("GET", "/x?q=acme&status=paid&sort=customer&desc=true&page=3", nil)
	for b.Loop() {
		ReadQuery[listQuery](r)
	}
}

func BenchmarkQueryLink(b *testing.B) {
	q := listQuery{Text: "acme", Status: "paid", Sort: "customer", Desc: true, Page: 3}
	for b.Loop() {
		QueryLink("/x", q)
	}
}
