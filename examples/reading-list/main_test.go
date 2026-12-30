package main

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/weftwood/weftwood/query"
	"github.com/weftwood/weftwood/webtest"
)

func testDB(t *testing.T) *sql.DB {
	db, err := openDB(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestQueries(t *testing.T) {
	if err := query.Check(t.Context(), testDB(t)); err != nil {
		t.Fatal(err)
	}
}

func add(page *webtest.Page, title, author string) {
	page.Fill("Title", title)
	page.Fill("Author", author)
	page.Click("Add book")
	page.See(title + " is on your list.")
}

func TestBook(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/")
	page.See("No books yet.")
	add(page, "Dune", "Frank Herbert")

	page.Click("Dune")
	page.At("/books/1")
	page.Click("Mark as read")
	page.See("Mark as unread")

	page.Click("Delete")
	page.At("/")
	page.See("The book is deleted.")
	page.See("No books yet.")
}

func TestFilter(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/")
	add(page, "Dune", "Frank Herbert")
	add(page, "Emma", "Jane Austen")
	list := page.Within("ul")

	page.Fill("Filter books", "herb")
	list.See("Dune")
	list.DontSee("Emma")

	page.Fill("Filter books", "")
	page.Click("Emma")
	page.Click("Mark as read")
	page.Click("All books")
	page.Check("Unread only")
	page.Within("ul").See("Dune")
	page.Within("ul").DontSee("Emma")
}

func TestNeedsTitle(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/")
	page.Fill("Title", "   ")
	page.Fill("Author", "Frank Herbert")
	page.Click("Add book")
	page.Status(422)
	page.See("Enter a title.")
}

func TestMissingBook(t *testing.T) {
	page := webtest.Open(t, newHandler(testDB(t)), "/books/7")
	page.Status(404)
	page.See("Page not found")
}
