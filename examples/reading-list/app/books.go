package app

import (
	"github.com/weftwood/weftwood/query"

	ui "reading-list/components"
)

// Book is a row of the table books.
type Book struct {
	ID     int
	Title  string
	Author string
	Notes  string
	Read   bool
}

var (
	allBooks   = query.New[ui.BookItem](`SELECT id, title, author, read FROM books ORDER BY id DESC`)
	bookByID   = query.New[Book](`SELECT id, title, author, notes, read FROM books WHERE id = $1`)
	addBook    = query.NewCommand(`INSERT INTO books (title, author, notes) VALUES ($1, $2, $3)`)
	toggleRead = query.NewCommand(`UPDATE books SET read = NOT read WHERE id = $1`)
	deleteBook = query.NewCommand(`DELETE FROM books WHERE id = $1`)
)
