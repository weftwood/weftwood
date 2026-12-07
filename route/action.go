package route

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
)

const (
	actionParameter       = "action"
	defaultFormBytes      = 1 << 20
	maxFormFields         = 256
	maxMultipartTextBytes = 256 << 10
)

// Action parses known fields, validates them, and calls one generated handler.
// It returns the typed page state when the submission needs a 422 response.
// A nil state and nil error indicate success.
type Action func(*http.Request, url.Values) (any, error)

type submittedFormKey struct{}

// SubmittedForm retrieves the typed state for the action being re-rendered.
func SubmittedForm[T any](r *http.Request) (T, bool) {
	form, ok := r.Context().Value(submittedFormKey{}).(T)
	return form, ok
}

// ActionURL adds a generated action selector to a page URL. An empty path
// remains empty, as it does for path builders with invalid parameters.
func ActionURL(path, name string) string {
	if path == "" || name == "" {
		return path
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + actionParameter + "=" + url.QueryEscape(name)
}

func (rt *router) servePost(w http.ResponseWriter, r *http.Request, endpoint *Endpoint) {
	buf := buffers.Get().(*bytes.Buffer)
	defer releaseBuffer(buf)
	var req request
	req.init(rt, r, buf)

	status, err := req.submit(w, endpoint, rt.opts.MaxFormBytes)
	if err != nil {
		status = rt.handleError(&req, w, err)
		if status == 0 {
			return
		}
		status = rt.renderStatus(&req, endpoint, status)
		req.write(w, status)
		return
	}
	switch status {
	case 0:
		// A redirect has already been written.
	case http.StatusUnprocessableEntity:
		req.write(w, status)
	default:
		req.state.apply(w)
		http.Error(w, http.StatusText(status), status)
	}
}

func (req *request) submit(w http.ResponseWriter, endpoint *Endpoint, limit int64) (status int, err error) {
	if err := req.prepareLayouts(endpoint.Layouts); err != nil {
		return 0, err
	}

	name, query, ok := actionQuery(req.r.URL.RawQuery)
	action := endpoint.Actions[name]
	if !ok || action == nil {
		return 0, NotFound()
	}
	if limit <= 0 {
		limit = defaultFormBytes
	}
	values, status := readForm(w, req.r, limit)
	if status != 0 {
		return status, nil
	}
	state, err := req.runAction(action, values)
	if err != nil {
		return 0, err
	}
	if state == nil {
		location := req.r.URL.EscapedPath()
		if query != "" {
			location += "?" + query
		}
		req.redirect(w, location, http.StatusSeeOther)
		return 0, nil
	}

	original := req.r
	req.r = original.WithContext(context.WithValue(original.Context(), submittedFormKey{}, state))
	defer func() { req.r = original }()
	return http.StatusUnprocessableEntity, req.attempt(endpoint.Layouts, endpoint.Page)
}

func (req *request) runAction(action Action, values url.Values) (state any, err error) {
	mark := req.state.beginStage()
	defer func() {
		if value := recover(); value != nil {
			if value == http.ErrAbortHandler {
				panic(value)
			}
			err = &PanicError{where: "action", Value: value, Stack: debug.Stack()}
		}
		if err != nil && !isControlError(err) {
			req.state.rollbackTo(mark)
		}
	}()
	return action(req.r, values)
}

// Strip only selector keys so repeated, encoded, and unordered application
// query parameters retain their original spelling in the redirect.
func actionQuery(raw string) (name, query string, ok bool) {
	var kept []string
	found := false
	for part := range strings.SplitSeq(raw, "&") {
		key, value, _ := strings.Cut(part, "=")
		if decoded, _ := url.QueryUnescape(key); decoded != actionParameter {
			kept = append(kept, part)
			continue
		}
		if found {
			return "", "", false
		}
		found = true
		var err error
		name, err = url.QueryUnescape(value)
		if err != nil || name == "" {
			return "", "", false
		}
	}
	if !found {
		return "", raw, true
	}
	return name, strings.Join(kept, "&"), true
}

func readForm(w http.ResponseWriter, r *http.Request, limit int64) (url.Values, int) {
	if r.ContentLength > limit {
		return nil, http.StatusRequestEntityTooLarge
	}
	kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, http.StatusUnsupportedMediaType
	}
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	switch kind {
	case "application/x-www-form-urlencoded":
		data, err := io.ReadAll(body)
		if err != nil {
			return nil, formReadStatus(err)
		}
		raw := string(data)
		count := 0
		for field := range strings.SplitSeq(raw, "&") {
			if field != "" {
				count++
			}
			if count > maxFormFields {
				return nil, http.StatusRequestEntityTooLarge
			}
		}
		values, err := url.ParseQuery(raw)
		if err != nil {
			return nil, http.StatusBadRequest
		}
		return values, 0
	case "multipart/form-data":
		if params["boundary"] == "" {
			return nil, http.StatusBadRequest
		}
		return readMultipartForm(body, params["boundary"])
	default:
		return nil, http.StatusUnsupportedMediaType
	}
}

func readMultipartForm(body io.Reader, boundary string) (url.Values, int) {
	reader := multipart.NewReader(body, boundary)
	values := make(url.Values)
	remaining := int64(maxMultipartTextBytes)
	for count := 0; ; count++ {
		part, err := reader.NextPart()
		if err == io.EOF {
			// Include the epilogue in the request body limit.
			if _, err := io.Copy(io.Discard, body); err != nil {
				return nil, formReadStatus(err)
			}
			return values, 0
		}
		if err != nil {
			return nil, formReadStatus(err)
		}
		if count == maxFormFields {
			return nil, http.StatusRequestEntityTooLarge
		}
		kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil || kind != "form-data" || params["name"] == "" {
			return nil, http.StatusBadRequest
		}
		if _, file := params["filename"]; file {
			return nil, http.StatusUnsupportedMediaType
		}
		name := params["name"]
		remaining -= int64(len(name))
		if remaining < 0 {
			return nil, http.StatusRequestEntityTooLarge
		}
		data, err := io.ReadAll(io.LimitReader(part, remaining+1))
		if err != nil {
			return nil, formReadStatus(err)
		}
		remaining -= int64(len(data))
		if remaining < 0 {
			return nil, http.StatusRequestEntityTooLarge
		}
		values[name] = append(values[name], string(data))
	}
}

func formReadStatus(err error) int {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}
