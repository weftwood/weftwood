// Package atomicfile puts complete files and directories in place.
package atomicfile

import (
	"os"
	"time"
)

const patience = 2 * time.Second

// Rename is os.Rename, but waits for others to close the file. On Windows, a
// file cannot be replaced, and a directory not moved, while an editor, a virus
// scanner or a watcher reads it, which usually takes a few milliseconds.
func Rename(from, to string) error {
	deadline := time.Now().Add(patience)
	for wait := time.Millisecond; ; wait = min(2*wait, 100*time.Millisecond) {
		err := os.Rename(from, to)
		if err == nil || !inUse(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(wait)
	}
}
