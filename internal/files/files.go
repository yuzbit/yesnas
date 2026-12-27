// Package files is the file manager: browsing, uploading, downloading, the trash, favorites and share links.
//
// Everything reads and writes as the user running this program, so it can do as much as a terminal; therefore it is only for administrators;
// the exception is share links: whoever has the link can download that item without logging in.
package files

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/settings"
	"yesnas/internal/steady"
)

const (
	key       = "files"
	source    = "Files"
	trashName = ".yesnas-trash"
	keepTrash = 30 * 24 * time.Hour
	linkLife  = 7 * 24 * time.Hour
	maxRecent = 60
)

type Place struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Free uint64 `json:"free"`
	Kind string `json:"kind"` // pool system home snap; network storage is smb sftp onedrive and so on
	Root string `json:"-"`    // where local storage is mounted, where usage counting starts; empty for others
	Kept bool   `json:"-"`    // the storage pool where a USB-stick system keeps itself
}

type Entry struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Items    int    `json:"items"`    // number of items in the folder, -1 if not counted
	Modified int64  `json:"modified"` // milliseconds
	Shared   bool   `json:"shared"`
	Starred  bool   `json:"starred"`
	Link     bool   `json:"link,omitempty"`    // has a share link the current user can stop
	Hidden   bool   `json:"hidden,omitempty"`  // a hidden file or a folder the system keeps, listed only when asked
	ID       string `json:"id,omitempty"`      // ID in the trash
	Deleted  int64  `json:"deleted,omitempty"` // deletion time
	At       string `json:"at,omitempty"`      // location in the trash
}

type trashed struct {
	By   string `json:"by,omitempty"` // who deleted it; empty for old records, visible only to administrators
	ID   string `json:"id"`
	From string `json:"from"` // original full path
	Root string `json:"root"` // the trash folder it is in
	At   int64  `json:"at"`
	Info *Entry `json:"info,omitempty"` // for cloud drives, recorded so listing does not need to ask the other side again
}

// at is the file's current location.
func (t trashed) at() string { return filepath.Join(t.Root, t.ID, filepath.Base(t.From)) }

type link struct {
	Token   string `json:"token"`
	Path    string `json:"path"`
	Expires int64  `json:"expires"`
	// who made it, checked again each time it is used; empty for old links, which leave out every personal folder
	By   string `json:"by,omitempty"`
	Real string `json:"real,omitempty"` // Path with links resolved when it was made; if that changes, the link stops working
}

type used struct {
	Path string `json:"path"`
	At   int64  `json:"at"`
	User string `json:"user,omitempty"` // one per person; empty for old records, counted as the administrator's
}

type star struct {
	Path string `json:"path"`
	User string `json:"user,omitempty"`
}

type doc struct {
	Starred []string  `json:"starred,omitempty"` // favorites formerly shared by everyone; moved to Stars after reading
	Stars   []star    `json:"stars"`
	Recent  []used    `json:"recent"`
	Trash   []trashed `json:"trash"`
	Links   []link    `json:"links"`
	Copying []string  `json:"copying,omitempty"` // temporary items being copied
}

// Shares describes the storages and shared folders.
type Shares interface {
	Places() []Place
	Shared() []Place
}

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type Service struct {
	Mail            func(ctx context.Context, path, to, note string) error // send a file by email
	Changed         func()                                                 // files changed
	Users           func() []string                                        // names of all users
	PersonalChanged func()                                                 // the personal folder location changed; shares must follow
	SystemDirs      func() []string                                        // folders the system keeps its own data in, such as the Docker folder
	// Account looks up a user for share links: whether enabled, the role and effective permissions; ok is false if there is no such user.
	// Wired by the app; until then a link only needs its creator to still exist, and leaves out others' personal folders.
	Account func(ctx context.Context, name string) (u auth.User, p auth.Perm, ok bool)
	// Lang is the language a user chose; empty if they didn't. It names their photos folder
	Lang func(ctx context.Context, name string) string

	store   *settings.Store
	shares  Shares
	rec     Recorder
	jobs    Jobs
	home    string
	exe     string // the folder this program is in
	thumbs  *thumbs
	up      *uploads
	lengths lengths

	mu       sync.Mutex // do not hold it while reading or writing files: a cloud drive may take a very long time to answer
	doc      doc
	personal personal
	leaving  string          // the old location while personal files are being moved from it in the background
	busy     map[string]bool // IDs in the trash being restored or deleted
}

func New(ctx context.Context, p *settings.Store, s Shares, r Recorder, j Jobs) (*Service, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	exe, _ := os.Executable()
	svc := &Service{store: p, shares: s, rec: r, jobs: j, home: home, exe: filepath.Dir(exe), thumbs: newThumbs(), lengths: lengths{slot: make(chan struct{}, 2)}, Changed: func() {}}
	svc.up = newUploads(p, j, func(ctx context.Context, path string) {
		svc.touch(ctx, path)
		svc.Changed()
	})
	svc.up.rec = r
	if err := svc.up.load(ctx); err != nil {
		return nil, err
	}
	if err := p.Load(ctx, personalKey, &svc.personal); err != nil {
		return nil, err
	}
	if err := p.Load(ctx, key, &svc.doc); err != nil {
		return nil, err
	}
	for _, x := range svc.doc.Starred {
		svc.doc.Stars = append(svc.doc.Stars, star{Path: x})
	}
	svc.doc.Starred = nil
	auth.PersonalDir, auth.PersonalBase = svc.personalDir, func(string) string { return svc.personalBase() }
	return svc, nil
}

// Run cleans up expired items and invalid links in the trash every hour.
func (s *Service) Run(ctx context.Context) error {
	go s.up.run(ctx)
	go s.sweep(slices.Clone(s.doc.Copying))
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Hour):
		}
		s.clean(ctx, time.Now())
	}
}

func (s *Service) clean(ctx context.Context, now time.Time) {
	s.mu.Lock()
	n := len(s.doc.Links)
	s.doc.Links = slices.DeleteFunc(s.doc.Links, func(l link) bool { return now.UnixMilli() > l.Expires })
	if len(s.doc.Links) != n {
		s.save(ctx)
	}
	list := slices.Clone(s.doc.Trash)
	s.mu.Unlock()
	for _, t := range list {
		// if the storage pool is not mounted, leave it for now and clean up after it is mounted
		if now.Sub(time.UnixMilli(t.At)) > keepTrash && exists(t.Root) {
			_, _ = s.purge(ctx, []string{t.ID})
		}
	}
}

/* —— Everything below marked "takes the lock first" must hold mu first —— */

// save takes the lock first.
func (s *Service) save(ctx context.Context) {
	if err := s.store.Save(context.WithoutCancel(ctx), key, s.doc); err != nil {
		slog.Error("save files state", "err", err)
	}
}

// drop permanently deletes one item in the trash.
func drop(t trashed) error {
	if filepath.Base(t.Root) != trashName || t.ID == "" || strings.ContainsAny(t.ID, "/.") {
		return errors.New("Invalid Trash record")
	}
	dir := filepath.Join(t.Root, t.ID)
	if t.Info != nil {
		return removeCloud(dir)
	}
	return removeAll(dir)
}

// removeAll adds write permission to read-only folders before deleting.
func removeAll(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return plain(os.RemoveAll(dir))
}

// touch records it as recently used.
func (s *Service) touch(ctx context.Context, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, who := time.Now().UnixMilli(), auth.Name(ctx)
	if i := slices.IndexFunc(s.doc.Recent, func(u used) bool { return u.User == who }); i >= 0 && s.doc.Recent[i].Path == path && now-s.doc.Recent[i].At < 60_000 {
		return
	}
	s.doc.Recent = slices.DeleteFunc(s.doc.Recent, func(u used) bool { return u.Path == path && u.User == who })
	s.doc.Recent = slices.Insert(s.doc.Recent, 0, used{path, now, who})
	// keep at most maxRecent entries per person
	n := map[string]int{}
	s.doc.Recent = slices.DeleteFunc(s.doc.Recent, func(u used) bool { n[u.User]++; return n[u.User] > maxRecent })
	s.save(ctx)
}

/* —— read —— */

func (s *Service) places() []Place {
	return append(s.shares.Places(), Place{Name: "Home", Path: s.home, Free: free(s.home), Kind: "home"})
}

type marks struct {
	shared, starred, linked map[string]bool
	clouds                  map[uint64]bool
}

func (s *Service) marks(ctx context.Context) marks {
	m := marks{map[string]bool{}, map[string]bool{}, map[string]bool{}, clouds()}
	for _, p := range s.shares.Shared() {
		m.shared[p.Path] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.doc.Stars {
		if mine(ctx, x.User) {
			m.starred[x.Path] = true
		}
	}
	now := time.Now().UnixMilli()
	for _, l := range s.doc.Links {
		if now < l.Expires && stoppable(ctx, l) {
			m.linked[l.Path] = true
		}
	}
	return m
}

func (m marks) entry(path string) (Entry, error) {
	st, err := os.Stat(path)
	if err != nil {
		return Entry{}, plain(err)
	}
	e := Entry{Path: path, Name: filepath.Base(path), Dir: st.IsDir(), Modified: st.ModTime().UnixMilli(), Shared: m.shared[path], Starred: m.starred[path], Link: m.linked[path]}
	if x, ok := st.Sys().(*syscall.Stat_t); e.Dir && ok && m.clouds[x.Dev] {
		e.Items = -1
	} else if e.Dir {
		e.Items = count(path)
	} else {
		e.Size = st.Size()
	}
	return e, nil
}

// countMax is how many items count reads at most, so a huge folder doesn't slow the list down; more than that returns countMax+1, shown as "10000+".
const countMax = 10000

func count(dir string) int {
	f, err := os.Open(dir)
	if err != nil {
		return 0
	}
	defer f.Close()
	names, _ := f.Readdirnames(countMax + 1)
	if len(names) > countMax {
		return countMax + 1
	}
	n := 0
	for _, x := range names {
		if !hidden(x) {
			n++
		}
	}
	return n
}

// bigDir is the item count above which a folder listing takes one of a few turns: each takes megabytes
// of memory while it is read and sent, so many at once could use up the memory.
const bigDir = 2000

var bigTurns = make(chan struct{}, 4)

// bigTurn waits for a turn if dir is big; done gives the turn back.
func bigTurn(ctx context.Context, dir string) (done func(), err error) {
	if count(dir) <= bigDir {
		return func() {}, nil
	}
	select {
	case bigTurns <- struct{}{}:
		return func() { <-bigTurns }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func hidden(name string) bool { return strings.HasPrefix(name, ".") || name == "lost+found" }

// systemHome is the folder on a pool that holds the saved system: accounts, settings and apps. Files never lists or changes it.
const systemHome = ".yesnas"

// inSystemHome reports whether path is the saved system folder or inside it.
func inSystemHome(path string) bool {
	return slices.Contains(strings.Split(filepath.Clean(path), "/"), systemHome)
}

// systemDirs are the folders the system keeps its own data in: the one holding everyone's personal folders, and the Docker folder.
// They are changed from settings, so Files hides them like hidden files.
func (s *Service) systemDirs() []string {
	dirs := []string{s.personalBase()}
	if s.SystemDirs != nil {
		dirs = append(dirs, s.SystemDirs()...)
	}
	for i, d := range dirs {
		if d != "" {
			dirs[i] = filepath.Clean(d)
		}
	}
	return dirs
}

// list reads dir. Hidden files and system folders are left out, or with all listed and marked hidden; the trash and lost+found are never listed.
func (s *Service) list(ctx context.Context, dir string, all bool) ([]Entry, error) {
	names, err := os.ReadDir(dir)
	if err != nil {
		return nil, plain(err)
	}
	sys := s.systemDirs()
	secret := func(name string) bool { return hidden(name) || slices.Contains(sys, filepath.Join(dir, name)) }
	names = slices.DeleteFunc(names, func(d fs.DirEntry) bool {
		n := d.Name()
		return n == trashName || n == "lost+found" || n == systemHome || !all && secret(n)
	})
	m := s.marks(ctx)
	read := func(d fs.DirEntry) (Entry, error) {
		e, err := m.entry(filepath.Join(dir, d.Name()))
		e.Hidden = secret(d.Name())
		return e, err
	}
	if steady.Holds(dir) {
		return soon(names, read), nil
	}
	out := []Entry{}
	for _, d := range names {
		if e, err := read(d); err == nil { // broken links are not shown
			out = append(out, e)
		}
	}
	return out, nil
}

// pick lists some paths, skipping those that no longer exist.
func (s *Service) pick(ctx context.Context, paths []string) []Entry {
	return soonPaths(paths, s.marks(ctx).entry)
}

// trash lists the trash: your own deletions; administrators see everything.
func (s *Service) trash(ctx context.Context) []Entry {
	s.mu.Lock()
	list := slices.DeleteFunc(slices.Clone(s.doc.Trash), func(t trashed) bool { return !auth.IsAdmin(ctx) && t.By != auth.Name(ctx) })
	s.mu.Unlock()
	net := clouds()
	var places []Place
	if slices.ContainsFunc(list, func(t trashed) bool { return t.Info != nil }) {
		places = s.places()
	}
	return soonAt(list, trashed.at, func(t trashed) (e Entry, err error) {
		if t.Info == nil {
			e, err = marks{clouds: net}.entry(t.at())
			if st, x := os.Stat(t.at()); err == nil && x == nil && net[st.Sys().(*syscall.Stat_t).Dev] {
				s.note(t.ID, e) // deleted earlier; was not recorded
			}
		} else if e = *t.Info; !slices.ContainsFunc(places, func(p Place) bool { return within(t.Root, p.Path) }) {
			err = fs.ErrNotExist // no connection
		}
		e.ID, e.Deleted, e.At, e.Path = t.ID, t.At, t.at(), t.From
		return e, err
	})
}

// note records the information of cloud drive items in the trash, saving it together with other changes.
func (s *Service) note(id string, e Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.doc.Trash, func(t trashed) bool { return t.ID == id }); i >= 0 {
		s.doc.Trash[i].Info = &e
	}
}

/* —— change —— */

// absolute checks the path sent by the web page.
func absolute(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return "", errors.New("Invalid path")
	}
	return filepath.Clean(path), nil
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "" || name == "." || name == "..":
		return "", errors.New("Name can't be empty")
	case strings.ContainsAny(name, "/\x00"):
		return "", errors.New("Name can't contain /")
	case len(name) > 240:
		return "", errors.New("Name is too long")
	case name == trashName:
		return "", errors.New("This name is reserved for the Trash")
	}
	return name, nil
}

// movable blocks locations that would cause problems if moved: storages, shared folders, the home directory and this program, and their parents.
func (s *Service) movable(path string) error {
	holds := func(p string) bool { return p == path || strings.HasPrefix(p, strings.TrimSuffix(path, "/")+"/") }
	for _, p := range s.shares.Shared() {
		if holds(p.Path) {
			return fmt.Errorf("\"%s\" is shared. Stop sharing it first.", p.Name)
		}
	}
	for _, p := range s.places() {
		if holds(p.Path) {
			return fmt.Errorf("Can't move or delete %s", p.Name)
		}
	}
	if holds(s.exe) || inSystemHome(path) {
		return errors.New("YesNAS itself is installed in this folder")
	}
	// the folder holding everyone's personal folders, and the folders the system keeps data in: deleting them by mistake breaks apps or accounts
	for _, d := range s.systemDirs() {
		if d != "" && holds(d) {
			return fmt.Errorf("The system uses %s. Change its location in Settings", filepath.Base(d))
		}
	}
	return nil
}

func (s *Service) mkdir(dir, name string) (string, error) {
	name, err := checkName(name)
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, name)
	return p, plain(os.Mkdir(p, 0o775))
}

// blank creates a new empty file.
func (s *Service) blank(ctx context.Context, dir, name string) (string, error) {
	name, err := checkName(name)
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, name)
	f, err := steady.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o664)
	if err != nil {
		return "", plain(err)
	}
	s.touch(ctx, p)
	return p, plain(f.Close())
}

func (s *Service) rename(ctx context.Context, path, name string) (string, error) {
	name, err := checkName(name)
	if err != nil {
		return "", err
	}
	if err := s.movable(path); err != nil {
		return "", err
	}
	to := filepath.Join(filepath.Dir(path), name)
	if to == path {
		return to, nil
	}
	if a, err := os.Lstat(to); err == nil {
		// on a case-insensitive file system, when only the case changes the two names are the same file
		if b, err := os.Lstat(path); err != nil || !os.SameFile(a, b) {
			return "", errors.New("An item with the same name already exists here")
		}
	}
	if err := os.Rename(path, to); err != nil {
		return "", plain(err)
	}
	s.follow(ctx, path, to)
	return to, nil
}

// follow makes favorites, recent items and share links follow after path is moved to to.
func (s *Service) follow(ctx context.Context, path, to string) {
	real, err := filepath.EvalSymlinks(to)
	if err != nil {
		real = to
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	follow := func(p string) string {
		if rest, ok := strings.CutPrefix(p, path); ok && (rest == "" || rest[0] == '/') {
			return to + rest
		}
		return p
	}
	for i := range s.doc.Stars {
		s.doc.Stars[i].Path = follow(s.doc.Stars[i].Path)
	}
	for i := range s.doc.Recent {
		s.doc.Recent[i].Path = follow(s.doc.Recent[i].Path)
	}
	for i, l := range s.doc.Links {
		if p := follow(l.Path); p != l.Path {
			s.doc.Links[i].Path, s.doc.Links[i].Real = p, real+strings.TrimPrefix(l.Path, path)
		}
	}
	s.save(ctx)
}

// remove moves to the trash and returns the ID, used for undo.
func (s *Service) remove(ctx context.Context, paths []string) (ids []string, err error) {
	saved := time.Now()
	defer func() {
		if len(ids) > 0 {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.save(ctx)
		}
	}()
	m := s.marks(ctx)
	for _, p := range paths {
		if err := s.movable(p); err != nil {
			return ids, err
		}
		root, err := bin(p)
		if err != nil {
			return ids, err
		}
		t := trashed{By: auth.Name(ctx), ID: newID(), From: p, Root: root, At: time.Now().UnixMilli()}
		if st, err := os.Lstat(p); err == nil && m.clouds[st.Sys().(*syscall.Stat_t).Dev] {
			if e, err := m.entry(p); err == nil {
				e.Shared, e.Starred = false, false
				t.Info = &e
			}
		}
		if err := os.MkdirAll(filepath.Dir(t.at()), 0o700); err != nil {
			return ids, plain(err)
		}
		if err := os.Rename(p, t.at()); err != nil {
			_ = os.Remove(filepath.Dir(t.at()))
			return ids, plain(err)
		}
		s.mu.Lock()
		s.doc.Trash = slices.Insert(s.doc.Trash, 0, t)
		if time.Since(saved) > time.Second { // if the power is cut halfway, it can still be found
			s.save(ctx)
			saved = time.Now()
		}
		s.mu.Unlock()
		ids = append(ids, t.ID)
	}
	return ids, nil
}

// settle runs f on each of ids in the trash and removes the record of those that succeed; stops on error.
func (s *Service) settle(ctx context.Context, ids []string, f func(trashed) error) (n int, err error) {
	s.mu.Lock()
	var list []trashed
	for _, t := range s.doc.Trash {
		if slices.Contains(ids, t.ID) && !s.busy[t.ID] {
			if s.busy == nil {
				s.busy = map[string]bool{}
			}
			s.busy[t.ID] = true
			list = append(list, t)
		}
	}
	s.mu.Unlock()
	done := map[string]bool{}
	for _, t := range list {
		if err = f(t); err != nil {
			break
		}
		done[t.ID] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range list {
		delete(s.busy, t.ID)
	}
	if len(done) > 0 {
		s.doc.Trash = slices.DeleteFunc(s.doc.Trash, func(t trashed) bool { return done[t.ID] })
		s.save(ctx)
	}
	return len(done), err
}

// bin is the trash that holds path: the topmost writable folder in the same file system, so deleting is just a rename with no copying.
func bin(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return "", plain(err)
	}
	dev, best := st.Sys().(*syscall.Stat_t).Dev, ""
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		d, err := os.Stat(dir)
		if err != nil || d.Sys().(*syscall.Stat_t).Dev != dev {
			break
		}
		// a temporary folder everyone can write to (/tmp) does not count: it is cleared on reboot
		if writable(dir) && d.Mode()&os.ModeSticky == 0 {
			best = dir
		}
		if dir == "/" {
			break
		}
	}
	if best == "" {
		return "", fmt.Errorf("You don't have permission to delete \"%s\"", filepath.Base(path))
	}
	root := filepath.Join(best, trashName)
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", plain(err)
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() {
		return "", fmt.Errorf("The Trash folder can't be used: %s", root)
	}
	return root, nil
}

func (s *Service) restore(ctx context.Context, ids []string) (int, error) {
	return s.settle(ctx, ids, func(t trashed) error {
		if err := os.MkdirAll(filepath.Dir(t.From), 0o775); err != nil {
			return plain(err)
		}
		if err := os.Rename(t.at(), vacant(t.From)); err != nil {
			return plain(err)
		}
		_ = os.Remove(filepath.Dir(t.at()))
		return nil
	})
}

func (s *Service) purge(ctx context.Context, ids []string) (int, error) {
	return s.settle(ctx, ids, drop)
}

func (s *Service) star(ctx context.Context, paths []string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	who := auth.Name(ctx)
	s.doc.Stars = slices.DeleteFunc(s.doc.Stars, func(x star) bool { return x.User == who && slices.Contains(paths, x.Path) })
	if on {
		for _, p := range paths {
			s.doc.Stars = append(s.doc.Stars, star{p, who})
		}
	}
	s.save(ctx)
}

func (s *Service) share(ctx context.Context, path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", plain(err)
	}
	if !st.Mode().IsRegular() && !st.IsDir() {
		return "", errors.New("This type of file can't be shared")
	}
	if st.IsDir() && slices.ContainsFunc(s.places(), func(p Place) bool {
		return p.Path == path || strings.HasPrefix(p.Path, strings.TrimSuffix(path, "/")+"/")
	}) {
		return "", errors.New("You can't share an entire storage location. Choose a folder inside it.")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", plain(err)
	}
	l := link{Token: strings.ToLower(rand.Text()), Path: path, Expires: time.Now().Add(linkLife).UnixMilli(), By: auth.Name(ctx), Real: real}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doc.Links = append(s.doc.Links, l)
	s.save(ctx)
	s.rec.Record(events.Info, source, fmt.Sprintf("Shared a link to %s, valid for 7 days", filepath.Base(path)))
	return l.Token, nil
}

func (s *Service) linked(token string) (link, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.doc.Links {
		if l.Token == token && time.Now().UnixMilli() < l.Expires {
			return l, true
		}
	}
	return link{}, false
}

// stoppable says the current user may stop the link: the person who made it, or an administrator.
func stoppable(ctx context.Context, l link) bool {
	return auth.IsAdmin(ctx) || l.By != "" && l.By == auth.Name(ctx)
}

// unshare stops the share link with token, or with no token all links to path, among those the current user may stop; returns how many stopped.
func (s *Service) unshare(ctx context.Context, token, path string) (int, error) {
	if token == "" && path == "" {
		return 0, errors.New("Invalid request")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var gone []string
	s.doc.Links = slices.DeleteFunc(s.doc.Links, func(l link) bool {
		hit := (token != "" && l.Token == token || token == "" && l.Path == path) && stoppable(ctx, l)
		if hit {
			gone = append(gone, l.Path)
		}
		return hit
	})
	if len(gone) == 0 { // someone else's links look the same as ones that are gone
		return 0, errLinkGone
	}
	s.save(ctx)
	s.rec.Record(events.Info, source, fmt.Sprintf("Stopped sharing the link to %s", filepath.Base(gone[0])))
	return len(gone), nil
}

var errLinkGone = errors.New("This link has expired")

// holder checks a share link again each time it is used, as the person who made it: the account must still exist and be enabled, and still be able to read the path.
// It returns what to leave out when the shared folder is packed: personal folders other than the creator's.
func (s *Service) holder(ctx context.Context, l link) (func(string) bool, error) {
	skip := others(s.personalBase(), l.By)
	if l.By == "" { // an old link that doesn't say who made it: every personal folder is left out
		if skip(l.Path) {
			return nil, errLinkGone
		}
		return skip, nil
	}
	if s.Account == nil {
		if s.Users == nil || !slices.Contains(s.Users(), l.By) || skip(l.Path) {
			return nil, errLinkGone
		}
		return skip, nil
	}
	u, p, ok := s.Account(ctx, l.By)
	if !ok || !u.On {
		return nil, errLinkGone
	}
	if u.Role == auth.Admin {
		return nil, nil
	}
	if p.Apps["files"] < auth.View || skip(l.Path) {
		return nil, errLinkGone
	}
	// the same folders auth gives a member on the web page: granted ones, their own personal folder and the shared folders they can use
	data := slices.Clone(p.Data)
	if d := s.personalDir(l.By); d != "" {
		data = append(data, auth.Folder{Path: d})
	}
	if auth.SharedDirs != nil {
		data = append(data, auth.SharedDirs(l.By)...)
	}
	if (auth.Perm{Data: data}).CanPath(l.Path, false) != nil {
		return nil, errLinkGone
	}
	return skip, nil
}

// intact says the shared item is still what was shared: not a link itself, and its real location hasn't changed.
func intact(l link) bool {
	st, err := os.Lstat(l.Path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	real, err := filepath.EvalSymlinks(l.Path)
	return err == nil && real == cmp.Or(l.Real, l.Path)
}

// receive writes content into dir; it writes a temporary file first, so no half-written file is left if interrupted. Adds a number on name conflicts.
func receive(dir, name string, body io.Reader) (string, error) {
	name, err := checkName(name)
	if err != nil {
		return "", err
	}
	tmp, err := steady.With(dir, func() (*os.File, error) { return os.CreateTemp(dir, ".yesnas-upload-*") })
	if err != nil {
		return "", plain(err)
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, body)
	if err = cmp.Or(err, tmp.Chmod(0o664), tmp.Close()); err != nil {
		tmp.Close()
		return "", plain(err)
	}
	return place(tmp.Name(), dir, name, false)
}

// place renames the written temporary file to its final name, adding a number on name conflicts; with replace, a file of that name is overwritten.
func place(tmp, dir, name string, replace bool) (string, error) {
	if to := filepath.Join(dir, name); replace {
		if st, err := os.Lstat(to); err == nil && st.Mode().IsRegular() {
			return to, plain(os.Rename(tmp, to))
		}
	}
	for {
		to := vacant(filepath.Join(dir, name))
		// hold the name with a hard link so a file that appears at the same moment is not overwritten; on unsupported file systems (exFAT and so on) just rename
		err := os.Link(tmp, to)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return to, plain(os.Rename(tmp, to))
		}
		_ = os.Remove(tmp)
		return to, nil
	}
}

/* —— tools —— */

// vacant adds a number on name conflicts: photo.jpg → photo 2.jpg.
func vacant(path string) string {
	ext := filepath.Ext(path)
	if st, err := os.Stat(path); err == nil && st.IsDir() || strings.TrimSuffix(filepath.Base(path), ext) == "" {
		ext = ""
	}
	base, out := strings.TrimSuffix(path, ext), path
	for i := 2; exists(out); i++ {
		out = base + " " + itoa(i) + ext
	}
	return out
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func writable(dir string) bool { return syscall.Access(dir, 2 /* W_OK */) == nil }

func free(dir string) uint64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return st.Bavail * uint64(st.Bsize)
}

// total is the capacity of the storage a folder is on; 0 when unknown.
func total(dir string) uint64 {
	var st syscall.Statfs_t
	if dir == "" || syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return st.Blocks * uint64(st.Bsize)
}

func newID() string { return strings.ToLower(rand.Text()[:12]) }

// plain puts common system errors in plain words.
func plain(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("The file or folder doesn't exist")
	case errors.Is(err, fs.ErrExist):
		return errors.New("An item with the same name already exists here")
	case errors.Is(err, fs.ErrPermission):
		return errors.New("You don't have permission")
	case errors.Is(err, syscall.ENOSPC):
		return errors.New("Not enough space")
	case errors.Is(err, syscall.EROFS):
		return errors.New("This location is read-only")
	case errors.Is(err, syscall.EBUSY):
		return errors.New("In use")
	}
	return err
}

// mine tells whether a record belongs to the current user: only their own count; records from before that did not note whose they were count as the administrator's.
func mine(ctx context.Context, user string) bool {
	if user == "" {
		return auth.IsAdmin(ctx)
	}
	return user == auth.Name(ctx)
}
