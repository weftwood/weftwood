package mail

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/render"
)

func TestPlainText(t *testing.T) {
	for _, tc := range []struct{ name, html, want string }{
		{"empty", ``, ""},
		{"paragraphs", `<h1>Hi</h1><p>One  two
			three</p><p>Four</p>`, "Hi\n\nOne two three\n\nFour"},
		{"inline spaces", `<p>a <b>b</b> c<i> d</i></p>`, "a b c d"},
		{"entities", `<p>a &amp; b&nbsp;c &lt;script&gt;</p>`, "a & b c <script>"},
		{"head", `<!doctype html><html lang="en"><head><title>T</title><style>p { color: red }</style></head><body><p>x</p></body></html>`, "x"},
		{"hidden", `<div style="color:red; DISPLAY : none">pre</div><p hidden>no</p><p>yes</p><!-- c -->`, "yes"},
		{"not hidden", `<p style="x-display:none">yes</p>`, "yes"},
		{"break", `<p>a<br>b<br/><br><br>c</p>`, "a\nb\n\nc"},
		{"rule", `<p>a</p><hr><p>b</p>`, "a\n\n---\n\nb"},
		{"divs", `<div>a</div><div>b</div>`, "a\nb"},
		{"lists", `<p>x</p><ul><li>a</li><li>b<ol start="3"><li>c</li><li>d</li></ol></li><li></li></ul><p>y</p>`, "x\n\n- a\n- b\n  3. c\n  4. d\n\ny"},
		{"wrapped item", `<ul><li><p>a</p><p>b</p></li></ul>`, "- a\n\n  b"},
		{"link", `<p>See <a href="https://a.test/x?a=1&amp;b=2"><b>the docs</b></a>.</p>`, "See the docs (https://a.test/x?a=1&b=2)."},
		{"link space", `<p><a href="https://a.test/">docs </a>now</p>`, "docs (https://a.test/) now"},
		{"bare link", `<p><a href="https://a.test/">https://a.test/</a></p>`, "https://a.test/"},
		{"mail link", `<p><a href="mailto:a@b.test">a@b.test</a> <a href="tel:+123">+123</a></p>`, "a@b.test +123"},
		{"empty link", `<p>x <a href="https://a.test/"></a></p>`, "x https://a.test/"},
		{"image link", `<a href="https://a.test/"><img src="https://a.test/i.png" alt="Logo"></a>`, "Logo (https://a.test/)"},
		{"cid image", `<p><img src="cid:logo" alt="Logo"></p>`, "Logo"},
		{"cid image with domain", `<p><img src="cid:logo@example.com" alt="Logo"></p>`, "Logo"},
		{"cid image link", `<a href="https://a.test/"><img src="cid:logo@example.com" alt="Logo"></a>`, "Logo (https://a.test/)"},
		{"fragment", `<a href="#top">Top</a>`, "Top"},
		{"layout table", `<table role="presentation"><tbody><tr><td>a</td><td><p>b</p></td></tr></tbody></table>`, "a\n\nb"},
		{"data table", `<table><thead><tr><th>Item</th><th>Price</th></tr></thead><tbody><tr><td>Tea <b>cup</b></td><td>4</td></tr><tr><td></td><td></td></tr></tbody></table>`, "Item | Price\nTea cup | 4"},
		{"data in layout", `<table role="presentation"><tbody><tr><td><table><tbody><tr><td>a</td><td>b</td></tr></tbody></table></td></tr></tbody></table>`, "a | b"},
		{"pre", "<pre>a  <b>b</b> c  \n\n  d</pre>", "a  b c\n\n  d"},
		{"controls", "<p>a\x00b\r\nc\u0085d\x1b[31m</p>", "ab c d[31m"},
		{"invalid UTF-8", "<p>a\xffb</p>", "a\uFFFDb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := fromHTML(tc.html)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSuffix(m.Text, "\n"); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
			if m.HTML != tc.html {
				t.Error("HTML changed")
			}
		})
	}
}

func TestRejectedMarkup(t *testing.T) {
	for html, want := range map[string]string{
		`<script>x</script>`:                                   "<script>",
		`<p><input type="text"></p>`:                           "<input>",
		`<form action="https://a.test/"></form>`:               "<form>",
		`<link rel="stylesheet" href="https://a.test">`:        "<link>",
		`<base href="https://a.test/">`:                        "<base>",
		`<div data-island="x"></div>`:                          "island",
		`<p onclick="x">a</p>`:                                 "onclick on <p>",
		`<img src="https://a.test/a" srcset="b 2x">`:           "srcset on <img>",
		`<meta http-equiv="refresh" content="0">`:              "http-equiv",
		`<a href="/SECRET">a</a>`:                              "absolute",
		`<a href="//a.test/SECRET">a</a>`:                      "absolute",
		`<a href="">a</a>`:                                     "absolute",
		`<a href="https:///SECRET">a</a>`:                      "absolute",
		`<a href="ftp://a.test/SECRET">a</a>`:                  "absolute",
		`<a href="https://a.test/%zzSECRET">a</a>`:             "absolute",
		`<a href="mailto:">a</a>`:                              "absolute",
		`<img src="mailto:a@b.test">`:                          "absolute",
		`<img src="#x">`:                                       "absolute",
		`<a href="cid:SECRET">a</a>`:                           "absolute",
		`<td background="cid:SECRET"></td>`:                    "absolute",
		`<img src="cid:">`:                                     "invalid cid URL",
		`<img src="cid://SECRET/a">`:                           "invalid cid URL",
		`<img src="cid:SECRET%40a">`:                           "invalid cid URL",
		`<img src="cid:SECRET?a=1">`:                           "invalid cid URL",
		`<img src="cid:SECRET#frag">`:                          "invalid cid URL",
		`<img src="cid:<SECRET>">`:                             "invalid cid URL",
		`<img src="cid:bad SECRET">`:                           "invalid cid URL",
		`<img src="cid:éSECRET">`:                              "invalid cid URL",
		`<img src="cid:` + strings.Repeat("SECRET", 50) + `">`: "invalid cid URL",
		`<td background="bg.png"></td>`:                        "background on <td>",
		`<a href="#ZgotmplZ">a</a>`:                            "unsafe URL",
		`<p>a`:                                                 "unclosed <p>",
		`<p>a</div>`:                                           "closing tag </div>",
		`</p>`:                                                 "closing tag </p>",
		`<p class='a'>a</p>`:                                   "malformed <p>",
		`<p class=a>a</p>`:                                     "malformed <p>",
		`<!-- a`:                                               "unclosed comment",
		`<!doctype`:                                            "unclosed declaration",
		`<title>a`:                                             "unclosed <title>",
		`a < b`:                                                "malformed tag",
		strings.Repeat("<div>", 1000):                          "too deeply",
	} {
		_, err := fromHTML(html)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "SECRET") || !IsPermanent(err) {
			t.Errorf("%.60s: got %v, want %q", html, err, want)
		}
	}
}

func TestNew(t *testing.T) {
	type props struct{ Name string }
	component := func(w io.Writer, p props, _ render.Children) error {
		io.WriteString(w, "<html><head><title>Hello \n ")
		render.Text(w, p.Name)
		_, err := io.WriteString(w, `</title></head><body><p>Hi</p></body></html>`)
		return err
	}
	m, err := New(component, props{"Ada & <Bob>\r\nBcc: x@y.test"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "Hello Ada & <Bob> Bcc: x@y.test" || m.Text != "Hi\n" {
		t.Fatalf("subject %q, text %q", m.Subject, m.Text)
	}
	broken := errors.New("broken")
	_, err = New(func(io.Writer, props, render.Children) error { return broken }, props{})
	if !errors.Is(err, broken) {
		t.Fatalf("component error = %v", err)
	}
}

func FuzzHTML(f *testing.F) {
	for _, seed := range []string{
		`<!doctype html><html><head><title>a</title></head><body><p class="x" hidden>a&amp;b</p></body></html>`,
		`<ul><li>a<ol><li>b</li></ol></li></ul><table><tbody><tr><td>a</td></tr></tbody></table>`,
		`<a href="https://a.test/">x</a><pre> a

 b</pre><br/><hr><img src="https://a.test/" alt="&#13;&#0;">`,
		`<!--`, `</`, `<a `, `<p a="`, "\x00\xff",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		m, err := fromHTML(src)
		if err != nil {
			return
		}
		if strings.ContainsAny(m.Text+m.Subject, "\x00\r") || strings.Contains(m.Subject, "\n") {
			t.Fatalf("control character in text %q or subject %q", m.Text, m.Subject)
		}
		m.To = []Address{{Address: "a@b.test"}}
		m.From = m.To[0]
		if data, err := m.Bytes(); err == nil {
			checkWire(t, data)
		} else if !IsPermanent(err) {
			t.Fatal(err)
		}
	})
}
