package render

import (
	"bytes"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestSrcset(t *testing.T) {
	one := func(url string) []ImageSource { return []ImageSource{{URL: url, Width: 8}} }
	for _, tc := range []struct {
		name string
		in   []ImageSource
		want string
	}{
		{"nil", nil, ``},
		{"empty", []ImageSource{}, ``},
		{"nothing left", []ImageSource{{URL: "javascript:alert(1)", Width: 1}, {Width: 2}, {URL: "  ", Density: 2}}, ``},
		{"widths", []ImageSource{{URL: "/a.jpg", Width: 480}, {URL: "/b.jpg", Width: 1600}}, ` srcset="/a.jpg 480w, /b.jpg 1600w"`},
		{"densities", []ImageSource{{URL: "/a", Density: 1}, {URL: "/b", Density: 1.5}, {URL: "/c", Density: 2}, {URL: "/d", Density: 1e21}}, ` srcset="/a 1x, /b 1.5x, /c 2x, /d 1000000000000000000000x"`},
		{"mix", []ImageSource{{URL: "/a", Width: 400}, {URL: "/b", Density: 2}, {URL: "/c"}, {URL: "/d", Width: 800, Density: 3}}, ` srcset="/a 400w, /b 2x, /c, /d 800w"`},
		{"not set", []ImageSource{{URL: "/a", Width: -1, Density: -2}, {URL: "/b", Density: math.NaN()}, {URL: "/c", Density: math.Inf(1)}, {URL: "/d", Density: math.Inf(-1)}, {URL: "/e", Width: -1, Density: 2}}, ` srcset="/a, /b, /c, /d, /e 2x"`},
		{"refused first", []ImageSource{{URL: "data:image/png;base64,aa", Width: 1}, {URL: "/b", Width: 2}, {URL: "/c\td", Width: 3}, {URL: "/e", Width: 4}}, ` srcset="/b 2w, /e 4w"`},

		{"comma inside", one("/image/width=400,quality=75/a.jpg"), ` srcset="/image/width=400,quality=75/a.jpg 8w"`},
		{"comma at the start", one(",,a.jpg"), ` srcset="%2C%2Ca.jpg 8w"`},
		{"comma at the end", one("/a.jpg?x=1,,"), ` srcset="/a.jpg?x=1%2C%2C 8w"`},
		{"only commas", one(",,"), ` srcset="%2C%2C 8w"`},
		{"spaces", one(" /my photo, 2.jpg "), ` srcset="/my%20photo,%202.jpg 8w"`},
		{"space and comma at the end", one("/a ,"), ` srcset="/a%20%2C 8w"`},
		{"tab", one("/a\tb.jpg"), ``},
		{"newline", one("/a\nb.jpg"), ``},
		{"quotes", one(`/a"b'c`), ` srcset="/a&#34;b&#39;c 8w"`},
		{"markup", one("/a?b=1&c=<d>"), ` srcset="/a?b=1&amp;c=&lt;d&gt; 8w"`},
		{"umlaut", one("/für.jpg"), ` srcset="/für.jpg 8w"`},
		{"escaped already", one("/a%20b%2C.jpg"), ` srcset="/a%20b%2C.jpg 8w"`},
		{"javascript", one("JavaScript:alert(1)"), ``},
		{"javascript after a comma", one(",javascript:alert(1)"), ``},
		{"data", one("data:image/png;base64,aa"), ``},
		{"other host", one("//cdn.example/a.jpg"), ` srcset="//cdn.example/a.jpg 8w"`},
		{"another candidate", one("/a 1w, https://evil.example/b"), ` srcset="/a%201w,%20https://evil.example/b 8w"`},
		{"another attribute", one(`/a" onerror="alert(1)`), ` srcset="/a&#34;%20onerror=&#34;alert(1) 8w"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buffer bytes.Buffer
			var other strings.Builder // any writer works
			if err := Srcset(&buffer, tc.in); err != nil {
				t.Fatal(err)
			}
			if err := Srcset(&other, tc.in); err != nil {
				t.Fatal(err)
			}
			if buffer.String() != tc.want || other.String() != tc.want {
				t.Errorf("got  %s\nand  %s\nwant %s", &buffer, &other, tc.want)
			}
		})
	}
}

// shortWriter fails after some writes.
type shortWriter struct{ left int }

func (w *shortWriter) Write(p []byte) (int, error) {
	if w.left--; w.left < 0 {
		return 0, errShort
	}
	return len(p), nil
}

var errShort = strconv.ErrRange

func TestSrcsetWriterError(t *testing.T) {
	sources := []ImageSource{{URL: ",a b,", Width: 1}, {URL: "/b", Density: 2}}
	for n := range 100 {
		w := &shortWriter{left: n}
		err := Srcset(w, sources)
		if err == nil {
			if n < 10 {
				t.Errorf("no error after %d writes", n)
			}
			return
		}
		if w.left < -1 {
			t.Fatalf("writes after the error at %d", n)
		}
	}
	t.Fatal("always fails")
}

// candidate is what a browser reads from a srcset.
type candidate struct {
	url     string
	width   int
	density float64
}

var (
	integer = regexp.MustCompile(`^[0-9]+$`)
	decimal = regexp.MustCompile(`^-?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:[eE][-+]?[0-9]+)?$`)
)

// parseSrcset is "parse a srcset attribute" of the HTML standard. ok is false
// if there was a parse error, or a candidate that browsers drop.
func parseSrcset(in string) (out []candidate, ok bool) {
	space := func(c byte) bool { return strings.IndexByte("\t\n\f\r ", c) >= 0 }
	ok = true
	for i := 0; ; {
		commas := 0
		for i < len(in) && (space(in[i]) || in[i] == ',') {
			if in[i] == ',' {
				commas++
			}
			i++
		}
		if commas > 0 {
			ok = false
		}
		if i == len(in) {
			return out, ok
		}
		start := i
		for i < len(in) && !space(in[i]) {
			i++
		}
		c := candidate{url: in[start:i]}
		var descriptors []string
		if trimmed := strings.TrimRight(c.url, ","); trimmed != c.url {
			ok = ok && len(c.url)-len(trimmed) == 1
			c.url = trimmed
		} else {
			current, parens := "", false
			add := func() {
				if current != "" {
					descriptors = append(descriptors, current)
				}
				current = ""
			}
			for ; i < len(in); i++ {
				b := in[i]
				if !parens && b == ',' {
					i++
					break
				}
				if !parens && space(b) {
					add()
					continue
				}
				current += string(b)
				parens = b == '(' || parens && b != ')'
			}
			add()
		}
		good := true
		for _, d := range descriptors {
			number, unit := d[:len(d)-1], d[len(d)-1]
			set := c.width != 0 || c.density != 0
			switch {
			case unit == 'w' && integer.MatchString(number):
				c.width, _ = strconv.Atoi(number)
				good = good && !set && c.width != 0
			case unit == 'x' && decimal.MatchString(number):
				c.density, _ = strconv.ParseFloat(number, 64)
				good = good && !set && c.density >= 0
			default:
				good = false
			}
		}
		if good {
			out = append(out, c)
		} else {
			ok = false
		}
	}
}

func TestParseSrcset(t *testing.T) {
	for in, want := range map[string][]candidate{
		"a 1w, b 2x,c":         {{"a", 1, 0}, {"b", 0, 2}, {"c", 0, 0}},
		"a,b 1w":               {{"a,b", 1, 0}},
		"a, b":                 {{"a", 0, 0}, {"b", 0, 0}},
		",a 1w":                {{"a", 1, 0}},
		"a 1w 2x, b (1, 2) 1w": nil,
	} {
		got, _ := parseSrcset(in)
		if len(got) != len(want) {
			t.Errorf("%+v: %v, want %v", in, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%+v: %v, want %v", in, got, want)
			}
		}
	}
}

// FuzzSrcset checks that a browser reads exactly the sources that went in.
func FuzzSrcset(f *testing.F) {
	f.Add("/a.jpg", "/b.jpg", 480, 0, 0.0, 2.0)
	f.Add("/w=4,q=7/a.jpg,", ",b c,", 0, -1, math.NaN(), math.Inf(1))
	f.Add(`/a" onerror="x`, "/a 1w, //evil.example/b", 1, 2, 3.0, 1e-9)
	f.Add("javascript:x", "data:,a", 1, 2, 3.0, 4.0)
	f.Add("/ü\u00a0\u2028\x85 (a, b)", "&#44;&comma;<\xff", 1, 2, 3.0, 4.0)
	f.Fuzz(func(t *testing.T, url1, url2 string, width1, width2 int, density1, density2 float64) {
		in := []ImageSource{{url1, width1, density1}, {url2, width2, density2}}
		var want []candidate
		for _, s := range in {
			c := candidate{url: SafeURL(s.URL)}
			if c.url == "" || c.url == "#ZgotmplZ" {
				continue
			}
			if s.Width > 0 {
				c.width = s.Width
			} else if s.Density > 0 && s.Density <= math.MaxFloat64 {
				c.density = s.Density
			}
			want = append(want, c)
		}
		var b bytes.Buffer
		if err := Srcset(&b, in); err != nil {
			t.Fatal(err)
		}
		attrs := attributes(t, "<img"+b.String()+">")
		if len(want) == 0 {
			if b.Len() != 0 {
				t.Fatalf("%+v: got %s, want nothing", in, &b)
			}
			return
		}
		if len(attrs) != 1 {
			t.Fatalf("%+v: attributes %q", in, attrs)
		}
		got, ok := parseSrcset(attrs["srcset"])
		if !ok || len(got) != len(want) {
			t.Fatalf("%+v: a browser reads %v (valid: %v) from %s", in, got, ok, &b)
		}
		decode := strings.NewReplacer("%20", " ", "%2C", ",").Replace
		for i, c := range got {
			w := want[i]
			if c.width != w.width || c.density != w.density || decode(c.url) != decode(w.url) ||
				strings.Count(c.url, ",") != strings.Count(strings.Trim(w.url, ","), ",") {
				t.Errorf("%+v: a browser reads %v from %s, want %v", in, c, &b, w)
			}
		}
	})
}

var fourSources = []ImageSource{
	{URL: "/photos/width=480,quality=75/lake.jpg", Width: 480}, {URL: "/photos/width=800,quality=75/lake.jpg", Width: 800},
	{URL: "/photos/width=1600,quality=75/lake.jpg", Width: 1600}, {URL: "/photos/lake 2.jpg?a=1&b=2", Density: 1.5},
}

func TestSrcsetAllocates(t *testing.T) {
	var out bytes.Buffer
	out.Grow(1 << 10)
	if n := testing.AllocsPerRun(100, func() {
		out.Reset()
		_ = Srcset(&out, fourSources)
	}); n != 0 {
		t.Errorf("%v allocations, want none", n)
	}
}

func BenchmarkSrcset(b *testing.B) {
	var out bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		out.Reset()
		if err := Srcset(&out, fourSources); err != nil {
			b.Fatal(err)
		}
	}
}
