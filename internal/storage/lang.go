package storage

import (
	"regexp"
	"slices"
	"strings"

	"yesnas/internal/i18n"
)

// Drives, storage pools and mounts in pushes and API replies are translated to the viewer's language. The pool level (single drive etc.) is compared by the web page and is not translated.

// defaultName is a name the system gave (system drive, encrypted partition, EXT4 partition); names the user chose are not translated
func defaultName(name string) bool {
	return name == "System drive" || name == "Encrypted partition" || strings.HasSuffix(name, " partition")
}

// systemPool is the label of the pool made when installing, with the number added when the name was taken: System drive, System drive 2.
// Earlier versions wrote it in Chinese (written here as code points, so the source stays English).
var systemPool = regexp.MustCompile(`^(System drive|System Drive|\x{7cfb}\x{7edf}\x{76d8})( \d+)?$`)

// PoolName shows a system-given pool name in lang; names the user chose stay as they are.
func PoolName(lang, name string) string {
	if m := systemPool.FindStringSubmatch(name); m != nil {
		return i18n.T(lang, "System drive") + m[2]
	}
	if lang == i18n.Zh && defaultName(name) {
		return i18n.T(lang, name)
	}
	return name
}

// LayoutIn translates the human-readable text in l to lang: what is being done, reasons, drive warnings and existing contents, and system-given storage pool names.
func LayoutIn(lang string, l Layout) Layout {
	l.Pools = slices.Clone(l.Pools)
	for i := range l.Pools {
		l.Pools[i].Name = PoolName(lang, l.Pools[i].Name)
	}
	if lang != i18n.Zh {
		return l
	}
	l.Disks = slices.Clone(l.Disks)
	for i := range l.Pools {
		p := &l.Pools[i]
		p.Doing, p.Why = i18n.T(lang, p.Doing), i18n.T(lang, p.Why)
	}
	for i := range l.Disks {
		d := &l.Disks[i]
		if d.Smart != nil {
			s := *d.Smart
			s.Warn = i18n.T(lang, s.Warn)
			d.Smart = &s
		}
		if d.Old != nil {
			o := *d.Old
			o.What = i18n.T(lang, o.What)
			d.Old = &o
		}
	}
	return l
}

// VolumesIn translates system-given mount names (system drive etc.) to lang
func VolumesIn(lang string, list []Volume) []Volume {
	list = slices.Clone(list)
	for i := range list {
		list[i].Name = PoolName(lang, list[i].Name)
	}
	return list
}
