package compiler

import (
	"regexp"
	"strings"
	"testing"
)

func TestTextSpace(t *testing.T) {
	static := regexp.MustCompile(`WriteStatic\(\w+, "[^"]*", \d+, "((?:[^"\\]|\\.)*)"\)`)
	for _, test := range []struct{ source, want string }{
		{"<p>\n\t<b>a</b>\n\tBy {x}\n</p>", "<p><b>a</b>By |</p>"},
		{"<p>{x} of\n\tmany <b>b</b>\n</p>", "<p>| of many <b>b</b></p>"},
		{"<p>\n\tone  \n\n\t two\t\n</p>", "<p>one two</p>"},
		{"<p>\r\n\tBy {x} \r\n\tand {x}\r\n</p>", "<p>By |and |</p>"},
		{"<p>\n\tBy\n\t{x}\n</p>", "<p>By|</p>"},
		{"<p> {x} </p>", "<p> | </p>"},
		{"<p>\n\tif x != \"\" {\n\t\tBy {x}\n\t}\n</p>", "<p>|By |</p>"},
	} {
		out, diags := CompileAssets("a.weft", []byte("package a\ncomponent A(x string) {\n"+test.source+"\n}\n"))
		if out.Go == nil {
			t.Fatal(diags)
		}
		var got []string
		for _, m := range static.FindAllStringSubmatch(string(out.Go), -1) {
			got = append(got, m[1])
		}
		if s := strings.Join(got, "|"); s != test.want {
			t.Errorf("%q\n got %s\nwant %s", test.source, s, test.want)
		}
	}
}
