package route

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"

	"github.com/weftwood/weftwood/render"
)

const callHeader = "Weft-Call"

// Call is a Go function that the islands of a page can call.
type Call struct {
	fn reflect.Value
	in []reflect.Type // after the request
}

var (
	requestType = reflect.TypeFor[*http.Request]()
	errorType   = reflect.TypeFor[error]()
)

// ServerFunc adapts a function marked //weft:server for generated route tables.
// It takes the request and wire values, and returns an error, after a wire value
// if it has a result.
func ServerFunc(fn any) Call {
	v := reflect.ValueOf(fn)
	t := v.Type()
	if t.Kind() != reflect.Func || t.IsVariadic() || t.NumIn() == 0 || t.In(0) != requestType ||
		t.NumOut() == 0 || t.NumOut() > 2 || t.Out(t.NumOut()-1) != errorType {
		panic(fmt.Sprintf("route: %s cannot be a server function", t))
	}
	c := Call{fn: v}
	for i := 1; i < t.NumIn(); i++ {
		c.in = append(c.in, t.In(i))
	}
	return c
}

// serveCall answers a call from an island. The layouts run first, as they do for
// the page and its actions, so that a layout that asks people to sign in also
// guards the functions of its pages.
func (rt *router) serveCall(w http.ResponseWriter, r *http.Request, endpoint *Endpoint) {
	rb := buffers.Get().(*renderBuf)
	defer releaseBuffer(rb)
	var req request
	req.init(rt, r, rb)
	req.noStream = true
	req.startTrace(endpoint.Pattern)
	defer func() {
		req.finishLate()
		req.finishTrace()
	}()

	result, err := req.call(w, endpoint)
	h := w.Header()
	apply := func(status int) {
		req.state.apply(w)
		h.Del("Weft-Redirect") // only a redirect opens another page
		req.sending(h, status)
	}
	var target redirect
	var bad badCall
	switch {
	case errors.As(err, &bad):
		apply(bad.status)
		http.Error(w, bad.Error(), bad.status)
	case errors.As(err, &target) && isControlError(err):
		// fetch would follow a redirect and hand the page to the script.
		apply(http.StatusNoContent)
		h.Set("Weft-Redirect", target.location)
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		status := rt.handleError(&req, w, err)
		apply(status)
		http.Error(w, http.StatusText(status), status)
	case result == nil:
		apply(http.StatusNoContent)
		w.WriteHeader(http.StatusNoContent)
	default:
		apply(http.StatusOK)
		h.Set("Content-Type", "application/json")
		h.Set("Content-Length", strconv.Itoa(len(result)))
		_, _ = w.Write(result)
	}
}

type badCall struct {
	status int
	error
}

func (req *request) call(w http.ResponseWriter, endpoint *Endpoint) ([]byte, error) {
	// Before the lookup, so that only people the layouts let in learn which
	// functions a page has.
	if err := req.prepareLayouts(endpoint.Layouts); err != nil {
		return nil, err
	}
	name := req.r.Header.Get(callHeader)
	fn, ok := endpoint.Calls[name]
	if !ok {
		return nil, badCall{http.StatusNotFound, errors.New("this page has no such server function; the app may have a new version")}
	}
	limit := req.rt.opts.MaxFormBytes
	if limit <= 0 {
		limit = defaultFormBytes
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.r.Body, limit))
	if err != nil {
		return nil, badCall{formReadStatus(err), errors.New("cannot read the arguments")}
	}
	args := make([]reflect.Value, len(fn.in))
	for i, t := range fn.in {
		args[i] = reflect.New(t).Elem()
	}
	if err := render.DecodeWire(body, args); err != nil {
		return nil, badCall{http.StatusBadRequest, err}
	}
	var result []byte
	rec := req.state.trace.Load()
	defer rec.Add("call", name, rec.Now())
	err = req.protect("server function", func() error {
		out := fn.fn.Call(append([]reflect.Value{reflect.ValueOf(req.r)}, args...))
		if err, _ := out[len(out)-1].Interface().(error); err != nil || len(out) == 1 {
			return err
		}
		result, err = render.EncodeWire(out[0].Interface())
		return err
	})
	return result, err
}
