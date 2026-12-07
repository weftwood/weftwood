package route

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Minimal valid 1x1 PNG bytes so http.DetectContentType returns "image/png".
var tinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

// Minimal valid JPEG header so http.DetectContentType returns "image/jpeg".
var tinyJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xff, 0xd9}

func makeLargePNG(size int) []byte {
	buf := make([]byte, size)
	copy(buf, tinyPNG)
	return buf
}

type multipartPart struct {
	field       string
	filename    string
	isFile      bool
	contentType string
	data        []byte
}

func buildMultipart(t *testing.T, parts []multipartPart) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		if !p.isFile {
			if err := w.WriteField(p.field, string(p.data)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, p.field, p.filename))
		ct := p.contentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		pw, err := w.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

func withTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := uploadTempDir
	uploadTempDir = dir
	t.Cleanup(func() { uploadTempDir = prev })
	return dir
}

func unregisterUploadAction(t *testing.T, action Action) {
	t.Helper()
	pc := reflect.ValueOf(action).Pointer()
	t.Cleanup(func() {
		uploadActionsMu.Lock()
		delete(uploadActions, pc)
		uploadActionsMu.Unlock()
	})
}

func TestSanitizeFilename(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
	}{
		{"avatar.png", "avatar.png"},
		{"../../etc/passwd", "passwd"},
		{`..\..\windows\system32\cmd.exe`, "cmd.exe"},
		{"/etc/passwd", "passwd"},
		{`C:\Users\bob\photo.jpg`, "photo.jpg"},
		{"dir/sub\\file.png", "file.png"},
		{"bad\x00name\r\n.png", "badname.png"},
		{"evil\u202epng.exe", "evilpng.exe"},
		{"..", "upload"},
		{".", "upload"},
		{"../../..", "upload"},
		{"   ", "upload"},
		{"", "upload"},
		{strings.Repeat("a", 400), strings.Repeat("a", maxFilenameRunes)},
	} {
		if got := sanitizeFilename(tc.raw); got != tc.want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestMatchAccept(t *testing.T) {
	for _, tc := range []struct {
		sniffed  string
		patterns []string
		want     bool
	}{
		{"image/png", []string{"image/png", "image/jpeg"}, true},
		{"image/jpeg", []string{"image/png", "image/jpeg"}, true},
		{"text/plain", []string{"image/png", "image/jpeg"}, false},
		{"image/webp", []string{"image/*"}, true},
		{"image/png", []string{"image/*"}, true},
		{"application/pdf", []string{"image/*"}, false},
		{"text/plain; charset=utf-8", []string{"text/plain"}, true},
		{"application/octet-stream", []string{"*/*"}, true},
		{"application/octet-stream", nil, true},
	} {
		if got := matchAccept(tc.sniffed, tc.patterns); got != tc.want {
			t.Errorf("matchAccept(%q, %v) = %t, want %t", tc.sniffed, tc.patterns, got, tc.want)
		}
	}
}

func TestMultipartFileParsing(t *testing.T) {
	tempDir := withTempDir(t)

	t.Run("single file in memory and text mix", func(t *testing.T) {
		body, ct := buildMultipart(t, []multipartPart{
			{field: "title", data: []byte("My Photo")},
			{field: "avatar", isFile: true, filename: "cat.png", contentType: "image/png", data: tinyPNG},
		})
		cfg := &uploadConfig{fields: map[string]int64{"avatar": 1 << 20}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		values, files, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != 0 {
			t.Fatalf("status=%d err=%v", status, err)
		}
		if values.Get("title") != "My Photo" {
			t.Fatalf("title = %q", values.Get("title"))
		}
		got := files["avatar"]
		if len(got) != 1 {
			t.Fatalf("files = %d", len(got))
		}
		f := got[0]
		if f.Empty() || f.Name != "cat.png" || f.Size != int64(len(tinyPNG)) || f.ContentType != "image/png" || f.ClientContentType != "image/png" {
			t.Fatalf("unexpected file metadata: %+v", f)
		}
		if f.tempPath != "" {
			t.Fatalf("small file unexpectedly spooled to disk: %s", f.tempPath)
		}
		data, err := f.Bytes()
		if err != nil || !bytes.Equal(data, tinyPNG) {
			t.Fatalf("Bytes() = %x, %v", data, err)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		readData, err := io.ReadAll(rc)
		if err != nil || !bytes.Equal(readData, tinyPNG) {
			t.Fatalf("Open() = %x, %v", readData, err)
		}
	})

	t.Run("multiple files and temp spooling", func(t *testing.T) {
		large := makeLargePNG(fileMemoryThreshold + 1024)
		body, ct := buildMultipart(t, []multipartPart{
			{field: "photos", isFile: true, filename: "small.jpg", contentType: "image/jpeg", data: tinyJPEG},
			{field: "photos", isFile: true, filename: "large.png", contentType: "image/png", data: large},
		})
		cfg := &uploadConfig{fields: map[string]int64{"photos": 2 << 20}}
		var cleanup uploadCleanup
		values, files, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != 0 {
			cleanup.removeAll()
			t.Fatalf("status=%d err=%v", status, err)
		}
		if len(values) != 0 || len(files["photos"]) != 2 {
			cleanup.removeAll()
			t.Fatalf("values=%v files=%d", values, len(files["photos"]))
		}
		if files["photos"][0].tempPath != "" || files["photos"][0].ContentType != "image/jpeg" {
			cleanup.removeAll()
			t.Fatalf("first file = %+v", files["photos"][0])
		}
		big := files["photos"][1]
		if big.tempPath == "" || filepath.Dir(big.tempPath) != tempDir {
			cleanup.removeAll()
			t.Fatalf("large file not spooled into tempDir: %q", big.tempPath)
		}
		if big.Size != int64(len(large)) || big.ContentType != "image/png" {
			cleanup.removeAll()
			t.Fatalf("large file metadata: %+v", big)
		}
		rc, err := big.Open()
		if err != nil {
			cleanup.removeAll()
			t.Fatal(err)
		}
		gotBytes, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || !bytes.Equal(gotBytes, large) {
			cleanup.removeAll()
			t.Fatalf("large file content mismatch: err=%v len=%d", err, len(gotBytes))
		}
		cleanup.removeAll()
		if _, err := os.Stat(big.tempPath); !os.IsNotExist(err) {
			t.Fatalf("temp file still exists after cleanup: %v", err)
		}
	})

	t.Run("empty file part means absent", func(t *testing.T) {
		body, ct := buildMultipart(t, []multipartPart{
			{field: "avatar", isFile: true, filename: "", contentType: "application/octet-stream", data: nil},
			{field: "title", data: []byte("kept")},
		})
		cfg := &uploadConfig{fields: map[string]int64{"avatar": 1 << 20}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		values, files, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != 0 {
			t.Fatalf("status=%d err=%v", status, err)
		}
		if values.Get("title") != "kept" || len(files["avatar"]) != 0 {
			t.Fatalf("values=%v files=%v", values, files)
		}
		field := GeneratedFormField("avatar")
		errs := NewFormErrors([]Field{field})
		f, ok := SingleFormFile(files["avatar"], true, 1<<20, []string{"image/png"}, &errs, field)
		if ok || !f.Empty() || errs.Field(field) != formRequired {
			t.Fatalf("required empty file: ok=%t empty=%t err=%q", ok, f.Empty(), errs.Field(field))
		}
		errs2 := NewFormErrors([]Field{field})
		f2, ok2 := SingleFormFile(files["avatar"], false, 1<<20, []string{"image/png"}, &errs2, field)
		if ok2 || !f2.Empty() || errs2.Any() {
			t.Fatalf("optional empty file: ok=%t empty=%t err=%q", ok2, f2.Empty(), errs2.Field(field))
		}
	})

	t.Run("too many files", func(t *testing.T) {
		parts := make([]multipartPart, 0, maxUploadFiles+1)
		for i := range maxUploadFiles + 1 {
			parts = append(parts, multipartPart{
				field:    "photos",
				isFile:   true,
				filename: fmt.Sprintf("f%d.png", i),
				data:     tinyPNG,
			})
		}
		body, ct := buildMultipart(t, parts)
		cfg := &uploadConfig{fields: map[string]int64{"photos": 1 << 20}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		_, _, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != http.StatusRequestEntityTooLarge {
			t.Fatalf("too many files: status=%d err=%v", status, err)
		}
	})

	t.Run("oversize single file reports validation error and cleans temp file", func(t *testing.T) {
		maxSize := int64(fileMemoryThreshold + 100)
		payload := makeLargePNG(fileMemoryThreshold + 500)
		body, ct := buildMultipart(t, []multipartPart{
			{field: "avatar", isFile: true, filename: "huge.png", contentType: "image/png", data: payload},
			{field: "title", data: []byte("still parsed")},
		})
		cfg := &uploadConfig{fields: map[string]int64{"avatar": maxSize}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		values, files, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != 0 {
			t.Fatalf("status=%d err=%v", status, err)
		}
		if values.Get("title") != "still parsed" {
			t.Fatalf("subsequent text field lost: %q", values.Get("title"))
		}
		entries, _ := os.ReadDir(tempDir)
		if len(entries) != 0 {
			t.Fatalf("oversized single file left temp files behind: %v", entries)
		}
		field := GeneratedFormField("avatar")
		errs := NewFormErrors([]Field{field})
		f, ok := SingleFormFile(files["avatar"], true, maxSize, []string{"image/png"}, &errs, field)
		if ok || !f.Empty() || errs.Field(field) != formFileTooLarge {
			t.Fatalf("oversize validation: ok=%t err=%q", ok, errs.Field(field))
		}
		if _, err := files["avatar"][0].Open(); !errors.Is(err, ErrNoFile) {
			t.Fatalf("oversized file Open() = %v, want ErrNoFile", err)
		}
	})

	t.Run("oversize total returns 413 without reading entire body", func(t *testing.T) {
		const limit = int64(2048)
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		pw, err := w.CreateFormFile("avatar", "big.png")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = pw.Write(makeLargePNG(32 << 10))
		_ = w.Close()

		// Declared Content-Length
		counting := &countingReader{r: bytes.NewReader(buf.Bytes())}
		r := httptest.NewRequest(http.MethodPost, "/", counting)
		r.ContentLength = int64(buf.Len())
		r.Header.Set("Content-Type", w.FormDataContentType())
		cfg := &uploadConfig{fields: map[string]int64{"avatar": 0}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		_, _, status, err := readForm(httptest.NewRecorder(), r, defaultFormBytes, limit, cfg, &cleanup)
		if err != nil || status != http.StatusRequestEntityTooLarge || counting.n != 0 {
			t.Fatalf("declared oversize: status=%d err=%v read=%d", status, err, counting.n)
		}

		// Unknown Content-Length (streamed)
		counting = &countingReader{r: bytes.NewReader(buf.Bytes())}
		r2 := httptest.NewRequest(http.MethodPost, "/", counting)
		r2.ContentLength = -1
		r2.Header.Set("Content-Type", w.FormDataContentType())
		_, _, status, err = readForm(httptest.NewRecorder(), r2, defaultFormBytes, limit, cfg, &cleanup)
		if err != nil || status != http.StatusRequestEntityTooLarge {
			t.Fatalf("streamed oversize: status=%d err=%v", status, err)
		}
		if counting.n >= int64(buf.Len()) {
			t.Fatalf("streamed oversize read entire body: %d of %d bytes", counting.n, buf.Len())
		}
	})

	t.Run("spoofed client Content-Type rejected by sniffed accept", func(t *testing.T) {
		body, ct := buildMultipart(t, []multipartPart{
			{field: "avatar", isFile: true, filename: "fake.png", contentType: "image/png", data: []byte("this is plain text, not a png")},
		})
		cfg := &uploadConfig{fields: map[string]int64{"avatar": 1 << 20}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		_, files, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != 0 {
			t.Fatalf("status=%d err=%v", status, err)
		}
		f := files["avatar"][0]
		if f.ClientContentType != "image/png" || f.ContentType != "text/plain" {
			t.Fatalf("sniffing failed: client=%q sniffed=%q", f.ClientContentType, f.ContentType)
		}
		field := GeneratedFormField("avatar")
		errs := NewFormErrors([]Field{field})
		_, ok := SingleFormFile(files["avatar"], true, 1<<20, []string{"image/png", "image/jpeg"}, &errs, field)
		if ok || errs.Field(field) != formFileType {
			t.Fatalf("spoof accepted: ok=%t err=%q", ok, errs.Field(field))
		}
	})

	t.Run("path traversal filename is stored safely and displayed sanitized", func(t *testing.T) {
		large := makeLargePNG(fileMemoryThreshold + 512)
		body, ct := buildMultipart(t, []multipartPart{
			{field: "avatar", isFile: true, filename: "../../etc/passwd", contentType: "image/png", data: large},
		})
		cfg := &uploadConfig{fields: map[string]int64{"avatar": 1 << 20}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		_, files, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != 0 {
			t.Fatalf("status=%d err=%v", status, err)
		}
		f := files["avatar"][0]
		if f.Name != "passwd" {
			t.Fatalf("Name = %q, want %q", f.Name, "passwd")
		}
		if filepath.Dir(f.tempPath) != tempDir || !strings.HasPrefix(filepath.Base(f.tempPath), "weft-upload-") {
			t.Fatalf("unsafe temp path: %q", f.tempPath)
		}
		if strings.Contains(f.tempPath, "passwd") || strings.Contains(f.tempPath, "..") {
			t.Fatalf("temp path used client filename: %q", f.tempPath)
		}
	})

	t.Run("file part for non-file field returns 415", func(t *testing.T) {
		body, ct := buildMultipart(t, []multipartPart{
			{field: "title", isFile: true, filename: "evil.png", data: tinyPNG},
		})
		cfg := &uploadConfig{fields: map[string]int64{"avatar": 1 << 20}}
		var cleanup uploadCleanup
		defer cleanup.removeAll()
		_, _, status, err := readForm(httptest.NewRecorder(), newMultipartReq(body, ct), defaultFormBytes, defaultUploadBytes, cfg, &cleanup)
		if err != nil || status != http.StatusUnsupportedMediaType {
			t.Fatalf("status=%d err=%v, want 415", status, err)
		}
	})
}

// Package-level functions give RegisterUploadAction distinct top-level PCs.
var testUploadHook func(*http.Request, url.Values) (any, error)

func testUploadDispatchAction(r *http.Request, v url.Values) (any, error) {
	return testUploadHook(r, v)
}

func TestUploadTempFileCleanup(t *testing.T) {
	tempDir := withTempDir(t)
	RegisterUploadAction(testUploadDispatchAction, []UploadField{{Name: "avatar", MaxSize: 2 << 20}})
	unregisterUploadAction(t, testUploadDispatchAction)

	large := makeLargePNG(fileMemoryThreshold + 2048)

	for _, tc := range []struct {
		name      string
		mode      string
		wantCode  int
		wantAbort bool
	}{
		{"success 303", "ok", http.StatusSeeOther, false},
		{"validation failure 422", "invalid", http.StatusUnprocessableEntity, false},
		{"action error 500", "error", http.StatusInternalServerError, false},
		{"action panic 500", "panic", http.StatusInternalServerError, false},
		{"action abort panic", "abort", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sawTempPath string
			testUploadHook = func(r *http.Request, _ url.Values) (any, error) {
				files := SubmittedFiles(r)["avatar"]
				if len(files) != 1 || files[0].tempPath == "" {
					t.Errorf("expected temp-spooled file, got %+v", files)
				} else {
					sawTempPath = files[0].tempPath
					if _, err := os.Stat(sawTempPath); err != nil {
						t.Errorf("temp file missing during action: %v", err)
					}
				}
				switch tc.mode {
				case "ok":
					return nil, nil
				case "invalid":
					return "invalid-state", nil
				case "error":
					return nil, errors.New("storage failure")
				case "panic":
					panic("unexpected action panic")
				case "abort":
					panic(http.ErrAbortHandler)
				default:
					return nil, nil
				}
			}

			h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{{
				Pattern: "/upload",
				Page:    markup("<form>upload</form>"),
				Actions: map[string]Action{"": testUploadDispatchAction},
			}}, Endpoint{})

			body, ct := buildMultipart(t, []multipartPart{
				{field: "avatar", isFile: true, filename: "big.png", contentType: "image/png", data: large},
			})
			r := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body))
			r.Header.Set("Content-Type", ct)
			w := httptest.NewRecorder()

			aborted := false
			func() {
				defer func() {
					if v := recover(); v != nil {
						if v == http.ErrAbortHandler {
							aborted = true
							return
						}
						panic(v)
					}
				}()
				h.ServeHTTP(w, r)
			}()

			if aborted != tc.wantAbort {
				t.Fatalf("aborted=%t, want %t", aborted, tc.wantAbort)
			}
			if !tc.wantAbort && w.Code != tc.wantCode {
				t.Fatalf("status=%d, want %d (body: %s)", w.Code, tc.wantCode, w.Body.String())
			}
			if sawTempPath == "" {
				t.Fatal("action did not observe a spooled temp file")
			}
			if _, err := os.Stat(sawTempPath); !os.IsNotExist(err) {
				t.Fatalf("temp file %s was not cleaned up: %v", sawTempPath, err)
			}
			entries, err := os.ReadDir(tempDir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("tempDir not empty after request: %v (%v)", entries, err)
			}
		})
	}

	t.Run("mid-stream 413 cleans earlier temp file", func(t *testing.T) {
		testUploadHook = func(*http.Request, url.Values) (any, error) {
			t.Error("action should not run on 413")
			return nil, nil
		}
		h := New(Options{Logger: slog.New(slog.DiscardHandler)}, []Endpoint{{
			Pattern: "/upload",
			Page:    markup("<form>upload</form>"),
			Actions: map[string]Action{"": testUploadDispatchAction},
		}}, Endpoint{})

		// First file spools to temp (>64 KiB); second file pushes total over limit.
		body, ct := buildMultipart(t, []multipartPart{
			{field: "avatar", isFile: true, filename: "one.png", contentType: "image/png", data: large},
			{field: "avatar", isFile: true, filename: "two.png", contentType: "image/png", data: large},
		})
		r := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body))
		r.ContentLength = -1 // force streaming past file 1 before hitting MaxBytesReader
		r.Header.Set("Content-Type", ct)
		r = r.WithContext(context.WithValue(r.Context(), testUploadLimitKey{}, int64(len(large)+1024)))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status=%d, want 413", w.Code)
		}
		entries, err := os.ReadDir(tempDir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("tempDir leaked files after mid-stream 413: %v (%v)", entries, err)
		}
	})
}

func TestSingleAndMultiFormFileHelpers(t *testing.T) {
	f1 := File{Name: "a.png", Size: 100, ContentType: "image/png", present: true}
	f2 := File{Name: "b.jpg", Size: 200, ContentType: "image/jpeg", present: true}
	fBad := File{Name: "c.txt", Size: 50, ContentType: "text/plain", present: true}
	field := GeneratedFormField("files")

	// SingleFormFile rejects multiple files.
	errs := NewFormErrors([]Field{field})
	if _, ok := SingleFormFile([]File{f1, f2}, true, 0, nil, &errs, field); ok || errs.Field(field) != formFileMultiple {
		t.Fatalf("duplicate single file: ok=%t err=%q", ok, errs.Field(field))
	}

	// MultiFormFiles accepts multiple matching files.
	errs = NewFormErrors([]Field{field})
	got := MultiFormFiles([]File{f1, f2}, true, 500, []string{"image/*"}, &errs, field)
	if errs.Any() || !slices.EqualFunc(got, []File{f1, f2}, func(a, b File) bool { return a.Name == b.Name }) {
		t.Fatalf("MultiFormFiles valid: got=%+v errs=%v", got, errs.Any())
	}

	// MultiFormFiles rejects if any file fails accept.
	errs = NewFormErrors([]Field{field})
	got = MultiFormFiles([]File{f1, fBad}, true, 500, []string{"image/*"}, &errs, field)
	if got != nil || errs.Field(field) != formFileType {
		t.Fatalf("MultiFormFiles bad type: got=%+v err=%q", got, errs.Field(field))
	}

	// MultiFormFiles rejects missing when required.
	errs = NewFormErrors([]Field{field})
	got = MultiFormFiles(nil, true, 500, []string{"image/*"}, &errs, field)
	if got != nil || errs.Field(field) != formRequired {
		t.Fatalf("MultiFormFiles required: got=%+v err=%q", got, errs.Field(field))
	}
}

func newMultipartReq(body []byte, contentType string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	return r
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func FuzzMultipartUpload(f *testing.F) {
	var validBuf bytes.Buffer
	mw := multipart.NewWriter(&validBuf)
	_ = mw.WriteField("title", "hello")
	pw, _ := mw.CreateFormFile("avatar", "../../etc/passwd")
	_, _ = pw.Write(tinyPNG)
	_ = mw.Close()

	f.Add(validBuf.Bytes(), mw.Boundary(), int64(4096), int64(1024), true)
	f.Add([]byte("--b\r\nContent-Disposition: form-data; name=\"avatar\"; filename=\"\"\r\n\r\n\r\n--b--\r\n"), "b", int64(1024), int64(512), true)
	f.Add([]byte("--b\r\nContent-Disposition: form-data; name=\"other\"; filename=\"x.txt\"\r\n\r\nhi\r\n--b--\r\n"), "b", int64(1024), int64(512), true)
	f.Add([]byte("--b\r\nContent-Disposition: form-data; name=\"title\"\r\n\r\nabc\r\n--b--\r\n"), "b", int64(1024), int64(0), false)
	f.Add([]byte("garbage"), "b", int64(64), int64(32), true)

	f.Fuzz(func(t *testing.T, raw []byte, boundary string, bodyLimit, maxFileSize int64, allowUploads bool) {
		if boundary == "" || len(boundary) > 70 || strings.ContainsAny(boundary, "\r\n\"\\;") {
			return
		}
		if bodyLimit <= 0 {
			bodyLimit = 1
		}
		if bodyLimit > 512<<10 {
			bodyLimit = 512 << 10
		}
		if maxFileSize < 0 {
			maxFileSize = 0
		}
		if maxFileSize > 256<<10 {
			maxFileSize = 256 << 10
		}

		dir := t.TempDir()
		prev := uploadTempDir
		uploadTempDir = dir
		defer func() { uploadTempDir = prev }()

		var cfg *uploadConfig
		if allowUploads {
			cfg = &uploadConfig{fields: map[string]int64{
				"avatar": maxFileSize,
				"photos": maxFileSize,
			}}
		}
		var cleanup uploadCleanup
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
		r.ContentLength = -1
		r.Header.Set("Content-Type", mime.FormatMediaType("multipart/form-data", map[string]string{"boundary": boundary}))

		values, files, status, err := readForm(httptest.NewRecorder(), r, bodyLimit, bodyLimit, cfg, &cleanup)
		if err != nil {
			cleanup.removeAll()
			t.Fatalf("unexpected internal error: %v", err)
		}
		if status == 0 {
			// Verify all invariants when parsing succeeds.
			textBytes := int64(0)
			for k, vs := range values {
				for _, v := range vs {
					textBytes += int64(len(k) + len(v))
				}
			}
			if textBytes > maxMultipartTextBytes {
				cleanup.removeAll()
				t.Fatalf("text bytes %d exceeded cap %d", textBytes, maxMultipartTextBytes)
			}
			totalFiles := 0
			for name, list := range files {
				if cfg == nil {
					cleanup.removeAll()
					t.Fatalf("parsed files when uploads disallowed: %s", name)
				}
				if _, ok := cfg.fields[name]; !ok {
					cleanup.removeAll()
					t.Fatalf("parsed file for undeclared field %q", name)
				}
				for _, file := range list {
					totalFiles++
					if file.Empty() {
						cleanup.removeAll()
						t.Fatalf("empty file recorded in files[%q]", name)
					}
					if strings.ContainsAny(file.Name, "/\\\x00\r\n") || file.Name == "." || file.Name == ".." {
						cleanup.removeAll()
						t.Fatalf("unsanitized filename: %q", file.Name)
					}
					if file.tempPath != "" && filepath.Dir(file.tempPath) != dir {
						cleanup.removeAll()
						t.Fatalf("temp file escaped temp dir: %q", file.tempPath)
					}
				}
			}
			if totalFiles > maxUploadFiles {
				cleanup.removeAll()
				t.Fatalf("file count %d exceeded maxUploadFiles %d", totalFiles, maxUploadFiles)
			}
		}

		cleanup.removeAll()
		entries, readErr := os.ReadDir(dir)
		if readErr != nil || len(entries) != 0 {
			t.Fatalf("temp dir not cleaned after fuzz input: %v (%v)", entries, readErr)
		}
	})
}
