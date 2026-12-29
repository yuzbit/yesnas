package auth

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
)

// The levels of feature permission; each level includes the previous one.
const (
	None = 0
	View = 1 // view only
	Edit = 2 // can change but not delete
	Full = 3 // includes irreversible operations such as delete and format
)

var yes = true

// Features are the features on the top bar that can be authorized separately. The terminal operates the system directly, so it is only usable or not; the overview is view-only.
var Features = []string{"home", "files", "photos", "downloads", "storage", "apps", "vm", "terminal", "system"}

// AppFeatures are the embedded apps (see webapps) that are authorized like a feature, by their ID. They are only usable or not:
// everyone has their own photos and downloads in them.
var AppFeatures = []string{"photos", "downloads"}

// MayApp says someone with these permissions may use an embedded app; the ones admins add themselves are for everyone.
func MayApp(role string, perm Perm, id string) bool {
	return role == Admin || !slices.Contains(AppFeatures, id) || perm.Apps[id] > None
}

// Perm is the permissions of a user or user group: the level for each feature, whether SSH login is allowed, and whether the web page can be used from the internet.
type Perm struct {
	Apps   map[string]int `json:"apps"`
	SSH    bool           `json:"ssh"`
	Remote bool           `json:"remote"`
	// folders that can be browsed in files, including everything inside
	Data []Folder `json:"data"`
}

// Folder is a folder that can be browsed; Write means it can be modified, otherwise view only.
type Folder struct {
	Path  string `json:"path"`
	Write bool   `json:"write"`
}

// Clean removes unknown features and limits levels to the valid range.
func (p Perm) Clean() Perm {
	out := Perm{Apps: map[string]int{}, SSH: p.SSH, Remote: p.Remote, Data: []Folder{}}
	for _, f := range p.Data {
		out.Data = addFolder(out.Data, f)
	}
	for _, f := range Features {
		v := level(f, p.Apps[f])
		if v > None {
			out.Apps[f] = v
		}
	}
	return out
}

// level limits the level to the levels this feature has.
func level(f string, v int) int {
	v = min(max(v, None), Full)
	switch {
	case (f == "terminal" || slices.Contains(AppFeatures, f)) && v > None:
		return Full
	case f == "home":
		return min(v, View)
	case v == Edit:
		// only read-only and read-write, like SSH: if you can change it you can delete it. The old "Modify" counts as read-write
		return Full
	}
	return v
}

// Merge combines two sets of permissions, taking the higher for each item.
func (p Perm) Merge(q Perm) Perm {
	out := p.Clean()
	for f, v := range q.Clean().Apps {
		out.Apps[f] = max(out.Apps[f], v)
	}
	for _, f := range q.Clean().Data {
		out.Data = addFolder(out.Data, f)
	}
	out.SSH = out.SSH || q.SSH
	out.Remote = out.Remote || q.Remote
	return out
}

// Own is the user's own permission settings. Items not set follow the user's groups; items that are set take the user's value, which may be higher or lower than the group's.
type Own struct {
	Apps   map[string]int `json:"apps,omitempty"` // individually set features; 0 means individually set to none
	SSH    *bool          `json:"ssh,omitempty"`
	Remote *bool          `json:"remote,omitempty"`
	Data   *[]Folder      `json:"data,omitempty"` // individually set folders, replacing the group's as a whole
}

// Clean removes unknown features and limits levels to the valid range.
func (o Own) Clean() Own {
	out := Own{Apps: map[string]int{}, SSH: o.SSH, Remote: o.Remote}
	for _, f := range Features {
		v, ok := o.Apps[f]
		if !ok {
			continue
		}
		out.Apps[f] = level(f, v)
	}
	if o.Data != nil {
		list := []Folder{}
		for _, f := range *o.Data {
			list = addFolder(list, f)
		}
		out.Data = &list
	}
	return out
}

// Over lays the user's settings over the group's permissions.
func (o Own) Over(g Perm) Perm {
	o, out := o.Clean(), g.Clean()
	for f, v := range o.Apps {
		if v > None {
			out.Apps[f] = v
		} else {
			delete(out.Apps, f)
		}
	}
	if o.SSH != nil {
		out.SSH = *o.SSH
	}
	if o.Remote != nil {
		out.Remote = *o.Remote
	}
	if o.Data != nil {
		out.Data = *o.Data
	}
	return out
}

// Web says the web page can be logged into: at least one feature is usable.
func (p Perm) Web() bool { return len(p.Clean().Apps) > 0 }

// Effective is the user's actual permissions: an admin can use all features, SSH and internet login follow the settings; a member gets their groups' permissions, adjusted by their own individual settings.
func (s *Service) Effective(id int64, role string, own Own) Perm {
	g := Perm{}
	if s.GroupPerm != nil {
		g = s.GroupPerm(id)
	}
	p := own.Over(g)
	// folders only decide which ones are visible; whether they can be changed follows the level of the "Files" feature
	data := make([]Folder, len(p.Data))
	for i, f := range p.Data {
		data[i] = Folder{Path: f.Path, Write: p.Apps["files"] >= Edit}
	}
	p.Data = data
	if role == Admin {
		for _, f := range Features {
			p.Apps[f] = Full
		}
	}
	return p
}

// which feature the first segment of the endpoint path belongs to; paths not in the table are usable only by admins.
var areas = map[string]string{
	"files": "files", "uploads": "files", "search": "files", "dirs": "files",
	"pools": "storage", "space": "storage", "snaps": "storage", "mounts": "storage", "shares": "storage", "backups": "storage",
	"containers": "apps", "docker": "apps", "images": "apps", "compose": "apps", "projects": "apps", "apps": "apps",
	"vms":      "vm",
	"terminal": "terminal",
	"tasks":    "system", "events": "system", "system": "system", "security": "system", "notify": "system", "remote": "system", "services": "system",
}

// visible to everyone after login: status and icons on the overview
var public = map[string]bool{"host": true, "metrics": true, "stream": true, "icon": true, "volumes": true, "webapps": true}

// when the last path segment is one of these, it counts as delete
var deleting = map[string]bool{"delete": true, "remove": true, "prune": true, "purge": true, "trash": true, "format": true, "wipe": true, "unsnap": true, "disk-remove": true, "nic-remove": true, "folder-remove": true, "reboot": true, "shutdown": true, "retention": true}

// need returns which level of which feature this request needs; an empty feature means only admins can use it.
func need(r *http.Request) (area string, level int, ok bool) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/"), "/")
	first, last := parts[0], parts[len(parts)-1]
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if public[first] && read || first == "sharing" && read {
		return "", None, true
	}
	// copying a folder into an embedded app only reads it; which folders is checked there
	if first == "webapps" && len(parts) == 3 && last == "import" && r.Method == http.MethodPost {
		return "files", View, true
	}
	// one's own photo folders in an embedded app; which folders is checked when one is added
	if first == "webapps" && len(parts) > 3 && parts[2] == "api" && parts[3] == "sources" {
		return "", None, true
	}
	// everyone's browser reports the errors it runs into, and everyone can send feedback
	if first == "feedback" {
		return "", None, true
	}
	// searching is for everyone who can see files; the recognition service, its token included, is for admins
	if first == "search" && len(parts) > 1 && parts[1] == "ai" {
		return "", 0, false
	}
	// which category a document is in is only one person's view of it
	if first == "search" && (last == "sorted" || last == "read") {
		return "files", View, true
	}
	area = areas[first]
	switch {
	case area == "":
		return "", 0, false
	case read:
		level = View
	case r.Method == http.MethodDelete || deleting[last]:
		level = Full
	default:
		level = Edit
	}
	if area == "terminal" {
		level = Full
	}
	return area, level, true
}

// allow checks whether a logged-in user may make this request, and returns the reason if not.
// display names of the features, same as under "Features" on the web page
var areaName = map[string]string{"home": "Overview", "files": "Files", "photos": "Photos", "downloads": "Downloads", "storage": "Storage", "apps": "Apps", "vm": "Virtual machines", "terminal": "Terminal", "system": "System"}

func (s *Service) allow(r *http.Request, got session) string {
	if msg := s.far(r, got); msg != "" {
		return msg
	}
	if got.role == Admin {
		return ""
	}
	// the profile page shows one's own activity log
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" && r.URL.Query().Get("actor") == got.name {
		return ""
	}
	// everything about one embedded app needs that app
	if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/webapps/"); ok {
		if id, _, _ := strings.Cut(rest, "/"); !MayApp(got.role, got.perm, id) {
			return "You don't have access to this feature. Ask an admin to grant it"
		}
	}
	area, level, ok := need(r)
	switch {
	case !ok:
		return "Only admins can do this"
	case area == "":
		return ""
	case got.perm.Apps[area] >= level:
		return ""
	case got.perm.Apps[area] == None:
		return "You don't have access to this feature. Ask an admin to grant it"
	case level == Full:
		return fmt.Sprintf("You can't delete in %s. Ask an admin to grant access", areaName[area])
	default:
		return fmt.Sprintf("You have view-only access to %s. Ask an admin for edit access", areaName[area])
	}
}

// far is the reason a user may not be here from the internet, empty if they may.
func (s *Service) far(r *http.Request, got session) string {
	if !got.perm.Remote && !inside(r.Context(), visitor(r)) {
		return "This account can't be used from the internet. Open YesNAS on your local network"
	}
	return ""
}

// web says the user can use the web page.
func (got session) web() bool { return got.name != "" && (got.role == Admin || got.perm.Web()) }

// sharesOnly says the user has no access to "Files", so of the files they can only use the shared folders.
func (got session) sharesOnly() bool {
	return got.name != "" && got.role != Admin && got.perm.Apps["files"] == None
}

// sharesCall says the request is one a member without "Files" may make, for the shared folders: the same things as over SMB, plus finding and favorites.
// Share links and email are left out: they pass files on to people outside. Where it may reach is checked by path, see sharesScope.
func sharesCall(r *http.Request) bool {
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v1/")
	if !ok {
		return false
	}
	first, rest, _ := strings.Cut(path, "/")
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch first {
	case "files":
		if read {
			return rest != "personal"
		}
		return r.Method == http.MethodPost && slices.Contains([]string{"mkdir", "rename", "copy", "move", "trash", "restore", "purge", "star"}, rest)
	case "uploads":
		return true
	case "search":
		return read && (rest == "" || rest == "ask")
	}
	return false
}

// Topics returns which live messages this request may receive.
func (s *Service) Topics(r *http.Request) func(topic string) bool {
	got, err := s.session(r)
	if err != nil || got.role == Admin {
		// "topic@username" is the copy for people who can't see everything
		return func(topic string) bool { return !strings.Contains(topic, "@") }
	}
	return got.topics()
}

// topics is which live messages a member may receive
func (got session) topics() func(topic string) bool {
	by := map[string]string{"containers": "apps", "usage": "apps", "deploys": "apps", "disks": "storage", "backups": "storage", "vms": "vm", "events": "system", "tasks": "system"}
	// the storage and backup state on the overview; whoever can see the overview receives it, view only.
	// Containers and virtual machines are not included: they need access to Apps and Virtual machines
	home := map[string]bool{"disks": true, "backups": true}
	full := func(topic string) bool {
		area, ok := by[topic]
		return !ok || got.perm.Apps[area] > None || home[topic] && got.perm.Apps["home"] > None
	}
	return func(topic string) bool {
		// those who can't see all tasks receive only the ones they started
		if base, name, ok := strings.Cut(topic, "@"); ok {
			return name == got.name && !full(base)
		}
		return full(topic)
	}
}

// visitor is the device visiting the web page; when passing through the local reverse proxy, it uses the address the proxy forwards.
func visitor(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	// a proxy on this machine or in a container appends the real peer last; earlier entries come from the client and can be forged
	if a := net.ParseIP(ip); a != nil && (a.IsLoopback() || a.IsPrivate()) {
		if l := strings.Split(r.Header.Get("X-Forwarded-For"), ","); net.ParseIP(strings.TrimSpace(l[len(l)-1])) != nil {
			return strings.TrimSpace(l[len(l)-1])
		}
	}
	return ip
}

// addFolder adds a folder; if it already exists, the higher permission wins.
func addFolder(list []Folder, f Folder) []Folder {
	if !filepath.IsAbs(f.Path) || strings.ContainsRune(f.Path, 0) {
		return list
	}
	f.Path = filepath.Clean(f.Path)
	for i := range list {
		if list[i].Path == f.Path {
			list[i].Write = list[i].Write || f.Write
			return list
		}
	}
	return append(list, f)
}

// CanPath checks whether the path can be read or written: it must be inside a browsable folder, and writing also requires that folder to be modifiable.
func (p Perm) CanPath(path string, write bool) error {
	real := resolve(path)
	found := false
	for _, f := range p.Data {
		root := resolve(f.Path)
		if real != root && !strings.HasPrefix(real, strings.TrimSuffix(root, "/")+"/") {
			continue
		}
		if f.Write || !write {
			return nil
		}
		found = true
	}
	if found {
		return errors.New("You have view-only access to Files. Ask an admin for edit access")
	}
	return errors.New("You don't have access to this location. Ask an admin to grant it")
}

// Resolve is the real path after resolving links; for one that doesn't exist yet, look at the folder it is in.
func Resolve(p string) string { return resolve(p) }

// resolve is the real path after resolving links; for one that doesn't exist yet, look at the folder it is in.
func resolve(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if dir := filepath.Dir(p); dir != p {
		return filepath.Join(resolve(dir), filepath.Base(p))
	}
	return p
}
