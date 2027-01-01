package assets

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Apps that do not share their files link no database code.
func TestNoDatabaseCode(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".", "../route", "../serve").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if slices.Contains(strings.Fields(string(out)), "database/sql") {
		t.Error("assets, route or serve imports database/sql")
	}
}
