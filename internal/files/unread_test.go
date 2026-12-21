package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file that can't be opened inside a folder is left out and named; on its own, or on a move, it still fails.
func TestCloneLeavesOutUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	dir := t.TempDir()
	from := filepath.Join(dir, "from")
	if err := os.MkdirAll(filepath.Join(from, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"good": 0o644, "sub/good": 0o644, "sub/locked": 0} {
		if err := os.WriteFile(filepath.Join(from, name), []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
	}
	left := &leftOut{}
	to := filepath.Join(dir, "to")
	if err := clone(from, to, nil, left, func(int) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(left.names) != 1 || left.names[0] != "locked" {
		t.Fatalf("left out %v", left.names)
	}
	for _, name := range []string{"good", "sub/good"} {
		if _, err := os.Stat(filepath.Join(to, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(to, "sub/locked")); err == nil {
		t.Fatal("the unreadable file was created")
	}
	if err := clone(from, filepath.Join(dir, "strict"), nil, nil, func(int) error { return nil }); err == nil {
		t.Fatal("a move must not pass over anything")
	}
	var u *unread
	if err := clone(filepath.Join(from, "sub/locked"), filepath.Join(dir, "one"), nil, &leftOut{}, func(int) error { return nil }); !errors.As(err, &u) {
		t.Fatal("copying just the unreadable file must fail", err)
	}
}

// a folder that can be seen while it is copied holds only whole files, and keeps their times
func TestCloneViaPart(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	when := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, name := range []string{"a", "sub/b"} {
		p := filepath.Join(from, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o640); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, when, when)
	}
	part := filepath.Join(to, partName+"x")
	if err := cloneVia(part, from, to, nil, nil, func(int) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if exists(part) {
		t.Error("the temporary file is still there")
	}
	for _, name := range []string{"a", "sub/b"} {
		p := filepath.Join(to, name)
		got, err := os.ReadFile(p)
		st, _ := os.Stat(p)
		if err != nil || string(got) != name || !st.ModTime().Equal(when) || st.Mode().Perm() != 0o640 {
			t.Errorf("%s: %q %v %v", name, got, err, st)
		}
	}
}
