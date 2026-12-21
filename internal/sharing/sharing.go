// Package sharing manages users, user groups and shared folders; the actual effect is done by the root component (internal/shares).
package sharing

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"yesnas/internal/i18n"

	"golang.org/x/net/webdav"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/files"
	"yesnas/internal/settings"
	"yesnas/internal/shares"
	"yesnas/internal/storage"
)

const (
	key      = "sharing"
	everyone = "everyone" // built-in group: all users
	measure  = 6 * time.Hour
	source   = "Sharing"
	webDAV   = "WebDAV"
)

type Ace struct {
	Kind string `json:"kind"` // user group
	ID   string `json:"id"`
	Perm string `json:"perm"` // rw ro
}

type Group struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Desc    string  `json:"desc"`
	Members []int64 `json:"members"`
	// features usable by all group members, merged with their own permissions
	Perm auth.Perm `json:"perm"`
}

type Share struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Pool    string   `json:"pool"`
	Dir     string   `json:"dir"`
	Proto   []string `json:"proto"` // SMB NFS WebDAV
	Hosts   []string `json:"hosts"` // addresses allowed to access with NFS
	ACL     []Ace    `json:"acl"`
	Recycle bool     `json:"recycle"`
}

// doc is everything saved; a change copies the whole thing, checks it and applies it, and saves only on success.
type doc struct {
	Groups []Group `json:"groups"`
	Shares []Share `json:"shares"`

	Options shares.Options `json:"options"`
}

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type Layout interface{ Layout() *storage.Layout }

type Service struct {
	Personal func() string   // location of the level that holds personal folders; empty means unavailable
	System   func() []string // folders the system keeps its own data in, such as the Docker folder; hidden when browsing like dot folders
	store    *settings.Store
	login    *auth.Service
	disks    Layout
	rec      Recorder

	mu     sync.Mutex // one change at a time
	doc    doc
	state  sync.RWMutex // protects reads and writes of doc and sizes
	sizes  map[string]uint64
	wake   chan struct{}
	locks  webdav.LockSystem
	meter  *meter
	site   atomic.Value // the web page's address, so emails sent in the background carry the login link
	access atomic.Value // map[string][]auth.Folder: the shared folders each user can use
	// Outside is the address for opening the web page from the internet; users with remote access see it in the email
	Outside func() string
	// Inside is the address for opening the web page on the home network: LAN IP and port
	Inside func() string
	// Mail sends one email using the sender mailbox in the notification settings
	Mail func(ctx context.Context, to, title, html, text string, images map[string][]byte) error
	// Net is network storage where backups can be put; it can only be browsed and have folders created, not shared
	Net func() []Volume
	// Guests are the VMs that use shared folders over SMB
	Guests func() []Guest
}

// Guest is an account dedicated to a VM that can only access the folders assigned to it; it does not appear in the user and share lists.
type Guest struct {
	ID      int64
	Name    string
	Folders []GuestFolder
}

type GuestFolder struct {
	Name, Path string
	RO         bool
}

// guests adds the VM accounts and folders to spec; shares on unmounted storage pools are skipped, and the account is kept.
func (s *Service) guests(spec *shares.Spec) {
	if s.Guests == nil {
		return
	}
	for _, g := range s.Guests() {
		spec.Users = append(spec.Users, shares.User{ID: g.ID, Name: g.Name, On: true})
		for _, f := range g.Folders {
			v, dir, err := s.locate(f.Path)
			if err != nil {
				continue
			}
			x := shares.Share{Name: f.Name, Pool: v.Pool, Dir: dir, SMB: true, Write: []int64{g.ID}}
			if f.RO {
				x.Read, x.Write = x.Write, nil
			}
			spec.Shares = append(spec.Shares, x)
		}
	}
}

// Grant updates shares per Guests and sets the password of one account; with id 0 it only updates.
func (s *Service) Grant(ctx context.Context, id int64, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.apply(ctx, s.snapshot())
	if err == nil && id > 0 {
		_, err = helper(ctx, "password", shares.Request{User: id, Password: password})
	}
	return err
}

func New(ctx context.Context, p *settings.Store, l *auth.Service, d Layout, r Recorder) (*Service, error) {
	s := &Service{store: p, login: l, disks: d, rec: r, doc: doc{Groups: []Group{}, Shares: []Share{}}, sizes: map[string]uint64{}, wake: make(chan struct{}, 1), locks: webdav.NewMemLS(), meter: newMeter()}
	l.OnLogin, l.OnPassword = s.welcome, s.Grant
	l.PasswordChanged = func(id int64) { go s.sendAccount(id, mailSelf, "", "") }
	return s, errors.Join(p.Load(ctx, key, &s.doc), p.Load(ctx, trafficKey, &s.meter.hours))
}

func (s *Service) snapshot() doc {
	s.state.RLock()
	defer s.state.RUnlock()
	return s.doc.clone()
}

func (d doc) clone() doc {
	out := doc{slices.Clone(d.Groups), slices.Clone(d.Shares), d.Options}
	for i := range out.Groups {
		out.Groups[i].Members = slices.Clone(out.Groups[i].Members)
	}
	for i := range out.Shares {
		out.Shares[i].ACL = slices.Clone(out.Shares[i].ACL)
	}
	return out
}

/* -- root component -- */

func helper(ctx context.Context, action string, r shares.Request) (st shares.Status, err error) {
	if !storage.HelperReady(ctx) {
		return st, fmt.Errorf("The system helper isn't running or needs an update: %s", storage.SetupCommand())
	}
	body, err := json.Marshal(r)
	if err != nil {
		return st, err
	}
	err = storage.AskHelper(ctx, "shares/"+action, body, &st)
	return st, err
}

// apply makes d take effect and saves it; mu must be taken first.
func (s *Service) apply(ctx context.Context, d doc) error {
	users, err := s.login.Users(ctx)
	if err != nil {
		return err
	}
	d.tidy(users)
	spec := d.spec(users)
	s.personal(&spec, d, users)
	s.guests(&spec)
	if _, err := helper(ctx, "apply", shares.Request{Spec: &spec}); err != nil {
		return err
	}
	if err := s.store.Save(ctx, key, d); err != nil {
		return err
	}
	s.state.Lock()
	s.doc = d
	s.state.Unlock()
	s.noteAccess(d, spec)
	s.login.Forget() // group permissions may have changed
	return nil
}

// tidy removes users and groups that were deleted.
func (d *doc) tidy(users []auth.User) {
	gone := func(id int64) bool { return !slices.ContainsFunc(users, func(u auth.User) bool { return u.ID == id }) }
	for i := range d.Groups {
		d.Groups[i].Members = slices.DeleteFunc(d.Groups[i].Members, gone)
	}
	for i := range d.Shares {
		d.Shares[i].ACL = slices.DeleteFunc(d.Shares[i].ACL, func(a Ace) bool {
			if a.Kind == "user" {
				id, _ := strconv.ParseInt(a.ID, 10, 64)
				return gone(id)
			}
			return a.ID != everyone && !slices.ContainsFunc(d.Groups, func(g Group) bool { return g.ID == a.ID })
		})
	}
}

// sshFolders is the folders visible over SSH, which cannot be more than the web page grants for "Files":
//   - If "Files" is None, the folders are unusable and also invisible over SSH;
//   - SSH has only read-only and read-write, and read-write can delete, so read-write is given only when the folder is modifiable and "Files" can delete (full control),
//     and read-only when "Files" is edit-only (can change, cannot delete).
func sshFolders(p auth.Perm) []shares.Folder {
	level := p.Apps["files"]
	if level < auth.View {
		return nil
	}
	var out []shares.Folder
	for _, f := range p.Data {
		out = append(out, shares.Folder{Path: f.Path, Write: f.Write && level >= auth.Edit})
	}
	return out
}

// spec expands user groups into users. Administrators can always read and write; when permissions come from several places the highest wins.
func (d doc) spec(users []auth.User) shares.Spec {
	out := shares.Spec{Users: []shares.User{}, Shares: []shares.Share{}, Options: d.Options}
	for _, u := range users {
		p := u.Perm.Over(d.groupPerm(u.ID))
		folders := sshFolders(p)
		out.Users = append(out.Users, shares.User{ID: u.ID, Name: u.Name, On: u.On, Admin: u.Role == auth.Admin, SSH: p.SSH, Folders: folders})
	}
	for _, x := range d.Shares {
		perm := map[int64]string{}
		grant := func(id int64, p string) {
			if perm[id] != "rw" {
				perm[id] = p
			}
		}
		for _, u := range users {
			if u.Role == auth.Admin {
				grant(u.ID, "rw")
			}
			for _, a := range x.ACL {
				if a.Kind == "user" && a.ID == strconv.FormatInt(u.ID, 10) || a.Kind == "group" && d.in(a.ID, u.ID) {
					grant(u.ID, a.Perm)
				}
			}
		}
		y := shares.Share{Name: x.Name, Pool: x.Pool, Dir: x.Dir, SMB: slices.Contains(x.Proto, "SMB"), NFS: slices.Contains(x.Proto, "NFS"), Hosts: x.Hosts, Recycle: x.Recycle}
		for _, id := range slices.Sorted(maps.Keys(perm)) {
			if perm[id] == "rw" {
				y.Write = append(y.Write, id)
			} else {
				y.Read = append(y.Read, id)
			}
		}
		out.Shares = append(out.Shares, y)
	}
	return out
}

func (d doc) in(group string, user int64) bool {
	return group == everyone || slices.ContainsFunc(d.Groups, func(g Group) bool { return g.ID == group && slices.Contains(g.Members, user) })
}

// welcome syncs the password to the shares on a successful login: only then is the plaintext known. Those that already have a share password are left alone.
func (s *Service) welcome(id int64, password string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		if !storage.HelperReady(ctx) {
			return
		}
		err := s.apply(ctx, s.snapshot()) // the first time the system account must be created first
		if err == nil {
			_, err = helper(ctx, "password", shares.Request{User: id, Password: password, Keep: true})
		}
		if err != nil {
			slog.Warn("share password", "err", err)
		}
	}()
}

/* -- background -- */

// Run periodically counts the size of each share, at the lowest priority.
func (s *Service) Run(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.meterRun(ctx)
	}()
	defer func() { <-done }() // traffic must be saved before exiting
	select {                  // wait for drive info to be read first
	case <-ctx.Done():
		return nil
	case <-time.After(15 * time.Second):
	}
	s.sync(ctx)
	for {
		next := map[string]uint64{}
		for _, x := range s.snapshot().Shares {
			if p := s.path(x); p != "" {
				next[x.ID] = size(ctx, p)
			}
		}
		s.state.Lock()
		s.sizes = next
		s.state.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-time.After(measure):
		}
	}
}

// personal fills in the personal folder location: everyone (administrators too) has their own "My Files" in SMB, and others' are hidden in shares and SSH.
func (s *Service) personal(spec *shares.Spec, d doc, users []auth.User) {
	if s.Personal == nil {
		return
	}
	base := s.Personal()
	if base == "" {
		return
	}
	spec.Personal = base
	byID := map[int64]auth.User{}
	for _, x := range users {
		byID[x.ID] = x
	}
	for i, u := range spec.Users {
		if x, ok := byID[u.ID]; ok {
			spec.Users[i].Personal, spec.Users[i].PersonalWrite = d.personalOf(base, x)
		}
	}
}

// personalOf returns u's personal folder and whether they can write: administrators always; members depend on their "Files" permission; dir is empty when unusable
func (d doc) personalOf(base string, u auth.User) (dir string, write bool) {
	level := auth.Full
	if u.Role != auth.Admin {
		level = u.Perm.Over(d.groupPerm(u.ID)).Apps["files"]
	}
	if base == "" || level < auth.View || !auth.PlainName(u.Name) {
		return "", false
	}
	return filepath.Join(base, u.Name), level >= auth.Edit
}

// noteAccess records the shared folders each user can use; the web page's files also grant permissions by this
func (s *Service) noteAccess(d doc, spec shares.Spec) {
	names := map[int64]string{}
	for _, u := range spec.Users {
		names[u.ID] = u.Name
	}
	out := map[string][]auth.Folder{}
	// the first ones follow d.Shares; the VMs' own folders come after, for their accounts only
	for i, y := range spec.Shares[:min(len(spec.Shares), len(d.Shares))] {
		p := s.path(d.Shares[i])
		if p == "" {
			continue
		}
		for _, id := range y.Read {
			out[names[id]] = append(out[names[id]], auth.Folder{Path: p})
		}
		for _, id := range y.Write {
			out[names[id]] = append(out[names[id]], auth.Folder{Path: p, Write: true})
		}
	}
	s.access.Store(out)
}

// SharedDirs is the shared folders this user can use
func (s *Service) SharedDirs(name string) []auth.Folder {
	m, _ := s.access.Load().(map[string][]auth.Folder)
	return m[name]
}

// Resync regenerates the share and SSH configuration from the current settings.
func (s *Service) Resync() { go s.sync(context.Background()) }

// sync hands the settings to the system management component once at startup: settings added after a component upgrade (such as the folders visible over SSH) take effect right away too.
func (s *Service) sync(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !storage.HelperReady(ctx) {
		return
	}
	if err := s.apply(ctx, s.snapshot()); err != nil {
		slog.Error("sharing sync", "err", err)
	}
}

func size(ctx context.Context, dir string) uint64 {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "nice", "-n19", "ionice", "-c3", "du", "-sx", "--block-size=1", dir).Output()
	n, _, _ := strings.Cut(string(out), "\t")
	b, _ := strconv.ParseUint(n, 10, 64)
	return b
}

/* -- directories -- */

type Volume struct {
	Pool string `json:"pool"`
	Path string `json:"path"`
	Name string `json:"name"`
	Free uint64 `json:"free"`
	Kind string `json:"kind,omitempty"` // type of network storage; empty for local ones
	// ReadOnly is network storage mounted read-only
	ReadOnly bool `json:"-"`
}

// volumes is where shares can be placed: mounted storage pools, and finally the system drive.
func (s *Service) volumes() []Volume {
	out := []Volume{}
	l := s.disks.Layout()
	if l == nil {
		return out
	}
	system := Volume{Pool: shares.System, Path: shares.SystemRoot, Name: "System drive"}
	for _, p := range l.Pools {
		if p.System {
			system.Free = max(system.Free, p.Free)
		} else if p.Mount != "" {
			out = append(out, Volume{Pool: p.ID, Path: p.Mount, Name: p.Name, Free: p.Free})
		}
	}
	if shares.Live() {
		// the storage pool that keeps the system comes first, and is the default when choosing a location
		id := shares.Kept()
		slices.SortStableFunc(out, func(a, b Volume) int {
			switch {
			case a.Pool == id && b.Pool != id:
				return -1
			case b.Pool == id && a.Pool != id:
				return 1
			}
			return 0
		})
		return out
	}
	return append(out, system)
}

// KeptDir is the directory of the storage pool that keeps the system; empty when it is not a USB-stick system or nothing is kept.
func (s *Service) KeptDir() string {
	id := shares.Kept()
	for _, v := range s.volumes() {
		if id != "" && v.Pool == id {
			return v.Path
		}
	}
	return ""
}

// PoolDir is the first storage pool other than the system drive, where new apps go by default; empty when there is none.
func (s *Service) PoolDir() string {
	for _, v := range s.volumes() {
		if v.Pool != shares.System {
			return v.Path
		}
	}
	return ""
}

// Places is all storage, for file management.
func (s *Service) Places() []files.Place {
	out := []files.Place{}
	for _, v := range s.volumes() {
		root := v.Path
		if v.Pool == shares.System {
			root = "/"
		}
		out = append(out, files.Place{Name: v.Name, Path: v.Path, Free: v.Free, Root: root, Kept: v.Pool != shares.System && v.Pool == shares.Kept()})
	}
	return out
}

// Shared is the current location of all shared folders.
func (s *Service) Shared() []files.Place {
	out := []files.Place{}
	for _, x := range s.snapshot().Shares {
		if p := s.path(x); p != "" {
			out = append(out, files.Place{Name: x.Name, Path: p})
		}
	}
	return out
}

// Clone shares to with the same permissions as from; does nothing if from is not shared.
func (s *Service) Clone(ctx context.Context, from, to, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.snapshot().Shares {
		if s.path(x) == from {
			x.ID, x.Name, x.Proto = "", name, []string{"SMB"}
			if err := s.saveShare(ctx, x, to); err != nil {
				return fmt.Errorf("The folder was cloned, but couldn't be shared: %w", err)
			}
		}
	}
	return nil
}

// Volumes is all storage, for backups.
func (s *Service) Volumes() []Volume { return s.volumes() }

// locate turns a full path into a storage pool and the relative path inside it.
func (s *Service) locate(path string) (Volume, string, error) { return locate(path, s.volumes()) }

// browse can also find folders in network storage.
func (s *Service) browse(path string) (Volume, string, error) {
	v, dir, err := s.locate(path)
	if err != nil && s.Net != nil {
		v, dir, err = locate(path, s.Net())
	}
	return v, dir, err
}

func locate(path string, vols []Volume) (v Volume, dir string, err error) {
	path = filepath.Clean(path)
	for _, v := range vols {
		if path == v.Path {
			return v, "", nil
		}
		if rest, ok := strings.CutPrefix(path, v.Path+"/"); ok {
			return v, rest, nil
		}
	}
	return v, "", errors.New("Choose a folder in a storage pool")
}

// path is the current location of the share; empty when the storage pool is not mounted.
func (s *Service) path(x Share) string {
	if x.Pool == shares.Root {
		return "/" + x.Dir
	}
	for _, v := range s.volumes() {
		if v.Pool == x.Pool {
			return filepath.Join(v.Path, x.Dir)
		}
	}
	return ""
}

// inside is what is seen when choosing a folder; files are only used to tell whether it is this folder, at most maxFiles are listed.
// When choosing a file, ext is comma-separated extensions, and only those are listed.
type inside struct {
	Dirs   []string `json:"dirs"`
	Files  []string `json:"files"`
	More   int      `json:"more"`   // number of files not listed
	Hidden []string `json:"hidden"` // the folders in Dirs that are hidden: dot folders and system folders, listed only when asked
}

// secret lists the system folders, cleaned, that are hidden when browsing.
func (s *Service) secret() []string {
	var out []string
	if s.Personal != nil {
		out = append(out, s.Personal())
	}
	if s.System != nil {
		out = append(out, s.System()...)
	}
	for i, d := range out {
		if d != "" {
			out[i] = filepath.Clean(d)
		}
	}
	return out
}

const maxFiles = 300

func (s *Service) dirs(path, ext string, all bool) (inside, error) {
	out := inside{Dirs: []string{}, Files: []string{}, Hidden: []string{}}
	v, dir, err := s.browse(path)
	if err != nil {
		return out, err
	}
	root, err := os.OpenRoot(v.Path) // do not follow links to the outside
	if errors.Is(err, os.ErrNotExist) && v.Pool == shares.System {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer root.Close()
	f, err := root.Open(cmp.Or(dir, "."))
	if err != nil {
		return out, err
	}
	defer f.Close()
	list, err := f.ReadDir(-1)
	sys := s.secret()
	for _, e := range list {
		n := e.Name()
		hide := strings.HasPrefix(n, ".") || slices.Contains(shares.Decoys, n) || slices.Contains(sys, filepath.Join(v.Path, dir, n))
		switch {
		case n == "lost+found" || n == ".yesnas" || strings.HasPrefix(n, ".yesnas-"):
		case e.IsDir() && hide:
			if all {
				out.Dirs = append(out.Dirs, n)
				out.Hidden = append(out.Hidden, n)
			}
		case hide:
		case e.IsDir():
			out.Dirs = append(out.Dirs, n)
		case e.Type().IsRegular() && (ext == "" || slices.Contains(strings.Split(ext, ","), strings.ToLower(filepath.Ext(e.Name())))):
			out.Files = append(out.Files, e.Name())
		}
	}
	slices.Sort(out.Dirs)
	slices.Sort(out.Files)
	if n := len(out.Files) - maxFiles; n > 0 {
		out.Files, out.More = out.Files[:maxFiles], n
	}
	return out, err
}

/* -- changes -- */

func (s *Service) saveShare(ctx context.Context, x Share, path string) error {
	d := s.snapshot()
	for _, a := range x.ACL {
		if a.Perm != "rw" && a.Perm != "ro" || a.Kind != "user" && a.Kind != "group" {
			return errors.New("Invalid permissions")
		}
	}
	if len(x.Proto) == 0 || slices.ContainsFunc(x.Proto, func(p string) bool { return p != "SMB" && p != "NFS" && p != webDAV }) {
		return errors.New("Choose a protocol")
	}
	if !slices.Contains(x.Proto, "NFS") {
		x.Hosts = []string{}
	}
	for _, h := range x.Hosts {
		if err := shares.CheckHost(h); err != nil {
			return err
		}
	}
	i := slices.IndexFunc(d.Shares, func(o Share) bool { return o.ID == x.ID })
	if x.ID != "" && i < 0 {
		return errors.New("Shared folder not found. Refresh the page.")
	}
	if i >= 0 && (path == "" || filepath.Clean(path) == s.path(d.Shares[i])) { // folder unchanged; other things can still be changed when the storage pool is not mounted
		if d.Shares[i].Pool == shares.Root {
			if err := rootShare(ctx, d.Shares[i].Dir, false); err != nil {
				return err
			}
		}
		x.Pool, x.Dir = d.Shares[i].Pool, d.Shares[i].Dir
		d.Shares[i] = x
		return s.apply(ctx, d)
	}
	v, dir, err := s.locate(path)
	if err != nil && filepath.IsAbs(path) && filepath.Clean(path) != "/" {
		// outside the storage pools: a folder entered by its full path
		v, dir, err = Volume{Pool: shares.Root, Path: "/"}, strings.TrimPrefix(filepath.Clean(path), "/"), nil
		if err := rootShare(ctx, dir, true); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if dir == "" {
		if v.Pool == shares.System {
			return errors.New("Choose a folder on the system drive, not the whole drive")
		}
		if st, err := helper(ctx, "status", shares.Request{}); err != nil {
			return err
		} else if !st.Root {
			return fmt.Errorf("To share an entire storage pool, update the system helper first: %s", storage.SetupCommand())
		}
	}
	if k := slices.IndexFunc(d.Shares, func(o Share) bool { return o.ID != x.ID && o.Pool == v.Pool && o.Dir == dir }); k >= 0 {
		return fmt.Errorf("This folder is already shared as \"%s\"", d.Shares[k].Name)
	}
	x.Pool, x.Dir = v.Pool, dir
	if i >= 0 {
		d.Shares[i] = x
	} else {
		x.ID = newID()
		d.Shares = append(d.Shares, x)
	}
	return s.apply(ctx, d)
}

// rootShare checks a share of a folder outside the storage pools (dir is relative to /). Every share is reached as the YesNAS user, which can manage the whole system,
// so only administrators may share such folders, and not the system's own folders or those of YesNAS itself; exists also checks the folder on disk.
func rootShare(ctx context.Context, dir string, exists bool) error {
	if !auth.IsAdmin(ctx) {
		return errors.New("Only administrators can share folders outside the storage pools")
	}
	if !exists { // the folder is unchanged: a share made before these rules keeps working
		return nil
	}
	return shares.CheckRootFolder(dir, os.Getuid(), shares.Own(os.Getuid())...)
}

// saveGroup saves a user group and its permissions on each share (rw, ro, anything else is none).
// GroupPerm is the permission a user gets from the self-created groups they are in.
func (s *Service) GroupPerm(id int64) auth.Perm { return s.snapshot().groupPerm(id) }

func (d doc) groupPerm(id int64) auth.Perm {
	p := auth.Perm{}
	for _, g := range d.Groups {
		if slices.Contains(g.Members, id) {
			p = p.Merge(g.Perm)
		}
	}
	return p
}

func (s *Service) saveGroup(ctx context.Context, g Group, perms map[string]string) error {
	d := s.snapshot()
	g.Perm = g.Perm.Clean()
	if g.ID != everyone {
		g.Name, g.Desc = strings.TrimSpace(g.Name), strings.TrimSpace(g.Desc)
		if n := len([]rune(g.Name)); n == 0 || n > 20 || len(g.Desc) > 400 {
			return errors.New("Group names must be 1–20 characters")
		}
		if builtIn(g.Name) || slices.ContainsFunc(d.Groups, func(o Group) bool { return o.ID != g.ID && o.Name == g.Name }) { // names of built-in groups, in either language
			return errors.New("A group with this name already exists")
		}
		i := slices.IndexFunc(d.Groups, func(o Group) bool { return o.ID == g.ID })
		switch {
		case g.ID == "":
			g.ID = newID()
			d.Groups = append(d.Groups, g)
		case i < 0:
			return errors.New("Group not found. Refresh the page.")
		default:
			d.Groups[i] = g
		}
	}
	d.grant("group", g.ID, perms)
	return s.apply(ctx, d)
}

// grant changes a user's or group's permissions on each shared folder; shares not in perms are left alone, and empty or none means no permission.
func (d *doc) grant(kind, id string, perms map[string]string) {
	for i := range d.Shares {
		x := &d.Shares[i]
		p, given := perms[x.ID]
		if !given {
			continue
		}
		at := slices.IndexFunc(x.ACL, func(a Ace) bool { return a.Kind == kind && a.ID == id })
		switch {
		case p != "rw" && p != "ro":
			if at >= 0 {
				x.ACL = slices.Delete(x.ACL, at, at+1)
			}
		case at >= 0:
			x.ACL[at].Perm = p
		default:
			x.ACL = append(x.ACL, Ace{kind, id, p})
		}
	}
}

func (d *doc) setGroups(user int64, ids []string) {
	for i := range d.Groups {
		g := &d.Groups[i]
		g.Members = slices.DeleteFunc(g.Members, func(m int64) bool { return m == user })
		if slices.Contains(ids, g.ID) {
			g.Members = append(g.Members, user)
		}
	}
}

func newID() string { return strings.ToLower(rand.Text()[:10]) }

// Audit switches ransomware protection: it records who renamed and deleted files in shares and places decoy files in each share. It is reapplied even if already so, to put back deleted decoys.
func (s *Service) Audit(ctx context.Context, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.snapshot()
	d.Options.Audit = on
	return s.apply(ctx, d)
}

// GroupsOf returns the self-created user groups a user is in, ID to name.
func (s *Service) GroupsOf(id int64) map[string]string {
	out := map[string]string{}
	for _, g := range s.snapshot().Groups {
		if slices.Contains(g.Members, id) {
			out[g.ID] = g.Name
		}
	}
	return out
}

// builtIn says whether name is taken by a built-in group, in English or Chinese.
func builtIn(name string) bool {
	for _, g := range []string{"All users", "Admin"} {
		if name == g || name == i18n.T(i18n.Zh, g) {
			return true
		}
	}
	return false
}
