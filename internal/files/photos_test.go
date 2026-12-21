package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"yesnas/internal/i18n"
)

func TestPhotosFolder(t *testing.T) {
	root := t.TempDir()
	ctx, lang := context.Background(), ""
	s := &Service{shares: fakeShares{root}, Lang: func(context.Context, string) string { return lang }}
	mine := func(name string) string {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	zh, en := i18n.DiskPhotos, "Photos"

	// a new one is named in English whatever the language; one an older version made in Chinese is kept
	for _, c := range []struct{ name, chosen, given, want string }{
		{"a", "", i18n.Zh, en}, {"b", "", i18n.En, en}, {"c", i18n.En, i18n.Zh, en}, {"d", i18n.Zh, i18n.En, en}, {"old", i18n.En, i18n.En, zh},
	} {
		dir, want := mine(c.name), filepath.Join(root, c.name, c.want)
		if c.want == zh {
			os.Mkdir(want, 0o755)
		}
		lang = c.chosen
		if got := s.photosIn(ctx, dir, c.given); got != want || !isDir(want) {
			t.Error(c, got)
		}
		for _, lang = range []string{i18n.Zh, i18n.En} {
			if got := s.photosIn(ctx, dir, c.given); got != want {
				t.Error("second folder", c, got)
			}
		}
		if list, _ := os.ReadDir(dir); len(list) != 1 {
			t.Error(c, list)
		}
	}

	// a link or a file with that name is not used
	lang = i18n.En
	dir := mine("e")
	os.Symlink(root, filepath.Join(dir, en))
	if got := s.photosIn(ctx, dir, ""); got != "" {
		t.Error("followed a link", got)
	}
	dir = mine("f")
	put(t, filepath.Join(dir, en), "x")
	if got := s.photosIn(ctx, dir, ""); got != "" {
		t.Error("used a file", got)
	}
	if got := s.photosIn(ctx, filepath.Join(root, "gone"), ""); got != "" || exists(filepath.Join(root, "gone")) {
		t.Error("made the personal folder", got)
	}

	// while the old one is on its way here, none is made
	old := t.TempDir()
	dir = mine("g")
	os.MkdirAll(filepath.Join(old, "g", zh), 0o755)
	s.leaving = old
	if got := s.photosIn(ctx, dir, ""); got != "" || !isEmpty(dir) {
		t.Error("made during a move", got)
	}
	s.leaving = ""
	if got := s.photosIn(ctx, dir, ""); got != filepath.Join(dir, en) {
		t.Error("after the move", got)
	}
}

func TestPhotosHome(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{shares: fakeShares{root}, personal: personal{Dir: root}}
	// nobody signed in: no name, so no folder
	if h, err := s.PhotosHome(context.Background()); err != ErrNoHome {
		t.Error(h, err)
	}
	// people and tidy see through a photos folder that is still empty
	s.Users = func() []string { return []string{"ann", "bob", "eve"} }
	os.MkdirAll(filepath.Join(root, "ann", "Photos"), 0o755)
	os.MkdirAll(filepath.Join(root, "eve"), 0o755)
	put(t, filepath.Join(root, "bob", "Photos", "a.jpg"), "x")
	if got := s.people(root); len(got) != 1 || got[0].Name != "bob" {
		t.Error(got)
	}
	s.personal.Dir = ""
	if s.tidy(root) && !s.isPlace(root) {
		t.Error("bob still has files")
	}
	if exists(filepath.Join(root, "ann")) || exists(filepath.Join(root, "eve")) || !exists(filepath.Join(root, "bob", "Photos", "a.jpg")) {
		t.Error("tidied wrong")
	}
}
