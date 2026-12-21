package search

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/lib/pq"

	"yesnas/internal/files"
)

func put(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSame(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int{0, 10, 256 << 10, 256<<10 + 1, 700_000} {
		b := bytes.Repeat([]byte("photo"), size/5+1)[:size]
		a := put(t, "a.jpg", b)
		if !same(ctx, a, put(t, "b.jpg", b)) {
			t.Errorf("%d bytes: a copy is the same", size)
		}
		if size == 0 {
			continue
		}
		for _, at := range []int{0, size / 2, size - 1} {
			c := bytes.Clone(b)
			c[at]++
			if same(ctx, a, put(t, "c.jpg", c)) {
				t.Errorf("%d bytes: byte %d differs", size, at)
			}
		}
		if same(ctx, a, put(t, "d.jpg", b[1:])) {
			t.Errorf("%d bytes: another size", size)
		}
	}
	a := put(t, "a.jpg", []byte("x"))
	if same(ctx, a, a+".gone") || same(ctx, filepath.Dir(a), filepath.Dir(a)) {
		t.Error("what can't be read is never the same")
	}
	big := func(at int64) string { // sparse, so it takes no room
		p := put(t, "big.mp4", nil)
		f, err := os.OpenFile(p, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := f.Truncate(whole + 5); err != nil {
			t.Fatal(err)
		}
		if at >= 0 {
			if _, err := f.WriteAt([]byte{1}, at); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	v := big(-1)
	if !same(ctx, v, big(-1)) || same(ctx, v, big(0)) || same(ctx, v, big(whole/2+10)) || same(ctx, v, big(whole+4)) {
		t.Error("a big video is compared at the start, the middle and the end")
	}
}

// somewhere is a NAS whose only storage is everything.
type somewhere struct{ Files }

func (somewhere) Everywhere() []files.Place { return []files.Place{{Path: ""}} }

// TestTwin needs a database: YESNAS_TEST_DB=postgres:///name?host=/var/run/postgresql. It only uses a temporary table.
func TestTwin(t *testing.T) {
	url := os.Getenv("YESNAS_TEST_DB")
	if url == "" {
		t.Skip("no YESNAS_TEST_DB")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // a temporary table belongs to one connection
	ctx := context.Background()
	if _, err := db.Exec(`CREATE TEMP TABLE search (path text PRIMARY KEY, size bigint, mtime bigint, todo smallint, body text DEFAULT '', norm text DEFAULT '', vec bytea)`); err != nil {
		t.Fatal(err)
	}
	s := &Service{db: db}
	add := func(p string, todo int, vec []byte) string {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO search (path, size, mtime, todo, vec) VALUES ($1, $2, 1, $3, $4)`, p, st.Size(), todo, vec); err != nil {
			t.Fatal(err)
		}
		return p
	}
	seen := add(put(t, "a.jpg", []byte("one photo")), toLook, nil)
	copied := add(put(t, "another name.jpg", []byte("one photo")), toLook, nil)
	other := add(put(t, "b.jpg", []byte("two photo")), toLook, nil)
	film := add(put(t, "a.mp4", []byte("one photo")), toLook, nil)
	if _, _, ok, err := s.twin(ctx, copied); ok || err != nil {
		t.Fatal("nothing was recognized yet", err)
	}
	if err := s.done(ctx, seen, 1, 0, "Some Text", []byte("vector")); err != nil {
		t.Fatal(err)
	}
	if text, vec, ok, err := s.twin(ctx, copied); !ok || err != nil || text != "Some Text" || string(vec) != "vector" {
		t.Fatal("the copy has the same result", text, vec, ok, err)
	}
	for _, p := range []string{other, film} {
		if _, _, ok, err := s.twin(ctx, p); ok || err != nil {
			t.Fatal(p, ok, err)
		}
	}

	// after the model changes the text stays, and the newest goes first whichever kind it is
	s.files = somewhere{}
	if err := s.forget(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE search SET mtime = CASE path WHEN $1 THEN 5 WHEN $2 THEN 9 ELSE 1 END`, seen, other); err != nil {
		t.Fatal(err)
	}
	if p, m, match, err := s.nextLook(ctx, nil); p != other || m != 9 || match || err != nil {
		t.Fatal("the newest first", p, m, match, err)
	}
	if p, m, match, err := s.nextLook(ctx, map[string]bool{other: true}); p != seen || m != 5 || !match || err != nil {
		t.Fatal("then the one whose text was read", p, m, match, err)
	}
	if err := s.matched(ctx, seen, 5, []byte("new")); err != nil {
		t.Fatal(err)
	}
	var todo int
	var body, vec string
	if err := db.QueryRow(`SELECT todo, body, vec FROM search WHERE path = $1`, seen).Scan(&todo, &body, &vec); err != nil || todo != 0 || body != "Some Text" || vec != "new" {
		t.Fatal("the text is kept", todo, body, vec, err)
	}
}
