package dev

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

const devScript = `<script type="module" src="/__weft/dev.js"></script>`
const sniffLimit = 64 << 10

func injectHTML(res *http.Response, revision string) error {
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	encoding := res.Header.Get("Content-Encoding")
	if media != "text/html" || (encoding != "" && !strings.EqualFold(encoding, "identity")) ||
		res.Request.Method == http.MethodHead || res.StatusCode < 200 || res.StatusCode == http.StatusNoContent ||
		res.StatusCode == http.StatusResetContent || res.StatusCode == http.StatusPartialContent ||
		res.StatusCode == http.StatusNotModified || res.Body == http.NoBody {
		return nil
	}

	limited := &io.LimitedReader{R: res.Body, N: sniffLimit + 1}
	var prefix bytes.Buffer
	in := bufio.NewReader(io.TeeReader(limited, &prefix))
	consumed, err := scanHead(in)
	at := prefix.Len() - in.Buffered() - consumed
	markup := devScript
	if revision != "" {
		markup = `<meta name="weft-dev-revision" content="` + revision + `">` + markup
	}
	switch {
	case errors.Is(err, io.EOF) && limited.N == 0:
		// The head did not fit within the scan limit. Pass the entire body through.
		markup = ""
	case err != nil && !errors.Is(err, io.EOF):
		return err
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(prefix.Bytes()[:at]), strings.NewReader(markup),
		bytes.NewReader(prefix.Bytes()[at:]), res.Body), res.Body}
	if markup != "" {
		if res.ContentLength >= 0 {
			res.ContentLength += int64(len(markup))
			res.Header.Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
		}
		for _, name := range []string{"ETag", "Last-Modified", "Content-MD5", "Digest", "Content-Digest", "Repr-Digest", "Accept-Ranges"} {
			res.Header.Del(name)
		}
		res.Header.Set("Cache-Control", "no-store")
	}
	return nil
}

// scanHead locates a closing head tag and returns how many of its bytes it
// consumed. It skips comments, attributes and raw text.
func scanHead(in *bufio.Reader) (int, error) {
	var raw string
	var templates int
	for {
		_, err := in.ReadSlice('<')
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return 0, err
		}
		next, err := in.Peek(1)
		if err != nil {
			return 0, err
		}
		closing := next[0] == '/'
		if raw != "" && !closing {
			continue
		}
		if raw == "" && next[0] == '!' {
			if start, _ := in.Peek(3); string(start) == "!--" {
				in.Discard(3)
				if err := skipComment(in); err != nil {
					return 0, err
				}
			} else if err := skipTag(in); err != nil {
				return 0, err
			}
			continue
		}
		if closing {
			in.Discard(1)
		}
		var name []byte
		var end byte
		for {
			data, err := in.Peek(1)
			if err != nil {
				return 0, err
			}
			c := data[0]
			if c == '>' || c == '/' || c == '<' || isSpace(c) {
				end = c
				break
			}
			in.Discard(1)
			name = append(name, c)
		}
		tag := strings.ToLower(string(name))
		if end == '<' || tag == "" || tag[0] < 'a' || tag[0] > 'z' || (raw != "" && tag != raw) {
			continue
		}
		// The caller needs the offset before '<', even when the tag spans reads.
		if closing && tag == "head" && raw == "" && templates == 0 {
			return len(name) + 2, nil
		}
		if err := skipTag(in); err != nil {
			return 0, err
		}
		if closing {
			if tag == raw {
				raw = ""
			} else if tag == "template" && templates > 0 {
				templates--
			}
			continue
		}
		switch tag {
		case "template":
			templates++
		case "script", "style", "title", "textarea", "noscript", "iframe", "xmp", "noembed", "noframes":
			raw = tag
		}
	}
}

func isSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\f':
		return true
	}
	return false
}

func skipTag(in *bufio.Reader) error {
	var quote byte
	for {
		c, err := in.ReadByte()
		if err != nil {
			return err
		}
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '>':
			return nil
		}
	}
}

func skipComment(in *bufio.Reader) error {
	var dashes int
	for {
		c, err := in.ReadByte()
		if err != nil {
			return err
		}
		switch {
		case c == '>' && dashes >= 2:
			return nil
		case c == '-':
			dashes++
		default:
			dashes = 0
		}
	}
}
