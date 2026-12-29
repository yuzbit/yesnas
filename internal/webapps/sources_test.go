package webapps

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yesnas/internal/auth"
	"yesnas/internal/files"
)

func TestCheckSource(t *testing.T) {
	type who struct{}
	s := &Service{
		ActAs: func(ctx context.Context, name string) (context.Context, bool, error) {
			if name == "broken" {
				return ctx, false, errors.New("no database")
			}
			return context.WithValue(ctx, who{}, name), name == "ann" || name == "new", nil
		},
		Access: func(ctx context.Context, path string) (files.Access, error) {
			if ctx.Value(who{}) != "ann" {
				t.Error("asked for", ctx.Value(who{}))
			}
			switch path {
			case "/gone":
				return files.Access{}, files.ErrNoFolder
			case "rel":
				return files.Access{}, files.ErrPath
			}
			return files.Access{Read: true, Path: "/real", Skip: []string{}}, nil
		},
		Home: func(ctx context.Context) (files.Home, error) {
			if ctx.Value(who{}) == "new" {
				return files.Home{}, files.ErrNoHome
			}
			if ctx.Value(who{}) != "ann" {
				t.Error("asked for", ctx.Value(who{}))
			}
			return files.Home{Path: "/home/Photos", UID: 7, GID: 8}, nil
		},
	}
	s.People = func(_ context.Context, app string) ([]auth.AppPerson, int64, error) {
		if app != "photos" {
			t.Error("asked about", app)
		}
		return []auth.AppPerson{{ID: "2", Name: "ann", May: true}}, 3, nil
	}
	s.set([]App{{ID: "photos", Upstream: "http://127.0.0.1:1", ImportToken: token}, {ID: "plain", Upstream: "http://127.0.0.1:1"}})
	mux := http.NewServeMux()
	s.Routes(mux)
	for _, c := range []struct {
		name, app, token, user, from, proxy, body string
		want                                      int
	}{
		{"fine", "photos", token, "ann", "127.0.0.1:9", "", `{"path":"/x"}`, 200},
		{"fine on IPv6", "photos", token, "ann", "[::1]:9", "", `{"path":"/x"}`, 200},
		{"wrong token", "photos", token + "x", "ann", "127.0.0.1:9", "", `{"path":"/x"}`, 401},
		{"no token sent", "photos", "", "ann", "127.0.0.1:9", "", `{"path":"/x"}`, 401},
		{"no token set", "plain", "", "ann", "127.0.0.1:9", "", `{"path":"/x"}`, 401},
		{"no such app", "nope", token, "ann", "127.0.0.1:9", "", `{"path":"/x"}`, 401},
		{"unknown user", "photos", token, "bob", "127.0.0.1:9", "", `{"path":"/x"}`, 401},
		{"no user", "photos", token, "", "127.0.0.1:9", "", `{"path":"/x"}`, 401},
		{"other device", "photos", token, "ann", "192.168.1.9:9", "", `{"path":"/x"}`, 401},
		{"through a proxy", "photos", token, "ann", "127.0.0.1:9", "127.0.0.1", `{"path":"/x"}`, 401},
		{"database down", "photos", token, "broken", "127.0.0.1:9", "", `{"path":"/x"}`, 500},
		{"bad body", "photos", token, "ann", "127.0.0.1:9", "", `nonsense`, 400},
		{"relative", "photos", token, "ann", "127.0.0.1:9", "", `{"path":"rel"}`, 400},
		{"gone", "photos", token, "ann", "127.0.0.1:9", "", `{"path":"/gone"}`, 404},
	} {
		ask := func(what string) (int, string) {
			r := httptest.NewRequest("POST", "/api/v1/webapps/"+c.app+"/"+what, strings.NewReader(c.body))
			r.RemoteAddr = c.from
			r.Header.Set("X-Import-Token", c.token)
			r.Header.Set("X-On-Behalf-Of", c.user)
			if c.proxy != "" {
				r.Header.Set("X-Forwarded-For", c.proxy)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if strings.Contains(w.Body.String(), token) {
				t.Error(c.name, w.Body)
			}
			return w.Code, strings.TrimSpace(w.Body.String())
		}
		code, body := ask("sources/check")
		if code != c.want || code == 200 && body != `{"read":true,"write":false,"path":"/real","skip":[]}` {
			t.Error(c.name, code, body)
		}
		// the photos folder needs the same proof, and ignores the body
		want := c.want
		if want == 400 || want == 404 {
			want = 200
		}
		if code, body = ask("home"); code != want || code == 200 && body != `{"path":"/home/Photos","uid":7,"gid":8}` {
			t.Error(c.name, "home", code, body)
		}
		// the list of people is about no one in particular, so it only needs the token
		want = 200
		if c.want == 401 && c.user == "ann" {
			want = 401
		}
		if code, body = ask("members"); code != want || code == 200 && body != `{"last":3,"users":[{"id":"2","name":"ann","admin":false,"may":true}]}` {
			t.Error(c.name, "members", code, body)
		}
	}
	r := httptest.NewRequest("POST", "/api/v1/webapps/photos/home", nil)
	r.RemoteAddr = "127.0.0.1:9"
	r.Header.Set("X-Import-Token", token)
	r.Header.Set("X-On-Behalf-Of", "new")
	w := httptest.NewRecorder()
	if mux.ServeHTTP(w, r); w.Code != 404 {
		t.Error("no personal folder", w.Code)
	}
}
