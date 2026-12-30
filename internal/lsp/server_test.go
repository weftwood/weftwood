package lsp

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// client talks to a server as an editor does.
type client struct {
	t        *testing.T
	out      *writer
	messages chan message
	next     int
	diags    map[string][]diagnostic
}

func start(t *testing.T) *client {
	t.Helper()
	fromClient, toServer := io.Pipe()
	fromServer, toClient := io.Pipe()
	c := &client{t: t, out: &writer{w: toServer}, messages: make(chan message, 1000), diags: make(map[string][]diagnostic)}
	exited := make(chan int, 1)
	go func() {
		exited <- Run(nil, "test", fromClient, toClient, t.Output())
		toClient.Close()
	}()
	go func() {
		defer close(c.messages)
		r := bufio.NewReader(fromServer)
		for {
			m, err := readMessage(r)
			if err != nil {
				return
			}
			c.messages <- m
		}
	}()
	c.request("initialize", map[string]any{})
	t.Cleanup(func() {
		c.request("shutdown", nil)
		_ = c.out.notify("exit", nil)
		if code := <-exited; code != 0 {
			t.Errorf("the server exited with %d", code)
		}
	})
	return c
}

func (c *client) receive(deadline <-chan time.Time) message {
	c.t.Helper()
	select {
	case m, ok := <-c.messages:
		if !ok {
			c.t.Fatal("the server closed the connection")
		}
		if m.Method == "textDocument/publishDiagnostics" {
			var p struct {
				URI         string
				Diagnostics []diagnostic
			}
			if err := json.Unmarshal(m.Params, &p); err != nil {
				c.t.Fatal(err)
			}
			path, _ := pathOf(p.URI)
			c.diags[path] = p.Diagnostics
		}
		return m
	case <-deadline:
		c.t.Fatalf("timed out; diagnostics: %+v", c.diags)
	}
	return message{}
}

func (c *client) request(method string, params any) json.RawMessage {
	c.t.Helper()
	result, err := c.try(method, params)
	if err != nil {
		c.t.Fatalf("%s: %s", method, err.Message)
	}
	return result
}

func (c *client) try(method string, params any) (json.RawMessage, *rpcError) {
	c.t.Helper()
	c.next++
	id := json.RawMessage(strconv.Itoa(c.next))
	raw, _ := json.Marshal(params)
	if err := c.out.send(message{ID: id, Method: method, Params: raw}); err != nil {
		c.t.Fatal(err)
	}
	deadline := time.After(30 * time.Second)
	for {
		m := c.receive(deadline)
		if string(m.ID) != string(id) {
			continue
		}
		if m.Error != nil {
			return nil, m.Error
		}
		result, _ := json.Marshal(m.Result)
		return result, nil
	}
}

// wait receives until the diagnostics of path satisfy ok.
func (c *client) wait(path string, ok func([]diagnostic) bool) {
	c.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		if list, seen := c.diags[path]; seen && ok(list) {
			return
		}
		c.receive(deadline)
	}
}

func (c *client) open(path, src string) {
	_ = c.out.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uriOf(path), "text": src}})
}

func (c *client) change(path, src string) {
	_ = c.out.notify("textDocument/didChange", map[string]any{
		"textDocument": map[string]any{"uri": uriOf(path)}, "contentChanges": []any{map[string]any{"text": src}},
	})
}

func (c *client) at(method, path, src string, offset int) json.RawMessage {
	c.t.Helper()
	return c.request("textDocument/"+method, map[string]any{
		"textDocument": map[string]any{"uri": uriOf(path)}, "position": newText(src).position(offset),
	})
}

func (c *client) hover(path, src, marker string) string {
	c.t.Helper()
	var result struct{ Contents struct{ Value string } }
	_ = json.Unmarshal(c.at("hover", path, src, find(c.t, src, marker)), &result)
	return strings.TrimSuffix(strings.TrimPrefix(result.Contents.Value, "```go\n"), "\n```")
}

// definition returns the target as file:text of its line.
func (c *client) definition(path, src, marker string) string {
	c.t.Helper()
	var l location
	_ = json.Unmarshal(c.at("definition", path, src, find(c.t, src, marker)), &l)
	target, ok := pathOf(l.URI)
	if !ok {
		return ""
	}
	if target != path {
		data, err := os.ReadFile(target)
		if err != nil {
			c.t.Fatal(err)
		}
		src = string(data)
	}
	t := newText(src)
	return filepath.Base(target) + ":" + t.src[t.offset(l.Range.Start):t.offset(l.Range.End)] + ":" + strconv.Itoa(l.Range.Start.Line+1)
}

func (c *client) complete(path, src string) []string {
	c.t.Helper()
	at := strings.Index(src, "|")
	src = src[:at] + src[at+1:]
	c.change(path, src)
	var result struct{ Items []completionItem }
	_ = json.Unmarshal(c.at("completion", path, src, at), &result)
	var labels []string
	for _, item := range result.Items {
		labels = append(labels, item.Label)
	}
	return labels
}

// find returns the offset of the | in marker.
func find(t *testing.T, src, marker string) int {
	t.Helper()
	before, after, _ := strings.Cut(marker, "|")
	i := strings.Index(src, before+after)
	if i < 0 {
		t.Fatalf("the source does not contain %q", before+after)
	}
	return i + len(before)
}

func example(t *testing.T, name string) (path, src string) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("../../examples", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, string(data)
}

func line(src, text string) int {
	return strings.Count(src[:strings.Index(src, text)], "\n") + 1
}

func none(list []diagnostic) bool { return len(list) == 0 }

func TestRoutePackage(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the example's imports")
	}
	path, src := example(t, "stream/app/page.weft")
	c := start(t)
	c.open(path, src)
	c.wait(path, none)

	// Compiler and Go errors, at the names they are about, in unsaved text.
	broken := strings.Replace(src, "return 10, nil", "return ten, nil", 1)
	c.change(path, broken)
	c.wait(path, func(list []diagnostic) bool {
		if len(list) != 1 || list[0].Message != "undefined: ten" || list[0].Source != "go" {
			return false
		}
		tx := newText(broken)
		return tx.src[tx.offset(list[0].Range.Start):tx.offset(list[0].Range.End)] == "ten"
	})
	c.change(path, src+"\ncomponent Broken() { <p></div> }\n")
	c.wait(path, func(list []diagnostic) bool {
		return len(list) > 0 && list[0].Code == "WEFT0003" && list[0].Source == "weft"
	})
	c.change(path, src)
	c.wait(path, none)

	// A route file keeps its names to itself. The prefix must not show.
	if got := c.hover(path, src, ") (Da|ta, error)"); !strings.HasPrefix(got, "type Data struct{Heading string") {
		t.Errorf("hover on Data: %q", got)
	}
	if got, want := c.definition(path, src, ") (Da|ta, error)"), "page.weft:Data:"+strconv.Itoa(line(src, "type Data struct")); got != want {
		t.Errorf("definition of Data: %q, want %q", got, want)
	}
	if got, want := c.definition(path, src, "{data.Head|ing}"), "page.weft:Heading:"+strconv.Itoa(line(src, "Heading string")); got != want {
		t.Errorf("definition of Heading: %q, want %q", got, want)
	}
	if got := c.definition(path, src, "time.Milli|second"); !strings.HasPrefix(got, "time.go:Millisecond:") {
		t.Errorf("definition of time.Millisecond: %q", got)
	}

	if got := c.complete(path, strings.Replace(src, "{data.Heading}", "{data.|}", 1)); !slices.Equal(got, []string{"Heading", "Slow", "Fast", "Broken", "Rows"}) {
		t.Errorf("completion after data.: %v", got)
	}
	got := c.complete(path, strings.Replace(src, "c := getControls()", "c := getControls()\n\tr.URL.Query().|", 1))
	if !slices.Contains(got, "Get") || slices.Contains(got, "Path") {
		t.Errorf("completion after a call: %v", got)
	}
	got = c.complete(path, strings.Replace(src, "{data.Heading}", "{da|}", 1))
	if !slices.Contains(got, "data") || !slices.Contains(got, "Data") || !slices.Contains(got, "time") || slices.Contains(got, "ctx") {
		t.Errorf("completion of a name: %v", got)
	}
	for _, name := range got {
		if strings.HasPrefix(name, "weft") || strings.HasPrefix(name, "__weft") {
			t.Errorf("completion offers the generated name %s", name)
		}
	}
}

func TestIsland(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the example's imports")
	}
	path, src := example(t, "counter-weft/counter.weft")
	c := start(t)
	c.open(path, src)
	c.wait(path, none)
	c.request("textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": uriOf(path)}})
	waitForGo(c, path, src, "Counter(props Counter|Props)")

	if got := c.hover(path, src, ">{cou|nt}</output>"); got != "state count = props.Start" {
		t.Errorf("hover on a state: %q", got)
	}
	if got := c.definition(path, src, ">{cou|nt}</output>"); got != "counter.weft:count:4" {
		t.Errorf("definition of a state: %q", got)
	}
	if got, want := c.definition(path, src, "on:click={in|c}"), "counter.weft:inc:"+strconv.Itoa(line(src, "const inc")); got != want {
		t.Errorf("definition of a script function: %q, want %q", got, want)
	}
	if got := c.definition(path, src, "Counter(props Counter|Props)"); !strings.HasPrefix(got, "main.go:CounterProps:") {
		t.Errorf("definition of a type in a Go file: %q", got)
	}
	if got := c.hover(path, src, "= props.St|art"); got != "field Start int" {
		t.Errorf("hover on a field: %q", got)
	}
	c.change(path, strings.Replace(src, "props.Start", "props.Strat", 1))
	c.wait(path, func(list []diagnostic) bool { return len(list) == 1 && list[0].Code == "WEFT0013" })
}

// waitForGo waits until the imports are loaded.
func waitForGo(c *client, path, src, marker string) {
	c.t.Helper()
	for range 600 {
		if c.hover(path, src, marker) != "" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	c.t.Fatal("the imports did not load")
}

func TestComponents(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the example's imports")
	}
	gallery, src := example(t, "ui-gallery/components/gallery.weft")
	c := start(t)
	c.open(gallery, src)
	c.wait(gallery, none)
	waitForGo(c, gallery, src, "<But|ton Type")
	if got := c.hover(gallery, src, "<But|ton Type"); !strings.HasPrefix(got, "component Button(") {
		t.Errorf("hover on a component: %q", got)
	}
	if got := c.definition(gallery, src, "<But|ton Type"); !strings.HasPrefix(got, "button.weft:Button:") {
		t.Errorf("definition of a component: %q", got)
	}
	end := strings.LastIndex(src, "}")
	got := c.complete(gallery, src[:end]+"<|\n}\n")
	if !slices.Contains(got, "Button") || !slices.Contains(got, "Card") {
		t.Errorf("completion after <: %v", got)
	}
	got = c.complete(gallery, src[:end]+"<Button Type=\"submit\" |></Button>\n}\n")
	if !slices.Contains(got, "Variant") || slices.Contains(got, "Type") {
		t.Errorf("completion of props: %v", got)
	}

	// Another package, with an edit there that is not in its generated file.
	page, src := example(t, "ui-gallery/app/page.weft")
	c.open(page, src)
	waitForGo(c, page, src, "<Pref|erences ")
	if got := c.hover(page, src, "<Pref|erences "); !strings.HasPrefix(got, "component Preferences(Action string") {
		t.Errorf("hover on a renamed component: %q", got)
	}
	src = strings.Replace(src, "<Preferences ", "<components.Preferences ", 1)
	c.change(page, src)
	waitForGo(c, page, src, "<components.Pref|erences")
	if got := c.hover(page, src, "<components.Pref|erences"); !strings.HasPrefix(got, "component Preferences(Action string, DisplayName render.FormField") {
		t.Errorf("hover on an imported component: %q", got)
	}
	if got := c.definition(page, src, "<components.Pref|erences"); got != "gallery.weft:Preferences:9" {
		t.Errorf("definition of an imported component: %q", got)
	}
	if got := c.definition(page, src, "Saved|Digest={"); got != "gallery.weft:SavedDigest:9" {
		t.Errorf("definition of an imported component's prop: %q", got)
	}
	if got := c.complete(page, strings.Replace(src, "<components.Preferences", "<components.|", 1)); !slices.Contains(got, "components.Preferences") {
		t.Errorf("completion of imported components: %v", got)
	}
	c.change(page, src)
	_, text := example(t, "ui-gallery/components/gallery.weft")
	c.change(gallery, strings.Replace(text, "Preferences(Action string", "Preferences(Target, Action string", 1))
	_ = c.out.notify("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": uriOf(gallery)}})
	c.change(page, strings.Replace(src, "<components.Preferences", "<components.Preferences Target=\"x\"", 1))
	c.wait(page, none)
}

func TestEditIsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("measures time")
	}
	path, src := example(t, "workbench/board.weft")
	c := start(t)
	c.open(path, src)
	waitForGo(c, path, src, "island component Work|bench(")
	c.wait(path, none)
	var times []time.Duration
	for i := range 20 {
		name := "missing" + strconv.Itoa(i)
		begin := time.Now()
		c.change(path, src+"\nvar _ = "+name+"\n")
		c.wait(path, func(list []diagnostic) bool { return len(list) == 1 && list[0].Message == "undefined: "+name })
		times = append(times, time.Since(begin))
		c.change(path, src)
		c.wait(path, none)
	}
	slices.Sort(times)
	t.Logf("edit → diagnostics, with the %v typing pause: median %v, max %v", typingPause, times[10], times[19])
}

func TestTagAt(t *testing.T) {
	for _, test := range []struct {
		src, name string
		attr, ok  bool
		used      string
	}{
		{`<|`, "", false, true, ""},
		{`<ui.Bu|`, "ui.Bu", false, true, ""},
		{`<Card |`, "Card", true, true, ""},
		{`<Card Title="a b" Open N={x > 1} |`, "Card", true, true, "Title Open N"},
		{`<Card Ti|`, "Card", true, true, ""},
		{`<Card Title="|`, "", false, false, ""},
		{`<Card N={|`, "", false, false, ""},
		{`<Card>|`, "", false, false, ""},
		{`<p>{a}</p> text |`, "", false, false, ""},
		{`if a < b {|`, "", false, false, ""},
	} {
		at := strings.Index(test.src, "|")
		tag, ok := tagAt(test.src[:at], at)
		if ok != test.ok || ok && (tag.name != test.name || tag.attr != test.attr || strings.Join(tag.used, " ") != test.used) {
			t.Errorf("%s: %+v %v", test.src, tag, ok)
		}
	}
}

func TestPositions(t *testing.T) {
	tx := newText("aé😀b\nc")
	for _, test := range []struct {
		at   int
		want position
	}{{0, position{0, 0}}, {3, position{0, 2}}, {7, position{0, 4}}, {8, position{0, 5}}, {9, position{1, 0}}, {10, position{1, 1}}} {
		if got := tx.position(test.at); got != test.want {
			t.Errorf("position(%d) = %v, want %v", test.at, got, test.want)
		}
		if got := tx.offset(test.want); got != test.at {
			t.Errorf("offset(%v) = %d, want %d", test.want, got, test.at)
		}
	}
}

func TestCurrentCompletion(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/comp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "nav.weft")
	base := "package comp\n\ntype P struct{}\n\ncomponent Nav() {\n\t<a href=\"/docs\" >Docs</a>\n}\n\nisland component I(props P) {\n\t<a href=\"/docs\" >Docs</a>\n}\n"
	if err := os.WriteFile(path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	c := start(t)
	c.open(path, base)
	// Wait for the package to type-check once.
	c.wait(path, none)

	got := c.complete(path, strings.Replace(base, `<a href="/docs" >`, `<a href="/docs" |>`, 1))
	if !slices.Contains(got, "weft:current") || !slices.Contains(got, `weft:current="section"`) {
		t.Errorf("completions on <a>: %v", got)
	}
	// Typing weft:c replaces the full directive name including the colon.
	gotPrefix := c.complete(path, strings.Replace(base, `<a href="/docs" >`, `<a href="/docs" weft:c|>`, 1))
	if !slices.Contains(gotPrefix, "weft:current") {
		t.Errorf("completions after weft:c: %v", gotPrefix)
	}
	// Already has aria-current -> no weft:current completion.
	gotAria := c.complete(path, strings.Replace(base, `<a href="/docs" >`, `<a href="/docs" aria-current="page" |>`, 1))
	if slices.Contains(gotAria, "weft:current") {
		t.Errorf("unexpected weft:current alongside aria-current: %v", gotAria)
	}
	// Inside an island -> no weft:current completion.
	gotIsland := c.complete(path, strings.Replace(base, "island component I(props P) {\n\t<a href=\"/docs\" >", "island component I(props P) {\n\t<a href=\"/docs\" |>", 1))
	if slices.Contains(gotIsland, "weft:current") {
		t.Errorf("unexpected weft:current in island: %v", gotIsland)
	}
}
