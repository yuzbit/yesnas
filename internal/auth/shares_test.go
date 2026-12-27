package auth

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A member without "Files" reaches only their shared folders, only through the file endpoints; the web page still counts them as not signed in.
func TestSharesOnly(t *testing.T) {
	SharedDirs = func(name string) []Folder {
		if name == "nobody" {
			return nil
		}
		return []Folder{{Path: "/x/movies"}, {Path: "/x/album", Write: true}}
	}
	PersonalDir = func(n string) string { return "/x/Personal/" + n }
	defer func() { SharedDirs, PersonalDir = nil, nil }()
	s := New(nil, nil, nil)
	add := func(name string, apps map[string]int, remote bool) {
		data := []Folder{{Path: "/x/assigned"}}
		s.cache[sha256.Sum256([]byte(name))] = session{id: 7, name: name, role: "member", perm: Perm{Apps: apps, Remote: remote, Data: data}, expires: time.Now().Add(time.Hour), checked: time.Now()}
	}
	add("share", nil, false)
	add("nobody", nil, false)
	add("apps", map[string]int{"apps": Full}, false)
	add("viewer", map[string]int{"files": View}, false)
	var ctx context.Context
	h := s.Require(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { ctx = r.Context() }))
	call := func(who, method, path, from string) int {
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = from + ":5000"
		r.AddCookie(&http.Cookie{Name: cookie, Value: who})
		w := httptest.NewRecorder()
		ctx = nil
		h.ServeHTTP(w, r)
		return w.Code
	}
	const home = "192.168.1.5"
	for _, c := range []struct {
		who, method, path, from string
		want                    int
	}{
		{"share", "GET", "/api/v1/files", home, 200},
		{"share", "GET", "/api/v1/files/raw", home, 200},
		{"share", "POST", "/api/v1/files/trash", home, 200},
		{"share", "PUT", "/api/v1/uploads/a/0", home, 200},
		{"share", "GET", "/api/v1/search", home, 200},
		{"share", "GET", "/api/v1/search/ask", home, 200},
		{"share", "GET", "/api/v1/files", "8.8.8.8", 403},
		{"share", "POST", "/api/v1/files/link", home, 401},
		{"share", "POST", "/api/v1/files/mail", home, 401},
		{"share", "PUT", "/api/v1/files/personal", home, 401},
		{"share", "GET", "/api/v1/search/sorted", home, 401},
		{"share", "GET", "/api/v1/search/ai", home, 401},
		{"share", "GET", "/api/v1/sharing", home, 401},
		{"share", "GET", "/api/v1/dirs", home, 401},
		{"share", "GET", "/api/v1/host", home, 401},
		{"share", "GET", "/api/v1/containers", home, 401},
		{"apps", "GET", "/api/v1/files", home, 200},
		{"apps", "GET", "/api/v1/containers", home, 200},
		{"apps", "POST", "/api/v1/files/link", home, 403},
		{"viewer", "GET", "/api/v1/files", home, 200},
		{"viewer", "POST", "/api/v1/files/trash", home, 403},
	} {
		if got := call(c.who, c.method, c.path, c.from); got != c.want {
			t.Errorf("%+v: got %d", c, got)
		}
	}
	for _, c := range []struct {
		who, path string
		write, ok bool
	}{
		{"share", "/x/movies/a", false, true},
		{"share", "/x/movies/a", true, false},
		{"share", "/x/album/a", true, true},
		{"share", "/x/moviesX", false, false},
		{"share", "/x/movies/../secret", false, false},
		{"share", "/x/Personal/share", false, false},
		{"share", "/x/assigned", false, false},
		{"nobody", "/x/movies", false, false},
		{"apps", "/x/album/a", true, true},
		{"apps", "/x/assigned", false, false},
	} {
		call(c.who, "GET", "/api/v1/files", home)
		if !SharesOnly(ctx) || IsAdmin(ctx) || (CheckPath(ctx, c.path, c.write) == nil) != c.ok {
			t.Errorf("%+v: got %v", c, CheckPath(ctx, c.path, c.write))
		}
	}
	r := httptest.NewRequest("GET", prefix, nil)
	r.AddCookie(&http.Cookie{Name: cookie, Value: "share"})
	if got, _ := s.session(r); got.name != "" {
		t.Error("the web page lets a shares-only member in")
	}
	if got, _ := s.member(r); got.name != "share" {
		t.Error("the app doesn't")
	}
}
