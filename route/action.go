package route

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"

	"github.com/weftwood/weftwood/render"
)

const (
	actionParameter       = "action"
	defaultFormBytes      = 1 << 20
	maxFormFields         = 256
	maxMultipartTextBytes = 256 << 10
)

// Action parses known fields, validates them, and calls one generated handler.
// It returns the typed page state when the page has to be shown again: with its
// errors (422), or with a row more or less (200). A nil state and nil error indicate success.
type Action func(*http.Request, url.Values) (any, error)

// uploadConfig lists the file fields one generated action accepts.
type uploadConfig []UploadField

func (c uploadConfig) maxSize(name string) (int64, bool) {
	for _, f := range c {
		if f.Name == name {
			return f.MaxSize, true
		}
	}
	return 0, false
}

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

// FormURL adds the query of the current address and an action selector to the path of
// a page. It is for generated code only.
func FormURL(r *http.Request, path, name string) string {
	if path != "" && r.URL.RawQuery != "" {
		// An address that someone else made cannot choose the action, or cut off the
		// selector with a #, which no browser sends.
		if query, _ := cutActions(r.URL.RawQuery); query != "" {
			path += "?" + strings.ReplaceAll(query, "#", "%23")
		}
	}
	return ActionURL(path, name)
}

func (rt *router) servePost(w http.ResponseWriter, r *http.Request, endpoint *Endpoint) {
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

	var uploads uploadCleanup
	defer uploads.removeAll()

	status, err := req.submit(w, endpoint, rt.opts.MaxFormBytes, rt.opts.MaxUploadBytes, &uploads)
	if err != nil {
		status = rt.handleError(&req, w, err)
		if status == 0 {
			return
		}
		if status = rt.renderStatus(&req, w, endpoint, status); status == 0 {
			return
		}
		req.write(w, status)
		return
	}
	switch status {
	case 0:
		// A redirect has already been written.
	case http.StatusOK:
		// As after a 422, Back must not ask to send the form again.
		if h := w.Header(); !hasNonEmptyDirective(h["Cache-Control"]) {
			h["Cache-Control"] = privateNoCacheHeader
		}
		req.write(w, status)
	case http.StatusUnprocessableEntity:
		req.write(w, status)
	default:
		req.state.apply(w)
		req.sending(w.Header(), status)
		http.Error(w, http.StatusText(status), status)
	}
}

func (req *request) submit(w http.ResponseWriter, endpoint *Endpoint, formLimit, uploadLimit int64, uploads *uploadCleanup) (status int, err error) {
	if err := req.prepareLayouts(endpoint.Layouts); err != nil {
		return 0, err
	}

	name, query, ok := actionQuery(req.r.URL.RawQuery)
	action := endpoint.Actions[name]
	if !ok || action == nil {
		return 0, NotFound()
	}
	if formLimit <= 0 {
		formLimit = defaultFormBytes
	}
	if uploadLimit <= 0 {
		uploadLimit = defaultUploadBytes
	}
	uploadCfg := uploadConfig(endpoint.Uploads[name])
	maxFields := endpoint.FormFields[name]
	ownLimit := maxFields > 0
	if !ownLimit {
		maxFields = maxFormFields
	}
	values, files, status, err := readForm(w, req.r, formLimit, uploadLimit, maxFields, uploadCfg, uploads)
	if err != nil {
		return 0, err
	}
	if status != 0 {
		return status, nil
	}
	if !ownLimit && values.Has(render.RowParameter) {
		// The page of an older version of the app had rows. A form with a limit of
		// its own checks this itself, since it can have rows.
		return http.StatusBadRequest, nil
	}

	original := req.r
	if len(files) != 0 {
		req.r = withSubmittedFiles(original, files)
	}
	state, err := req.runAction(name, action, values)
	req.r = original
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

	Flash(original, "", "") // "Saved." does not go with form errors
	req.r = original.WithContext(context.WithValue(original.Context(), submittedFormKey{}, state))
	defer func() { req.r = original }()
	status = http.StatusUnprocessableEntity
	if ChangesRows(values) {
		status = http.StatusOK // nothing was checked, so nothing is wrong
	}
	return status, req.attempt(endpoint.Layouts, endpoint.Page)
}

func (req *request) runAction(name string, action Action, values url.Values) (state any, err error) {
	rec := req.state.trace.Load()
	defer rec.Add("action", name, rec.Now())
	err = req.protect("action", func() (err error) {
		state, err = action(req.r, values)
		return err
	})
	return state, err
}

// protect runs app code as a stage of its own, and turns a panic into an error.
func (req *request) protect(where string, run func() error) (err error) {
	mark := req.state.beginStage()
	defer func() {
		if value := recover(); value != nil {
			if value == http.ErrAbortHandler {
				panic(value)
			}
			err = &PanicError{where: where, Value: value, Stack: debug.Stack()}
		}
		if err != nil && !isControlError(err) {
			req.state.rollbackTo(mark)
		}
	}()
	return run()
}

func actionQuery(raw string) (name, query string, ok bool) {
	query, actions := cutActions(raw)
	if len(actions) == 0 {
		return "", raw, true
	}
	name, err := url.QueryUnescape(actions[0])
	if err != nil || name == "" || len(actions) > 1 {
		return "", "", false
	}
	return name, query, true
}

// cutActions strips only selector keys, and returns their values, so that repeated,
// encoded, and unordered application query parameters retain their original spelling.
func cutActions(raw string) (query string, actions []string) {
	var kept []string
	for part := range strings.SplitSeq(raw, "&") {
		key, value, _ := strings.Cut(part, "=")
		if decoded, _ := url.QueryUnescape(key); decoded == actionParameter {
			actions = append(actions, value)
		} else {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "&"), actions
}

func readForm(w http.ResponseWriter, r *http.Request, formLimit, uploadLimit int64, maxFields int, uploadCfg uploadConfig, uploads *uploadCleanup) (url.Values, map[string][]File, int, error) {
	maxLimit := formLimit
	if uploadCfg != nil && uploadLimit > maxLimit {
		maxLimit = uploadLimit
	}
	if r.ContentLength > maxLimit {
		return nil, nil, http.StatusRequestEntityTooLarge, nil
	}
	kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, nil, http.StatusUnsupportedMediaType, nil
	}
	switch kind {
	case "application/x-www-form-urlencoded":
		if r.ContentLength > formLimit {
			return nil, nil, http.StatusRequestEntityTooLarge, nil
		}
		body := http.MaxBytesReader(w, r.Body, formLimit)
		defer body.Close()
		data, err := io.ReadAll(body)
		if err != nil {
			return nil, nil, formReadStatus(err), nil
		}
		raw := string(data)
		count := 0
		for field := range strings.SplitSeq(raw, "&") {
			if field != "" {
				count++
			}
			if count > maxFields {
				return nil, nil, http.StatusRequestEntityTooLarge, nil
			}
		}
		values, err := url.ParseQuery(raw)
		if err != nil {
			return nil, nil, http.StatusBadRequest, nil
		}
		return values, nil, 0, nil
	case "multipart/form-data":
		limit := formLimit
		if uploadCfg != nil {
			limit = uploadLimit
		}
		if r.ContentLength > limit {
			return nil, nil, http.StatusRequestEntityTooLarge, nil
		}
		if params["boundary"] == "" {
			return nil, nil, http.StatusBadRequest, nil
		}
		body := http.MaxBytesReader(w, r.Body, limit)
		defer body.Close()
		return readMultipartForm(body, params["boundary"], maxFields, uploadCfg, uploads)
	default:
		return nil, nil, http.StatusUnsupportedMediaType, nil
	}
}

func readMultipartForm(body io.Reader, boundary string, maxFields int, uploadCfg uploadConfig, uploads *uploadCleanup) (url.Values, map[string][]File, int, error) {
	reader := multipart.NewReader(body, boundary)
	values := make(url.Values)
	var files map[string][]File
	remaining := int64(maxMultipartTextBytes)
	fileCount := 0
	for count := 0; ; count++ {
		part, err := reader.NextPart()
		if err == io.EOF {
			// Include the epilogue in the request body limit.
			if _, err := io.Copy(io.Discard, body); err != nil {
				return nil, nil, formReadStatus(err), nil
			}
			return values, files, 0, nil
		}
		if err != nil {
			return nil, nil, formReadStatus(err), nil
		}
		if count == maxFields {
			return nil, nil, http.StatusRequestEntityTooLarge, nil
		}
		kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil || kind != "form-data" || params["name"] == "" {
			return nil, nil, http.StatusBadRequest, nil
		}
		name := params["name"]
		if rawFilename, isFile := params["filename"]; isFile {
			if uploadCfg == nil {
				return nil, nil, http.StatusUnsupportedMediaType, nil
			}
			maxSize, allowed := uploadCfg.maxSize(name)
			if !allowed {
				return nil, nil, http.StatusUnsupportedMediaType, nil
			}
			f, present, status, err := readFilePart(part, rawFilename, maxSize, fileCount < maxUploadFiles, uploads)
			if err != nil {
				return nil, nil, 0, err
			}
			if status != 0 {
				return nil, nil, status, nil
			}
			if present {
				fileCount++
				if files == nil {
					files = make(map[string][]File)
				}
				files[name] = append(files[name], f)
			}
			continue
		}
		remaining -= int64(len(name))
		if remaining < 0 {
			return nil, nil, http.StatusRequestEntityTooLarge, nil
		}
		data, err := io.ReadAll(io.LimitReader(part, remaining+1))
		if err != nil {
			return nil, nil, formReadStatus(err), nil
		}
		remaining -= int64(len(data))
		if remaining < 0 {
			return nil, nil, http.StatusRequestEntityTooLarge, nil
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
