//go:build weftdev

package assets

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"sync"
)

// FromDevDir opens a live asset tree. The dev server publishes each child's
// manifest by rename and keeps the content-hashed files for the entire session.
func FromDevDir(dir, manifestName string) *Build {
	if manifestName == "" {
		manifestName = "manifest.json"
	}
	files := os.DirFS(dir)
	var mu sync.Mutex
	var current Manifest
	var currentID string
	var last fs.FileInfo
	load := func() (Manifest, string) {
		mu.Lock()
		defer mu.Unlock()
		info, err := fs.Stat(files, manifestName)
		if err != nil || (last != nil && os.SameFile(last, info) &&
			last.ModTime() == info.ModTime() && last.Size() == info.Size()) {
			return current, currentID
		}
		file, err := files.Open(manifestName)
		if err != nil {
			return current, currentID
		}
		defer file.Close()
		info, err = file.Stat()
		if err != nil {
			return current, currentID
		}
		data, err := io.ReadAll(file)
		if err != nil {
			return current, currentID
		}
		var next Manifest
		if json.Unmarshal(data, &next) == nil {
			current, currentID, last = next, manifestBuildID(data), info
		}
		return current, currentID
	}
	return &Build{files: files, liveManifest: load}
}
