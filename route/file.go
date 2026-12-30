package route

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	defaultUploadBytes  = 32 << 20
	maxUploadFiles      = 16
	fileMemoryThreshold = 64 << 10
	maxFilenameRunes    = 255
)

// ErrNoFile is returned by File.Open and File.Bytes when no file is available.
var ErrNoFile = errors.New("route: no uploaded file")

// File represents an uploaded file parsed from a multipart form submission.
// Its zero value represents an absent file (Empty returns true).
//
// Files up to 64 KiB are spooled in memory; larger files are spooled to a
// temporary file created with os.CreateTemp and removed automatically when the
// request ends. Copy any contents you need to keep before the action returns.
type File struct {
	// Name is the sanitized client filename for display only. Never use it as a
	// filesystem path.
	Name string

	// Size is the uploaded file length in bytes.
	Size int64

	// ContentType is the lowercase MIME media type (type/subtype) sniffed from
	// the file's leading bytes with http.DetectContentType.
	ContentType string

	// ClientContentType is the Content-Type header sent by the client for the
	// multipart part, if any. Never trust it for validation or serving.
	ClientContentType string

	data      []byte
	tempPath  string
	present   bool
	oversized bool
}

// Empty reports whether no file was submitted for this field.
func (f File) Empty() bool { return !f.present }

// Open returns a fresh ReadCloser over the uploaded file contents.
func (f File) Open() (io.ReadCloser, error) {
	if !f.present || f.oversized {
		return nil, ErrNoFile
	}
	if f.tempPath != "" {
		return os.Open(f.tempPath)
	}
	return io.NopCloser(bytes.NewReader(f.data)), nil
}

// Bytes returns a copy of the uploaded file contents. Prefer Open for large
// files to avoid loading the entire file into memory.
func (f File) Bytes() ([]byte, error) {
	if !f.present || f.oversized {
		return nil, ErrNoFile
	}
	if f.tempPath != "" {
		return os.ReadFile(f.tempPath)
	}
	if len(f.data) == 0 {
		return []byte{}, nil
	}
	return slices.Clone(f.data), nil
}

// UploadField describes one generated file upload field for multipart parsing.
// It is for generated code only.
type UploadField struct {
	Name    string
	MaxSize int64
}

type submittedFilesKey struct{}

// SubmittedFiles retrieves uploaded files for the active action. It is for
// generated code only.
func SubmittedFiles(r *http.Request) map[string][]File {
	files, _ := r.Context().Value(submittedFilesKey{}).(map[string][]File)
	return files
}

func withSubmittedFiles(r *http.Request, files map[string][]File) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), submittedFilesKey{}, files))
}

// SingleFormFile extracts and validates a single uploaded file for generated
// form decoders.
func SingleFormFile(files []File, required bool, maxSize int64, accept []string, errs *FormErrors, field Field) (File, bool) {
	switch {
	case len(files) > 1:
		errs.Report(field, FormProblem{Rule: "single", Message: "Submit only one file for this field."})
		return File{}, false
	case len(files) == 0:
		if required {
			errs.Report(field, FormProblem{Rule: "required", Message: formRequired})
		}
		return File{}, false
	}
	f := files[0]
	if !errs.Report(field, checkFormFile(f, maxSize, accept)) {
		return File{}, false
	}
	return f, true
}

// MultiFormFiles extracts and validates repeated uploaded files for generated
// form decoders.
func MultiFormFiles(files []File, required bool, maxSize int64, accept []string, errs *FormErrors, field Field) []File {
	if len(files) == 0 {
		if required {
			errs.Report(field, FormProblem{Rule: "required", Message: formRequired})
		}
		return nil
	}
	for _, f := range files {
		if !errs.Report(field, checkFormFile(f, maxSize, accept)) {
			return nil
		}
	}
	return slices.Clone(files)
}

func checkFormFile(f File, maxSize int64, accept []string) FormProblem {
	if f.oversized || (maxSize > 0 && f.Size > maxSize) {
		return FormProblem{Rule: "maxsize", Limit: strconv.FormatInt(maxSize, 10), Message: "Choose a smaller file."}
	}
	if len(accept) > 0 && !matchAccept(f.ContentType, accept) {
		return FormProblem{Rule: "accept", Limit: strings.Join(accept, ", "), Message: "Choose a file of an accepted type."}
	}
	return FormProblem{}
}

func matchAccept(sniffed string, patterns []string) bool {
	if len(patterns) == 0 {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(sniffed)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(sniffed))
	}
	major, _, ok := strings.Cut(mediaType, "/")
	if !ok {
		return false
	}
	for _, pattern := range patterns {
		if pattern == "*/*" || pattern == mediaType {
			return true
		}
		if prefix, wild := strings.CutSuffix(pattern, "/*"); wild && prefix == major {
			return true
		}
	}
	return false
}

// sniffContentType detects the media type from the file's leading bytes and
// returns its lowercase "type/subtype" form.
func sniffContentType(head []byte) string {
	if len(head) > 512 {
		head = head[:512]
	}
	detected := http.DetectContentType(head)
	if mediaType, _, err := mime.ParseMediaType(detected); err == nil {
		return mediaType
	}
	return detected
}

// sanitizeFilename turns a client-supplied filename into a safe display label.
// It strips directory components (both POSIX and Windows separators), control
// and format/bidi characters, and rejects dot-only names.
func sanitizeFilename(raw string) string {
	raw = strings.ToValidUTF8(raw, "")
	if i := strings.LastIndexAny(raw, "/\\"); i >= 0 {
		raw = raw[i+1:]
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxFilenameRunes))
	runes := 0
	for _, r := range raw {
		if r == 0 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if runes >= maxFilenameRunes {
			break
		}
		b.WriteRune(r)
		runes++
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" || clean == "." || clean == ".." {
		return "upload"
	}
	return clean
}

// uploadTempDir allows tests in package route to isolate and inspect temp files.
var uploadTempDir string

type uploadCleanup struct {
	paths []string
}

func (c *uploadCleanup) add(path string) {
	if path != "" {
		c.paths = append(c.paths, path)
	}
}

func (c *uploadCleanup) removeAll() {
	for _, path := range c.paths {
		_ = os.Remove(path)
	}
	c.paths = nil
}

// readFilePart reads one multipart file part, spooling up to fileMemoryThreshold
// bytes in memory and spilling larger payloads to a temp file registered in
// cleanup. It returns present=false for an empty unselected file input.
func readFilePart(part *multipart.Part, rawFilename string, maxSize int64, canAdd bool, cleanup *uploadCleanup) (file File, present bool, status int, err error) {
	if !canAdd {
		if rawFilename != "" {
			return File{}, false, http.StatusRequestEntityTooLarge, nil
		}
		var probe [1]byte
		n, readErr := part.Read(probe[:])
		if n == 0 && readErr == io.EOF {
			return File{}, false, 0, nil
		}
		if readErr != nil && readErr != io.EOF {
			return File{}, false, formReadStatus(readErr), nil
		}
		return File{}, false, http.StatusRequestEntityTooLarge, nil
	}

	var mem bytes.Buffer
	n, copyErr := io.CopyN(&mem, part, fileMemoryThreshold+1)
	if copyErr != nil && copyErr != io.EOF {
		return File{}, false, formReadStatus(copyErr), nil
	}
	if rawFilename == "" && n == 0 {
		return File{}, false, 0, nil
	}

	head := mem.Bytes()
	f := File{
		Name:              sanitizeFilename(rawFilename),
		ContentType:       sniffContentType(head),
		ClientContentType: strings.TrimSpace(part.Header.Get("Content-Type")),
		present:           true,
	}

	// Entire file fit within the memory spool threshold.
	if copyErr == io.EOF || n <= fileMemoryThreshold {
		f.Size = n
		if maxSize > 0 && n > maxSize {
			f.oversized = true
			return f, true, 0, nil
		}
		f.data = bytes.Clone(head)
		return f, true, 0, nil
	}

	// File exceeded memory threshold; check if it already exceeded per-field maxSize.
	if maxSize > 0 && n > maxSize {
		drained, drainErr := io.Copy(io.Discard, part)
		if drainErr != nil {
			return File{}, false, formReadStatus(drainErr), nil
		}
		f.Size = n + drained
		f.oversized = true
		return f, true, 0, nil
	}

	tmp, createErr := os.CreateTemp(uploadTempDir, "weft-upload-*")
	if createErr != nil {
		return File{}, false, 0, createErr
	}
	tmpPath := tmp.Name()
	cleanup.add(tmpPath)

	if _, writeErr := tmp.Write(head); writeErr != nil {
		_ = tmp.Close()
		return File{}, false, 0, writeErr
	}

	total := n
	if maxSize > 0 {
		remaining := maxSize - total
		copied, err := io.CopyN(tmp, part, remaining+1)
		total += copied
		if err != nil && err != io.EOF {
			_ = tmp.Close()
			return File{}, false, formReadStatus(err), nil
		}
		if total > maxSize {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			drained, drainErr := io.Copy(io.Discard, part)
			if drainErr != nil {
				return File{}, false, formReadStatus(drainErr), nil
			}
			f.Size = total + drained
			f.oversized = true
			return f, true, 0, nil
		}
	} else {
		copied, err := io.Copy(tmp, part)
		total += copied
		if err != nil {
			_ = tmp.Close()
			return File{}, false, formReadStatus(err), nil
		}
	}

	if closeErr := tmp.Close(); closeErr != nil {
		return File{}, false, 0, closeErr
	}
	f.Size = total
	f.tempPath = tmpPath
	return f, true, 0, nil
}
