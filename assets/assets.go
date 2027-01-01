// Package assets serves the files produced by weft build.
package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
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
	missing      atomic.Pointer[FindFunc]
}

// File is the content of one file under /assets/.
type File struct {
	Raw  []byte
	Gzip []byte // nil if the build has no gzip version
}

// FindFunc finds a file under /assets/ by its name, such as main-ABC.js. It
// returns nil if no build has the file. Requests call it at the same time.
type FindFunc func(ctx context.Context, name string) (*File, error)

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

// OnMissing sets the function that finds the files that this build does not
// have. Package rollout uses it to serve the files of other builds.
func (b *Build) OnMissing(find FindFunc) { b.missing.Store(&find) }

// Live reports whether this is the build of weft dev, whose files change while
// the app runs.
func (b *Build) Live() bool { return b.liveManifest != nil }

// Files returns the sorted names of the files under /assets/, with those that
// weft retain kept.
func (b *Build) Files() ([]string, error) {
	var names []string
	for _, root := range []string{"raw", "retained/raw"} {
		err := fs.WalkDir(b.files, root, func(name string, d fs.DirEntry, err error) error {
			if name == root && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err == nil && d.Type().IsRegular() {
				names = append(names, strings.TrimPrefix(name, root+"/"))
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// ReadFile returns the content of a file that Files lists.
func (b *Build) ReadFile(name string) (File, error) {
	root := ""
	raw, err := fs.ReadFile(b.files, "raw/"+name)
	if errors.Is(err, fs.ErrNotExist) {
		root = "retained/"
		raw, err = fs.ReadFile(b.files, root+"raw/"+name)
	}
	if err != nil {
		return File{}, err
	}
	gz, err := fs.ReadFile(b.files, root+"gzip/"+name)
	if errors.Is(err, fs.ErrNotExist) {
		return File{Raw: raw}, nil
	}
	return File{Raw: raw, Gzip: gz}, err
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
			b.serveMissing(w, r, name)
			return
		}
	}
	defer raw.Close()
	if !readOnly(w, r) {
		return
	}
	var body fs.File = raw
	size, gzip := info.Size(), false
	if negotiate.Gzip(r.Header.Values("Accept-Encoding")) {
		if gz, compressed := b.open(root + "gzip/" + name); gz != nil {
			defer gz.Close()
			body, size, gzip = gz, compressed.Size(), true
		}
	}
	serveAsset(w, r, name, body, size, gzip)
}

// maxMissingName is longer than any name that weft build makes, and short
// enough for an index of a database.
const maxMissingName = 1024

func (b *Build) serveMissing(w http.ResponseWriter, r *http.Request, name string) {
	find := b.missing.Load()
	if find == nil || len(name) > maxMissingName {
		notFound(w, r)
		return
	}
	file, err := (*find)(r.Context(), name)
	if err != nil {
		// The file can exist, so nobody may keep this answer.
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "The file is not available right now.", http.StatusServiceUnavailable)
		return
	}
	if file == nil {
		notFound(w, r)
		return
	}
	if !readOnly(w, r) {
		return
	}
	body, gzip := file.Raw, false
	if file.Gzip != nil && negotiate.Gzip(r.Header.Values("Accept-Encoding")) {
		body, gzip = file.Gzip, true
	}
	serveAsset(w, r, name, bytes.NewReader(body), int64(len(body)), gzip)
}

// readOnly answers other methods than GET and HEAD, and reports whether the
// request had one of these.
func readOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	w.WriteHeader(http.StatusMethodNotAllowed)
	return false
}

func serveAsset(w http.ResponseWriter, r *http.Request, name string, body io.Reader, size int64, gzip bool) {
	h := w.Header()
	h.Add("Vary", "Accept-Encoding")
	if gzip {
		h.Set("Content-Encoding", "gzip")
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
