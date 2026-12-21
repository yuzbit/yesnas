package webapps

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"yesnas/internal/i18n"
)

func TestManage(t *testing.T) {
	const id = "0c0d1076-ccdd-4fd9-9c17-b90d1078be94"
	i18n.Add(map[string]string{"Waiting for a test": "等待测试"})
	var got []string
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Import-Token") != token || r.Header.Get("Cookie") != "" {
			t.Error("headers", r.Header)
		}
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-On-Behalf-Of")+" "+string(b))
		switch r.Header.Get("X-On-Behalf-Of") {
		case "stranger":
			w.WriteHeader(401)
		case "refused":
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"error":"等待测试"}`))
		case "odd":
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"测"}`))
		case "page":
			_, _ = w.Write([]byte(`<html>`))
		case "broken":
			w.WriteHeader(500)
		case "quiet":
			w.WriteHeader(204)
		default:
			_, _ = w.Write([]byte(`[{"n":12345678901234567890,"last_error":"等待测试","label":"等待测试"}]`))
		}
	}))
	defer app.Close()
	s := &Service{}
	s.set([]App{{ID: "photos", Upstream: app.URL, ImportToken: token}, {ID: "plain", Upstream: app.URL}, {ID: "down", Upstream: "http://127.0.0.1:1", ImportToken: token}})
	mux := http.NewServeMux()
	mux.HandleFunc("/{id}/api/{path...}", func(w http.ResponseWriter, r *http.Request) {
		user := r.Header.Get("User")
		s.pass(w, r, user, user == "root")
	})
	for _, c := range []struct {
		user, method, path, body string
		want                     int
		reply                    string
	}{
		{"ann", "GET", "photos/api/sources", "", 200, `[{"label":"` + "等待测试" + `","last_error":"Waiting for a test","n":12345678901234567890}]`},
		{"ann", "POST", "photos/api/sources", `{"path":"/x"}`, 200, ""},
		{"ann", "PATCH", "photos/api/sources/" + id, `{"enabled":false}`, 200, ""},
		{"ann", "DELETE", "photos/api/sources/" + id, "", 200, ""},
		{"ann", "POST", "photos/api/sources/" + id + "/scan", "", 200, ""},
		{"quiet", "POST", "photos/api/sources/" + id + "/scan", "", 200, "{}"},
		{"stranger", "GET", "photos/api/sources", "", 409, ""},
		{"refused", "GET", "photos/api/sources", "", 409, `{"error":"Waiting for a test"}`},
		{"odd", "GET", "photos/api/sources", "", 400, `{"error":"The app couldn't do this"}`},
		{"page", "GET", "photos/api/sources", "", 409, ""},
		{"broken", "GET", "photos/api/sources", "", 502, ""},
		{"ann", "GET", "down/api/sources", "", 502, ""},
		{"ann", "GET", "plain/api/sources", "", 409, ""},
		{"ann", "GET", "nope/api/sources", "", 404, ""},
		{"ann", "POST", "photos/api/sources", `nonsense`, 400, ""},
		{"ann", "POST", "photos/api/sources/" + id + "/move", `{"path":"/x"}`, 200, ""},
		{"ann", "DELETE", "photos/api/sources/" + id + "/move", "", 200, ""},
		// only what is listed
		{"ann", "PUT", "photos/api/sources", "", 404, ""},
		{"ann", "GET", "photos/api/sources/purge-preview", "", 404, ""},
		{"ann", "DELETE", "photos/api/sources/x", "", 404, ""},
		{"ann", "GET", "photos/api/users", "", 404, ""},
		{"ann", "POST", "photos/api/uploads/", "", 404, ""},
		{"ann", "GET", "photos/api/sources%2F..%2Fsettings", "", 404, ""},
		{"root", "PUT", "photos/api/ai/endpoint", "{}", 404, ""},
		{"root", "PUT", "photos/api/ai/tier", "{}", 404, ""},
		{"root", "PUT", "photos/api/settings/net.domain", `"x"`, 404, ""},
		{"root", "PUT", "photos/api/settings/..%2Fusers", `"x"`, 404, ""},
		// for admins
		{"ann", "GET", "photos/api/settings", "", 403, ""},
		{"ann", "PUT", "photos/api/settings/maps.online", `"on"`, 403, ""},
		{"ann", "PUT", "photos/api/perf", `{}`, 403, ""},
		{"root", "GET", "photos/api/ai/status", "", 404, ""},
		{"", "GET", "photos/api/sources", "", 403, ""},
		{"root", "GET", "photos/api/settings", "", 200, ""},
		{"root", "PUT", "photos/api/settings/storage.upload_dir", `"/x"`, 200, ""},
		{"root", "DELETE", "photos/api/ai/models/other", "", 404, ""},
		{"root", "POST", "photos/api/ai/models/other/download", "", 404, ""},
	} {
		got = nil
		r := httptest.NewRequest(c.method, "/"+c.path, strings.NewReader(c.body))
		r.Header.Set("Cookie", "yesnas=secret")
		w := httptest.NewRecorder()
		w.Header().Set(i18n.Header, i18n.En)
		r.Header.Set("User", c.user)
		mux.ServeHTTP(w, r)
		body := strings.TrimSpace(w.Body.String())
		if w.Code != c.want || c.reply != "" && body != c.reply || strings.Contains(body, token) {
			t.Error(c.user, c.method, c.path, w.Code, body)
		}
		_, path, _ := strings.Cut(c.path, "/")
		if sent := c.method + " /" + path + " " + c.user + " " + c.body; c.want == 200 && !slices.Equal(got, []string{sent}) || (c.want == 403 || c.want == 404) && len(got) > 0 {
			t.Error(c.user, c.method, c.path, "sent", got)
		}
	}
}

func TestLink(t *testing.T) {
	e := Engine{URL: "http://127.0.0.1:39003", Token: "engine-token", Model: "chinese-clip-vit-l-14", When: "idle"}
	push := []string{"POST ai/test", `PUT ai/tier {"tier":"balanced"}`, "PUT ai/endpoint"}
	for name, c := range map[string]struct {
		status string
		test   string
		want   []string
	}{
		"new":             {`{"endpoint":{"mode":"builtin"},"tier_auto":true}`, `{"ok":true}`, push},
		"no token yet":    {`{"endpoint":{"mode":"builtin"},"connected":true,"tier_auto":true}`, `{"ok":true}`, push},
		"tier was chosen": {`{"endpoint":{"mode":"builtin"},"tier":"balanced"}`, `{"ok":true}`, []string{push[0], push[2]}},
		"can't reach us":  {`{"endpoint":{"mode":"builtin"},"tier_auto":true}`, `{"ok":false}`, push[:1]},
		"done":            {`{"endpoint":{"mode":"remote","remote_url":"http://127.0.0.1:39003","has_token":true},"tier":"balanced","connected":true,"config":{}}`, "", nil},
		"done, stopped":   {`{"endpoint":{"mode":"remote","remote_url":"http://127.0.0.1:39003","has_token":true},"tier":"balanced"}`, "", nil},
		"old token":       {`{"endpoint":{"mode":"remote","remote_url":"http://127.0.0.1:39003","has_token":true},"tier":"balanced","connected":true,"config":null}`, `{"ok":true}`, []string{push[0], push[2]}},
		"old port":        {`{"endpoint":{"mode":"remote","remote_url":"http://127.0.0.1:3003","has_token":true},"tier":"balanced"}`, `{"ok":true}`, []string{push[0], push[2]}},
		"another model":   {`{"endpoint":{"mode":"remote","remote_url":"http://127.0.0.1:39003","has_token":true},"tier":"quality","connected":true,"config":{}}`, "", push[1:2]},
		"another machine": {`{"endpoint":{"mode":"remote","remote_url":"http://192.168.1.20:3003"},"tier_auto":true}`, "", nil},
	} {
		var got []string
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if r.Header.Get("X-On-Behalf-Of") != "root" {
				w.WriteHeader(403)
				return
			}
			path := strings.TrimPrefix(r.URL.Path, "/api/")
			switch path {
			case "ai/status":
				_, _ = w.Write([]byte(c.status))
				return
			case "perf":
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(`{"settings":{"schedule":"idle","night_start":1,"night_end":7}}`))
					return
				}
			case "ai/test", "ai/endpoint":
				var in map[string]string
				if json.Unmarshal(b, &in) != nil || in["mode"] != "remote" || in["url"] != e.URL || in["token"] != e.Token {
					t.Error(name, string(b))
				}
				b = nil
			}
			got = append(got, strings.TrimSpace(r.Method+" "+path+" "+string(b)))
			if path == "ai/test" {
				_, _ = w.Write([]byte(c.test))
			} else {
				_, _ = w.Write([]byte("{}"))
			}
		}))
		s := &Service{
			Engine: func(context.Context) (Engine, bool) { return e, true },
			Admins: func(context.Context) []string { return []string{"other", "root"} },
		}
		s.set([]App{{ID: "photos", Upstream: app.URL, ImportToken: token}})
		s.linkAll(t.Context())
		if !slices.Equal(got, c.want) {
			t.Error(name, got)
		}
		// nothing to hand over
		got = nil
		s.Engine = func(context.Context) (Engine, bool) { return Engine{}, false }
		if s.linkAll(t.Context()); got != nil {
			t.Error(name, got)
		}
		app.Close()
	}
}

// An app that has the multilingual set uses it; an older one gets the balanced set, once.
func TestMultilingual(t *testing.T) {
	for status, want := range map[string]string{
		`"tier":"quality","tiers":["quality","multilingual"]`:      `{"tier":"multilingual"}`,
		`"tier":"multilingual","tiers":["quality","multilingual"]`: "",
		`"tier":"quality"`:  `{"tier":"balanced"}`,
		`"tier":"balanced"`: "",
	} {
		got := ""
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/ai/tier" {
				b, _ := io.ReadAll(r.Body)
				got += string(b)
			}
			if r.URL.Path == "/api/ai/status" {
				_, _ = w.Write([]byte(`{"endpoint":{"mode":"remote","remote_url":"http://127.0.0.1:1","has_token":true},"connected":true,"config":{},` + status + `}`))
				return
			}
			w.WriteHeader(404)
		}))
		s := &Service{
			Engine: func(context.Context) (Engine, bool) {
				return Engine{URL: "http://127.0.0.1:1", Token: "x", Model: "clipstral-1b"}, true
			},
			Admins: func(context.Context) []string { return []string{"root"} },
		}
		s.set([]App{{ID: "photos", Upstream: app.URL, ImportToken: token}})
		if s.linkAll(t.Context()); got != want {
			t.Error(status, got)
		}
		app.Close()
	}
}

func TestFollow(t *testing.T) {
	now := schedule{"idle", 1, 7}
	for when, want := range map[string]schedule{
		"": {"always", 1, 7}, "idle": now, "night": {"night", 23, 7},
		"at:1000": {"always", 1, 7}, "at:99999999999999": now, // keeps its own until then
	} {
		if got := now.follow(when); got != want {
			t.Error(when, got)
		}
	}
	// only what differs is sent, and only what the app knows
	var got []string
	settings := `"schedule":"idle","night_start":1,"night_end":7`
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodGet {
			got = append(got, r.URL.Path+" "+string(b))
		}
		if r.URL.Path == "/api/perf" {
			_, _ = w.Write([]byte(`{"settings":{` + settings + `}}`))
			return
		}
		_, _ = w.Write([]byte(`{"endpoint":{"mode":"remote","remote_url":"http://127.0.0.1:1","has_token":true},"tier":"lite"}`))
	}))
	defer app.Close()
	e := Engine{URL: "http://127.0.0.1:1", Token: "x", Model: "chinese-clip-vit-b-16", When: "night", NoFaces: true}
	s := &Service{Engine: func(context.Context) (Engine, bool) { return e, true }}
	for _, c := range []struct{ more, when, want string }{
		{"", "night", `/api/perf {"night_end":7,"night_start":23,"schedule":"night"}`},
		{`,"look_off":false,"faces_off":false`, "idle", `/api/perf {"faces_off":true}`},
		{`,"look_off":true,"faces_off":true`, "idle", `/api/perf {"look_off":false}`},
		{`,"look_off":false,"faces_off":true`, "idle", ""},
	} {
		got, settings, e.When = nil, `"schedule":"idle","night_start":1,"night_end":7`+c.more, c.when
		if err := s.link(t.Context(), App{ID: "photos", Upstream: app.URL, ImportToken: token}, "root"); err != nil || strings.Join(got, "\n") != c.want {
			t.Error(c, got, err)
		}
	}
}

func TestFaces(t *testing.T) {
	reply := `{"settings":{},"faces":{"done":7,"left":3,"pace":1.5}}`
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-On-Behalf-Of") != "root" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(reply))
	}))
	defer app.Close()
	s := &Service{Admins: func(context.Context) []string { return []string{"other", "root"} }}
	s.set([]App{{ID: "photos", Upstream: app.URL, ImportToken: token}})
	if done, left, pace, ok := s.Faces(t.Context()); done != 7 || left != 3 || pace != 1.5 || !ok {
		t.Error(done, left, pace, ok)
	}
	for _, reply = range []string{`{"settings":{}}`, `{"faces":null}`, `no`} { // an app that can't stop looking
		if _, _, _, ok := s.Faces(t.Context()); ok {
			t.Error(reply)
		}
	}
}
