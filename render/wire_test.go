package render

import (
	"bytes"
	"encoding/json"
	"html"
	"math"
	"reflect"
	"strings"
	"testing"

	nethtml "golang.org/x/net/html"
)

type wireRow struct {
	Z     string
	ID    int64    `json:"id"`
	Title string   `json:"title"`
	Done  bool     `json:"done"`
	Price float64  `json:"_price"`
	Small uint8    `json:"small"`
	Tags  []string `json:"tags"`
}

type wireTree struct {
	Rows []wireRow  `json:"rows"`
	Kids []wireTree `json:"kids"`
	Bin  []byte     `json:"bin"`
}

// wireMap is the plain way to say what WireState encodes.
func wireMap(v reflect.Value) any {
	switch v.Kind() {
	case reflect.Struct:
		m := map[string]any{}
		for i := range v.NumField() {
			key, _ := WireKey(v.Type().Field(i).Name, string(v.Type().Field(i).Tag))
			m[key] = wireMap(v.Field(i))
		}
		return m
	case reflect.Slice:
		list := make([]any, v.Len())
		for i := range list {
			list[i] = wireMap(v.Index(i))
		}
		return list
	}
	return v.Interface()
}

// FuzzWireState checks that state is encoded as json.Marshal does it, and that
// a browser reads the same state from the attribute.
func FuzzWireState(f *testing.F) {
	f.Add("it's", int64(-3), 1e21, byte(7))
	f.Add("\x00\x01\b\t\n\f\r\x1f\x7f\"\\/<>&'", int64(1), 1e-7, byte(0))
	f.Add("\u2028\u2029\u202a\u00e2\u0800 \U0001F600 &quot; &#39; ' data-x='", int64(1<<53-1), math.Copysign(0, -1), byte(255))
	f.Add("\xe2\x80", int64(0), 5e-324, byte(1))
	f.Add("'><script>alert(1)</script>", int64(0), 123456789.125, byte(1))
	f.Fuzz(func(t *testing.T, s string, n int64, x float64, c byte) {
		n %= 1 << 53
		row := wireRow{Z: s, ID: n, Title: s + s, Done: n > 0, Price: x, Small: c, Tags: []string{s, "", s}}
		value := wireTree{Rows: []wireRow{row, {}}, Kids: []wireTree{{Bin: []byte{c, 0}}, {Rows: []wireRow{row}}}}
		state, err := WireState(value)
		if s != strings.ToValidUTF8(s, "") || math.IsNaN(x) || math.IsInf(x, 0) {
			if err == nil {
				t.Fatalf("accepted %q, %v", s, x)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(wireMap(reflect.ValueOf(value)))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(state.(wireJSON)); got != string(want) {
			t.Fatalf("got  %s\nwant %s", got, want)
		}
		// The second form is how hand-written components pass state.
		for _, state := range []any{state, value} {
			var page bytes.Buffer
			if err := IslandOpen(&page, "div", "Card", OnLoad, state); err != nil {
				t.Fatal(err)
			}
			attrs := attributes(t, page.String())
			if state != nil && len(attrs) != 4 {
				t.Fatalf("attributes: %q", attrs)
			}
			if _, encoded := state.(wireJSON); encoded && attrs["data-state"] != string(want) {
				t.Fatalf("a browser reads %q, want %q", attrs["data-state"], want)
			}
			if !json.Valid([]byte(attrs["data-state"])) {
				t.Fatalf("not JSON: %s", attrs["data-state"])
			}
		}
	})
}

// attributes parses page, which must be one tag, as a browser does.
func attributes(t *testing.T, page string) map[string]string {
	t.Helper()
	z := nethtml.NewTokenizer(strings.NewReader(page))
	if z.Next() != nethtml.StartTagToken {
		t.Fatalf("not a tag: %s", page)
	}
	out := map[string]string{}
	for _, a := range z.Token().Attr {
		out[a.Key] = a.Val
	}
	if z.Next() != nethtml.ErrorToken {
		t.Fatalf("more than one tag: %s", page)
	}
	return out
}

func FuzzEscape(f *testing.F) {
	f.Add("a & b < c > d \" e ' f")
	f.Add("\r\n\x00\xff")
	f.Fuzz(func(t *testing.T, s string) {
		var text, island bytes.Buffer
		if err := Text(&text, s); err != nil {
			t.Fatal(err)
		}
		if err := IslandValue(&island, s); err != nil {
			t.Fatal(err)
		}
		want := html.EscapeString(s)
		if text.String() != want {
			t.Errorf("Text(%q) = %q, want %q", s, &text, want)
		}
		want = strings.NewReplacer("\r", "&#13;", "\x00", "\uFFFD").Replace(want)
		if island.String() != want {
			t.Errorf("IslandValue(%q) = %q, want %q", s, &island, want)
		}
	})
}

func TestValueKinds(t *testing.T) {
	type name string
	type count int32
	var b bytes.Buffer
	for _, err := range []error{
		Value(&b, "a&"), Value(&b, name("<b")), Value(&b, -12), Value(&b, count(7)), Value(&b, int64(math.MinInt64)), Value(&b, uint64(math.MaxUint64)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	// Any writer works, not just a buffer.
	if err := Value(struct{ *bytes.Buffer }{&b}, 5); err != nil {
		t.Fatal(err)
	}
	if want := "a&amp;&lt;b-127-9223372036854775808184467440737095516155"; b.String() != want {
		t.Errorf("got  %s\nwant %s", &b, want)
	}
}

func BenchmarkIslandState(b *testing.B) {
	state := wireTree{}
	for i := range 200 {
		state.Rows = append(state.Rows, wireRow{ID: int64(i), Title: `Read "The Go Programming Language"`, Done: i%2 == 0, Tags: []string{"work"}})
	}
	var out bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		out.Reset()
		wire, err := WireState(state)
		if err != nil {
			b.Fatal(err)
		}
		if err := GeneratedIslandAttrs(&out, "Table", wire, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.SetBytes(int64(out.Len()))
}
