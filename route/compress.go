package route

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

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

// writeGzip compresses the page and sends it. sum is the page's digest, or nil
// for a page that must not be kept, such as one with no-store.
func (req *request) writeGzip(w http.ResponseWriter, status int, sum *[sha256.Size]byte) {
	rec := req.state.trace.Load()
	started := rec.Now()
	send := func(page []byte) {
		rec.Add("gzip", "", started)
		req.sending(w.Header(), status)
		w.Header().Set("Content-Length", strconv.Itoa(len(page)))
		w.WriteHeader(status)
		_, _ = w.Write(page)
	}
	cache := &req.rt.gzipped
	keep := false
	if sum != nil {
		if page := cache.get(sum); page != nil {
			send(page)
			return
		}
		keep = req.buf.Len() <= maxCachedPage && cache.again(sum)
	}
	if keep {
		// This page comes up more than once, so a better level pays off.
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		_, _ = zw.Write(req.buf.Bytes())
		_ = zw.Close()
		page := bytes.Clone(b.Bytes())
		cache.put(sum, page)
		send(page)
		return
	}
	g := gzipBuffers.Get().(*gzipBuf)
	g.buf.Reset()
	g.zw.Reset(&g.buf)
	// Writes to a bytes.Buffer do not fail.
	_, _ = g.zw.Write(req.buf.Bytes())
	_ = g.zw.Close()
	send(g.buf.Bytes())
	if g.buf.Cap() <= maxPooledBytes {
		gzipBuffers.Put(g)
	}
}

const (
	// maxGzipCache bounds the memory for compressed pages.
	maxGzipCache = 4 << 20
	// maxCachedPage bounds one page before compression, so that what is
	// compressed for the cache always fits.
	maxCachedPage = 1 << 20
)

// gzipCache keeps the compressed form of pages that the app rendered with the
// same bytes at least twice, since compressing takes longer than rendering. The
// key is the digest of the whole page, so an entry only ever serves a page that
// was just rendered with exactly that content.
type gzipCache struct {
	// seen has a part of the digest of recent pages. A page for one visitor,
	// seen once, does not push out others.
	seen [1024]atomic.Uint64

	mu sync.Mutex
	// Entries start in recent. When it is half the limit, it becomes older and
	// what older had is dropped. A hit moves an entry back to recent.
	recent, older map[[sha256.Size]byte][]byte
	size          int
}

// again reports whether sum is one of the pages that came by lately.
func (c *gzipCache) again(sum *[sha256.Size]byte) bool {
	mark := binary.LittleEndian.Uint64(sum[8:])
	return c.seen[binary.LittleEndian.Uint16(sum[:])%uint16(len(c.seen))].Swap(mark) == mark
}

func (c *gzipCache) get(sum *[sha256.Size]byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if page, ok := c.recent[*sum]; ok {
		return page
	}
	page, ok := c.older[*sum]
	if ok {
		delete(c.older, *sum)
		c.add(sum, page)
	}
	return page
}

func (c *gzipCache) put(sum *[sha256.Size]byte, page []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.recent[*sum]; !ok {
		c.add(sum, page)
	}
}

func (c *gzipCache) add(sum *[sha256.Size]byte, page []byte) {
	const overhead = 128 // of a map entry
	if n := len(page) + overhead; c.recent == nil || c.size+n > maxGzipCache/2 {
		c.recent, c.older, c.size = map[[sha256.Size]byte][]byte{}, c.recent, 0
	}
	c.recent[*sum] = page
	c.size += len(page) + overhead
}
