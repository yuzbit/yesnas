package files

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"yesnas/internal/auth"
	"yesnas/internal/i18n"
)

// ErrNoHome means the user has no personal folder to write to, or its drive isn't there right now.
var ErrNoHome = errors.New("This user has no personal folder that can be used right now")

// Home is a user's photos folder inside their personal folder.
type Home struct {
	Path string `json:"path"` // with links resolved
	// who owns files made in Files. An app that writes here as root gives its files to them, so the user can change and delete them
	UID int `json:"uid"`
	GID int `json:"gid"`
}

// photosNames are the names the photos folder can have. One that exists is used whatever the language is now, so changing the
// language doesn't make a second one.
var photosNames = []string{i18n.DiskPhotos, "Photos"}

// PhotosHome returns the photos folder of the user in ctx, and creates it if needed.
func (s *Service) PhotosHome(ctx context.Context) (Home, error) {
	// someone who can't use Files, or only view, gets nothing created
	if dir := s.mine(ctx); dir == "" || s.check(ctx, dir, true) != nil {
		return Home{}, ErrNoHome
	}
	dir := s.ensureMine(ctx, i18n.Zh)
	if dir == "" {
		return Home{}, ErrNoHome
	}
	dir = s.photosIn(ctx, dir, i18n.Zh)
	if dir == "" {
		return Home{}, ErrNoHome
	}
	can, err := s.AccessTo(ctx, dir)
	if err != nil || !can.Read || !can.Write {
		return Home{}, ErrNoHome
	}
	out := Home{Path: can.Path, UID: os.Getuid(), GID: os.Getgid()}
	// in a folder with the setgid bit, new files get the folder's group
	if st, err := os.Stat(can.Path); err == nil && st.Mode()&os.ModeSetgid != 0 {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			out.GID = int(sys.Gid)
		}
	}
	return out, nil
}

// photosIn returns the photos folder in a user's personal folder and creates it if there is none; empty if it can't.
// The name follows the language the user chose, else lang. A link is never used: apps write here as root.
func (s *Service) photosIn(ctx context.Context, dir, lang string) string {
	real := func(p string) bool {
		st, err := os.Lstat(p)
		return err == nil && st.IsDir()
	}
	if s.Lang != nil {
		if l := s.Lang(ctx, auth.Name(ctx)); l != "" {
			lang = l
		}
	}
	names := slices.Clone(photosNames)
	if lang != i18n.Zh {
		slices.Reverse(names)
	}
	for _, n := range names {
		if p := filepath.Join(dir, n); real(p) {
			return p
		}
	}
	// personal files are being moved here in the background: one made now would turn the one on its way into "name 2"
	s.mu.Lock()
	old := s.leaving
	s.mu.Unlock()
	if old != "" {
		for _, n := range names {
			if real(filepath.Join(old, filepath.Base(dir), n)) {
				return ""
			}
		}
	}
	// folders YesNAS makes are named in English, whatever the language
	p := filepath.Join(dir, "Photos")
	if os.Mkdir(p, 0o775) != nil && !real(p) {
		return ""
	}
	return p
}

// noFiles says a personal folder has nothing of the user's own: it is empty, or only has an empty photos folder.
func noFiles(dir string) bool {
	list, err := os.ReadDir(dir)
	return err == nil && !slices.ContainsFunc(list, func(e os.DirEntry) bool {
		return !e.IsDir() || !slices.Contains(photosNames, e.Name()) || !isEmpty(filepath.Join(dir, e.Name()))
	})
}

func isEmpty(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err == io.EOF
}
