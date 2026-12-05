package bench

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/weftwood/weftwood/render"
)

func handwritten(w io.Writer, items []string) error {
	if _, err := io.WriteString(w, "<main><h1>Tasks</h1><ul>"); err != nil {
		return err
	}
	for _, item := range items {
		if _, err := io.WriteString(w, "<li>"); err != nil {
			return err
		}
		if err := render.Text(w, item); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "</li>"); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "</ul></main>")
	return err
}

func items() []string {
	items := make([]string, 200)
	for i := range items {
		items[i] = fmt.Sprintf("Task %d", i+1)
		if i%5 == 0 {
			items[i] += " <review & send>"
		}
	}
	return items
}

func TestListPageMatchesHandwritten(t *testing.T) {
	var generated, manual bytes.Buffer
	props := ListPageProps{items: items()}
	if err := ListPage(&generated, props, nil); err != nil {
		t.Fatal(err)
	}
	if err := handwritten(&manual, props.items); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(generated.Bytes(), manual.Bytes()) {
		t.Fatal("the renderers wrote different HTML")
	}
}

func BenchmarkListPage(b *testing.B) {
	props := ListPageProps{items: items()}
	b.Run("Generated", func(b *testing.B) {
		var buf bytes.Buffer
		buf.Grow(16 << 10)
		b.ReportAllocs()
		for b.Loop() {
			buf.Reset()
			if err := ListPage(&buf, props, nil); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Handwritten", func(b *testing.B) {
		var buf bytes.Buffer
		buf.Grow(16 << 10)
		b.ReportAllocs()
		for b.Loop() {
			buf.Reset()
			if err := handwritten(&buf, props.items); err != nil {
				b.Fatal(err)
			}
		}
	})
}
