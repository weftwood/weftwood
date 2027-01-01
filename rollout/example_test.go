package rollout_test

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"testing/fstest"
	"time"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/rollout"
	"github.com/weftwood/weftwood/serve"
)

// In an app, this is the package that weft build generates.
var webassets = struct{ Build *assets.Build }{assets.FromFS(fstest.MapFS{"manifest.json": {Data: []byte("{}")}})}

func ExampleShare() {
	db, err := sql.Open("pgx", "postgres://localhost/app")
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	err = rollout.Share(ctx, db, rollout.Postgres, webassets.Build)
	cancel()
	if err != nil {
		// The app works without it, but a deploy can break pages for a moment.
		log.Print(err)
	}

	pages := http.NewServeMux()
	if err := serve.Run(webassets.Build.Mount(pages), serve.Options{}); err != nil {
		log.Fatal(err)
	}
}
