package starter

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"yesnas/internal/events"
	"yesnas/internal/webapps"
)

type memory map[string][]byte

func (m memory) Load(_ context.Context, key string, v any) error {
	if b, ok := m[key]; ok {
		return json.Unmarshal(b, v)
	}
	return nil
}

func (m memory) Save(_ context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	m[key] = b
	return err
}

type quiet struct{}

func (quiet) Record(events.Level, string, string) {}

const catalog = `{"apps":[
 {"id":"one","name":{"en":"One","zh":"一"},"compose":"services: {}","env":{"DB":"secret","TOKEN":"import","HOME":"dir","YESNAS":"host","CID":"client-id","CSECRET":"client-secret"},
  "web":{"upstream":"http://127.0.0.1:1"},"redirect":"/apps/one/auth/callback"},
 {"id":"two","name":{"en":"Two"},"compose":"services: {}"},
 {"id":"Bad ID","name":{"en":"x"},"compose":"x"}
]}`

func TestInstall(t *testing.T) {
	store := memory{}
	s := New(store, quiet{})
	envs := map[string]map[string]string{}
	var webs []webapps.App
	clients, fail := 0, true
	s.Fetch = func(context.Context) ([]byte, error) { return []byte(catalog), nil }
	s.Ready = func() bool { return true }
	s.Has = func(name string) bool { return name == "two" || envs[name] != nil } // two was installed by hand; a failed try leaves its project
	s.Folder = func() string { return "/apps" }
	s.Host = func() string { return "http://127.0.0.1:80" }
	s.SavedEnv = func(name string) map[string]string { return envs[name] }
	s.Setup = func(_ context.Context, name, _, _ string, env map[string]string) error {
		envs[name] = env
		if fail {
			return errors.New("no network")
		}
		return nil
	}
	s.Client = func(context.Context, string, []string) (string, string, error) {
		clients++
		return "cid", "csecret", nil
	}
	s.AddWeb = func(_ context.Context, a webapps.App) error { webs = append(webs, a); return nil }
	s.Lang = func(context.Context) string { return "" } // no admin has picked a language yet
	ctx := context.Background()

	if apps, _ := s.apps(ctx); len(apps) != 2 {
		t.Fatalf("bad IDs must be dropped: %d", len(apps))
	}
	_ = store.Save(ctx, key, pending{Apps: []string{"one", "two", "gone"}, Lang: "zh"})
	if err := s.installAll(ctx, pending{Apps: []string{"one", "two", "gone"}, Lang: "zh"}); err == nil {
		t.Fatal("failure not reported")
	}
	var p pending
	_ = store.Load(ctx, key, &p)
	if len(p.Apps) != 1 || p.Apps[0] != "one" {
		t.Fatalf("only the failed app stays picked: %v", p.Apps)
	}
	first := envs["one"]
	if first["DB"] == "" || first["TOKEN"] == "" || first["HOME"] != "/apps/one" || first["YESNAS"] != "http://127.0.0.1:80" || first["CID"] != "cid" || first["CSECRET"] != "csecret" {
		t.Fatalf("env: %v", first)
	}
	db := first["DB"]

	fail = false
	if err := s.installAll(ctx, p); err != nil {
		t.Fatal(err)
	}
	if envs["one"]["DB"] != db || clients != 1 {
		t.Fatalf("a second try must keep the passwords and the sign-in client: %v, %d clients", envs["one"], clients)
	}
	if len(webs) != 1 || webs[0].ID != "one" || webs[0].Name != "一" || webs[0].ImportToken != envs["one"]["TOKEN"] {
		t.Fatalf("embedded app: %+v", webs)
	}
	p = pending{}
	_ = store.Load(ctx, key, &p)
	if len(p.Apps) != 0 {
		t.Fatalf("nothing left to install: %v", p.Apps)
	}
}
