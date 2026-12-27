package migrate

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestRead(t *testing.T) {
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	list, err := read(fstest.MapFS{
		"migrations/10_c.sql":                file("SELECT 1;"),
		"migrations/0002_b.sql":              file("SELECT 1;\r\n"),
		"migrations/20261227093000_d-e.sql":  file("-- weft:no-transaction\nBEGIN;\nCOMMIT;"),
		"migrations/README.md":               file("x"),
		"migrations/0001_trigger_and_do.sql": file("CREATE TRIGGER t AFTER INSERT ON a BEGIN\n SELECT 1;\nEND;\nDO $$\nBEGIN\n PERFORM 1;\nEND $$;"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range list {
		names = append(names, m.name)
	}
	if got := strings.Join(names, " "); got != "0001_trigger_and_do.sql 0002_b.sql 10_c.sql 20261227093000_d-e.sql" || !list[3].bare || list[0].bare {
		t.Errorf("order: %s", got)
	}
	unix, _ := read(fstest.MapFS{"0002_b.sql": file("SELECT 1;\n")})
	if unix[0].checksum != list[1].checksum {
		t.Error("line ends change the checksum")
	}
	for want, files := range map[string]fstest.MapFS{
		"go:embed pattern":     {"a.txt": file("")},
		"such as 0002":         {"notes.sql": file("SELECT 1;")},
		"is empty":             {"1_a.sql": file(" \n")},
		"have the same number": {"1_a.sql": file("SELECT 1;"), "x/0001_b.sql": file("SELECT 1;")},
		"remove BEGIN and":     {"1_a.sql": file("SELECT 1;\n  COMMIT;")},
		"remove BEGIN":         {"1_a.sql": file("begin transaction;\nSELECT 1;\ncommit;")},
	} {
		if _, err := read(files); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
