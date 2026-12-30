package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/weftwood/weftwood/route"
)

type Note struct{ ID, Title, Text string }

type Attachment struct {
	ID          string
	Caption     string
	Name        string
	Size        int64
	ContentType string
	Payload     []byte
}

type InvoiceLine struct {
	Name string
	Qty  int
	Paid bool
}

type Invoice struct {
	Customer string
	Lines    []InvoiceLine
}

type notebook struct {
	mu             sync.Mutex
	nextID         int
	nextAttachment int
	notes          map[string]Note
	attachments    []Attachment
	invoices       []Invoice
}

type notebookKey struct{}

// WithNotebook gives a notes handler its own in-memory store.
func WithNotebook(next http.Handler) http.Handler {
	book := &notebook{notes: map[string]Note{
		"welcome": {ID: "welcome", Title: "Welcome", Text: "This notebook uses file-based routes."},
		"routing": {ID: "routing", Title: "Routing", Text: "Layouts are shared by the pages beneath them."},
	}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), notebookKey{}, book)))
	})
}

func notebookFor(r *http.Request) *notebook {
	return r.Context().Value(notebookKey{}).(*notebook)
}

func (b *notebook) list() []Note {
	b.mu.Lock()
	defer b.mu.Unlock()
	notes := make([]Note, 0, len(b.notes))
	for _, note := range b.notes {
		notes = append(notes, note)
	}
	slices.SortFunc(notes, func(a, b Note) int { return strings.Compare(a.ID, b.ID) })
	return notes
}

func (b *notebook) get(id string) (Note, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	note, ok := b.notes[id]
	return note, ok
}

var noteTitleTaken = errors.New("A note already has this title.")

func (b *notebook) save(note Note) (Note, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.notes[note.ID]; note.ID != "" && !exists {
		return Note{}, route.NotFound()
	}
	for id, existing := range b.notes {
		if id != note.ID && strings.EqualFold(existing.Title, note.Title) {
			return Note{}, noteTitleTaken
		}
	}
	if note.ID == "" {
		b.nextID++
		note.ID = fmt.Sprintf("note-%d", b.nextID)
	}
	b.notes[note.ID] = note
	return note, nil
}

func (b *notebook) delete(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.notes[id]; !ok {
		return false
	}
	delete(b.notes, id)
	return true
}

func (b *notebook) listAttachments() []Attachment {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.attachments)
}

func (b *notebook) addAttachment(item Attachment) Attachment {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextAttachment++
	item.ID = fmt.Sprintf("attachment-%d", b.nextAttachment)
	b.attachments = append(b.attachments, item)
	return item
}

func (b *notebook) listInvoices() []Invoice {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.invoices)
}

func (b *notebook) addInvoice(inv Invoice) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.invoices = append(b.invoices, inv)
}
