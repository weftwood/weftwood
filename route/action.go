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
	"reflect"
	"runtime/debug"
	"strings"
	"sync"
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

type uploadConfig struct {
	fields map[string]int64
}

var (
	uploadActionsMu sync.RWMutex
	uploadActions   = make(map[uintptr]*uploadConfig)
)

// RegisterUploadAction associates a generated top-level Action function with
// its declared file upload fields. It is for generated code only.
func RegisterUploadAction(action Action, fields []UploadField) {
	if action == nil || len(fields) == 0 {
		return
	}
	cfg := &uploadConfig{fields: make(map[string]int64, len(fields))}
	for _, f := range fields {
		cfg.fields[f.Name] = f.MaxSize
	}
	pc := reflect.ValueOf(action).Pointer()
	uploadActionsMu.Lock()
	uploadActions[pc] = cfg
	uploadActionsMu.Unlock()
}

func lookupUploadConfig(action Action) *uploadConfig {
	if action == nil {
		return nil
	}
	pc := reflect.ValueOf(action).Pointer()
	uploadActionsMu.RLock()
	cfg := uploadActions[pc]
	uploadActionsMu.RUnlock()
	return cfg
}

type testUploadLimitKey struct{}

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

	var uploads uploadCleanup
	defer uploads.removeAll()

	// TODO(route.Options): pass rt.opts.MaxUploadBytes once Options adds it.
	status, err := req.submit(w, endpoint, rt.opts.MaxFormBytes, 0, &uploads)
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
		if override, ok := req.r.Context().Value(testUploadLimitKey{}).(int64); ok && override > 0 {
			uploadLimit = override
		} else {
			uploadLimit = defaultUploadBytes
		}
	}
	uploadCfg := lookupUploadConfig(action)
	values, files, status, err := readForm(w, req.r, formLimit, uploadLimit, uploadCfg, uploads)
	if err != nil {
		return 0, err
	}
	if status != 0 {
		return status, nil
	}

	original := req.r
	if len(files) != 0 {
		req.r = withSubmittedFiles(original, files)
	}
	state, err := req.runAction(action, values)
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

func readForm(w http.ResponseWriter, r *http.Request, formLimit, uploadLimit int64, uploadCfg *uploadConfig, uploads *uploadCleanup) (url.Values, map[string][]File, int, error) {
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
			if count > maxFormFields {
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
		return readMultipartForm(body, params["boundary"], uploadCfg, uploads)
	default:
		return nil, nil, http.StatusUnsupportedMediaType, nil
	}
}

func readMultipartForm(body io.Reader, boundary string, uploadCfg *uploadConfig, uploads *uploadCleanup) (url.Values, map[string][]File, int, error) {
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
		if count == maxFormFields {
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
			maxSize, allowed := uploadCfg.fields[name]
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
