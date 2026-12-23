package appbuild

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/compiler"
)

// PublicDir is the app directory whose files are served as they are at the
// root of the site. In the generated package they are below the same name.
const PublicDir = "public"

var publicFile = regexp.MustCompile(`^[-a-zA-Z0-9_.~@+]+$`)

// HiddenPublic reports whether a file or directory of public/ is left out of
// the build. Hidden names hold data such as .DS_Store or .env. The exception
// is /.well-known/, which has a meaning on the web.
func HiddenPublic(name string) bool {
	return strings.HasPrefix(name, ".") && name != ".well-known"
}

// addPublic copies the files of public/ to tree and returns the content hash
// for each URL path.
func addPublic(dir string, cfg Config, tree map[string][]byte) (map[string]string, error) {
	root := filepath.Join(dir, PublicDir)
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s must be a directory", root)
	}
	routes, err := compiler.ResolveRoutes(dir, cfg.Routes, cfg.Output)
	if err != nil {
		return nil, err
	}
	pages, err := compiler.StaticRoutes(routes)
	if err != nil {
		return nil, err
	}
	hashes := make(map[string]string)
	err = filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || file == root {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if HiddenPublic(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !publicFile.MatchString(entry.Name()) {
			return fmt.Errorf("%s/%s: use only ASCII letters, digits and -_.~@+ in names", PublicDir, name)
		}
		if entry.IsDir() {
			return nil
		}
		url := "/" + name
		switch ext := path.Ext(name); {
		case !entry.Type().IsRegular():
			return fmt.Errorf("%s%s is not a regular file", PublicDir, url)
		case ext == ".go" || ext == ".weft":
			return fmt.Errorf("%s%s would be visible to everyone; move source files out of %s", PublicDir, url, PublicDir)
		case strings.HasPrefix(url, assets.Prefix):
			return fmt.Errorf("%s%s: %s is for the files that weft build generates", PublicDir, url, assets.Prefix)
		case pages[url] != "":
			return fmt.Errorf("%s%s has the same URL as the page %s", PublicDir, url, pages[url])
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(data)
		hashes[url] = fmt.Sprintf("%x", hash[:8])
		tree["public/raw"+url] = data
		if compressible(name) {
			// Small files can grow.
			zipped, err := compress(data)
			if err != nil {
				return err
			}
			if len(zipped) < len(data) {
				tree["public/gzip"+url] = zipped
			}
		}
		return nil
	})
	return hashes, err
}

func compress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if _, err := writer.Write(data); err != nil {
		return nil, err
	}
	err := writer.Close()
	return buf.Bytes(), err
}

var cssURL = regexp.MustCompile(`(?i)\burl\(\s*("/[^"\\\n]*"|'/[^'\\\n]*'|/[^\s"'()\\]*)\s*\)`)

// versionURLs adds the content hash to url(/font.woff2) for files in public/.
func versionURLs(css []byte, manifest assets.Manifest) []byte {
	if len(manifest.Public) == 0 {
		return css
	}
	return cssURL.ReplaceAllFunc(css, func(match []byte) []byte {
		value := cssURL.FindSubmatchIndex(match)
		url := string(match[value[2]:value[3]])
		quote := ""
		if url[0] != '/' {
			quote, url = url[:1], url[1:len(url)-1]
		}
		file, fragment, hasFragment := strings.Cut(url, "#")
		next := manifest.PublicURL(file)
		if next == file {
			return match
		}
		if hasFragment {
			next += "#" + fragment
		}
		return fmt.Appendf(nil, "%s%s%s%s%s", match[:value[2]], quote, next, quote, match[value[3]:])
	})
}
