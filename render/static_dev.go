//go:build weftdev

package render

import (
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
)

const (
	staticMagic    = "WFTL\x01"
	envLiterals    = "WEFT_DEV_LITERALS"
	envLiteralsKey = "WEFT_DEV_LITERALS_BUILD"
)

type staticSnapshot struct {
	info  fs.FileInfo
	build string
	gen   uint64
	files map[string][]string
}

type staticStore struct {
	path   string
	build  string
	mu     sync.Mutex
	active atomic.Pointer[staticSnapshot]
}

var devStatics = newStaticStore(os.Getenv(envLiterals), os.Getenv(envLiteralsKey))

func newStaticStore(path, build string) *staticStore {
	return &staticStore{path: path, build: build}
}

// WriteStatic writes a static HTML chunk, reading live literal overrides
// published by weft dev when available and falling back to literal.
func WriteStatic(w io.Writer, fileID string, slot int, literal string) error {
	_, err := io.WriteString(w, devStatics.lookup(fileID, slot, literal))
	return err
}

func (s *staticStore) lookup(fileID string, slot int, fallback string) string {
	if s == nil || s.path == "" || s.build == "" {
		return fallback
	}
	snap := s.current()
	if snap == nil {
		return fallback
	}
	slots := snap.files[fileID]
	if slot < 0 || slot >= len(slots) {
		return fallback
	}
	return slots[slot]
}

func (s *staticStore) current() *staticSnapshot {
	snap := s.active.Load()
	info, err := os.Stat(s.path)
	if err != nil {
		return snap
	}
	if snap != nil && sameSnapshotFile(snap.info, info) {
		return snap
	}
	return s.reload()
}

func sameSnapshotFile(a, b fs.FileInfo) bool {
	return a != nil && b != nil &&
		os.SameFile(a, b) &&
		a.ModTime().Equal(b.ModTime()) &&
		a.Size() == b.Size()
}

func (s *staticStore) reload() *staticSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.active.Load()
	f, err := os.Open(s.path)
	if err != nil {
		return snap
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return snap
	}
	if snap != nil && sameSnapshotFile(snap.info, info) {
		return snap
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return snap
	}
	next, ok := decodeStaticSnapshot(data, s.build)
	if !ok {
		return snap
	}
	if snap != nil && next.gen < snap.gen {
		return snap
	}
	next.info = info
	s.active.Store(next)
	return next
}

func decodeStaticSnapshot(data []byte, wantBuild string) (*staticSnapshot, bool) {
	if wantBuild == "" || len(data) < len(staticMagic)+8+4 {
		return nil, false
	}
	if string(data[:len(staticMagic)]) != staticMagic {
		return nil, false
	}
	rest := data[len(staticMagic):]
	gen := binary.BigEndian.Uint64(rest[:8])
	rest = rest[8:]
	build, rest, ok := readStaticString(rest)
	if !ok || build != wantBuild {
		return nil, false
	}
	fileCount, rest, ok := readUint32(rest)
	if !ok {
		return nil, false
	}
	files := make(map[string][]string, fileCount)
	for range fileCount {
		fileID, next, ok := readStaticString(rest)
		if !ok {
			return nil, false
		}
		rest = next
		slotCount, next, ok := readUint32(rest)
		if !ok {
			return nil, false
		}
		rest = next
		// Guard against absurd allocations on malformed input.
		if uint64(slotCount)*4 > uint64(len(rest)) {
			return nil, false
		}
		slots := make([]string, slotCount)
		for i := range slots {
			lit, next, ok := readStaticString(rest)
			if !ok {
				return nil, false
			}
			slots[i] = lit
			rest = next
		}
		files[fileID] = slots
	}
	if len(rest) < 1 {
		return nil, false
	}
	padLen := int(rest[0])
	if len(rest)-1 != padLen {
		return nil, false
	}
	return &staticSnapshot{build: build, gen: gen, files: files}, true
}

func readUint32(b []byte) (uint32, []byte, bool) {
	if len(b) < 4 {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(b[:4]), b[4:], true
}

func readStaticString(b []byte) (string, []byte, bool) {
	n, rest, ok := readUint32(b)
	if !ok || uint64(n) > uint64(len(rest)) {
		return "", nil, false
	}
	return string(rest[:n]), rest[n:], true
}
