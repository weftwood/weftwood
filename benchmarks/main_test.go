package main

import (
	"slices"
	"testing"
	"time"
)

func TestTableRows(t *testing.T) {
	got := tableRows(`<table><tr class="row"><td>A &amp; b</td><td><!--w:t2-->0<!--/w:t2--></td></tr> <tr><td>c</td></tr></table>`)
	if want := []string{"A & b 0", "c"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestScripts(t *testing.T) {
	got, err := scripts("http://a", `<link rel="preload" as="script" href="/1.js"/><script src="/2.js" async=""></script><script src="/old.js" noModule=""></script>
<link rel="stylesheet" href="/x.css"><link rel="modulepreload" href="/3.js"><script type="module" src="/2.js"></script><script>inline()</script>`)
	if want := []string{"http://a/1.js", "http://a/2.js", "http://a/3.js"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q %v, want %q", got, err, want)
	}
}

func TestTimes(t *testing.T) {
	for s, want := range map[string]time.Duration{"0:01.50": 1500 * time.Millisecond, "12:00.00": 12 * time.Minute, "1-02:00:03": 26*time.Hour + 3*time.Second} {
		if got, err := parseTime(s); err != nil || got != want {
			t.Errorf("parseTime(%q) = %v %v, want %v", s, got, err, want)
		}
	}
	// The name of a process can have spaces and parentheses.
	if got, err := parseStat("12 (next (v16) x) S 1 2 3 4 5 6 7 8 9 10 150 25 0 0"); err != nil || got != 1750*time.Millisecond {
		t.Errorf("parseStat = %v %v", got, err)
	}
}
