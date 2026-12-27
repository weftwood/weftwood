package query_test

import (
	"context"
	"database/sql"
	"fmt"
	"log"

	"github.com/weftwood/weftwood/query"
)

type Note struct {
	ID     int64
	Title  string
	UserID *string // NULL is nil
}

var notesOf = query.New[Note](`SELECT id, title, user_id FROM notes WHERE user_id = $1 ORDER BY id`)

func Example() {
	db, err := sql.Open("pgx", "postgres://localhost/app")
	if err != nil {
		log.Fatal(err)
	}
	notes, err := notesOf.All(context.Background(), db, "u1")
	if err != nil {
		log.Fatal(err)
	}
	for _, note := range notes {
		fmt.Println(note.ID, note.Title)
	}
}
