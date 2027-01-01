package render

import (
	"bytes"
	"io"
	"math"
	"strconv"
	"strings"
)

// ImageSource is one size of a picture, for srcset={...}.
type ImageSource struct {
	URL     string
	Width   int     // in pixels of the file, such as 800
	Density float64 // or, for a picture of a fixed size, such as 2 for 2x
}

// srcsetEscapes also replaces spaces, which end an address in a srcset.
var srcsetEscapes = func() escapes {
	e := textEscapes
	e[' '] = "%20"
	return e
}()

// Srcset writes a srcset attribute with the sources whose address SafeURL
// accepts, or nothing if there is none.
func Srcset(w io.Writer, sources []ImageSource) error {
	out := errWriter{w: w}
	before := ` srcset="`
	for _, s := range sources {
		url := SafeURL(s.URL)
		if url == "" || url == unsafeURL {
			continue
		}
		out.text(before)
		before = ", "
		// The browser reads commas around an address as separators. Those inside
		// belong to it.
		middle := strings.TrimLeft(url, ",")
		out.commas(len(url) - len(middle))
		url = strings.TrimRight(middle, ",")
		if out.err == nil {
			out.err = escape(w, url, &srcsetEscapes)
		}
		out.commas(len(middle) - len(url))
		switch {
		case s.Width > 0:
			out.text(" ")
			if out.err == nil {
				out.err = writeInt(w, int64(s.Width))
			}
			out.text("w")
		case s.Density > 0 && !math.IsInf(s.Density, 1):
			out.text(" ")
			if out.err == nil {
				out.err = writeDecimal(w, s.Density)
			}
			out.text("x")
		}
	}
	if before == ", " {
		out.text(`"`)
	}
	return out.err
}

func (e *errWriter) commas(n int) {
	for range n {
		e.text("%2C")
	}
}

func writeDecimal(w io.Writer, n float64) error {
	if b, ok := w.(*bytes.Buffer); ok {
		b.Write(strconv.AppendFloat(b.AvailableBuffer(), n, 'f', -1, 64))
		return nil
	}
	_, err := io.WriteString(w, strconv.FormatFloat(n, 'f', -1, 64))
	return err
}
