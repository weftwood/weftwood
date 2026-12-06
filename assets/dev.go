//go:build weftdev

package assets

import (
	"encoding/json"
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
	var last fs.FileInfo
	load := func() Manifest {
		mu.Lock()
		defer mu.Unlock()
		info, err := fs.Stat(files, manifestName)
		if err != nil || (last != nil && os.SameFile(last, info) &&
			last.ModTime() == info.ModTime() && last.Size() == info.Size()) {
			return current
		}
		file, err := files.Open(manifestName)
		if err != nil {
			return current
		}
		defer file.Close()
		var next Manifest
		if info, err := file.Stat(); err == nil && json.NewDecoder(file).Decode(&next) == nil {
			current, last = next, info
		}
		return current
	}
	return &Build{files: files, liveManifest: load}
}
