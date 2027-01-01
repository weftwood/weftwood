// Package guides turns the Markdown files in docs into pages: blocks of text
// that components render, and an index to search.
package guides

import (
	"cmp"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/docs"
)

// Source is where files outside the guides are.
const Source = "https://github.com/weftwood/weftwood/blob/main/"

// Guide is one guide.
type Guide struct {
	Name, Title, About string
	Blocks             []Block // without the title
	Sections           []Section
}

// Section is a heading of a guide with the text below it.
type Section struct {
	Guide, GuideTitle string
	ID, Title         string
	Level             int
	Text              string

	guide, title, text string // in lower case, to search
}

// Href is the address of a section.
func (s Section) Href() string {
	if s.ID == "" {
		return "/docs/" + s.Guide
	}
	return "/docs/" + s.Guide + "#" + s.ID
}

// Group is a part of the menu.
type Group struct {
	Title  string
	Guides []*Guide
}

// Groups holds all guides in the order of the menu.
var Groups = load([]Group{
	{Title: "Build pages"},
	{Title: "Add features"},
	{Title: "Develop and ship"},
}, map[string]int{
	"languages": 1, "auth": 1, "mail": 1, "database": 1, "jobs": 1, "ratelimit": 1, "packages": 1, "shaders": 1,
	"dev": 2, "testing": 2, "editor": 2, "build": 2, "caching": 2, "security": 2, "deploy": 2,
})

// All lists the guides in the order of the menu.
var All = func() (all []*Guide) {
	for _, g := range Groups {
		all = append(all, g.Guides...)
	}
	return all
}()

func load(groups []Group, group map[string]int) []Group {
	known := map[string]bool{}
	for _, t := range docs.Topics {
		known[t.Name] = true
	}
	for _, t := range docs.Topics {
		source, err := docs.Files.ReadFile(t.Name + ".md")
		if err != nil {
			panic(err) // a test in docs checks the list
		}
		g := &Guide{Name: t.Name, About: t.About, Blocks: parse(string(source), func(href string) string { return resolve(href, known) })}
		if len(g.Blocks) > 0 && g.Blocks[0].Kind == Heading {
			g.Title = plain(g.Blocks[0].Text)
			g.Blocks = g.Blocks[1:]
		}
		g.Sections = sections(g)
		at := &groups[group[t.Name]]
		at.Guides = append(at.Guides, g)
	}
	return groups
}

// resolve turns a link between files into one between pages. Files that are not
// guides are on GitHub.
func resolve(href string, known map[string]bool) string {
	if strings.Contains(href, "://") || strings.HasPrefix(href, "#") {
		return href
	}
	file, anchor, _ := strings.Cut(href, "#")
	if anchor != "" {
		anchor = "#" + anchor
	}
	if name, ok := strings.CutSuffix(file, ".md"); ok && known[name] {
		return "/docs/" + name + anchor
	}
	if rest, ok := strings.CutPrefix(file, "../"); ok {
		return Source + rest + anchor
	}
	return Source + "docs/" + file + anchor
}

func sections(g *Guide) []Section {
	out := []Section{{Guide: g.Name, GuideTitle: g.Title, Title: g.Title, Level: 1}}
	var text strings.Builder
	finish := func() {
		out[len(out)-1].Text = strings.Join(strings.Fields(text.String()), " ")
		text.Reset()
	}
	for _, b := range g.Blocks {
		if b.Kind == Heading {
			finish()
			out = append(out, Section{Guide: g.Name, GuideTitle: g.Title, ID: b.ID, Title: plain(b.Text), Level: b.Level})
			continue
		}
		blockText(&text, b)
	}
	finish()
	for i := range out {
		s := &out[i]
		s.guide, s.title, s.text = strings.ToLower(s.Guide+" "+s.GuideTitle), strings.ToLower(s.Title), strings.ToLower(s.Text)
	}
	return out
}

func blockText(w *strings.Builder, b Block) {
	w.WriteString(plain(b.Text) + " " + b.Source + " ")
	for _, item := range b.Items {
		for _, kid := range item {
			blockText(w, kid)
		}
	}
	for _, row := range append([][]Cell{b.Head}, b.Rows...) {
		for _, cell := range row {
			w.WriteString(plain(cell) + " ")
		}
	}
}

// Find returns the guide called name and those before and after it.
func Find(name string) (previous, guide, next *Guide) {
	for i, g := range All {
		if g.Name != name {
			continue
		}
		if i > 0 {
			previous = All[i-1]
		}
		if i+1 < len(All) {
			next = All[i+1]
		}
		return previous, g, next
	}
	return nil, nil, nil
}

// Hit is a section that matches a search.
type Hit struct {
	Href, Guide, Title string
	// The words around the first match, which is Match.
	Before, Match, After string
}

// Search returns the sections that have every word of query, best first.
func Search(query string, limit int) []Hit {
	if len(query) > 200 {
		return nil
	}
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil
	}
	words = words[:min(len(words), 10)]
	type scored struct {
		Section
		score int
	}
	var found []scored
	for _, g := range All {
	sections:
		for _, s := range g.Sections {
			score := 0
			for _, w := range words {
				n := min(strings.Count(s.text, w), 5)
				if strings.Contains(s.guide, w) {
					n += 10
				}
				if i := strings.Index(s.title, w); i >= 0 {
					n += 40
					if i == 0 || s.title[i-1] == ' ' {
						n += 20
					}
				}
				if n == 0 {
					continue sections
				}
				if s.Level == 1 {
					n += 2 // a guide starts with what it is about
				}
				score += n
			}
			if s.Level == 1 && strings.Contains(s.guide, strings.Join(words, " ")) {
				score += 60 // the guide itself
			}
			if s.Guide == "tutorial" && !strings.Contains(s.guide, words[0]) {
				score /= 3 // it mentions many things that other guides explain
			}
			found = append(found, scored{s, score})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	hits := make([]Hit, 0, min(limit, len(found)))
	for _, f := range found[:min(limit, len(found))] {
		h := Hit{Href: f.Href(), Guide: f.GuideTitle, Title: f.Title}
		h.Before, h.Match, h.After = excerpt(f.Text, words)
		hits = append(hits, h)
	}
	return hits
}

// excerpt cuts the words around the first match out of text.
func excerpt(text string, words []string) (before, match, after string) {
	const around = 60
	lower := strings.ToLower(text)
	if len(lower) != len(text) { // a letter whose lower case has another size
		lower = text
	}
	at, length := -1, 0
	for _, w := range words {
		if i := strings.Index(lower, w); i >= 0 && (at < 0 || i < at) {
			at, length = i, len(w)
		}
	}
	if at < 0 {
		at = 0
	}
	from, to := max(0, at-around), min(len(text), at+length+2*around)
	if from > 0 {
		if i := strings.IndexByte(text[from:at], ' '); i >= 0 {
			from += i + 1
		} else {
			from = at
		}
	}
	if to < len(text) {
		if i := strings.LastIndexByte(text[at+length:to], ' '); i >= 0 {
			to = at + length + i
		} else {
			to = at + length
		}
	}
	before, match, after = text[from:at], text[at:at+length], text[at+length:to]
	if from > 0 {
		before = "… " + before
	}
	if to < len(text) {
		after += " …"
	}
	return before, match, after
}
