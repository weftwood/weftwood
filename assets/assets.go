// Package assets serves content-hashed files produced by weft build.
package assets

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
)

const Prefix = "/assets/"

const immutable = "public, max-age=31536000, immutable"

// Manifest describes the browser entry points and their eager static imports.
type Manifest struct {
	Entries  map[string]string   `json:"entries"`
	Preloads map[string][]string `json:"preloads"`
}

// Build serves a set of content-hashed assets.
type Build struct {
	files        fs.FS
	manifest     Manifest
	buildID      string
	liveManifest func() (Manifest, string)
}

func manifestBuildID(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// FromFS opens a generated asset tree. It panics if its embedded manifest is
// missing or malformed, which indicates a corrupt generated package.
func FromFS(files fs.FS) *Build {
	b := &Build{files: files}
	data, err := fs.ReadFile(files, "manifest.json")
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(data, &b.manifest); err != nil {
		panic(err)
	}
	b.buildID = manifestBuildID(data)
	return b
}

// BuildID returns a stable 16-character hex fingerprint derived from the
// current asset manifest.
func (b *Build) BuildID() string {
	_, id := b.currentState()
	return id
}

// Manifest returns a copy of the logical entry URLs and preload graph.
func (b *Build) Manifest() Manifest {
	current := b.currentManifest()
	m := Manifest{Entries: maps.Clone(current.Entries), Preloads: maps.Clone(current.Preloads)}
	for name, imports := range m.Preloads {
		m.Preloads[name] = slices.Clone(imports)
	}
	return m
}

// URL returns the content-hashed URL of a named JS or CSS entry.
func (b *Build) URL(name string) string {
	return b.currentManifest().Entries[name]
}

// Preloads returns the deduplicated static JS imports of the named eager
// entries. Include only the entries used by the current page.
func (b *Build) Preloads(entries ...string) []string {
	return b.currentManifest().preloads(entries)
}

// Resolve returns stylesheet, preload, and script URLs from one manifest.
func (b *Build) Resolve(styles, entries []string) (css, preloads, js []string) {
	m := b.currentManifest()
	return m.urls(styles), m.preloads(entries), m.urls(entries)
}

func (m Manifest) urls(entries []string) []string {
	var urls []string
	for _, entry := range entries {
		if url := m.Entries[entry]; url != "" && !slices.Contains(urls, url) {
			urls = append(urls, url)
		}
	}
	return urls
}

func (m Manifest) preloads(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	var urls []string
	seen := make(map[string]bool)
	for _, entry := range entries {
		seen[m.Entries[entry]] = true
	}
	for _, entry := range entries {
		for _, u := range m.Preloads[entry] {
			if !seen[u] {
				seen[u] = true
				urls = append(urls, u)
			}
		}
	}
	return urls
}

func (b *Build) currentManifest() Manifest {
	m, _ := b.currentState()
	return m
}

func (b *Build) currentState() (Manifest, string) {
	if b.liveManifest != nil {
		return b.liveManifest()
	}
	return b.manifest, b.buildID
}

// Mount routes assets before a ServeMux can redirect noncanonical paths.
func (b *Build) Mount(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, Prefix) {
			b.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (b *Build) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, Prefix)
	if !ok || !fs.ValidPath(name) || name == "." || r.URL.EscapedPath() != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	raw, err := b.files.Open("raw/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer raw.Close()
	info, err := raw.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body fs.File = raw
	size := info.Size()
	h.Add("Vary", "Accept-Encoding")
	if acceptsGzip(r.Header.Values("Accept-Encoding")) {
		if gz, err := b.files.Open("gzip/" + name); err == nil {
			defer gz.Close()
			if compressed, err := gz.Stat(); err == nil && compressed.Mode().IsRegular() {
				body, size = gz, compressed.Size()
				h.Set("Content-Encoding", "gzip")
			}
		}
	}
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Content-Type", contentType(name))
	h.Set("Cache-Control", immutable)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, body)
	}
}

func contentType(name string) string {
	ext := path.Ext(name)
	switch ext {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	}
	if typ := mime.TypeByExtension(ext); typ != "" {
		return typ
	}
	return "application/octet-stream"
}

// Explicit codings take precedence over *. Identity is acceptable by default
// and wins when explicitly preferred. When nothing matches, serve identity.
func acceptsGzip(headers []string) bool {
	gzip, identity, wildcard := -1, -1, -1
	for _, header := range headers {
		for item := range strings.SplitSeq(header, ",") {
			coding, param, hasParam := strings.Cut(item, ";")
			q := 1000
			if hasParam {
				q = quality(strings.TrimSpace(param))
			}
			switch strings.ToLower(strings.TrimSpace(coding)) {
			case "gzip":
				gzip = combineQuality(gzip, q)
			case "identity":
				identity = combineQuality(identity, q)
			case "*":
				wildcard = combineQuality(wildcard, q)
			}
		}
	}
	if gzip == -1 {
		gzip = wildcard
	}
	return gzip > 0 && gzip >= identity
}

// Repeated exclusions still apply if another field lists the same coding.
func combineQuality(previous, q int) int {
	if previous < 0 {
		return q
	}
	return min(previous, q)
}

func quality(param string) int {
	name, value, ok := strings.Cut(param, "=")
	if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
		return 0
	}
	whole, fraction, _ := strings.Cut(strings.TrimSpace(value), ".")
	if (whole != "0" && whole != "1") || len(fraction) > 3 {
		return 0
	}
	q := 0
	for _, c := range fraction {
		if c < '0' || c > '9' || (whole == "1" && c != '0') {
			return 0
		}
		q = q*10 + int(c-'0')
	}
	if whole == "1" {
		return 1000
	}
	for range 3 - len(fraction) {
		q *= 10
	}
	return q
}
