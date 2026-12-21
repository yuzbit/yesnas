package webapps

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"yesnas/internal/tasks"
)

// Engine is YesNAS's recognition service on this machine. It listens on this machine only, so only apps that run here can use it.
// When is when pictures are recognized, see tasks.Hold. Off stops recognizing what is in them, NoFaces looking for faces.
type Engine struct {
	URL, Token, Model, When string
	Off, NoFaces            bool
}

// multilingual is the set only newer versions of the app have; an older one keeps to the balanced set.
const multilingual = "multilingual"

// tiers are the app's names for its sets of models, by the search model YesNAS uses
var tiers = map[string]string{"clipstral-1b": multilingual, "chinese-clip-vit-b-16": "lite", "chinese-clip-vit-l-14": "balanced", "chinese-clip-vit-h-14": "quality"}

// schedule is what the app calls the time YesNAS recognizes pictures at.
type schedule struct {
	Schedule string `json:"schedule"`
	Start    int    `json:"night_start"`
	End      int    `json:"night_end"`
}

// follow returns the app's schedule changed to YesNAS's. The app can't wait for a certain time: it keeps its own until then.
func (now schedule) follow(when string) schedule {
	switch at, _ := strings.CutPrefix(when, "at:"); {
	case when == tasks.Night:
		return schedule{"night", tasks.Dusk, tasks.Dawn}
	case when == tasks.Idle:
		now.Schedule = "idle"
	default:
		if ms, _ := strconv.ParseInt(at, 10, 64); time.UnixMilli(ms).Before(time.Now()) {
			now.Schedule = "always"
		}
	}
	return now
}

// link lets an app use YesNAS's recognition service, so nobody has to copy an address and a token, and keeps it on the
// model and schedule chosen in YesNAS.
// An app that was told to use another machine keeps doing so, and so does one that can't reach the service.
func (s *Service) link(ctx context.Context, app App, user string) error {
	e, ok := s.Engine(ctx)
	if !ok {
		return nil
	}
	send := func(method, path string, in, out any) error {
		var body []byte
		if in != nil {
			body, _ = json.Marshal(in)
		}
		b, err := ask(ctx, app, user, method, path, body)
		if err != nil || out == nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	var now struct {
		Endpoint struct {
			Mode     string `json:"mode"`
			URL      string `json:"remote_url"`
			HasToken bool   `json:"has_token"`
		} `json:"endpoint"`
		Connected bool             `json:"connected"`
		Config    *json.RawMessage `json:"config"` // missing when the token is wrong
		Tier      string           `json:"tier"`
		Auto      bool             `json:"tier_auto"`
		Tiers     []string         `json:"tiers"` // missing in an older app
	}
	if err := send(http.MethodGet, "ai/status", nil, &now); err != nil {
		return err
	}
	if now.Endpoint.Mode == "remote" && !local(now.Endpoint.URL) {
		return nil
	}
	ours := now.Endpoint.Mode == "remote" && now.Endpoint.URL == e.URL && now.Endpoint.HasToken && (now.Config != nil || !now.Connected)
	to := map[string]string{"mode": "remote", "url": e.URL, "token": e.Token}
	if !ours {
		var test struct{ OK bool }
		if err := send(http.MethodPost, "ai/test", to, &test); err != nil || !test.OK {
			return err
		}
	}
	// Before the service: left to itself, the app picks the largest model as soon as it sees a graphics card, even with little memory.
	// With the model YesNAS uses, only one is kept in memory.
	tier := tiers[e.Model]
	if tier == multilingual && !slices.Contains(now.Tiers, tier) {
		tier = "balanced"
	}
	if tier != "" && (now.Auto || now.Tier != tier) {
		if err := send(http.MethodPut, "ai/tier", map[string]string{"tier": tier}, nil); err != nil {
			return err
		}
		slog.Info("the app now uses the same recognition model", "app", app.ID, "tier", tier)
	}
	if !ours {
		if err := send(http.MethodPut, "ai/endpoint", to, nil); err != nil {
			return err
		}
		slog.Info("the app now uses the recognition service", "app", app.ID)
	}
	var perf struct {
		Settings struct {
			schedule
			// missing in an app that can't turn them off
			LookOff  *bool `json:"look_off"`
			FacesOff *bool `json:"faces_off"`
		}
	}
	if err := send(http.MethodGet, "perf", nil, &perf); err != nil {
		return nil // an older app, whose schedule can't be changed from here
	}
	set := perf.Settings
	change := map[string]any{}
	if want := set.follow(e.When); want != set.schedule {
		change["schedule"], change["night_start"], change["night_end"] = want.Schedule, want.Start, want.End
	}
	if set.LookOff != nil && *set.LookOff != e.Off {
		change["look_off"] = e.Off
	}
	if set.FacesOff != nil && *set.FacesOff != e.NoFaces {
		change["faces_off"] = e.NoFaces
	}
	if len(change) > 0 {
		return send(http.MethodPut, "perf", change, nil)
	}
	return nil
}

func local(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

// Follow passes changed recognition settings on to the apps soon.
func (s *Service) Follow() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Faces is how far the Photos app got looking for faces: done, left, and how many a minute lately. ok is false when it can't say,
// or can't stop looking.
func (s *Service) Faces(ctx context.Context) (done, left int, pace float64, ok bool) {
	app, found := s.app("photos")
	if !found || app.ImportToken == "" || s.Admins == nil {
		return 0, 0, 0, false
	}
	for _, name := range s.Admins(ctx) {
		b, err := ask(ctx, app, name, http.MethodGet, "perf", nil)
		if e := (appError{}); errors.As(err, &e) && (e.code == http.StatusUnauthorized || e.code == http.StatusForbidden) {
			continue // not a user of the app: try the next one
		}
		var perf struct {
			Faces *struct {
				Done, Left int
				Pace       float64
			}
		}
		if err != nil || json.Unmarshal(b, &perf) != nil || perf.Faces == nil {
			return 0, 0, 0, false
		}
		return perf.Faces.Done, perf.Faces.Left, perf.Faces.Pace, true
	}
	return 0, 0, 0, false
}

// Run keeps the apps connected to the recognition service (its address and token change when it is installed again) and on its settings.
func (s *Service) Run(ctx context.Context) error {
	go s.trackDownloads(ctx)
	for wait := 10 * time.Second; ; wait = time.Minute {
		select {
		case <-ctx.Done():
			return nil
		case <-s.changed:
		case <-time.After(wait):
		}
		s.linkAll(ctx)
	}
}

func (s *Service) linkAll(ctx context.Context) {
	if s.Engine == nil || s.Admins == nil {
		return
	}
	app, ok := s.app("photos")
	if !ok || app.ImportToken == "" {
		return
	}
	for _, name := range s.Admins(ctx) {
		err := s.link(ctx, app, name)
		if e := (appError{}); errors.As(err, &e) && (e.code == http.StatusUnauthorized || e.code == http.StatusForbidden) {
			continue // not an admin in the app: try the next one
		}
		if err != nil && ctx.Err() == nil {
			slog.Debug("hand the recognition service to the app", "app", app.ID, "err", err)
		}
		return
	}
}
