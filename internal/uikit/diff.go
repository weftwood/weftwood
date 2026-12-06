package uikit

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
)

func diffFiles(root *os.Root, files []sourceFile, output io.Writer) error {
	for _, file := range files {
		local, exists, err := localFile(root, file.path)
		if err != nil {
			return err
		}
		if exists && bytes.Equal(file.data, local) {
			continue
		}
		target := "local/" + file.path
		if !exists {
			target = "/dev/null"
		}
		if err := writeDiff(output, "registry/"+file.path, target, file.data, local); err != nil {
			return err
		}
	}
	return nil
}

// writeDiff emits one unified hunk, keeping common prefix and suffix context.
func writeDiff(w io.Writer, from, to string, before, after []byte) error {
	a, b := diffLines(before), diffLines(after)
	lo, hi := 0, 0
	for lo < min(len(a), len(b)) && a[lo] == b[lo] {
		lo++
	}
	for hi < min(len(a), len(b))-lo && a[len(a)-hi-1] == b[len(b)-hi-1] {
		hi++
	}
	start := max(0, lo-3)
	endA, endB := len(a)-max(0, hi-3), len(b)-max(0, hi-3)
	var buf strings.Builder
	fmt.Fprintf(&buf, "--- %s\n+++ %s\n@@ -%s +%s @@\n", from, to, diffRange(start, endA), diffRange(start, endB))
	for _, section := range []struct {
		prefix string
		lines  []string
	}{{" ", a[start:lo]}, {"-", a[lo : len(a)-hi]}, {"+", b[lo : len(b)-hi]}, {" ", a[len(a)-hi : endA]}} {
		for _, line := range section.lines {
			buf.WriteString(section.prefix + line)
			if !strings.HasSuffix(line, "\n") {
				buf.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	_, err := io.WriteString(w, buf.String())
	return err
}

func diffLines(data []byte) []string {
	var lines []string
	for line := range strings.SplitAfterSeq(string(data), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func diffRange(start, end int) string {
	if end == start {
		return fmt.Sprintf("%d,0", start)
	}
	return fmt.Sprintf("%d,%d", start+1, end-start)
}
