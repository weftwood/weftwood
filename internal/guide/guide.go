// Package guide implements weft docs.
package guide

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/docs"
)

const usage = `Usage:
  weft docs                  list the guides
  weft docs topic            print a guide
  weft docs topic words...   print its sections with these words in the heading
  weft docs words...         find the sections that mention these words
`

// Run prints the guides that belong to this version of Weftwood.
func Run(args []string, version string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft docs", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	args = flags.Args()
	if len(args) == 0 {
		fmt.Fprintf(stdout, "Guides for weft %s\n\n", cmp.Or(version, "(built from a checkout)"))
		for _, t := range docs.Topics {
			fmt.Fprintf(stdout, "  %-12s%s\n", t.Name, t.About)
		}
		fmt.Fprintf(stdout, "\n%s", usage)
		return 0
	}
	topic := strings.TrimSuffix(strings.ToLower(args[0]), ".md")
	if !known(topic) {
		return search(strings.Join(args, " "), stdout, stderr)
	}
	text := read(topic)
	if len(args) == 1 {
		fmt.Fprint(stdout, text)
		return 0
	}
	words := strings.ToLower(strings.Join(args[1:], " "))
	all := split(text)
	found := false
	for i := 0; i < len(all); i++ {
		if !strings.Contains(strings.ToLower(all[i].title), words) {
			continue
		}
		found = true
		level := all[i].level
		fmt.Fprint(stdout, all[i].text)
		for i+1 < len(all) && all[i+1].level > level { // its subsections
			i++
			fmt.Fprint(stdout, all[i].text)
		}
	}
	if !found {
		fmt.Fprintf(stderr, "weft docs: no section of %s has %q in its heading. Its sections are:\n", topic, words)
		for _, s := range all {
			fmt.Fprintf(stderr, "%s%s\n", strings.Repeat("  ", s.level), s.title)
		}
		return 1
	}
	return 0
}

func known(topic string) bool {
	for _, t := range docs.Topics {
		if t.Name == topic {
			return true
		}
	}
	return false
}

func read(topic string) string {
	data, err := docs.Files.ReadFile(topic + ".md")
	if err != nil {
		panic(err) // a test checks the list
	}
	return string(data)
}

type section struct {
	level int
	title string
	text  string // with its heading
}

// split cuts a guide at its headings. Code blocks can contain lines with #.
func split(text string) []section {
	var result []section
	fenced := false
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		level := len(line) - len(strings.TrimLeft(line, "#"))
		if len(result) == 0 || !fenced && level > 0 && strings.HasPrefix(line[level:], " ") {
			result = append(result, section{level: level, title: strings.TrimSpace(line[level:])})
		}
		result[len(result)-1].text += line
	}
	return result
}

func search(words string, stdout, stderr io.Writer) int {
	type hit struct {
		topic, title string
		count        int
	}
	var hits []hit
	for _, t := range docs.Topics {
		for _, s := range split(read(t.Name)) {
			n := strings.Count(strings.ToLower(s.text), strings.ToLower(words))
			if strings.Contains(strings.ToLower(s.title), strings.ToLower(words)) {
				n += 100
			}
			if n != 0 {
				hits = append(hits, hit{t.Name, s.title, n})
			}
		}
	}
	if len(hits) == 0 {
		fmt.Fprintf(stderr, "weft docs: no guide mentions %q. Run weft docs for the list.\n", words)
		return 1
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.count - a.count })
	fmt.Fprintf(stdout, "Sections that mention %q, best first:\n\n", words)
	for _, h := range hits[:min(len(hits), 15)] {
		fmt.Fprintf(stdout, "  weft docs %s %q\n", h.topic, h.title)
	}
	return 0
}
