package assets

import (
	"slices"
	"testing"
	"testing/fstest"
)

func TestResolveStyles(t *testing.T) {
	build := FromFS(fstest.MapFS{"manifest.json": {Data: []byte(`{
		"entries": {"style":"/assets/style-A.css","map":"/assets/map-A.js","chart":"/assets/chart-A.js"},
		"preloads": {},
		"styles": {"map":"/assets/map-A.css"}
	}`)}})
	for _, tt := range []struct{ entries, want []string }{
		{[]string{"chart"}, []string{"/assets/style-A.css"}},
		// The app's stylesheet comes last, so it can override the package's.
		{[]string{"chart", "map", "map"}, []string{"/assets/map-A.css", "/assets/style-A.css"}},
	} {
		if css, _, _ := build.Resolve([]string{"style"}, tt.entries); !slices.Equal(css, tt.want) {
			t.Errorf("Resolve(%v) = %v, want %v", tt.entries, css, tt.want)
		}
	}
	build.Manifest().Styles["map"] = "changed"
	if css, _, _ := build.Resolve(nil, []string{"map"}); css[0] != "/assets/map-A.css" {
		t.Error("Manifest returned the live styles map")
	}
}
