package backup

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"yesnas/internal/sharing"
)

// Backups are laid out like this: original storage / time / content. When a job's content comes from several places, each place gets a folder with the same time.

// from decides which folder each item goes in; what is already in old is unchanged, so incremental backups can continue even after a storage is renamed.
func from(srcs []string, old map[string]string, places []sharing.Volume) map[string]string {
	out := maps.Clone(old)
	if out == nil {
		out = map[string]string{}
	}
	for _, p := range srcs {
		if out[p] != "" {
			continue
		}
		name := "YesNAS"
		if v := volumeOf(p, places); p != Sys && v != nil {
			name = v.Name
		}
		out[p] = clean(name, "Storage")
	}
	return out
}

// clean makes name usable as a folder name on any storage, some of which can't take these characters or a name ending in a dot or space; or when nothing is left.
func clean(name, or string) string {
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r <= ' ' || strings.ContainsRune(`\/:*?"<>|`, r) }), " ")
	return cmp.Or(strings.Trim(name, " ."), or)
}

// items decides the folder each item has in a version, keeping the names in old so incremental backups go on:
// the storage's name for a whole storage, clearer than where it happens to be mounted, otherwise the folder's own name.
func items(srcs []string, old map[string]string, places []sharing.Volume) map[string]string {
	out := map[string]string{}
	taken := func(n string) bool { return slices.Contains(slices.Collect(maps.Values(out)), n) }
	for _, p := range srcs {
		if n := old[p]; n != "" && !taken(n) {
			out[p] = n
		}
	}
	for _, p := range srcs {
		if out[p] != "" {
			continue
		}
		base := filepath.Base(p)
		if p == Sys {
			base = "System settings"
		} else if v := volumeOf(p, places); v != nil && filepath.Clean(v.Path) == p {
			base = clean(v.Name, base)
		}
		n := base
		for i := 2; taken(n); i++ {
			n = base + " " + strconv.Itoa(i)
		}
		out[p] = n
	}
	return out
}

// names are the folders the items have inside a version: none when the job backs up its one item straight into the version,
// the names kept in Items, or for jobs made before those were kept, each folder's own name.
func (j Job) names() []string {
	switch {
	case j.Flat && len(j.Srcs) == 1:
		return []string{""}
	case j.Items == nil:
		return unique(j.Srcs)
	}
	out := make([]string, len(j.Srcs))
	for i, p := range j.Srcs {
		out[i] = cmp.Or(j.Items[p], filepath.Base(p))
	}
	return out
}

// roots are the folders in root that have held versions of this job.
func (j Job) roots(root string) []string {
	out := []string{root}
	if j.tag() != "" {
		for _, n := range slices.Compact(slices.Sorted(maps.Values(j.From))) {
			out = append(out, filepath.Join(root, n))
		}
	}
	return out
}

// versions are the versions of this job already in root, newest first.
func (j Job) versions(root string) []int64 {
	out := []int64{}
	for _, r := range j.roots(root) {
		out = append(out, versions(r, j.tag())...)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	slices.Reverse(out)
	return out
}

// locate finds name in version ver; empty if there is none.
func (j Job) locate(root string, ver int64, name string) string {
	for _, r := range j.roots(root) {
		dir := filepath.Join(r, folder(ver)+suffix(j.tag()))
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil && owned(dir, j.tag()) {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

// remote is where item i is in the cloud drive's latest.
func (j Job) remote(i int, name string) string {
	if j.tag() == "" {
		return name
	}
	return path.Join(j.From[j.Srcs[i]], name)
}

// part is content from the same storage.
type part struct {
	root, work string
	last       string // which version it was modified from during a mirror
	srcs       []int
}

func (j Job) parts(root string) []*part {
	out := []*part{}
	for i, p := range j.Srcs {
		at, work := filepath.Join(root, j.From[p]), j.workName() // reuse after an interruption next time
		if j.tag() == "" {
			at, work = root, "partial"
		}
		k := slices.IndexFunc(out, func(x *part) bool { return x.root == at })
		if k < 0 {
			k = len(out)
			out = append(out, &part{root: at, work: filepath.Join(at, work)})
		}
		out[k].srcs = append(out[k].srcs, i)
	}
	return out
}

func partOf(list []*part, i int) *part {
	return list[slices.IndexFunc(list, func(p *part) bool { return slices.Contains(p.srcs, i) })]
}

/* —— content in network storage —— */

func device(p string) uint64 {
	var st unix.Stat_t
	if unix.Stat(p, &st) != nil {
		return 0
	}
	return uint64(st.Dev)
}

// mounted checks whether the network storage is really mounted right now; if not, there is just an empty folder.
func mounted(p string) bool {
	d := device(p)
	return d != 0 && d != device(filepath.Dir(p))
}

// reach checks whether p in network storage v can be backed up to dests: the same server and the same account may be mounted twice,
// and from the paths you can't tell that the backup is being put inside the backup content.
func (s *Service) reach(v *sharing.Volume, p string, dests []Dest) error {
	if !mounted(v.Path) {
		return errors.New(v.Name + " isn't connected")
	}
	if s.Where == nil {
		return nil
	}
	server, dir, self := s.Where(v.Pool)
	if self {
		return errors.New(v.Name + " is this NAS. Choose a folder in a storage pool instead.")
	}
	src := path.Join("/", dir, strings.TrimPrefix(p, v.Path))
	places := s.places()
	for _, d := range dests {
		if o := byID(d.Vol, places); o == nil || o.Kind != v.Kind {
			continue
		}
		if at, dir, _ := s.Where(d.Vol); at == server && inside(strings.ToLower(path.Join("/", dir, d.Dir)), strings.ToLower(src)) {
			return errors.New("A backup can't be stored inside the folders it backs up")
		}
	}
	return nil
}
