package compiler

import (
	"bytes"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evanw/esbuild/pkg/api"
)

// In these tests the markup is the body of a component.
var formatMarkup = []struct{ name, src, want string }{
	{"indentation",
		"<div>\n<p>\n      a\n   </p>\n  </div>",
		"\t<div>\n\t\t<p>\n\t\t\ta\n\t\t</p>\n\t</div>"},
	{"nesting", "<ul>\nfor _, n := range Ns {\n<li>\nif n > 1 {\n<b>\na\n</b>\n}\n</li>\n}\n</ul>",
		"\t<ul>\n\t\tfor _, n := range Ns {\n\t\t\t<li>\n\t\t\t\tif n > 1 {\n\t\t\t\t\t<b>\n\t\t\t\t\t\ta\n\t\t\t\t\t</b>\n\t\t\t\t}\n\t\t\t</li>\n\t\t}\n\t</ul>"},
	{"several tags on a line",
		"<table><tbody>\n  <tr><td>\n a\n </td></tr>\n</tbody></table>",
		"\t<table><tbody>\n\t\t<tr><td>\n\t\t\ta\n\t\t</td></tr>\n\t</tbody></table>"},
	{"a tag that opens in a text",
		"<p>a\nb <i>c\nd</i> e\nf</p>",
		"\t<p>a\n\t\tb <i>c\n\t\t\td</i> e\n\t\tf</p>"},
	{"void tags",
		"<div>\n<br>\n<input name='a'>\nb\n</div>",
		"\t<div>\n\t\t<br>\n\t\t<input name='a'>\n\t\tb\n\t</div>"},
	{"trailing space",
		"<p>a</p>  \n<p>b \t\nc</p>\t",
		"\t<p>a</p>\n\t<p>b\n\t\tc</p>"},
	{"blank lines",
		"<p>a</p>\n\n  \n\n<p>b\n\n\nc</p>",
		"\t<p>a</p>\n\n\t<p>b\n\n\t\tc</p>"},
	{"attributes",
		"<a  href = \"/a\"\ttitle= {N}   class='b' >c</a >",
		"\t<a href=\"/a\" title={N} class='b'>c</a>"},
	{"attributes on lines",
		"<a href=\"/a\"\n title={N}\n\n      class=\"b\">\nc\n</a>",
		"\t<a href=\"/a\"\n\t\ttitle={N}\n\t\tclass=\"b\">\n\t\tc\n\t</a>"},
	{"tag end on its own line",
		"<input\nname=\"a\"\n   >\n<Part\nN={1}\n   />",
		"\t<input\n\t\tname=\"a\"\n\t>\n\t<Part\n\t\tN={1}\n\t/>"},
	{"fields with a type",
		"<input  type = \"radio\"   weft:field={ F }  value={N+1}>\n<input type='hidden' weft:field = {F}>",
		"\t<input type=\"radio\" weft:field={F} value={N + 1}>\n\t<input type='hidden' weft:field={F}>"},
	{"self-closing tags",
		"<br/><Part/><Part  />",
		"\t<br /><Part /><Part />"},
	{"when an island loads",
		"<Part  weft:load = \"visible\"/>",
		"\t<Part weft:load=\"visible\" />"},
	{"expressions",
		"<p title={ N+1 }>{ N }{N+1}{ max( N,2 ) }</p>",
		"\t<p title={N + 1}>{N}{N + 1}{max(N, 2)}</p>"},
	{"expressions on lines",
		"<p>{\n max(N,\n2)\n}</p>\n<p>\n{max(\nN,\n2,\n)}\n</p>",
		"\t<p>{\n\t\tmax(N,\n\t\t\t2)\n\t}</p>\n\t<p>\n\t\t{max(\n\t\t\tN,\n\t\t\t2,\n\t\t)}\n\t</p>"},
	{"raw strings in expressions",
		"<p>\n{max(len(`a\n  b\n`),\n2)}\n</p>",
		"\t<p>\n\t\t{max(len(`a\n  b\n`),\n\t\t\t2)}\n\t</p>"},
	{"if",
		"if  N>1&&N<5   {\na\n}   else   if N==7{\nb\n}\nelse{\nc\n}",
		"\tif N > 1 && N < 5 {\n\t\ta\n\t} else if N == 7 {\n\t\tb\n\t} else {\n\t\tc\n\t}"},
	{"condition on lines",
		"if N>1 &&\nN<5 {\na\n}",
		"\tif N > 1 &&\n\t\tN < 5 {\n\t\ta\n\t}"},
	{"for",
		"for _,n:=range  Ns{\n{n}\n}",
		"\tfor _, n := range Ns {\n\t\t{n}\n\t}"},
	{"literal in a header",
		"for _, n := range ([]int{1,2}) {\n{n}\n}",
		"\tfor _, n := range ([]int{1,2}) {\n\t\t{n}\n\t}"},
	{"await",
		"await  n:=L{\n{n}\n}\npending{\na\n}   failed   {\nb\n}",
		"\tawait n := L {\n\t\t{n}\n\t} pending {\n\t\ta\n\t} failed {\n\t\tb\n\t}"},
	{"live",
		"live  n:=L {\n{n}\n}",
		"\tlive n := L {\n\t\t{n}\n\t}"},
	{"template comments",
		"{/* a */}\n<p>\n{/* b\n  c  \n\n*/ }\n</p>",
		"\t{/* a */}\n\t<p>\n\t\t{/* b\n\t\t  c\n\n\t\t*/}\n\t</p>"},
	{"Go comments",
		"{ N /* a */ }\nif N>1 /* a */ {\nb\n} /* c */ else {\nd\n}",
		"\t{ N /* a */ }\n\tif N>1 /* a */ {\n\t\tb\n\t} /* c */ else {\n\t\td\n\t}"},
	{"Go comment at the start of an expression",
		"{ /* a */ N }",
		"\t{ /* a */ N }"},
	{"space between tags",
		"<b>a</b> <i>b</i><i>c</i>  <b> d </b>",
		"\t<b>a</b> <i>b</i><i>c</i>  <b> d </b>"},
	{"space in a text",
		"a  b {N} c   {N}",
		"\ta  b {N} c   {N}"},
	{"space in a block on one line",
		"if N > 1 { a } else { <b>b</b> }",
		"\tif N > 1 { a } else { <b>b</b> }"},
	{"HTML comments",
		"<div>\n<!-- a\n b  \n-->\n</div>",
		"\t<div>\n\t\t<!-- a\n b  \n-->\n\t</div>"},
	{"pre",
		"<div>\n<pre>\n  a  \n    b <b>c</b>\n</pre>\n</div>",
		"\t<div>\n\t\t<pre>\n  a  \n    b <b>c</b>\n\t\t</pre>\n\t</div>"},
	{"code in pre",
		"<pre><code>\nif N > 1 {\n<b>a</b>\n}\n</code></pre>",
		"\t<pre><code>\n\t\tif N > 1 {\n\t\t\t<b>a</b>\n\t\t}\n\t</code></pre>"},
	{"textarea",
		"<div>\n<textarea>\n  a  \n\n\n { N+1 }\n</textarea>\n</div>",
		"\t<div>\n\t\t<textarea>\n  a  \n\n\n {N + 1}\n</textarea>\n\t</div>"},
	{"attribute values",
		"<p class=\" a\n   b  \n\">c</p>",
		"\t<p class=\" a\n   b  \n\">c</p>"},
	{"style",
		"<div>\n<style>\n  p {{ color:red }  \n\n\n</style>\n</div>",
		"\t<div>\n\t\t<style>\n  p {{ color:red }  \n\n\n</style>\n\t</div>"},
	{"script",
		"<div>\n<script type=\"application/json\">\n  [1,\n 2]\n </script>\n</div>",
		"\t<div>\n\t\t<script type=\"application/json\">\n  [1,\n 2]\n </script>\n\t</div>"},
	{"svg",
		"<svg viewBox='0 0 1 1' >\n<title> a\n b</title>\n<path d='M0\n 0'/>\n</svg>",
		"\t<svg viewBox='0 0 1 1'>\n\t\t<title> a\n b</title>\n\t\t<path d='M0\n 0' />\n\t</svg>"},
	{"words like keywords",
		"<p>\niffy\nforty\nbecause if x\n</p>",
		"\t<p>\n\t\tiffy\n\t\tforty\n\t\tbecause if x\n\t</p>"},
	{"CRLF",
		"<p>\r\na\r\n\r\n\r\nb</p>\r\n{`a\r\nb`}",
		"\t<p>\n\t\ta\n\n\t\tb</p>\n\t{`a\nb`}"},
	{"CRLF in output",
		"<p title=\"a\r\nb\">c</p>\r\n<textarea>a\r\nb</textarea>\r\n<!-- a\r\nb -->",
		"\t<p title=\"a\r\nb\">c</p>\n\t<textarea>a\r\nb</textarea>\n\t<!-- a\r\nb -->"},
}

// These are whole files.
var formatFiles = []struct{ name, src, want string }{
	{"Go",
		"package  views\nimport (\n\"strconv\"\n  \"fmt\"\n)\ntype  T struct{\nA int\nLong string\n}\n\n\n\nfunc f(a,b int)string{return fmt.Sprint(a+b)+strconv.Itoa(1)}\ncomponent  Page ( T T,N   int ){\n<p>{f(N,1)}</p>\n}\nvar x=1",
		"package views\n\nimport (\n\t\"fmt\"\n\t\"strconv\"\n)\n\ntype T struct {\n\tA    int\n\tLong string\n}\n\nfunc f(a, b int) string { return fmt.Sprint(a+b) + strconv.Itoa(1) }\ncomponent Page(T T, N int) {\n\t<p>{f(N, 1)}</p>\n}\n\nvar x = 1\n"},
	{"components",
		"package views\ncomponent A() {<b>a</b>} component B() {}\n// C is\n//   a component.\ncomponent C() {\n<i>c</i>\n} // after\n\n\n\ntype T int\n",
		"package views\n\ncomponent A() {<b>a</b>}\ncomponent B() {}\n\n// C is\n//   a component.\ncomponent C() {\n\t<i>c</i>\n} // after\n\ntype T int\n"},
	{"parameters on lines",
		"package views\n\ncomponent A(\nName string,\n  N int, // how many\n) {\n<p>a</p>\n}\n\ncomponent B(\nName string,\n  N int,\n) {\n<p>a</p>\n}\n",
		"package views\n\ncomponent A(\n\tName string,\n\tN int, // how many\n) {\n\t<p>a</p>\n}\n\ncomponent B(\n\tName string,\n\tN int,\n) {\n\t<p>a</p>\n}\n"},
	{"import after a component",
		"package views\n\ncomponent A() {\n<p>a</p>\n}\n\nimport  \"fmt\"\n\nvar _  = fmt.Sprint\n",
		"package views\n\ncomponent A() {\n\t<p>a</p>\n}\n\nimport  \"fmt\"\n\nvar _  = fmt.Sprint\n"},
	{"island",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland  component A(props AProps) {\n// about n\nstate  n=props.N\n\n\n  state rows  =  props.Rows // all\ncomputed m = n+1\n<script lang=\"ts\">\n  const add = () => {\n    n.set(n()+1)\n  }\n   \n</script>\n<ul  on:click={ () => add() }>\nfor _,row:=range rows key={ row.ID }{\nstate open=false\n<script lang=\"ts\">\n const x = 1\n   </script>\n<li>{ row.ID }</li>\n}\n</ul>\n}\n",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\t// about n\n\tstate n = props.N\n\n\tstate rows = props.Rows // all\n\tcomputed m = n + 1\n\t<script lang=\"ts\">\n\t\tconst add = () => {\n\t\t  n.set(n()+1)\n\t\t}\n\n\t</script>\n\t<ul on:click={() => add()}>\n\t\tfor _, row := range rows key={row.ID} {\n\t\t\tstate open = false\n\t\t\t<script lang=\"ts\">\n\t\t\t\tconst x = 1\n\t\t\t</script>\n\t\t\t<li>{row.ID}</li>\n\t\t}\n\t</ul>\n}\n"},
	{"template literals",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n    state n = props.N\n    <script lang=\"ts\">\n      const a = `x\n   y ${n() > 1 ? `\n  z` : { a: \"}\" }.a}\n w`;\n      const b = /[`/]/.test(a) ? 4 / 2 : \"`\";\n      n.set(a.length + Number(b));\n    </script>\n    <p on:click={() => {\n      n.set(`\n  q`.length);\n    }}>{n}</p>\n}\n",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\tstate n = props.N\n\t<script lang=\"ts\">\n\t\tconst a = `x\n   y ${n() > 1 ? `\n  z` : { a: \"}\" }.a}\n w`;\n\t\tconst b = /[`/]/.test(a) ? 4 / 2 : \"`\";\n\t\tn.set(a.length + Number(b));\n\t</script>\n\t<p on:click={() => {\n\t  n.set(`\n  q`.length);\n\t}}>{n}</p>\n}\n"},
	{"comment on lines in a script that is in place",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\tstate n = props.N\n\t<script lang=\"ts\">\n\t\t/* a\n\t\t * b\n\t\t */\n\t\tn.set(1)\n  </script>\n\t<p>{n}</p>\n}\n",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\tstate n = props.N\n\t<script lang=\"ts\">\n\t\t/* a\n\t\t * b\n\t\t */\n\t\tn.set(1)\n\t</script>\n\t<p>{n}</p>\n}\n"},
	{"comment on lines in a script that is not",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n    state n = props.N\n    <script lang=\"ts\">\n      /* a\n       * b\n       */\n      n.set(1)\n    </script>\n    <p>{n}</p>\n}\n",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\tstate n = props.N\n\t<script lang=\"ts\">\n      /* a\n       * b\n       */\n      n.set(1)\n\t</script>\n\t<p>{n}</p>\n}\n"},
	{"GLSL",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n  state n = props.N\n  <script lang=\"glsl\">\n    uniform int n;\n    void main() {\n      color = vec4(float(n)); // `\n    }\n  </script>\n  <canvas></canvas>\n}\n",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\tstate n = props.N\n\t<script lang=\"glsl\">\n\t\tuniform int n;\n\t\tvoid main() {\n\t\t  color = vec4(float(n)); // `\n\t\t}\n\t</script>\n\t<canvas></canvas>\n}\n"},
	{"CRLF in a script",
		"package views\r\n\r\ntype AProps struct {\r\n\tN    int\r\n\tRows []Row\r\n}\r\n\r\ntype Row struct {\r\n\tID string\r\n}\r\n\r\nisland component A(props AProps) {\r\n\tstate n = props.N\r\n\t<script lang=\"ts\">\r\n\t\tconst a = `x\r\ny`\r\n\t\tn.set(a.length)\r\n\t</script>\r\n\t<p>{n}</p>\r\n}\r\n",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\tstate n = props.N\n\t<script lang=\"ts\">\n\t\tconst a = `x\r\ny`\n\t\tn.set(a.length)\n\t</script>\n\t<p>{n}</p>\n}\n"},
	{"code after the script tag",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n  state n = props.N\n  <script lang=\"ts\">n.set(1)\n  n.set(2)</script>\n  <p>{n}</p>\n}\n",
		"package views\n\ntype AProps struct {\n\tN    int\n\tRows []Row\n}\n\ntype Row struct {\n\tID string\n}\n\nisland component A(props AProps) {\n\tstate n = props.N\n\t<script lang=\"ts\">n.set(1)\n  n.set(2)</script>\n\t<p>{n}</p>\n}\n"},
	{"one-line functions beside a component", "package views\n\nfunc metadata() {}\ncomponent A() {}\nfunc f(n int) {}\n",
		"package views\n\nfunc metadata() {}\ncomponent A() {}\nfunc f(n int) {}\n"},
	{"components on one line", "package views\n\n/* a */ component A() {} component B() {} // b\n",
		"package views\n\n/* a */\ncomponent A() {}\ncomponent B() {} // b\n"},
	{"comment in the type of a parameter", "package views\n\ncomponent A(N [/* a */]int,  M int) {}\n",
		"package views\n\ncomponent A(N [/* a */]int,  M int) {}\n"},
	{"empty comment", "package views\n//\ntype T int\n", "package views\n\ntype T int\n"},
	{"form feed in a script", "package views\n\ntype P struct{ N int }\n\nisland component A(p P) {\n\t<script lang=\"ts\">\n  let a = 1\n\f\n  </script>\n\t<p>{p.N}</p>\n}\n",
		"package views\n\ntype P struct{ N int }\n\nisland component A(p P) {\n\t<script lang=\"ts\">\n\t\t  let a = 1\n\t\t\f\n\t</script>\n\t<p>{p.N}</p>\n}\n"},
	{"data attributes without a value", "package views\n\ncomponent A() {\n\t<input   data-a/>\n\t<p data-b   data-c=\"\" >x</p>\n}\n",
		"package views\n\ncomponent A() {\n\t<input data-a />\n\t<p data-b data-c=\"\">x</p>\n}\n"},
	{"empty list", "package views\n\ntype P struct{ N int }\n\nisland component A(p P) {\n\tstate   rows=[]  P{  }\n\t<p>{len(rows)}</p>\n}\n",
		"package views\n\ntype P struct{ N int }\n\nisland component A(p P) {\n\tstate rows = []P{}\n\t<p>{len(rows)}</p>\n}\n"},
	{"blank line at the start of a shader", "package views\n\ntype P struct{ N int }\n\nisland component A(p P) {\n\tstate n = p.N\n\t<script lang=\"glsl\"> \n \n\t\tuniform int n;\n\t</script>\n\t<canvas></canvas>\n}\n",
		"package views\n\ntype P struct{ N int }\n\nisland component A(p P) {\n\tstate n = p.N\n\t<script lang=\"glsl\">\n\n\t\tuniform int n;\n\t</script>\n\t<canvas></canvas>\n}\n"},
}

func TestFormat(t *testing.T) {
	const before = "package views\n\ncomponent Part(N int) {\n\t{N}\n}\n\ncomponent Page(N int, Ns []int, L Late) {\n"
	for _, test := range formatMarkup {
		t.Run(test.name, func(t *testing.T) {
			testFormat(t, "views.weft", before+test.src+"\n}\n", before+test.want+"\n}\n")
		})
	}
	for _, test := range formatFiles {
		t.Run(test.name, func(t *testing.T) { testFormat(t, "views.weft", test.src, test.want) })
	}
}

func testFormat(t *testing.T, name, src, want string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	got, diags := Format(path, []byte(src), nil)
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s\n(%q)", got, want, got)
	}
	checkFormat(t, path, []byte(src), got)
}

// checkFormat compares what the compiler makes of a file and of its formatted
// version. It does not use the comparison of Format itself.
func checkFormat(t *testing.T, path string, src, out []byte) {
	t.Helper()
	if again, diags := Format(path, out, nil); len(diags) != 0 || !bytes.Equal(again, out) {
		t.Errorf("%s: formatting again gives:\n%s\ninstead of:\n%s\n%v", path, again, out, diags)
	}
	compile := routeCompiler(path)
	if compile == nil {
		compile = func(src []byte) (Output, []Diagnostic) { return CompileAssets(path, src) }
	}
	before, _ := compile(src)
	after, diags := compile(out)
	if before.Go == nil {
		return // Format allows errors in a formatted file, and in the rules of routes
	}
	if after.Go == nil {
		t.Fatalf("%s: the formatted file has errors: %v\n%s", path, diags, out)
	}
	if !slices.Equal(before.Literals, after.Literals) {
		t.Errorf("%s: the HTML differs:\n%q\n%q", path, before.Literals, after.Literals)
	}
	if before.SkeletonHash != after.SkeletonHash {
		t.Errorf("%s: the Go code differs:\n%s\n%s", path, before.Go, after.Go)
	}
	if a, b := clientCode(before.Client), clientCode(after.Client); a != b {
		t.Errorf("%s: the browser code differs:\n%s\n%s", path, a, b)
	}
}

// clientCode returns the program that esbuild sees, without the indentation and
// the line numbers of shaders.
func clientCode(src []byte) string {
	var text strings.Builder
	for line := range strings.Lines(string(src)) {
		if strings.Contains(line, "Shader.shader(") {
			for _, blank := range []string{`\t`, `\r`, `\n`, " "} {
				line = strings.ReplaceAll(line, blank, "")
			}
			line = line[:strings.LastIndex(line, ",")] + ");\n"
		}
		text.WriteString(line)
	}
	result := api.Transform(text.String(), api.TransformOptions{Loader: api.LoaderTS, MinifyWhitespace: true})
	if len(result.Errors) != 0 {
		return text.String()
	}
	return string(result.Code)
}

// repositoryFiles returns the .weft files of the repository, and what the
// templates in it make.
func repositoryFiles(t testing.TB) map[string][]byte {
	files := make(map[string][]byte)
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == "node_modules" || path != ".." && strings.HasPrefix(entry.Name(), ".")) {
			return filepath.SkipDir
		}
		if name := strings.TrimSuffix(path, ".tmpl"); strings.HasSuffix(name, ".weft") {
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if name != path {
				src = bytes.ReplaceAll(src, []byte("{{.RoutesPackage}}"), []byte("app"))
			}
			files[path] = src
		}
		return nil
	})
	if err != nil || len(files) < 90 {
		t.Fatalf("found %d files: %v", len(files), err)
	}
	return files
}

func TestFormatRepository(t *testing.T) {
	compared := 0
	for path, src := range repositoryFiles(t) {
		if out, _ := CompileAssets(path, src); out.Go != nil {
			compared++
		}
		out, diags := Format(path, src, nil)
		if len(diags) != 0 {
			t.Errorf("%s: %v", path, diags)
			continue
		}
		checkFormat(t, path, src, out)
	}
	if compared < 90 {
		t.Errorf("only %d files compile", compared)
	}
}

func TestFormatErrors(t *testing.T) {
	for _, src := range []string{
		"package views\n\ncomponent Page() {\n<p>a\n}\n",
		"package views\n\nfunc {\n\ncomponent Page() {\n<p>a</p>\n}\n",
		"package views\n\ncomponent Page() {\n<p>{a b}</p>\n}\n",
		"package views\n\nisland component Page(props Missing) {\n<p>a</p>\n}\n",
	} {
		out, diags := Format(filepath.Join(t.TempDir(), "views.weft"), []byte(src), nil)
		if out != nil || len(diags) == 0 {
			t.Errorf("%q: got %q, %v", src, out, diags)
		}
	}
	// A warning is no reason to refuse, or to report.
	out, diags := Format("views.weft", []byte("package views\n\ncomponent Page() {\n<img src=\"/a\">\n}\n"), nil)
	if out == nil || len(diags) != 0 {
		t.Errorf("got %q, %v", out, diags)
	}
}

// disturb changes the layout of a file at a few random places, often into
// something that still compiles.
func disturb(src string, seed uint64) string {
	rng := rand.New(rand.NewPCG(seed, 0))
	pieces := []string{" ", "  ", "\t", "\n", "\n", "\n\n\n", "\r\n", "\r", "\f", " \n ", "`", "'", "\"", "{", "}", "//", "/*", "*/",
		"{/* a\n b */}", "<!-- a\n b -->", "// a\n", "/* a */", "/* a\n b */", "{ 1 }", "{1+2}", "{`a\n b`}", "<b> a </b>", "<br/>",
		"<pre>\n a\n  <i>b</i>\n</pre>", "<textarea>\n a </textarea>", "\nif  1>0 {\n a }\n else { b }\n", "\nfor range  3 {a}\n", ";", "é", "\\"}
	for range rng.IntN(6) {
		at := rng.IntN(len(src) + 1)
		if rng.IntN(3) > 0 { // near existing space
			if i := strings.IndexAny(src[at:], " \n\t"); i >= 0 {
				at += i
			}
		}
		end := at
		if rng.IntN(4) == 0 {
			for end < len(src) && space(src[end]) {
				end++
			}
		}
		src = src[:at] + pieces[rng.IntN(len(pieces))] + src[end:]
	}
	return src
}

func FuzzFormat(f *testing.F) {
	for _, src := range repositoryFiles(f) {
		f.Add(string(src), uint64(0))
		f.Add(string(src), uint64(1))
	}
	for _, test := range formatFiles {
		f.Add(test.src, uint64(0))
	}
	f.Add("package a\n\ncomponent A(N int) {\n<p>\n{N}\n</p>\n}\n", uint64(3))
	path := filepath.Join(f.TempDir(), "fuzz.weft")
	f.Fuzz(func(t *testing.T, src string, seed uint64) {
		src = disturb(src, seed)
		out, diags := Format(path, []byte(src), nil)
		if len(diags) != 0 {
			// gofmt itself moves lines that have a form feed.
			if diags[0].Code == formatError && !strings.Contains(src, "\f") {
				t.Fatalf("%s\n%q\n%s", diags[0], src, formatSource(path, []byte(src), true))
			}
			return
		}
		checkFormat(t, path, []byte(src), out)
	})
}

// Format on save must feel instant.
func TestFormatIsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("measures")
	}
	files := repositoryFiles(t)
	var largest string
	start := time.Now()
	for path, src := range files {
		Format(path, src, nil)
		if len(src) > len(files[largest]) {
			largest = path
		}
	}
	t.Logf("%d files in %v", len(files), time.Since(start))
	for _, kind := range []string{"formatted", "to format"} {
		src := files[largest]
		if kind == "to format" {
			src = bytes.ReplaceAll(src, []byte("\n"), []byte("\n "))
		} else {
			src, _ = Format(largest, src, nil)
		}
		times := make([]time.Duration, 100)
		for i := range times {
			start := time.Now()
			if _, diags := Format(largest, src, nil); len(diags) != 0 {
				t.Fatal(diags)
			}
			times[i] = time.Since(start)
		}
		slices.Sort(times)
		t.Log(fmt.Sprintf("%s, %d bytes, %s: p50 %v, p90 %v", largest, len(src), kind, times[50], times[90]))
		if times[50] > 200*time.Millisecond { // with room for slow machines
			t.Errorf("%s: %v", kind, times[50])
		}
	}
}
