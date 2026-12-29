package auth

import (
	"net/http/httptest"
	"testing"
)

func TestAllow(t *testing.T) {
	s := New(nil, nil, nil)
	viewer := session{name: "Zoë", role: Member, perm: Perm{Apps: map[string]int{"files": Full, "storage": View, "photos": Full}}}
	plain := session{name: "Max", role: Member, perm: Perm{Apps: map[string]int{"files": Full}}}
	for _, c := range []struct {
		method, path, remote string
		who                  session
		ok                   bool
	}{
		{"GET", "/api/v1/files?path=/", "192.168.1.5:1", viewer, true},
		{"DELETE", "/api/v1/files/trash", "192.168.1.5:1", viewer, true},
		{"GET", "/api/v1/pools", "192.168.1.5:1", viewer, true},
		{"POST", "/api/v1/pools/scrub", "192.168.1.5:1", viewer, false},
		{"GET", "/api/v1/containers", "192.168.1.5:1", viewer, false},
		{"POST", "/api/v1/users", "192.168.1.5:1", viewer, false},
		{"GET", "/api/v1/whatever", "192.168.1.5:1", viewer, false},
		{"GET", "/api/v1/host", "192.168.1.5:1", viewer, true},
		{"GET", "/api/v1/events?actor=Zoë", "192.168.1.5:1", viewer, true},
		{"GET", "/api/v1/events", "192.168.1.5:1", viewer, false},
		{"GET", "/api/v1/files", "8.8.8.8:1", viewer, false},
		{"POST", "/api/v1/webapps/photos/import", "192.168.1.5:1", viewer, true},
		{"POST", "/api/v1/webapps/photos/import", "192.168.1.5:1", session{perm: Perm{Apps: map[string]int{"home": View}}}, false},
		{"PUT", "/api/v1/webapps", "192.168.1.5:1", viewer, false},
		{"GET", "/api/v1/webapps", "192.168.1.5:1", plain, true},
		{"POST", "/api/v1/webapps/photos/import", "192.168.1.5:1", plain, false},
		{"GET", "/api/v1/webapps/photos/api/sources", "192.168.1.5:1", plain, false},
		{"GET", "/api/v1/webapps/notes/api/sources", "192.168.1.5:1", plain, true}, // one an admin added
		{"GET", "/api/v1/search?q=a", "192.168.1.5:1", viewer, true},
		{"GET", "/api/v1/search/look?q=a", "192.168.1.5:1", viewer, true},
		{"POST", "/api/v1/search/sorted", "192.168.1.5:1", viewer, true},
		{"POST", "/api/v1/search/read", "192.168.1.5:1", viewer, true},
		{"GET", "/api/v1/search/ai", "192.168.1.5:1", viewer, false},
		{"POST", "/api/v1/search/ai", "192.168.1.5:1", viewer, false},
		{"POST", "/api/v1/search/ai/models/x", "192.168.1.5:1", viewer, false},
		{"DELETE", "/api/v1/search/ai/models/x", "192.168.1.5:1", viewer, false},
		{"GET", "/api/v1/search/ai", "192.168.1.5:1", session{role: Admin}, true},
		{"POST", "/api/v1/search/ai", "192.168.1.5:1", session{role: Admin}, true},
		{"POST", "/api/v1/webapps/photos/api/sources", "192.168.1.5:1", viewer, true},
		{"DELETE", "/api/v1/webapps/photos/api/sources/x", "192.168.1.5:1", viewer, true},
		{"POST", "/api/v1/webapps/photos/api/sources", "8.8.8.8:1", viewer, false},
		{"PUT", "/api/v1/webapps/photos/api/settings/x", "192.168.1.5:1", viewer, false},
		{"PUT", "/api/v1/webapps/photos/api/ai/tier", "192.168.1.5:1", viewer, false},
		{"POST", "/api/v1/users", "8.8.8.8:1", session{role: Admin, perm: Perm{Remote: true}}, true},
		{"POST", "/api/v1/users", "8.8.8.8:1", session{role: Admin}, false},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		r.RemoteAddr = c.remote
		if got := s.allow(r, c.who) == ""; got != c.ok {
			t.Errorf("%s %s from %s: allowed=%v", c.method, c.path, c.remote, got)
		}
	}
}

func TestMerge(t *testing.T) {
	p := Perm{Apps: map[string]int{"storage": View, "terminal": 1, "nope": 3}}.Merge(Perm{Apps: map[string]int{"storage": Edit, "vm": View}, SSH: true})
	if p.Apps["storage"] != Full || p.Apps["vm"] != View || p.Apps["terminal"] != Full || p.Apps["nope"] != 0 || !p.SSH || p.Remote {
		t.Fatalf("merge = %+v", p)
	}
}

func TestCanPath(t *testing.T) {
	d := t.TempDir()
	p := Perm{Data: []Folder{{Path: d + "/photos"}, {Path: d + "/docs", Write: true}}}.Clean()
	for _, c := range []struct {
		path  string
		write bool
		ok    bool
	}{
		{d + "/photos/a.jpg", false, true},
		{d + "/photos/a.jpg", true, false},
		{d + "/photos2", false, false},
		{d + "/docs/x/y", true, true},
		{d, false, false},
		{d + "/docs/../photos/a", true, false},
	} {
		if got := p.CanPath(c.path, c.write) == nil; got != c.ok {
			t.Errorf("%s write=%v: %v", c.path, c.write, got)
		}
	}
}

func TestOver(t *testing.T) {
	no, yes := false, true
	g := Perm{Apps: map[string]int{"files": View, "apps": View}, SSH: true, Data: []Folder{{Path: "/a"}}}
	// nothing set: follows the groups entirely
	if p := (Own{}).Over(g); p.Apps["files"] != View || !p.SSH || len(p.Data) != 1 {
		t.Fatalf("inherit: %+v", p)
	}
	// individually set values take the user's, and may be lower
	list := []Folder{{Path: "/b", Write: true}}
	p := Own{Apps: map[string]int{"files": None, "vm": Full}, SSH: &no, Remote: &yes, Data: &list}.Over(g)
	if _, ok := p.Apps["files"]; ok || p.Apps["apps"] != View || p.Apps["vm"] != Full || p.SSH || !p.Remote || len(p.Data) != 1 || p.Data[0].Path != "/b" {
		t.Fatalf("override: %+v", p)
	}
	// individually set to no folders
	empty := []Folder{}
	if p := (Own{Data: &empty}).Over(g); len(p.Data) != 0 {
		t.Fatalf("empty data: %+v", p)
	}
}

func TestTopics(t *testing.T) {
	home := session{name: "dj", role: Member, perm: Perm{Apps: map[string]int{"home": View, "files": Full}}}
	apps := session{name: "dj", role: Member, perm: Perm{Apps: map[string]int{"apps": View, "vm": View}}}
	for _, c := range []struct {
		who   session
		topic string
		ok    bool
	}{
		// the overview alone does not show containers or virtual machines
		{home, "containers", false},
		{home, "usage", false},
		{home, "deploys", false},
		{home, "vms", false},
		{home, "events", false},
		{home, "disks", true},
		{home, "backups", true},
		{home, "host", true},
		{home, "tasks@dj", true},
		{home, "tasks@eve", false},
		{apps, "containers", true},
		{apps, "usage", true},
		{apps, "vms", true},
		{apps, "disks", false},
	} {
		if got := c.who.topics()(c.topic); got != c.ok {
			t.Errorf("%v %s: allowed=%v", c.who.perm.Apps, c.topic, got)
		}
	}
}
