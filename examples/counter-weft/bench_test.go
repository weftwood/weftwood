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
	branch := `<!--w:b6:0--><p class="text-sm text-slate-600" id="threshold">At or below 9</p>`
	if props.Start > 9 {
		disabled = " disabled"
		branch = `<!--w:b6:1--><p class="text-sm text-slate-600" id="threshold">Above 9: <!--w:t7-->` + count + `<!--/w:t7--></p>`
	}
	_, err = io.WriteString(w, ` class="grid gap-4 rounded-xl border border-slate-200 bg-white p-6 shadow-sm" aria-labelledby="counter-heading"><h2 class="text-xl font-semibold" id="counter-heading">Counter</h2><div class="flex items-center gap-2"><button data-w-b="1" class="size-10 rounded-md bg-indigo-700 text-lg text-white hover:bg-indigo-800" type="button" id="increment" aria-label="Increment">+</button><button data-w-b="2" class="size-10 rounded-md border border-slate-300 text-lg hover:bg-slate-100" type="button" id="decrement" aria-label="Decrement">−</button><output data-w-b="3" class="px-3 text-xl font-semibold tabular-nums" id="count" data-count="`+
		count+`"><!--w:t4-->`+count+`<!--/w:t4--></output></div><label class="grid w-fit gap-1 text-sm font-medium">Count input <input data-w-b="5" class="w-44 rounded-md border border-slate-300 px-3 py-2 disabled:bg-slate-100" id="count-input" value="`+count+`"`+disabled+`></label>`+
		branch+`<!--/w:b6--></section>`)
	return err
}

func generatedCounter(w io.Writer, props CounterProps) error { return Counter(w, props, nil) }

// The benchmark compares two renderers of the same HTML.
func TestHandwrittenCounter(t *testing.T) {
	for _, start := range []int{0, 10} {
		var a, b bytes.Buffer
		if err := generatedCounter(&a, CounterProps{Start: start}); err != nil {
			t.Fatal(err)
		}
		if err := handwrittenCounter(&b, CounterProps{Start: start}); err != nil {
			t.Fatal(err)
		}
		if a.String() != b.String() {
			t.Fatalf("update handwrittenCounter to match counter.weft\ngenerated:   %s\nhandwritten: %s", &a, &b)
		}
	}
}

func BenchmarkCounterSSR(b *testing.B) {
	props := CounterProps{Start: 10}
	for _, impl := range []struct {
		name   string
		render func(io.Writer, CounterProps) error
	}{{"generated", generatedCounter}, {"handwritten", handwrittenCounter}} {
		b.Run(impl.name, func(b *testing.B) {
			var out bytes.Buffer
			if err := impl.render(&out, props); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(out.Len()))
			for b.Loop() {
				out.Reset()
				if err := impl.render(&out, props); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
