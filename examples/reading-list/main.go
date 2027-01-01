// Command reading-list runs the web server.
package main

import (
	"context"
	"database/sql"
	"embed"
	"flag"
	"log"
	"net/http"
	"os"

	_ "modernc.org/sqlite"

	"github.com/weftwood/weftwood/migrate"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"

	"reading-list/app"
	"reading-list/webassets"
)

// Browsers load only what this policy allows. Add a source here before using
// images, fonts or scripts from another site.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

//go:embed migrations/*.sql
var migrations embed.FS

// openDB opens the database and brings its tables up to date.
func openDB(ctx context.Context, file string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// More connections at once make SQLite slower. Code that holds one, such as a
	// transaction or a loop over open rows, must not ask for a second.
	db.SetMaxOpenConns(8)
	if _, err := migrate.Up(ctx, db, migrate.SQLite, migrations); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func newHandler(db *sql.DB) http.Handler {
	pages := app.Routes(route.Options{
		Assets:     webassets.Build,
		Styles:     []string{"style"},
		Navigation: true,
		// The public address, such as https://example.com, for link previews.
		BaseURL: os.Getenv("WEFT_BASE_URL"),
	})
	// Refuses forms posted from other sites.
	handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(app.WithDB(db, pages)))
	return route.SecureHeaders(handler, route.SecureHeadersOptions{
		ContentSecurityPolicy: contentSecurityPolicy,
	})
}

func main() {
	addr := flag.String("addr", "", "listen address (default: all interfaces at $PORT, or 127.0.0.1:8080)")
	file := flag.String("db", "books.db", "file of the database")
	flag.Parse()
	db, err := openDB(context.Background(), *file)
	if err != nil {
		log.Fatal(err)
	}
	err = serve.Run(newHandler(db), serve.Options{Addr: *addr, LivePath: "/livez", ReadyPath: "/readyz", Ready: db.PingContext})
	db.Close()
	if err != nil {
		log.Fatal(err)
	}
}
