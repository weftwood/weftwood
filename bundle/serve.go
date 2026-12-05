package bundle

import (
	"mime"
	"net/http"
	"path"
	"strconv"
)

// ServeHTTP serves this build's immutable files. Mount it at AssetPrefix.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, ok := a.Files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(r.URL.Path))
	switch path.Ext(r.URL.Path) {
	case ".js":
		contentType = "text/javascript; charset=utf-8"
	case ".css":
		contentType = "text/css; charset=utf-8"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method == http.MethodGet {
		w.Write(data)
	}
}
