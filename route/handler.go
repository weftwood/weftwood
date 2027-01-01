package route

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
)

// Handler answers one HTTP method of a route.weft file.
type Handler func(http.ResponseWriter, *http.Request) error

// allMethods are the methods that a route.weft file can declare, in the order of
// the Allow header.
var allMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// serveHandler answers a request for a route.weft file. The layouts run first, as
// they do for pages, actions and server functions, so that a layout that asks
// people to sign in also guards the files and data beneath it.
func (rt *router) serveHandler(w http.ResponseWriter, r *http.Request, endpoint *Endpoint) {
	handler := endpoint.Handlers[r.Method]
	if handler == nil && r.Method == http.MethodHead {
		handler = endpoint.Handlers[http.MethodGet] // net/http drops the body
	}
	h := w.Header()
	if handler == nil {
		applyCacheControl(h, noStoreHeader)
		h.Set("Allow", allowedMethods(endpoint.Handlers))
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodGet && r.Header.Get("Weft-Nav") != "" {
		// Enhanced navigation can only show pages. Hand the link to the browser
		// now, instead of after making a file that would be thrown away.
		location := r.URL.EscapedPath()
		if r.URL.RawQuery != "" {
			location += "?" + r.URL.RawQuery
		}
		applyCacheControl(h, noStoreHeader)
		h.Set("Weft-Redirect", location)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// A handler can run for as long as a download or an event stream lasts, so
	// it gets a pooled buffer only when it needs one.
	var none renderBuf
	var req request
	req.init(rt, r, &none)
	req.noStream = true
	req.startTrace(endpoint.Pattern)
	defer func() {
		req.finishLate()
		req.finishTrace()
	}()
	res := &response{ResponseWriter: w, req: &req, before: maps.Clone(h)}

	err := req.prepareLayouts(endpoint.Layouts)
	if err == nil {
		req.state.cancelAllLate() // nothing will show what the layouts began
		if req.r.Body != nil && req.r.Body != http.NoBody {
			limit := rt.opts.MaxFormBytes
			if limit <= 0 {
				limit = defaultFormBytes
			}
			body := &requestBody{w: w, all: req.r.Body}
			body.limit(limit)
			req.r.Body = body
		}
		rec := req.state.trace.Load()
		started := rec.Now()
		err = req.protect("handler", func() error { return handler(res, req.r) })
		rec.Add("handler", "", started)
	}
	switch {
	case err != nil && res.wrote:
		// The status is gone. Break the connection, so that nobody takes a part
		// of a file for all of it.
		if r.Context().Err() == nil {
			rt.reportError(req.r, http.StatusInternalServerError, err)
		}
		panic(http.ErrAbortHandler)
	case err != nil:
		res.fail(endpoint, err)
	case res.wrote:
	case r.Method == http.MethodHead:
		res.WriteHeader(http.StatusOK)
	default:
		res.WriteHeader(http.StatusNoContent)
	}
}

func allowedMethods(handlers map[string]Handler) string {
	var allow []string
	for _, method := range allMethods {
		if handlers[method] != nil || method == http.MethodOptions ||
			method == http.MethodHead && handlers[http.MethodGet] != nil {
			allow = append(allow, method)
		}
	}
	return strings.Join(allow, ", ")
}

// response is the http.ResponseWriter of a Handler. It adds what the layouts and
// functions such as SetCookie set, and the router's cache policy.
type response struct {
	http.ResponseWriter
	req    *request
	before http.Header // what was set before the handler
	wrote  bool
}

func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// merge adds the headers of the request's state. What the handler has set on the
// ResponseWriter wins.
func (w *response) merge() {
	h := w.Header()
	own := maps.Clone(h)
	w.req.state.applyHeaders(w.ResponseWriter)
	for name, values := range own {
		if name != "Set-Cookie" && !slices.Equal(values, w.before[name]) {
			h[name] = values
		}
	}
}

func (w *response) WriteHeader(status int) {
	if w.wrote {
		return
	}
	if status < 200 && status != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(status) // more follows
		return
	}
	w.wrote = true
	w.merge()
	policy := noStoreHeader
	if m := w.req.r.Method; (m == http.MethodGet || m == http.MethodHead) && (status < 300 || status == http.StatusNotModified) {
		policy = privateNoCacheHeader
	}
	applyCacheControl(w.Header(), policy)
	w.req.sending(w.Header(), status)
	w.ResponseWriter.WriteHeader(status)
}

func (w *response) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.ResponseWriter.Write(p)
}

// ReadFrom lets the operating system send files.
func (w *response) ReadFrom(src io.Reader) (int64, error) {
	w.WriteHeader(http.StatusOK)
	return io.Copy(w.ResponseWriter, src)
}

func (w *response) FlushError() error {
	w.WriteHeader(http.StatusOK)
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Flush implements http.Flusher for handlers that type-assert it.
func (w *response) Flush() { _ = w.FlushError() }

// Hijack implements http.Hijacker, for WebSockets.
func (w *response) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.wrote = true
		w.req.status = http.StatusSwitchingProtocols
		w.req.finishTrace() // The connection can stay open for hours.
	}
	return conn, rw, err
}

// fail answers for a handler or layout that returned an error: with the nearest
// status page for people, and a line of text for programs.
func (w *response) fail(endpoint *Endpoint, err error) {
	w.wrote = true
	h := w.Header()
	clear(h)
	maps.Copy(h, w.before)

	req, rt := w.req, w.req.rt
	var pe *PanicError
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) && !errors.As(err, &pe) {
		err = Status(http.StatusRequestEntityTooLarge)
	}
	status := rt.handleError(req, w.ResponseWriter, err)
	if status == 0 {
		return
	}
	h.Add("Vary", "Accept") // a layout can have made the answer public
	if !strings.Contains(strings.ToLower(strings.Join(req.r.Header["Accept"], ",")), "text/html") {
		req.state.apply(w.ResponseWriter)
		req.sending(h, status)
		text := http.StatusText(status)
		if text == "" {
			text = fmt.Sprint(status)
		}
		http.Error(w.ResponseWriter, text, status)
		return
	}
	rb := buffers.Get().(*renderBuf)
	defer releaseBuffer(rb)
	req.use(rb)
	if status = rt.renderStatus(req, w.ResponseWriter, endpoint, status); status == 0 {
		return
	}
	req.write(w.ResponseWriter, status)
}

// use makes the request render into rb.
func (req *request) use(rb *renderBuf) {
	req.rb, req.buf, req.document.buf = rb, &rb.buf, &rb.buf
}

// JSON answers a request with value as JSON. Return its error from the handler:
// if value cannot be encoded, nothing has been written, and the answer is a 500.
//
// In a route.weft file, answers to GET requests get an ETag and are compressed,
// as pages are. Set another Content-Type before the call to keep it.
func JSON(w http.ResponseWriter, status int, value any) error {
	rb := buffers.Get().(*renderBuf)
	defer releaseBuffer(rb)
	if err := json.NewEncoder(&rb.buf).Encode(value); err != nil {
		return err
	}
	h := w.Header()
	contentType := h.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
	}
	res, ok := w.(*response)
	if !ok || res.wrote {
		h.Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, err := rb.buf.WriteTo(w)
		return err
	}
	res.wrote = true
	res.merge()
	res.req.use(rb)
	defer res.req.use(new(renderBuf))
	etag, hasETag := h[etagHeader]
	res.req.send(res.ResponseWriter, status, contentType, etag, hasETag)
	return nil
}

// ReadJSON decodes the body of a request into the value that value points to.
// The handler can return the error as it is: the answer is 415 if the request
// does not say that it is JSON, 413 if it is too large, and 400 if it cannot be
// decoded. Unknown fields are ignored.
func ReadJSON(r *http.Request, value any) error {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" && !strings.HasSuffix(media, "+json") {
		// Only a browser that has asked this site first (CORS) sends this type
		// from another site.
		return fmt.Errorf("the request has the Content-Type %q, not JSON: %w", media, statusError{http.StatusUnsupportedMediaType})
	}
	d := json.NewDecoder(r.Body)
	err := d.Decode(value)
	if err == nil {
		if _, err = d.Token(); err == io.EOF {
			return nil
		}
		if err == nil {
			err = errors.New("more than one value")
		}
	}
	var tooLarge *http.MaxBytesError
	var target *json.InvalidUnmarshalError
	if errors.As(err, &tooLarge) || errors.As(err, &target) {
		return err
	}
	return fmt.Errorf("cannot decode the JSON of the request: %w (%w)", err, statusError{http.StatusBadRequest})
}

// requestBody is the limited body of a request for a Handler.
type requestBody struct {
	io.ReadCloser
	w   http.ResponseWriter
	all io.ReadCloser
}

func (b *requestBody) limit(n int64) { b.ReadCloser = http.MaxBytesReader(b.w, b.all, n) }

// MaxBody changes how many bytes a handler in a route.weft file can read from the
// body of its request. Call it before reading. Without it, the limit is
// Options.MaxFormBytes. Reading more fails with an *http.MaxBytesError, for which
// the answer is 413 when the handler returns it.
func MaxBody(r *http.Request, bytes int64) {
	if b, ok := r.Body.(*requestBody); ok {
		b.limit(bytes)
	}
}
