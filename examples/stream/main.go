package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/weftwood/weftwood/examples/stream/app"
	"github.com/weftwood/weftwood/examples/stream/webassets"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func newHandler(onError func(*http.Request, int, error)) http.Handler {
	pages := app.Routes(route.Options{
		Assets:     webassets.Build,
		Styles:     []string{"style"},
		Navigation: true,
		OnError:    onError,
	})
	handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(pages))
	return route.SecureHeaders(handler, route.SecureHeadersOptions{
		ContentSecurityPolicy: contentSecurityPolicy,
	})
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	slow := flag.Duration("slow", 500*time.Millisecond, "time that the slowest section takes")
	flag.Parse()
	app.SetControls(app.Controls{WaitSlow: func(ctx context.Context) error {
		select {
		case <-time.After(*slow):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	if err := serve.Run(newHandler(nil), serve.Options{Addr: *addr, LivePath: "/livez", ReadyPath: "/readyz"}); err != nil {
		log.Fatal(err)
	}
}
