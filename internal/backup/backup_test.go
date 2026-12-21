package backup

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/i18n"
	"yesnas/internal/sharing"
	"yesnas/internal/sys"
)

type fakeVols []sharing.Volume

func (f *fakeVols) Volumes() []sharing.Volume { return *f }

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o644)); err != nil {
		t.Fatal(err)
	}
}

func read(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "-"
	}
	return string(b)
}

func TestCopy(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	vols := &fakeVols{{Pool: "a", Path: a}, {Pool: "b", Path: b}}
	s := &Service{vols: vols}
	src, root := filepath.Join(a, "Photos"), filepath.Join(b, "Backup", "x-1")
	write(t, src+"/same", "same")
	write(t, src+"/edit", "one")
	j := Job{ID: "1", Folder: "x-1", Srcs: []string{src}, Mode: "inc", Versions: 2}
	d := Dest{Vol: "b", Dir: "Backup"}
	run := func() []int64 {
		t.Helper()
		r, err := s.copyTo(context.Background(), j, d, func(float64, int64) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Log(r.note, r.size)
		if n := uint64(len(read(src+"/same")) + len(read(src+"/edit"))); read(src+"/same") != "-" && r.size != n {
			t.Error("size", r.size, n)
		}
		return r.vers
	}
	run()
	write(t, src+"/edit", "three")
	v := run()
	if len(v) != 2 {
		t.Fatal(v)
	}
	at := func(i int, f string) string { return filepath.Join(root, folder(v[i]), "Photos", f) }
	if read(at(0, "edit")) != "three" || read(at(1, "edit")) != "one" {
		t.Error("old version changed")
	}
	x, _ := os.Stat(at(0, "same"))
	y, _ := os.Stat(at(1, "same"))
	if !os.SameFile(x, y) {
		t.Error("unchanged file copied again")
	}
	os.Remove(src + "/same")
	if v = run(); len(v) != 2 || read(at(0, "same")) != "-" || read(at(1, "same")) != "same" {
		t.Error("third version", v)
	}
	// when storage isn't mounted, existing backups must not be touched
	*vols = fakeVols{{Pool: "b", Path: b}}
	j.Mode = "mirror"
	if _, err := s.copyTo(context.Background(), j, d, func(float64, int64) {}); err == nil || read(at(0, "edit")) != "three" {
		t.Error("ran without source", err)
	}
	*vols = fakeVols{{Pool: "a", Path: a}, {Pool: "b", Path: b}}
	if v = run(); len(v) != 1 || read(at(0, "edit")) != "three" {
		t.Error("mirror", v)
	}
}

func TestRuns(t *testing.T) {
	s := &Service{list: []*Job{{ID: "1"}}}
	for i := range int64(keepRuns + 5) {
		s.record("1", Run{Time: i})
	}
	if r := s.list[0].Runs; len(r) != keepRuns || r[0].Time != keepRuns+4 {
		t.Error(len(r), r[0])
	}
	if summary("Incremental", 0) != "No new content" || summary("Full", 0) != "Full 0 B" {
		t.Error("summary")
	}
}

func TestPrevious(t *testing.T) {
	now := time.Date(2026, 12, 7, 2, 30, 0, 0, time.UTC) // Monday
	for p, want := range map[string]string{"Hourly": "12-07 02:00", "Daily at 02:00": "12-07 02:00", "Daily at 03:00": "12-06 03:00", "Sundays at 03:00": "12-06 03:00", "Mondays at 03:00": "11-30 03:00"} {
		if got := previous(p, now).Format("01-02 15:04"); got != want {
			t.Errorf("%s: %s", p, got)
		}
	}
	for p, want := range map[string]string{"Hourly": "12-07 03:00", "Daily at 02:00": "12-08 02:00", "Daily at 03:00": "12-07 03:00", "Sundays at 03:00": "12-13 03:00", "Mondays at 03:00": "12-07 03:00"} {
		if got := next(p, now).Format("01-02 15:04"); got != want {
			t.Errorf("next %s: %s", p, got)
		}
	}
	if validPlan("Octodays at 03:00") {
		t.Error("bad weekday accepted")
	}
	if !previous(manual, now).IsZero() || !next(manual, now).IsZero() {
		t.Error("manual")
	}
}

func TestSpot(t *testing.T) {
	s := &Service{list: []*Job{
		{ID: "a", Dests: []Dest{{Vol: "v", Dir: "used"}}},
		{ID: "b", Folder: "Photos-b", Dests: []Dest{{Vol: "v", Dir: "earlier"}}},
	}}
	for _, x := range []struct {
		name, dir string
		names     []string
		want      string
	}{
		{"Photos", "new", nil, ""},
		{"Photos", "new", []string{"My files", "Photos"}, ""},
		{"Photos", "earlier", []string{"Photos-b"}, ""},
		{"Photos", "used", nil, "Photos"}, // another job hasn't started yet, so it is empty
		{"Photos", "new", []string{"Latest", "Photos", "Photos 2"}, "Photos 3"},
		{"old", "used", nil, "Back up old"},
		{"...", "used", nil, "Back up"},
	} {
		if got := s.spot(Job{Name: x.name}, Dest{Vol: "v", Dir: x.dir}, x.names); got != x.want {
			t.Errorf("%+v: %q", x, got)
		}
	}
}

// Several jobs put backups directly in the same folder, which has other things in it too: each cleans up its own.
func TestDirect(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	s := &Service{vols: &fakeVols{{Pool: "a", Path: a}, {Pool: "b", Path: b}}}
	write(t, a+"/Photos/f", "f")
	write(t, a+"/Photos/ro/f", "f")
	_ = os.Chmod(a+"/Photos/ro", 0o500)
	defer os.Chmod(a+"/Photos/ro", 0o700)
	write(t, b+"/20200101-000000/f", "mine") // the name looks like a version but isn't
	write(t, b+"/20200101-000000"+suffix("1")+"/f", "mine")
	write(t, b+"/partial/f", "mine")
	write(t, b+"/"+marker, "other")
	d := Dest{Vol: "b"}
	last := map[string][]int64{}
	for range 4 {
		for _, j := range []Job{{ID: "1", Mode: "inc", Versions: 2}, {ID: "2", Mode: "mirror", Versions: 9}, {ID: "3", Mode: "full", Versions: 1}} {
			j.Srcs = []string{a + "/Photos"}
			r, err := s.copyTo(t.Context(), j, d, func(float64, int64) {})
			if err != nil {
				t.Fatal(j.ID, err)
			}
			last[j.ID] = r.vers
		}
	}
	if len(last["1"]) != 2 || len(last["2"]) != 1 || len(last["3"]) != 1 {
		t.Error(last)
	}
	seen := map[string]bool{}
	for id, l := range last {
		for _, v := range l {
			if seen[folder(v)+suffix(id)] || read(filepath.Join(b, folder(v)+suffix(id), "Photos/ro/f")) != "f" || !owned(filepath.Join(b, folder(v)+suffix(id)), id) {
				t.Error(id, folder(v)+suffix(id))
			}
			seen[folder(v)+suffix(id)] = true
			defer os.Chmod(filepath.Join(b, folder(v)+suffix(id), "Photos/ro"), 0o700)
		}
	}
	if read(b+"/20200101-000000/f") != "mine" || read(b+"/partial/f") != "mine" || read(b+"/"+marker) != "other" {
		t.Error("touched other files")
	}
	if l, _ := os.ReadDir(b); len(l) != 8 || read(b+"/20200101-000000"+suffix("1")+"/f") != "mine" {
		t.Error(l)
	}
}

// original storage / time / content; after the storage is renamed or content changes, old versions can still be found and cleaned up.
func TestOrigins(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	places := fakeVols{{Pool: "a", Path: a, Name: "Pool 1"}, {Pool: "c", Path: c, Name: "192.168.1.2 · share/bébé"}, {Pool: "b", Path: b, Name: "b"}}
	s := &Service{vols: &places}
	write(t, a+"/x/f", "1")
	write(t, c+"/x/f", "2")
	j := Job{ID: "1", Mode: "inc", Versions: 2, Srcs: []string{a + "/x", c + "/x"}}
	j.From = from(j.Srcs, nil, places)
	run := func() []int64 {
		t.Helper()
		r, err := s.copyTo(t.Context(), j, Dest{Vol: "b", Dir: "Backup"}, func(float64, int64) {})
		if err != nil {
			t.Fatal(err)
		}
		return r.vers
	}
	root := b + "/Backup"
	at := func(o string, v int64) string { return filepath.Join(root, o, folder(v)+suffix("1")) }
	run()
	v := run()
	const net = "192.168.1.2 · share bébé"
	if len(v) != 2 || read(at("Pool 1", v[0])+"/x/f") != "1" || read(at(net, v[0])+"/x 2/f") != "2" {
		t.Fatal(v)
	}
	x, _ := os.Stat(at(net, v[0]) + "/x 2/f")
	y, _ := os.Stat(at(net, v[1]) + "/x 2/f")
	if !os.SameFile(x, y) {
		t.Error("copied again")
	}
	places[0].Name = "New name"
	j.Srcs = j.Srcs[:1]
	j.From = from(j.Srcs, j.From, places)
	if v = run(); len(v) != 2 || j.locate(root, v[1], "x 2") != at(net, v[1])+"/x 2" || j.locate(root, v[0], "x 2") != "" || read(at("Pool 1", v[0])+"/x/f") != "1" {
		t.Error("after edit", v)
	}
	if v = run(); len(v) != 2 {
		t.Error(v)
	}
	if _, err := os.Stat(root + "/" + net); err == nil {
		t.Error("empty folder left")
	}
	j.Mode = "mirror"
	write(t, a+"/x/f", "3")
	if v = run(); len(v) != 1 || read(at("Pool 1", v[0])+"/x/f") != "3" {
		t.Error("mirror", v)
	}
	// network storage that isn't mounted is an empty folder and can't be used for backup
	places[0].Kind = "smb"
	if _, err := s.copyTo(t.Context(), j, Dest{Vol: "b", Dir: "Backup"}, func(float64, int64) {}); (mounted(a)) != (err == nil) {
		t.Error("unmounted source", err)
	}
	if l := j.versions(root); len(l) != 1 || read(at("Pool 1", l[0])+"/x/f") != "3" {
		t.Error("backup lost")
	}
}

func TestReach(t *testing.T) {
	net := []sharing.Volume{{Pool: "p", Path: "/proc", Kind: "onedrive"}, {Pool: "q", Path: "/mnt/backup-q", Kind: "onedrive"}}
	s := &Service{vols: &fakeVols{}, Net: func() []sharing.Volume { return net }}
	who := "me"
	s.Where = func(id string) (string, string, bool) {
		if id == "p" {
			return "me", "/Documents", false
		}
		return who, "", false
	}
	for dir, ok := range map[string]bool{"Documents/Photos/Backup": false, "Documents/Backup": true, "back": true} {
		if err := s.reach(&net[0], "/proc/Photos", []Dest{{Vol: "q", Dir: dir}}); (err == nil) != ok {
			t.Error(dir, err)
		}
	}
	who = "other"
	if err := s.reach(&net[0], "/proc/Photos", []Dest{{Vol: "q", Dir: "Documents/Photos"}}); err != nil {
		t.Error(err)
	}
}

// Version names don't follow the time zone; after changing the time zone, old versions keep their original time.
func TestFolderZone(t *testing.T) {
	old := time.Local
	defer func() { time.Local = old }()
	time.Local = time.FixedZone("x", -5*3600)
	at := time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC).UnixMilli()
	if folder(at) != "20261209-040000" || stamps([]string{"20261209-040000" + ext})[0] != at {
		t.Error(folder(at))
	}
}

func TestPercent(t *testing.T) {
	for line, want := range map[string]string{
		"    367,001,600B 100%   1.89GB/s    0:00:00 (xfr#2, to-chk=0/3)": "367,001,600 100",
		"     52,428,800  14%   1.31GB/s    0:00:00":                      "52,428,800 14",
		"         32,768B   0%       0B/s    0:00:00  ":                   "32,768 0",
	} {
		if m := percent.FindStringSubmatch(line); m == nil || m[1]+" "+m[2] != want {
			t.Errorf("%q: %q", line, m)
		}
	}
}

func TestSummary(t *testing.T) {
	start := time.Date(2026, 12, 13, 14, 3, 0, 0, sys.Now().Location()).UnixMilli()
	r := Run{Time: start, Took: (22*60 + 5) * 1000, State: "ok"}
	got := r.summary(result{vers: []int64{1, 2, 3}, size: 320e9, sent: 1.2e9})
	want := "Started at 2026-12-13 14:03, ended at 14:25\nTook 22m 5s\nSent 1.2 GB, average 905.7 KB/s\nBackup size 320.0 GB, 3 versions kept"
	if got != want {
		t.Errorf("%q", got)
	}
	if got := events.Text(i18n.Zh, "照片 → 142 complete · Incremental 1.2 GB, 3 unreadable"); got != "照片 → 142 完成 · 增量 1.2 GB，3 项无法读取" {
		t.Errorf("%q", got)
	}
	if got := events.Text(i18n.Zh, got); strings.Contains(got, "Took") || strings.Contains(got, "Sent") {
		t.Errorf("not translated: %q", got)
	}
	if took(3*3600e3+7*60e3) != "Took 3h 7m" || took(400) != "Took 1s" {
		t.Error(took(3*3600e3 + 7*60e3))
	}
}

// an unfinished backup is written in a visible folder; one left hidden by an older version is carried on there
func TestWorkFolder(t *testing.T) {
	if got := (Job{ID: "1", Name: "Photos"}).workName(); got != "Backing up"+suffix("1") {
		t.Errorf("%q", got)
	}
	a, b := t.TempDir(), t.TempDir()
	places := fakeVols{{Pool: "a", Path: a, Name: "Pool 1"}, {Pool: "b", Path: b, Name: "b"}}
	s := &Service{vols: &places}
	write(t, a+"/x/f", "1")
	j := Job{ID: "1", Name: "Photos", Mode: "inc", Versions: 2, Srcs: []string{a + "/x"}}
	j.From = from(j.Srcs, nil, places)
	at := filepath.Join(b, "Backup", "Pool 1")
	write(t, at+"/"+hidden+"1/x/old", "left over")
	write(t, at+"/Photos（备份中）"+suffix("1")+"/x/old", "left over")
	write(t, at+"/"+i18n.DiskWorking+suffix("1")+"/x/old", "left over")
	var seen []string
	r, err := s.copyTo(t.Context(), j, Dest{Vol: "b", Dir: "Backup"}, func(float64, int64) {
		if seen == nil {
			l, _ := os.ReadDir(at)
			for _, e := range l {
				seen = append(seen, e.Name())
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{j.workName()}) {
		t.Error("while running:", seen)
	}
	l, _ := os.ReadDir(at)
	if len(l) != 1 || l[0].Name() != folder(r.vers[0])+suffix("1") || read(filepath.Join(at, l[0].Name(), "x/f")) != "1" {
		t.Error("after:", l)
	}
}

func TestItems(t *testing.T) {
	places := []sharing.Volume{{Pool: "n", Path: "/mnt/net1", Name: "142: share"}}
	got := items([]string{"/mnt/net1", "/mnt/net1/x", "/data/x", Sys}, nil, places)
	want := map[string]string{"/mnt/net1": "142 share", "/mnt/net1/x": "x", "/data/x": "x 2", Sys: "System settings"}
	if !maps.Equal(got, want) {
		t.Error(got)
	}
	// kept names stay, even when a new item would take them
	got = items([]string{"/data/x", "/mnt/net1/x"}, map[string]string{"/mnt/net1/x": "x"}, places)
	if got["/mnt/net1/x"] != "x" || got["/data/x"] != "x 2" {
		t.Error(got)
	}
	if n := (Job{Srcs: []string{"/a/b"}, Flat: true}).names(); !slices.Equal(n, []string{""}) {
		t.Error(n)
	}
	if n := (Job{Srcs: []string{"/a/b", "/c/b"}}).names(); !slices.Equal(n, []string{"b", "b 2"}) {
		t.Error("before names were kept:", n)
	}
}

// A job with one item keeps its contents right in the version folder, through incremental and mirror runs.
func TestFlat(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	places := fakeVols{{Pool: "a", Path: a, Name: "Pool 1"}, {Pool: "b", Path: b, Name: "b"}}
	s := &Service{vols: &places}
	write(t, a+"/x/f", "1")
	write(t, a+"/x/g", "2")
	at := filepath.Join(b, "Backup", "Pool 1")
	for _, mode := range []string{"inc", "mirror"} {
		j := Job{ID: mode, Name: "Photos", Mode: mode, Versions: 3, Srcs: []string{a + "/x"}, Flat: true}
		j.From = from(j.Srcs, nil, places)
		d := Dest{Vol: "b", Dir: "Backup"}
		if _, err := s.copyTo(t.Context(), j, d, func(float64, int64) {}); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(a + "/x/g")
		r, err := s.copyTo(t.Context(), j, d, func(float64, int64) {})
		write(t, a+"/x/g", "2")
		if err != nil {
			t.Fatal(err)
		}
		v := filepath.Join(at, folder(r.vers[0])+suffix(mode))
		if read(v+"/f") != "1" || !owned(v, mode) {
			t.Error(mode, "content not right in the version:", v)
		}
		if _, err := os.Stat(v + "/g"); err == nil {
			t.Error(mode, "deleted file still there")
		}
		if l := j.locate(at, r.vers[0], ""); l != v {
			t.Error(mode, "locate:", l)
		}
		if want := map[string]int{"inc": 2, "mirror": 1}[mode]; len(r.vers) != want {
			t.Error(mode, "versions:", r.vers)
		}
	}
}
