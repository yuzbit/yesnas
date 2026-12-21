package files

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOthers(t *testing.T) {
	base := "/pool/Personal"
	skip := others(base, "ann")
	for path, want := range map[string]bool{
		"/pool": false, "/pool/Personal": true, "/pool/Personal/ann": false, "/pool/Personal/ann/a": false,
		"/pool/Personal/bob": true, "/pool/Personal/bob/a": true, "/pool/Personal2": false,
		"/pool/.snapshots": false, "/pool/.snapshots/20240101": false, "/pool/.snapshots/20240101/Personal/ann/x": false,
		"/pool/.snapshots/20240101/Personal/bob": true, "/pool/.snapshots/20240101/Personal/bob/x": true,
	} {
		if got := skip(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
	if others("", "ann")("/pool/Personal/bob") {
		t.Error("no personal folders yet")
	}
}

// packing or copying a folder above the personal folders leaves out other people's, also in snapshots
func TestWalkSkipsOthers(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "Personal")
	for _, p := range []string{"Personal/ann/a", "Personal/bob/b", "pub/c", ".snapshots/1/Personal/bob/d", ".snapshots/1/Personal/ann/e"} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte("x"), 0o600)
	}
	files := func(skip func(string) bool) []string {
		var b bytes.Buffer
		if err := pack(&b, []string{dir}, skip); err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range z.File {
			if f.Name[len(f.Name)-1] != '/' {
				out = append(out, filepath.Base(f.Name))
			}
		}
		slices.Sort(out)
		return out
	}
	if got := files(nil); !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Error("admin", got)
	}
	// the level holding personal folders is no one's, the same as auth.CheckPath, so ann's own is left out from above too
	if got := files(others(base, "ann")); !slices.Equal(got, []string{"c"}) {
		t.Error("member", got)
	}
	to := filepath.Join(t.TempDir(), "copy")
	if err := clone(dir, to, others(base, "ann"), nil, func(int) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{"pub/c": true, "Personal/bob": false, ".snapshots/1/Personal/bob": false, ".snapshots/1/Personal": false, ".snapshots/1": true} {
		if got := exists(filepath.Join(to, p)); got != want {
			t.Errorf("copy %s: %v", p, got)
		}
	}
	if n, _ := weigh(dir, others(base, "ann"), false); n != 1 {
		t.Error("weigh", n)
	}
}
