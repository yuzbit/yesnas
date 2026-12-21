package files

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"yesnas/internal/events"
	"yesnas/internal/i18n"

	"yesnas/internal/auth"
	"yesnas/internal/httpx"
	"yesnas/internal/shares"
	"yesnas/internal/snaps"
)

// "My files" is each person's own folder: <personal folder location>/<user name>. Only that person and administrators can enter.
// The location defaults to /data/Personal on the system drive (a USB-stick system has no system drive and uses Personal in the storage pool that holds the system); administrators can change it in "General" to a folder in a storage pool or on the system drive.
const personalKey = "files/personal"

// defaultPersonal is Personal; where an older version already made the Chinese one, that one, so the files are still found
var defaultPersonal = func() string {
	if old := filepath.Join(shares.SystemRoot, i18n.DiskPersonal); isDir(old) {
		return old
	}
	return filepath.Join(shares.SystemRoot, "Personal")
}()

type personal struct {
	Dir string `json:"dir"` // folder chosen by the administrator; empty means the default
}

// someone is a personal folder that has files
type someone struct {
	Name  string `json:"name"`
	Items int    `json:"items"` // number of items in the first level
}

// people lists the personal folders in base that have files; only folders named after users count, other folders are left alone
func (s *Service) people(base string) []someone {
	out := []someone{}
	if base == "" || s.Users == nil {
		return out
	}
	users := s.Users()
	list, _ := os.ReadDir(base)
	for _, e := range list {
		if !e.IsDir() || !slices.Contains(users, e.Name()) {
			continue
		}
		if in, err := os.ReadDir(filepath.Join(base, e.Name())); err == nil && len(in) > 0 && !noFiles(filepath.Join(base, e.Name())) {
			out = append(out, someone{e.Name(), len(in)})
		}
	}
	return out
}

// migrate moves each person's files from from into the folder of the same name in to. If the new location has no folder for the person yet (or it is empty), the whole folder is moved over; otherwise the contents are moved in.
// On the same drive it is a rename and finishes immediately; across drives it goes to the background, with later set to true.
func (s *Service) migrate(ctx context.Context, from, to string) (later bool, err error) {
	if from == "" || to == "" || from == to || within(to, from) || within(from, to) {
		return false, nil
	}
	if !isDir(to) {
		return false, errors.New("The new location isn't ready yet, so files can't be moved there")
	}
	// what is moved is the content inside each person's folder, not the folder itself: the move runs in the background,
	// and during that time the new location first gets an empty folder for each person, so moving the whole folder over would become "name 2".
	for _, p := range s.people(from) {
		src, dst := filepath.Join(from, p.Name), filepath.Join(to, p.Name)
		in, err := os.ReadDir(src)
		if err != nil {
			return later, plain(err)
		}
		if len(in) == 0 {
			continue
		}
		if err := os.Mkdir(dst, 0o775); err != nil && !isDir(dst) {
			return later, plain(err)
		}
		kids := make([]string, 0, len(in))
		for _, e := range in {
			kids = append(kids, filepath.Join(src, e.Name()))
		}
		l, err := s.paste(ctx, kids, dst, true)
		if err != nil {
			return later, err
		}
		later = later || l
	}
	return later, nil
}

// tidy deletes the empty user folders in the old location, and deletes the old location too once all are empty; returns whether everything was cleaned up.
// Only empty folders named after users are deleted; other folders and those with files are left alone. The old location is not deleted if it was chosen again, or if it is a whole drive.
func (s *Service) tidy(from string) bool {
	if _, err := os.Stat(from); err != nil {
		return true
	}
	if s.Users != nil {
		for _, name := range s.Users() {
			if auth.PlainName(name) {
				dir := filepath.Join(from, name)
				if noFiles(dir) {
					for _, n := range photosNames {
						_ = os.Remove(filepath.Join(dir, n))
					}
				}
				_ = os.Remove(dir) // cannot delete it if it is not empty
			}
		}
	}
	if from == s.personalBase() || s.isPlace(from) {
		return true
	}
	return os.Remove(from) == nil
}

// isPlace says dir is the whole system drive or a storage pool
func (s *Service) isPlace(dir string) bool {
	return slices.ContainsFunc(s.shares.Places(), func(p Place) bool { return p.Path == dir })
}

// tidyLater waits for the background migration to finish and then tidies up, waiting at most a day.
func (s *Service) tidyLater(from string) {
	defer func() {
		s.mu.Lock()
		if s.leaving == from {
			s.leaving = ""
		}
		s.mu.Unlock()
	}()
	for range 24 * 60 {
		time.Sleep(time.Minute)
		if s.tidy(from) {
			return
		}
	}
}

// inStorage says the path is inside the system drive or a storage pool; personal folders can only be placed in these.
func (s *Service) inStorage(dir string) bool {
	return slices.ContainsFunc(s.shares.Places(), func(p Place) bool { return dir == p.Path || strings.HasPrefix(dir, p.Path+"/") })
}

// defaultBase is the default location, used on the web page to restore the default; a USB-stick system has none, and the chosen one is it.
func (s *Service) defaultBase() string {
	if shares.Live() {
		return s.personalBase()
	}
	return defaultPersonal
}

// PersonalBase is the level that holds everyone's personal folders, for shares.
func (s *Service) PersonalBase() string { return s.personalBase() }

// personalBase is the level that holds everyone's personal folders; if the chosen folder is gone (storage pool not mounted), do not use it for now, to avoid creating it on the system drive.
func (s *Service) personalBase() string {
	s.mu.Lock()
	dir := s.personal.Dir
	s.mu.Unlock()
	if dir == "" {
		return defaultPersonal
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}

func (s *Service) personalDir(name string) string {
	base := s.personalBase()
	if base == "" || !auth.PlainName(name) {
		return ""
	}
	return filepath.Join(base, name)
}

// onPool picks the personal folder location on a USB-stick system: Personal in the storage pool used to keep the system at initialization.
func (s *Service) onPool(ctx context.Context, places []Place) {
	s.mu.Lock()
	set := s.personal.Dir != ""
	s.mu.Unlock()
	if set || isDir(defaultPersonal) {
		return
	}
	i := slices.IndexFunc(places, func(p Place) bool { return p.Kept })
	if i < 0 {
		return
	}
	dir := filepath.Join(places[i].Path, "Personal")
	if err := os.Mkdir(dir, 0o775); err != nil && !isDir(dir) {
		return
	}
	next := personal{Dir: dir}
	if err := s.store.Save(context.WithoutCancel(ctx), personalKey, next); err != nil {
		return
	}
	s.mu.Lock()
	s.personal = next
	s.mu.Unlock()
	if s.PersonalChanged != nil {
		s.PersonalChanged()
	}
}

// mine is where the current user's personal folder belongs, whether or not it exists yet; empty if there is no place for it.
func (s *Service) mine(ctx context.Context) string {
	if shares.Live() {
		s.onPool(ctx, s.shares.Places())
	}
	return s.personalDir(auth.Name(ctx))
}

// ensureMine creates the current user's personal folder and returns its location; empty if it cannot be created.
// The level that holds personal folders is created by the share service as root and owned by this program's account; only one's own folder is created here.
// A new one starts with a photos folder, see photosIn for lang. The share service may have created it already, so an empty one counts as new.
func (s *Service) ensureMine(ctx context.Context, lang string) string {
	dir := s.mine(ctx)
	if dir == "" || os.Mkdir(dir, 0o775) != nil && !isDir(dir) {
		return ""
	}
	if isEmpty(dir) {
		s.photosIn(ctx, dir, lang)
	}
	return dir
}

var errForeign = errors.New("This is someone else's personal folder. You don't have permission")

// owns says path is not in base, or is in name's own folder; the same rule as auth.CheckPath, so base itself is no one's.
func owns(base, path, name string) bool {
	rest, in := strings.CutPrefix(path, base)
	if !in || rest != "" && rest[0] != '/' {
		return true
	}
	owner, _, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	return owner == name
}

// live is where a path inside a snapshot is in the pool now: /pool/.snapshots/<id>/a is /pool/a; other paths are unchanged.
func live(p string) string {
	parts := strings.Split(p, "/")
	if i := slices.Index(parts, snaps.Folder); i > 0 && i+1 < len(parts) {
		return filepath.Join("/", filepath.Join(parts[:i]...), filepath.Join(parts[i+2:]...))
	}
	return p
}

// others returns a test for paths in a personal folder that isn't name's, including the same folder inside a snapshot; links are checked both as written and resolved.
func others(base, name string) func(string) bool {
	if base == "" {
		return func(string) bool { return false }
	}
	real := auth.Resolve(base)
	return func(p string) bool {
		p = filepath.Clean(p)
		r := auth.Resolve(p)
		for _, x := range []string{p, live(p), r, live(r)} {
			if !owns(base, x, name) || !owns(real, x, name) {
				return true
			}
		}
		return false
	}
}

// skipper returns what the caller can't see while walking a folder: others' personal folders; nil for admins, who see everything.
func (s *Service) skipper(ctx context.Context) func(string) bool {
	if auth.IsAdmin(ctx) {
		return nil
	}
	return others(s.personalBase(), auth.Name(ctx))
}

// check is auth.CheckPath that also covers others' personal folders inside snapshots.
func (s *Service) check(ctx context.Context, path string, write bool) error {
	if err := auth.CheckPath(ctx, path, write); err != nil {
		return err
	}
	if skip := s.skipper(ctx); skip != nil && skip(path) {
		return errForeign
	}
	return nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (s *Service) personalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+base+"/personal", func(w http.ResponseWriter, r *http.Request) {
		if !auth.IsAdmin(r.Context()) {
			httpx.Fail(w, http.StatusForbidden, "Only admins can change this")
			return
		}
		s.mu.Lock()
		dir := s.personal.Dir
		s.mu.Unlock()
		using := s.personalBase()
		httpx.JSON(w, map[string]any{"dir": dir, "using": using, "default": s.defaultBase(), "people": s.people(using)})
	})
	mux.HandleFunc("PUT "+base+"/personal", func(w http.ResponseWriter, r *http.Request) {
		if !auth.IsAdmin(r.Context()) {
			httpx.Fail(w, http.StatusForbidden, "Only admins can change this")
			return
		}
		var in struct {
			personal
			Move bool `json:"move"` // move the existing files over
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid settings")
			return
		}
		if in.Dir != "" {
			in.Dir = filepath.Clean(in.Dir)
			if !filepath.IsAbs(in.Dir) || !s.inStorage(in.Dir) || !isDir(in.Dir) {
				httpx.Fail(w, http.StatusBadRequest, "Choose a folder on the system drive or in a storage pool")
				return
			}
			if s.isPlace(in.Dir) {
				httpx.Fail(w, http.StatusBadRequest, "Choose a folder on the system drive or in a storage pool, not the whole drive")
				return
			}
		}
		if in.Dir == "" && shares.Live() {
			httpx.Fail(w, http.StatusBadRequest, "Choose a folder on a storage pool")
			return
		}
		old := s.personalBase()
		to := in.Dir
		if to == "" {
			to = defaultPersonal
		}
		later := false
		if in.Move {
			l, err := s.migrate(r.Context(), old, to)
			if err != nil {
				httpx.Fail(w, http.StatusBadRequest, err.Error())
				return
			}
			later = l
		}
		if err := s.store.Save(r.Context(), personalKey, in.personal); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "Couldn't save")
			return
		}
		s.mu.Lock()
		s.personal = in.personal
		s.leaving = ""
		if later {
			s.leaving = old
		}
		s.mu.Unlock()
		if in.Move && !s.tidy(old) && later {
			go s.tidyLater(old)
		}
		s.Changed()
		if s.PersonalChanged != nil {
			s.PersonalChanged()
		}
		using := s.personalBase()
		if in.Move {
			s.rec.Record(events.Info, source, "Moved personal files to "+using)
		} else {
			s.rec.Record(events.Info, source, "Personal files are now kept in "+using)
		}
		httpx.JSON(w, map[string]any{"dir": in.Dir, "using": using, "people": s.people(using), "later": later})
	})
}
