// Package docs holds Weftwood's guides for weft docs.
package docs

import "embed"

//go:embed *.md
var Files embed.FS

// Topics lists the guides for people who build apps, most needed first.
var Topics = []struct{ Name, About string }{
	{"tutorial", "a small app from start to finish"},
	{"routing", "pages, layouts, loaders, values in the address, forms, uploads, errors, typed links"},
	{"compiler", ".weft syntax, components, islands, error codes"},
	{"ui", "the UI kit: weft add, diff and update, themes"},
	{"build", "weft.json, assets, Tailwind CSS, public files"},
	{"dev", "weft dev: live reload and the error overlay"},
	{"testing", "test pages, forms and islands without a browser"},
	{"editor", "weft lsp and editor setup"},
	{"streaming", "send slow parts of a page later with await"},
	{"live", "parts of a page that update themselves"},
	{"navigation", "navigation without full page loads, prefetching"},
	{"languages", "an app in several languages: addresses, texts, a switch, search engines"},
	{"packages", "npm packages and web workers in islands"},
	{"shaders", "WebGL shaders in islands"},
	{"auth", "sessions, signup, login, password reset"},
	{"mail", "email templates and sending"},
	{"database", "queries into Go structs, migrations, for PostgreSQL and SQLite"},
	{"jobs", "background and scheduled jobs"},
	{"ratelimit", "limits for logins, emails and the like"},
	{"caching", "cache headers, ETags, pages that a proxy may keep"},
	{"security", "security headers, CSRF, HTTPS behind a proxy"},
	{"deploy", "shutdown, limits, compression, rolling deploys"},
}
