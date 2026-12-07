package dev

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"maps"
	"path/filepath"
	"slices"

	"github.com/weftwood/weftwood/compiler"
)

const staticSnapshotMagic = "WFTL\x01"

func newBuildToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// encodeLiteralsSnapshot encodes the full override table for one build in the
// binary format decoded by render/static_dev.go.
func encodeLiteralsSnapshot(build string, gen uint64, files map[string][]string) []byte {
	var buf []byte
	buf = append(buf, staticSnapshotMagic...)
	buf = binary.BigEndian.AppendUint64(buf, gen)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(build)))
	buf = append(buf, build...)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(files)))
	for _, id := range slices.Sorted(maps.Keys(files)) {
		slots := files[id]
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(id)))
		buf = append(buf, id...)
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(slots)))
		for _, lit := range slots {
			buf = binary.BigEndian.AppendUint32(buf, uint32(len(lit)))
			buf = append(buf, lit...)
		}
	}
	// Vary trailer length across generations so stat sizes cycle even if a
	// filesystem reuses an inode within a coarse modification-time tick.
	pad := byte(gen % 64)
	buf = append(buf, pad)
	buf = append(buf, make([]byte, pad)...)
	return buf
}

// literalState tracks the compiled .weft skeletons and live literal overrides
// for the currently serving child binary.
type literalState struct {
	skeletons map[string][32]byte
	fileDirs  map[string]string // non-route fileID -> abs dir
	routes    map[string]bool   // route fileIDs
	literals  map[string][]string
	path      string
	token     string
	gen       uint64
}

func (s literalState) clone() literalState {
	out := literalState{
		skeletons: maps.Clone(s.skeletons),
		fileDirs:  maps.Clone(s.fileDirs),
		routes:    maps.Clone(s.routes),
		path:      s.path,
		token:     s.token,
		gen:       s.gen,
	}
	if s.literals != nil {
		out.literals = make(map[string][]string, len(s.literals))
		for id, slots := range s.literals {
			out.literals[id] = slices.Clone(slots)
		}
	}
	return out
}

func (s *literalState) applyFull(files []compiler.DevFile) {
	s.skeletons = make(map[string][32]byte, len(files))
	s.fileDirs = make(map[string]string)
	s.routes = make(map[string]bool)
	s.literals = make(map[string][]string, len(files))
	for _, f := range files {
		s.skeletons[f.FileID] = f.SkeletonHash
		s.literals[f.FileID] = slices.Clone(f.Literals)
		if f.Route {
			s.routes[f.FileID] = true
		} else {
			s.fileDirs[f.FileID] = filepath.Clean(filepath.Dir(f.Path))
		}
	}
}

func (s *literalState) applyDirs(dirs []string, files []compiler.DevFile) {
	if s.skeletons == nil {
		s.skeletons = make(map[string][32]byte)
	}
	if s.fileDirs == nil {
		s.fileDirs = make(map[string]string)
	}
	if s.literals == nil {
		s.literals = make(map[string][]string)
	}
	dirSet := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		dirSet[filepath.Clean(d)] = true
	}
	for id, d := range s.fileDirs {
		if dirSet[d] {
			delete(s.skeletons, id)
			delete(s.fileDirs, id)
			delete(s.literals, id)
		}
	}
	for _, f := range files {
		if f.Route {
			continue
		}
		s.skeletons[f.FileID] = f.SkeletonHash
		s.fileDirs[f.FileID] = filepath.Clean(filepath.Dir(f.Path))
		s.literals[f.FileID] = slices.Clone(f.Literals)
	}
}

func (s literalState) matchesSkeletons(compiled []compiler.DevFile, full bool, dirs []string) bool {
	if len(s.skeletons) == 0 || len(compiled) == 0 || s.path == "" || s.token == "" {
		return false
	}
	seen := make(map[string]bool, len(compiled))
	for _, f := range compiled {
		want, ok := s.skeletons[f.FileID]
		if !ok || want != f.SkeletonHash {
			return false
		}
		if f.Route != s.routes[f.FileID] {
			return false
		}
		seen[f.FileID] = true
	}
	if full {
		return len(seen) == len(s.skeletons)
	}
	dirSet := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		dirSet[filepath.Clean(d)] = true
	}
	for id, d := range s.fileDirs {
		if dirSet[d] && !seen[id] {
			return false
		}
	}
	return true
}

func (s literalState) withLiterals(compiled []compiler.DevFile) map[string][]string {
	out := make(map[string][]string, len(s.literals))
	for id, slots := range s.literals {
		out[id] = slices.Clone(slots)
	}
	for _, f := range compiled {
		out[f.FileID] = slices.Clone(f.Literals)
	}
	return out
}
