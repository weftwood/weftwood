package appbuild

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/assets"
)

const (
	retainedDir    = "retained/"
	retainedIndex  = retainedDir + "builds.json"
	defaultRetains = 3
)

// retained holds the assets of earlier builds. Its tree has the same raw and
// gzip layout as the current build, below retainedDir.
type retained struct {
	builds []retainedBuild // newest first
	tree   map[string][]byte
}

type retainedBuild struct {
	ID    string   `json:"id"`
	Files []string `json:"files"`
}

// RunRetain implements weft retain.
func RunRetain(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft retain", flag.ContinueOnError)
	flags.SetOutput(stderr)
	keep := flags.Int("keep", defaultRetains, "number of builds to retain; 0 removes them all")
	from := flags.String("from", "", "generated asset package of the live build (default: the app's own)")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() > 1 || *keep < 0 {
		fmt.Fprintln(stderr, "weft retain: expected at most one app directory and a nonnegative -keep")
		return 2
	}
	dir := "."
	if flags.NArg() == 1 {
		dir = flags.Arg(0)
	}
	if err := retain(dir, *from, *keep, stderr); err != nil {
		fmt.Fprintf(stderr, "weft retain: %s: %v\n", dir, err)
		return 1
	}
	return 0
}

// retain adds the build in from to the app's retained builds. Builds that
// from itself retained come along, so a chain of deploys keeps its history.
func retain(dir, from string, keep int, stderr io.Writer) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	cfg, err := ReadConfig(dir)
	if err != nil {
		return err
	}
	output := filepath.Join(dir, cfg.Output)
	tree, err := readOutput(output)
	if err != nil {
		return err
	}
	// Removing everything skips the old files, so it also repairs damage.
	var next retained
	if keep > 0 {
		if next, err = collectRetained(output, from, tree, keep); err != nil {
			return err
		}
	}
	maps.DeleteFunc(tree, func(name string, _ []byte) bool { return strings.HasPrefix(name, retainedDir) })
	if err := next.addTo(tree); err != nil {
		return err
	}
	if tree[generatedFile], err = embedSource(cfg.Output, tree); err != nil {
		return err
	}
	if err := syncOutput(output, tree, false); err != nil {
		return err
	}
	size := 0
	for _, data := range next.tree {
		size += len(data)
	}
	fmt.Fprintf(stderr, "weft retain: %s: %d builds, %d B\n", output, len(next.builds), size)
	return nil
}

func collectRetained(output, from string, tree map[string][]byte, keep int) (retained, error) {
	own, err := readRetained(output)
	if err != nil {
		return retained{}, err
	}
	live, history := tree, own
	if from != "" {
		if live, err = readOutput(from); err != nil {
			return retained{}, err
		}
		if history, err = readRetained(from); err != nil {
			return retained{}, err
		}
	}
	latest, err := snapshotBuild(live)
	if err != nil {
		return retained{}, err
	}
	return mergeRetained(keep, latest, history, own)
}

// readOutput reads a complete generated asset package.
func readOutput(dir string) (map[string][]byte, error) {
	if !hasHeader(filepath.Join(dir, manifestFile), manifestHeader) {
		return nil, fmt.Errorf("%s has no weft build output; run weft build first", dir)
	}
	tree := make(map[string][]byte)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		tree[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	return tree, err
}

// snapshotBuild turns the current build in tree into a retained one.
func snapshotBuild(tree map[string][]byte) (retained, error) {
	var manifest assets.Manifest
	if err := json.Unmarshal(tree[manifestFile], &manifest); err != nil {
		return retained{}, fmt.Errorf("%s: %w", manifestFile, err)
	}
	build := retainedBuild{ID: assets.ManifestID(tree[manifestFile])}
	snapshot := retained{tree: make(map[string][]byte)}
	for name, data := range tree {
		if asset, ok := strings.CutPrefix(name, "raw/"); ok {
			build.Files = append(build.Files, asset)
			snapshot.tree[retainedDir+name] = data
		} else if strings.HasPrefix(name, "gzip/") {
			snapshot.tree[retainedDir+name] = data
		}
	}
	for name, url := range manifest.Entries {
		if _, ok := tree["raw/"+strings.TrimPrefix(url, assets.Prefix)]; !ok {
			return retained{}, fmt.Errorf("entry %q is missing its file; run weft build", name)
		}
	}
	slices.Sort(build.Files)
	snapshot.builds = []retainedBuild{build}
	return snapshot, nil
}

// mergeRetained keeps the first builds of the sources, in order. Names contain
// a content hash, so builds share the files they have in common.
func mergeRetained(keep int, sources ...retained) (retained, error) {
	merged := retained{tree: make(map[string][]byte)}
	for _, source := range sources {
		for _, build := range source.builds {
			if len(merged.builds) == keep {
				return merged, nil
			}
			if slices.ContainsFunc(merged.builds, func(b retainedBuild) bool { return b.ID == build.ID }) {
				continue
			}
			merged.builds = append(merged.builds, build)
			for _, name := range build.Files {
				raw, zipped := retainedDir+"raw/"+name, retainedDir+"gzip/"+name
				if have, ok := merged.tree[raw]; ok {
					if !bytes.Equal(have, source.tree[raw]) {
						return retained{}, fmt.Errorf("two builds have different contents for %s", name)
					}
					continue // gzip bytes may differ between Go releases
				}
				merged.tree[raw] = source.tree[raw]
				if data, ok := source.tree[zipped]; ok {
					merged.tree[zipped] = data
				}
			}
		}
	}
	return merged, nil
}

// readRetained loads the retained builds of an output directory. Files that
// no build lists are left out, so weft build removes them.
func readRetained(dir string) (retained, error) {
	r := retained{tree: make(map[string][]byte)}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(retainedIndex)))
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	var index struct {
		Builds []retainedBuild `json:"builds"`
	}
	if err := json.Unmarshal(data, &index); err != nil {
		return r, fmt.Errorf("%s: %w", retainedIndex, err)
	}
	for _, build := range index.Builds {
		for _, name := range build.Files {
			if !publicPath.MatchString(name) || !filepath.IsLocal(filepath.FromSlash(name)) {
				return r, fmt.Errorf("%s: invalid file %q", retainedIndex, name)
			}
			for _, variant := range []string{"raw/", "gzip/"} {
				key := retainedDir + variant + name
				if r.tree[key] != nil {
					continue
				}
				data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(key)))
				if errors.Is(err, fs.ErrNotExist) && variant == "gzip/" {
					continue
				}
				if err != nil {
					return r, fmt.Errorf("retained build %s: %w; restore the file or run weft retain -keep 0", build.ID, err)
				}
				r.tree[key] = data
			}
		}
	}
	r.builds = index.Builds
	return r, nil
}

func (r retained) addTo(tree map[string][]byte) error {
	if len(r.builds) == 0 {
		return nil
	}
	maps.Copy(tree, r.tree)
	data, err := json.MarshalIndent(struct {
		Generator string          `json:"generator"`
		Builds    []retainedBuild `json:"builds"`
	}{generatorName, r.builds}, "", "  ")
	tree[retainedIndex] = append(data, '\n')
	return err
}
