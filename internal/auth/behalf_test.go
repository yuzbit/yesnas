package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// only the app's own endpoint may skip signing in
func TestAppCall(t *testing.T) {
	s := New(nil, nil, nil)
	h := s.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for _, c := range []struct {
		method, path string
		open         bool
	}{
		{"POST", "/api/v1/webapps/photos/sources/check", true},
		{"POST", "/api/v1/webapps/photos/members", true},
		{"GET", "/api/v1/webapps/photos/members", false},
		{"POST", "/api/v1/webapps/photos/home", true},
		{"GET", "/api/v1/webapps/photos/home", false},
		{"POST", "/api/v1/webapps/photos/home/x", false},
		{"POST", "/api/v1/webapps%2Fphotos/home", false},
		{"GET", "/api/v1/webapps/photos/sources/check", false},
		{"POST", "/api/v1/webapps/photos/import", false},
		{"POST", "/api/v1/webapps/photos/sources/check/x", false},
		{"POST", "/api/v1/webapps/../sources/check", false},
		{"POST", "/api/v1/webapps%2Fphotos/sources/check", false},
		{"POST", "/api/v1/files%2F..%2Fwebapps/photos/sources/check", false},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if (w.Code == http.StatusTeapot) != c.open {
			t.Error(c.method, c.path, w.Code)
		}
	}
}

func TestFilesOf(t *testing.T) {
	PersonalDir = func(n string) string { return "/people/" + n }
	SharedDirs = func(string) []Folder { return []Folder{{Path: "/team", Write: true}, {Path: "/look"}} }
	defer func() { PersonalDir, SharedDirs = nil, nil }()
	with := func(level int) Perm {
		return Perm{Apps: map[string]int{"files": level}, Data: []Folder{{Path: "/pool", Write: level >= Edit}}}
	}
	for _, c := range []struct {
		role  string
		level int
		path  string
		read  bool
		write bool
	}{
		{"member", Full, "/people/ann/x", true, true},
		{"member", Full, "/team", true, true},
		{"member", Full, "/look", true, false},
		{"member", Full, "/pool/a", true, true},
		{"member", Full, "/else", false, false},
		{"member", View, "/team", true, false},
		{"member", View, "/people/ann", true, false},
		{"member", None, "/people/ann", false, false}, // Files turned off
		{"member", None, "/pool", false, false},
		{Admin, None, "/else", true, true},
	} {
		ctx := filesOf(context.Background(), "ann", c.role, with(c.level))
		if r, w := CheckPath(ctx, c.path, false) == nil, CheckPath(ctx, c.path, true) == nil; r != c.read || w != c.write || Name(ctx) != "ann" {
			t.Error(c.role, c.level, c.path, r, w)
		}
	}
	// without Files, Photos and Downloads keep what is theirs in the personal folder, and reach nothing else
	ctx := filesOf(context.Background(), "ann", Member, Perm{Apps: map[string]int{"photos": Full}, Data: []Folder{{Path: "/pool", Write: true}}})
	if CheckPath(ctx, "/people/ann/Photos", true) != nil || CheckPath(ctx, "/people/bob", false) == nil || CheckPath(ctx, "/pool", false) == nil || CheckPath(ctx, "/team", false) == nil {
		t.Error("photos without files")
	}
	for _, name := range []string{"", string(make([]byte, 201))} {
		if _, ok, err := (&Service{}).ActAs(context.Background(), name); ok || err != nil {
			t.Error("accepted", len(name), err)
		}
	}
}
