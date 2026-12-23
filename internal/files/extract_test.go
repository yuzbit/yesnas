package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The program under test runs itself to confine 7-Zip and tar; here that is the test binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 4 && os.Args[1] == "confined" {
		fmt.Fprintln(os.Stderr, Confine(os.Args[2], os.Args[3], os.Args[4:]))
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func never() bool { return false }

func tree(t *testing.T, dir string) (out []string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if r, _ := filepath.Rel(dir, p); r != "." && !d.IsDir() {
			out = append(out, r)
		}
		return nil
	})
	return out
}

func open(t *testing.T, name, password string) (string, error) {
	t.Helper()
	isTar, flag := tarKind(name)
	if !isTar && !hasTool(name) {
		t.Skip("no 7-Zip here")
	}
	return unpack(t.Context(), name, filepath.Base(name), filepath.Join(filepath.Dir(name), tmpName+newID()), password, isTar, flag, func(float64) {}, never)
}

func TestConfined(t *testing.T) {
	in, out, away := t.TempDir(), t.TempDir(), t.TempDir()
	for _, d := range []string{in, away} {
		if err := os.WriteFile(filepath.Join(d, "a"), []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) error {
		_, err := confined(t.Context(), in, out, nil, nil, never, args[0], args[1:]...)
		return err
	}
	if err := run("/usr/bin/cp", filepath.Join(in, "a"), filepath.Join(out, "a")); err != nil {
		t.Fatal("may read one folder and write the other:", err)
	}
	for _, args := range [][]string{
		{"/usr/bin/cat", filepath.Join(away, "a")},
		{"/usr/bin/cat", "/etc/passwd"},
		{"/usr/bin/cat", fmt.Sprintf("/proc/%d/environ", os.Getpid())},
		{"/usr/bin/touch", filepath.Join(in, "b")},
		{"/usr/bin/cp", filepath.Join(in, "a"), filepath.Join(away, "b")},
		{"/usr/bin/bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/22"},
	} {
		if run(args...) == nil {
			t.Error("not held back:", args)
		}
	}
}

func TestTar(t *testing.T) {
	dir := t.TempDir()
	f, _ := os.Create(filepath.Join(dir, "x.tar.gz"))
	g := gzip.NewWriter(f)
	w := tar.NewWriter(g)
	for _, h := range []tar.Header{
		{Name: "top/a.txt", Typeflag: tar.TypeReg, Size: 2, Mode: 0o4755},
		{Name: "top/out", Typeflag: tar.TypeSymlink, Linkname: "/etc"},
		{Name: "top/up", Typeflag: tar.TypeSymlink, Linkname: "../../.."},
	} {
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = w.Write([]byte("hi"))
		}
	}
	w.Close()
	g.Close()
	f.Close()
	out, err := open(t, f.Name(), "")
	if err != nil || out != filepath.Join(dir, "top") {
		t.Fatal(out, err)
	}
	if got := tree(t, out); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatal("links must be dropped:", got)
	}
	if st, _ := os.Stat(filepath.Join(out, "a.txt")); st.Mode() != 0o775 {
		t.Fatal(st.Mode())
	}
	// again: the first one stays
	if out, err = open(t, f.Name(), ""); err != nil || out != filepath.Join(dir, "top 2") {
		t.Fatal(out, err)
	}
	b, _ := os.ReadFile(f.Name())
	_ = os.WriteFile(filepath.Join(dir, "cut.tgz"), b[:len(b)/2], 0o600)
	if _, err = open(t, filepath.Join(dir, "cut.tgz"), ""); !errors.Is(err, errDamaged) {
		t.Fatal(err)
	}
	if l, _ := filepath.Glob(filepath.Join(dir, tmpName+"*")); len(l) > 0 {
		t.Fatal("left behind:", l)
	}
}

func TestZip(t *testing.T) {
	dir := t.TempDir()
	f, _ := os.Create(filepath.Join(dir, "songs.v1.zip"))
	z := zip.NewWriter(f)
	for _, n := range []string{"\xb1\xf9\xd3\xea.txt", "../../evil.txt", "/abs.txt", trashName + "/x"} { // the first is Chinese in GBK
		w, err := z.CreateHeader(&zip.FileHeader{Name: n, NonUTF8: true})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("hi"))
	}
	z.Close()
	f.Close()
	out, err := open(t, f.Name(), "")
	if err != nil || out != filepath.Join(dir, "songs.v1") {
		t.Fatal(out, err)
	}
	got := tree(t, dir)
	if !slices.Contains(got, "songs.v1/\u51b0\u96e8.txt") {
		t.Error("name not read as GBK:", got)
	}
	for _, p := range got {
		if p != "songs.v1.zip" && !strings.HasPrefix(p, "songs.v1/") {
			t.Error("escaped:", p)
		}
	}
	if exists(filepath.Join(filepath.Dir(dir), "evil.txt")) {
		t.Error("escaped")
	}
}

func TestPassword(t *testing.T) {
	if !exists(sevenZip) {
		t.Skip("no 7-Zip here")
	}
	for _, how := range [][]string{{"a.7z"}, {"b.7z", "-mhe=on"}, {"c.zip"}, {"d.zip", "-mem=AES256"}} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "one.txt"), []byte("one"), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "two.txt"), []byte(strings.Repeat("two", 1000)), 0o600)
		name := filepath.Join(dir, how[0])
		cmd := exec.Command(sevenZip, append([]string{"a", "-pp ss", name, "one.txt", "two.txt"}, how[1:]...)...)
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(b))
		}
		if _, err := peek(context.Background(), name, ""); !errors.Is(err, errLocked) {
			t.Error(how, "no password:", err)
		}
		if _, err := peek(context.Background(), name, "nope"); !errors.Is(err, errWrongKey) {
			t.Error(how, "wrong password:", err)
		}
		if in, err := peek(context.Background(), name, "p ss"); err != nil || in.size != 3003 {
			t.Error(how, "right password:", in, err)
		}
		out, err := open(t, name, "p ss")
		if b, _ := os.ReadFile(filepath.Join(out, "one.txt")); err != nil || string(b) != "one" {
			t.Error(how, out, err)
		}
	}
}

func TestStem(t *testing.T) {
	for in, want := range map[string]string{"a.zip": "a", "a.b.tar.gz": "a.b", "a.tgz": "a", "a.part1.rar": "a", "a.part01.rar": "a", "a.7z.001": "a", "[320K\u00b7MP3+FLAC].rar": "[320K\u00b7MP3+FLAC]"} {
		if got := stemRe.ReplaceAllString(in, ""); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
