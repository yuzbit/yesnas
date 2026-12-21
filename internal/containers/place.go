package containers

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// place is where new apps and new projects go.
func (s *Service) place() string {
	if d := s.prefs.Load().Dir; d != "" {
		return d
	}
	return s.base()
}

// Place is the Docker folder: where apps keep their data, with the images in a hidden folder inside.
func (s *Service) Place() string { return s.place() }

// base is the default location when no other directory is chosen: a storage pool when there is one, else the system drive.
func (s *Service) base() string { return cmp.Or(s.kept(), s.pooled(), filepath.Clean(s.root)) }

// pooled is the docker folder in the first storage pool; empty when there is no pool.
func (s *Service) pooled() string {
	if s.Pool == nil {
		return ""
	}
	return dockerIn(s.Pool())
}

// kept is the default location on a USB stick system: the docker folder in the storage pool that holds the system; empty on other systems.
func (s *Service) kept() string {
	if s.Kept == nil {
		return ""
	}
	return dockerIn(s.Kept())
}

// dockerIn is the docker folder in a storage pool, made if missing; empty for no pool.
func dockerIn(pool string) string {
	if pool == "" {
		return ""
	}
	dir := filepath.Join(pool, "docker")
	_ = os.Mkdir(dir, 0o755)
	return dir
}

// places also includes ones used before: after switching directories, the original apps stay where they were.
func (s *Service) places() []string {
	p := s.prefs.Load()
	out := []string{filepath.Clean(s.root)}
	for _, d := range append([]string{s.kept(), s.pooled(), p.Dir}, p.Past...) {
		if d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// resolve is the location the chosen directory actually uses; empty means the default.
//
// Always use a separate docker folder: deleting an app deletes the same-named folder here, so it must not be mixed with other files.
func (s *Service) resolve(dir string) (string, error) {
	if dir == "" || slices.Contains(s.places(), filepath.Clean(dir)) {
		if dir = filepath.Clean(dir); dir == "." || dir == filepath.Clean(s.root) {
			return "", nil
		}
	}
	if !filepath.IsAbs(dir) || dir == "/" || strings.ContainsFunc(dir, func(r rune) bool { return r < ' ' || r == ':' || r == '$' }) {
		return "", errors.New("Invalid folder. It can't contain colons or $.")
	}
	if dir = filepath.Clean(dir); filepath.Base(dir) != "docker" {
		dir = filepath.Join(dir, "docker")
	}
	if st, err := os.Stat(filepath.Dir(dir)); err != nil || !st.IsDir() {
		return "", errors.New("Couldn't find " + filepath.Dir(dir))
	}
	return dir, nil
}

// choose checks and creates the chosen directory, and returns the one actually used.
func (s *Service) choose(dir string) (string, error) {
	dir, err := s.resolve(dir)
	if err != nil || dir == "" {
		return dir, err
	}
	_ = os.Mkdir(dir, 0o755)
	f, err := os.CreateTemp(dir, ".yesnas-")
	if err != nil {
		return "", errors.New("You don't have permission to write to " + dir)
	}
	f.Close()
	_ = os.Remove(f.Name())
	return dir, nil
}

// offline means the storage holding dir isn't mounted; creating a folder now would write onto the system drive.
func offline(dir string) bool {
	w := strings.Split(filepath.Clean(dir), "/")
	if len(w) < 4 || w[1] != "mnt" {
		return false
	}
	_, err := os.Stat("/mnt/" + w[2])
	return os.IsNotExist(err)
}
