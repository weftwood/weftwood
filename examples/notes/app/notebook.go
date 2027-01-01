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
	ID   string
	Name string
	Qty  int
	Paid bool
}

type Invoice struct {
	ID       string
	Customer string
	Delivery string
	Lines    []InvoiceLine
}

type notebook struct {
	mu             sync.Mutex
	nextID         int
	nextAttachment int
	nextInvoice    int
	nextLine       int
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
	b.nextInvoice++
	inv.ID = fmt.Sprintf("invoice-%d", b.nextInvoice)
	b.numberLines(inv.Lines)
	b.invoices = append(b.invoices, inv)
}

// numberLines gives the new lines an ID.
func (b *notebook) numberLines(lines []InvoiceLine) {
	for i := range lines {
		if lines[i].ID == "" {
			b.nextLine++
			lines[i].ID = fmt.Sprintf("line-%d", b.nextLine)
		}
	}
}

func (b *notebook) invoice(id string) (Invoice, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.invoices, func(inv Invoice) bool { return inv.ID == id })
	if i < 0 {
		return Invoice{}, false
	}
	return b.invoices[i], true
}

var invoiceLineGone = errors.New("This line is not in the invoice any more. Remove it and add it again.")

// saveInvoice replaces an invoice. If a line has the ID of a line that the invoice does
// not have, or the same ID as a line above it, it returns the number of that line.
func (b *notebook) saveInvoice(inv Invoice) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	at := slices.IndexFunc(b.invoices, func(old Invoice) bool { return old.ID == inv.ID })
	if at < 0 {
		return 0, route.NotFound()
	}
	same := func(id string) func(InvoiceLine) bool {
		return func(line InvoiceLine) bool { return line.ID == id }
	}
	for i, line := range inv.Lines {
		if line.ID != "" && (!slices.ContainsFunc(b.invoices[at].Lines, same(line.ID)) ||
			slices.ContainsFunc(inv.Lines[:i], same(line.ID))) {
			return i, invoiceLineGone
		}
	}
	b.numberLines(inv.Lines)
	b.invoices[at] = inv
	return 0, nil
}
