package main

import (
	"bytes"
	"io"
	"strconv"
	"testing"

	"github.com/weftwood/weftwood/render"
)

func handwrittenCounter(w io.Writer, props CounterProps) error {
	wire, err := render.WireState(props)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, "<section"); err != nil {
		return err
	}
	if err := render.GeneratedIslandAttrs(w, "Counter", wire, nil, nil); err != nil {
		return err
	}
	count := strconv.Itoa(props.Start)
	disabled := ""
	branch := `<!--w:b6:0--><p id="threshold">At or below 9</p>`
	if props.Start > 9 {
		disabled = " disabled"
		branch = `<!--w:b6:1--><p id="threshold">Above 9: <!--w:t7-->` + count + `<!--/w:t7--></p>`
	}
	_, err = io.WriteString(w, ` aria-labelledby="counter-heading"><h2 id="counter-heading">Counter</h2><button data-w-b="1" type="button" id="increment">+</button><button data-w-b="2" type="button" id="decrement">−</button><output data-w-b="3" id="count" data-count="`+
		count+`"><!--w:t4-->`+count+`<!--/w:t4--></output><label>Count input <input data-w-b="5" id="count-input" value="`+count+`"`+disabled+`></label>`+
		branch+`<!--/w:b6--></section>`)
	return err
}

func BenchmarkCounterSSR(b *testing.B) {
	props := CounterProps{Start: 10}
	generated := func(w io.Writer, props CounterProps) error { return Counter(w, props, nil) }
	var a, c bytes.Buffer
	if err := generated(&a, props); err != nil {
		b.Fatal(err)
	}
	if err := handwrittenCounter(&c, props); err != nil {
		b.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), c.Bytes()) {
		b.Fatalf("benchmark renderers differ\ngenerated: %s\nhandwritten: %s", &a, &c)
	}
	for _, impl := range []struct {
		name   string
		render func(io.Writer, CounterProps) error
	}{{"generated", generated}, {"handwritten", handwrittenCounter}} {
		b.Run(impl.name, func(b *testing.B) {
			var out bytes.Buffer
			out.Grow(a.Len())
			b.ReportAllocs()
			b.SetBytes(int64(a.Len()))
			for b.Loop() {
				out.Reset()
				if err := impl.render(&out, props); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
