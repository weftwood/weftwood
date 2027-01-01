//go:build weftdev

package rollout

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"os"
	"path/filepath"
	"testing"

	"github.com/weftwood/weftwood/assets"
)

type noDatabase struct{ t *testing.T }

func (n noDatabase) Connect(context.Context) (driver.Conn, error) {
	n.t.Error("Share used the database")
	return nil, driver.ErrBadConn
}
func (n noDatabase) Driver() driver.Driver { return nil }

func TestShareUnderWeftDev(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(noDatabase{t})
	defer db.Close()
	b := assets.FromDevDir(dir, "")
	if err := Share(t.Context(), db, SQLite, b); err != nil {
		t.Fatal(err)
	}
	want(t, get(t.Context(), b, "a.js"), 404, "")
}
