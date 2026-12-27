package query

import (
	"strings"
	"testing"
	"time"
)

type base struct {
	ID        int64
	CreatedAt time.Time
}

type note struct {
	base
	Title   string `db:"Name"`
	UserID  *string
	Tags    []string `db:"-"`
	private int
}

func TestBind(t *testing.T) {
	_ = note{}.private
	targets, err := bind[note]([]string{"name", "ID", "user_id", "created_at"})
	if err != nil {
		t.Fatal(err)
	}
	var n note
	got := targets(&n)
	if got[0] != &n.Title || got[1] != &n.ID || got[2] != &n.UserID || got[3] != &n.CreatedAt {
		t.Error("wrong fields")
	}
	if _, err := bind[time.Time]([]string{"x"}); err != nil {
		t.Error(err)
	}
	type twice struct {
		base
		Other int `db:"id"`
	}
	type hidden struct {
		name string `db:"name"`
	}
	_ = hidden{}.name
	for want, err := range map[string]error{
		"column nme has no field in query.note":                       fail[note]("id", "created_at", "nme", "user_id"),
		"no column name for field Title of query.note":                fail[note]("id", "created_at", "nme", "user_id"),
		"returns column id twice":                                     fail[note]("id", "id", "created_at", "name", "user_id"),
		"the query returns 2 columns (a, b), but string takes one":    fail[string]("a", "b"),
		"use query.note instead of *query.note":                       fail[*note]("id"),
		"fields ID and Other of query.twice are both column id":       fail[twice]("id"),
		"field name of query.hidden has a db tag but is not exported": fail[hidden]("name"),
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %s", err, want)
		}
	}
}

func fail[T any](columns ...string) error {
	_, err := bind[T](columns)
	return err
}

func TestSnake(t *testing.T) {
	for name, want := range map[string]string{"ID": "id", "UserID": "user_id", "HTTPCode": "http_code", "CreatedAt": "created_at",
		"Address2": "address2", "A": "a", "User_ID": "user_id", "OAuth2Token": "o_auth2_token"} {
		if got := snake(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestParameters(t *testing.T) {
	for query, want := range map[string]int{
		"SELECT 1": 0,
		"SELECT ? + ?, '?', \"?\" -- ?\n /* ? */": 2,
		"SELECT $2, $1, $2, 'it''s $9'":           2,
		"SELECT data ? 'key' WHERE id = $1":       1,
	} {
		if got := parameters(bare(query)); got != want {
			t.Errorf("%s: %d, want %d", query, got, want)
		}
	}
}

func BenchmarkBind(b *testing.B) {
	columns := []string{"name", "id", "user_id", "created_at"}
	for b.Loop() {
		targets, _ := bind[note](columns)
		var n note
		for range 100 {
			targets(&n)
		}
	}
}
