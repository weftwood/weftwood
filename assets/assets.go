// Package assets serves the files produced by weft build.
package assets

import (
	"bytes"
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
	"time"

	"github.com/weftwood/weftwood/internal/negotiate"
)

const Prefix = "/assets/"

const (
	immutable  = "public, max-age=31536000, immutable"
	revalidate = "public, max-age=0, must-revalidate"
)

// Manifest describes the browser entry points and their eager static imports.
type Manifest struct {
	Entries  map[string]string   `json:"entries"`
	Preloads map[string][]string `json:"preloads"`
	// Styles maps a script entry to the CSS that its modules import.
	Styles map[string]string `json:"styles,omitempty"`
	// Public maps the URL path of each file in public/ to its content hash.
	Public map[string]string `json:"public,omitempty"`
}

// Build serves the content-hashed assets and public files of one build.
type Build struct {
	files        fs.FS
	manifest     Manifest
	buildID      string
	liveManifest func() (Manifest, string)
}

// ManifestID returns the BuildID of a build with this manifest file.
func ManifestID(data []byte) string {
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
	b.buildID = ManifestID(data)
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
	m := Manifest{Entries: maps.Clone(current.Entries), Preloads: maps.Clone(current.Preloads), Styles: maps.Clone(current.Styles), Public: maps.Clone(current.Public)}
	for name, imports := range m.Preloads {
		m.Preloads[name] = slices.Clone(imports)
	}
	return m
}

// URL returns the content-hashed URL of a named JS or CSS entry.
func (b *Build) URL(name string) string {
	return b.currentManifest().Entries[name]
}

// PublicURL returns the URL of a file in public/, given its path such as
// /logo.png, with its content hash in the query. Browsers keep that URL for a
// year instead of checking it on each visit. Other paths are returned as they
// are.
func (b *Build) PublicURL(path string) string {
	return b.currentManifest().PublicURL(path)
}

// PublicURL is [Build.PublicURL] for this manifest.
func (m Manifest) PublicURL(path string) string {
	if hash := m.Public[path]; hash != "" {
		return path + "?v=" + hash
	}
	return path
}

// Preloads returns the deduplicated static JS imports of the named eager
// entries. Include only the entries used by the current page.
func (b *Build) Preloads(entries ...string) []string {
	return b.currentManifest().preloads(entries)
}

// Resolve returns stylesheet, preload, and script URLs from one manifest.
func (b *Build) Resolve(styles, entries []string) (css, preloads, js []string) {
	m := b.currentManifest()
	for _, entry := range entries {
		if url := m.Styles[entry]; url != "" && !slices.Contains(css, url) {
			css = append(css, url)
		}
	}
	return append(css, m.urls(styles)...), m.preloads(entries), m.urls(entries)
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

// Mount serves the assets under /assets/ and the files of public/ at the root
// of the site, and passes other requests to next. It comes before a ServeMux,
// which would redirect noncanonical paths.
func (b *Build) Mount(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, Prefix) {
			b.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if hash := b.currentManifest().Public[r.URL.Path]; hash != "" && b.servePublic(w, r, hash) {
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (b *Build) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, Prefix)
	if !ok || !fs.ValidPath(name) || name == "." || r.URL.EscapedPath() != r.URL.Path {
		notFound(w, r)
		return
	}
	// Pages opened before a deploy still ask for the files of their build,
	// which weft retain keeps in the same layout.
	root := ""
	raw, info := b.open("raw/" + name)
	if raw == nil {
		root = "retained/"
		if raw, info = b.open(root + "raw/" + name); raw == nil {
			notFound(w, r)
			return
		}
	}
	defer raw.Close()
	h := w.Header()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body fs.File = raw
	size := info.Size()
	h.Add("Vary", "Accept-Encoding")
	if negotiate.Gzip(r.Header.Values("Accept-Encoding")) {
		if gz, compressed := b.open(root + "gzip/" + name); gz != nil {
			defer gz.Close()
			body, size = gz, compressed.Size()
			h.Set("Content-Encoding", "gzip")
		}
	}
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Content-Type", contentType(name))
	h.Set("Cache-Control", immutable)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, body)
	}
}

// servePublic reports whether it found the file. Its URL can stay the same when
// the content changes, so browsers check it unless the URL has the hash.
func (b *Build) servePublic(w http.ResponseWriter, r *http.Request, hash string) bool {
	name := strings.TrimPrefix(r.URL.Path, "/")
	file, _ := b.open("public/raw/" + name)
	if file == nil {
		return false
	}
	defer file.Close()
	h := w.Header()
	etag := hash
	if gz, compressed := b.open("public/gzip/" + name); gz != nil {
		defer gz.Close()
		h.Add("Vary", "Accept-Encoding")
		// Byte ranges count the bytes of the original file.
		if r.Header.Get("Range") == "" && negotiate.Gzip(r.Header.Values("Accept-Encoding")) {
			file = gz
			etag += "-gzip"
			h.Set("Content-Encoding", "gzip")
			h.Set("Content-Length", strconv.FormatInt(compressed.Size(), 10))
		}
	}
	h.Set("ETag", `"`+etag+`"`)
	h.Set("Content-Type", contentType(name))
	h.Set("Cache-Control", revalidate)
	if r.URL.RawQuery == "v="+hash {
		h.Set("Cache-Control", immutable)
	}
	content, ok := file.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(file)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		content = bytes.NewReader(data)
	}
	http.ServeContent(w, r, "", time.Time{}, content)
	return true
}

// open returns a regular file, or nil.
func (b *Build) open(name string) (fs.File, fs.FileInfo) {
	file, err := b.files.Open(name)
	if err != nil {
		return nil, nil
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, nil
	}
	return file, info
}

// notFound forbids caching. While a deploy rolls out, a server on the old
// build can get a request for a new file, and a CDN that stored the 404 would
// keep breaking the page after the deploy.
func notFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	http.NotFound(w, r)
}

// contentTypes covers formats that Go only knows if the operating system does,
// which a minimal container does not.
var contentTypes = map[string]string{
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".txt":         "text/plain; charset=utf-8",
	".md":          "text/markdown; charset=utf-8",
	".csv":         "text/csv; charset=utf-8",
	".webmanifest": "application/manifest+json",
	".map":         "application/json",
	".ico":         "image/x-icon",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".otf":         "font/otf",
	".mp4":         "video/mp4",
	".webm":        "video/webm",
	".mov":         "video/quicktime",
	".mp3":         "audio/mpeg",
	".m4a":         "audio/mp4",
	".ogg":         "audio/ogg",
	".wav":         "audio/wav",
	".zip":         "application/zip",
}

func contentType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if typ := contentTypes[ext]; typ != "" {
		return typ
	}
	if typ := mime.TypeByExtension(ext); typ != "" {
		return typ
	}
	return "application/octet-stream"
}
