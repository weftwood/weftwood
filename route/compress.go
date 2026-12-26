package route

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/weftwood/weftwood/internal/negotiate"
)

// minGzipBytes is about one TCP segment. A smaller page takes one packet with
// or without compression.
const minGzipBytes = 1400

var varyAcceptEncoding = []string{"Accept-Encoding"}[:1:1]

// negotiateGzip reports whether to compress the rendered page. It adds Vary
// whenever the answer depends on the request, so caches keep both forms.
func (req *request) negotiateGzip(header http.Header) bool {
	if opts := req.document.opts; opts == nil || opts.DisableCompression ||
		req.buf.Len() < minGzipBytes || len(header["Content-Encoding"]) != 0 || hasNoTransform(header["Cache-Control"]) {
		return false
	}
	addVaryAcceptEncoding(header)
	return negotiate.Gzip(req.r.Header["Accept-Encoding"])
}

// negotiateStreamGzip negotiates gzip for a streamed response whose total length
// is not yet known when headers are sent.
func (req *request) negotiateStreamGzip(header http.Header) bool {
	if opts := req.document.opts; opts == nil || opts.DisableCompression ||
		len(header["Content-Encoding"]) != 0 || hasNoTransform(header["Cache-Control"]) {
		return false
	}
	addVaryAcceptEncoding(header)
	return negotiate.Gzip(req.r.Header["Accept-Encoding"])
}

func hasNoTransform(values []string) (found bool) {
	if len(values) == 1 && (values[0] == PrivateNoCache || values[0] == NoStore) {
		return false
	}
	scanCacheDirectives(values, func(_, name string, _ bool) {
		found = found || strings.EqualFold(name, "no-transform")
	})
	return found
}

func addVaryAcceptEncoding(header http.Header) {
	values := header["Vary"]
	if len(values) == 0 {
		header["Vary"] = varyAcceptEncoding
		return
	}
	for _, value := range values {
		for name := range strings.SplitSeq(value, ",") {
			if name = trimOWS(name); name == "*" || strings.EqualFold(name, "Accept-Encoding") {
				return
			}
		}
	}
	header.Add("Vary", "Accept-Encoding")
}

type gzipBuf struct {
	buf bytes.Buffer
	zw  *gzip.Writer
}

var gzipBuffers = sync.Pool{New: func() any {
	g := new(gzipBuf)
	// BestSpeed gets within a few percent of the default level on HTML for
	// about half the CPU.
	g.zw, _ = gzip.NewWriterLevel(&g.buf, gzip.BestSpeed)
	return g
}}

func writeGzip(w http.ResponseWriter, status int, page []byte) {
	g := gzipBuffers.Get().(*gzipBuf)
	g.buf.Reset()
	g.zw.Reset(&g.buf)
	// Writes to a bytes.Buffer do not fail.
	_, _ = g.zw.Write(page)
	_ = g.zw.Close()
	w.Header().Set("Content-Length", strconv.Itoa(g.buf.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(g.buf.Bytes())
	if g.buf.Cap() <= maxPooledBytes {
		gzipBuffers.Put(g)
	}
}
