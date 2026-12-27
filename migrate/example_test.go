package migrate_test

import (
	"context"
	"database/sql"
	"embed"
	"log"

	"github.com/weftwood/weftwood/migrate"
)

// In an app: //go:embed migrations/*.sql
var migrations embed.FS

func ExampleUp() {
	db, err := sql.Open("pgx", "postgres://localhost/app")
	if err != nil {
		log.Fatal(err)
	}
	applied, err := migrate.Up(context.Background(), db, migrate.Postgres, migrations)
	if err != nil {
		log.Fatal(err)
	}
	log.Print("ran ", applied)
}
