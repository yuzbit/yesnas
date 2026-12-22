// Package starter installs the apps picked in the setup wizard. Which apps are offered, and how each is set up, comes from
// the release center as a signed list, so no app is written into YesNAS. The pick is saved during setup and the apps are
// installed once the system runs from where it was set up to (an internal drive, or a pool it is saved on), in the
// background like any other install. A failed install is tried again later, until it works.
package starter

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/webapps"
)

const (
	key    = "starter_apps"
	source = "Setup"
)

// Text is the same text in each language, by language code (en, zh)
type Text map[string]string

// In picks the text for a language, falling back to English
func (t Text) In(lang string) string {
	if v := t[lang]; v != "" {
		return v
	}
	return t["en"]
}

// App is one entry of the list. Env says what YesNAS puts in each variable of the project's .env:
//
//	secret         a new random password
//	import         the token that lets YesNAS add files to the app (also given to the embedded app)
//	client-id      the app's single sign-on ID, registered with Redirect
//	client-secret  its secret
//	dir            the project's folder
//	host           where the app reaches YesNAS on this machine, e.g. http://127.0.0.1:80
type App struct {
	ID       string            `json:"id"` // the Compose project name and the address segment: /apps/<id>/
	Name     Text              `json:"name"`
	Desc     Text              `json:"desc"`
	Size     string            `json:"size"` // roughly how much it downloads, e.g. 1.5 GB
	Art      []string          `json:"art"`  // SVG paths of its picture, drawn on a 48×48 grid
	Compose  string            `json:"compose"`
	Env      map[string]string `json:"env"`
	Web      *Web              `json:"web"`      // shown inside YesNAS
	Redirect string            `json:"redirect"` // where single sign-on returns to, as a path on the YesNAS site
}

// Web is where an app runs, to show it inside YesNAS
type Web struct {
	Upstream string `json:"upstream"`
	Search   string `json:"search"`
}

type list struct {
	Apps []App `json:"apps"`
}

var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Brief is what the setup page shows
type Brief struct {
	ID   string   `json:"id"`
	Name Text     `json:"name"`
	Desc Text     `json:"desc"`
	Size string   `json:"size"`
	Art  []string `json:"art"`
	// State is installing while it waits or is being installed, installed once its project exists
	State string `json:"state,omitempty"`
}

type pending struct {
	Apps []string `json:"apps"`
	Lang string   `json:"lang,omitempty"` // the language setup was done in, for the names until an admin picks one
	// Begun are the apps whose install was started here: a failed try leaves the project behind,
	// which must not count as installed by hand
	Begun []string `json:"begun,omitempty"`
}

// Store keeps settings (settings.Store)
type Store interface {
	Load(ctx context.Context, key string, v any) error
	Save(ctx context.Context, key string, v any) error
}

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type Service struct {
	store Store
	rec   Recorder
	wake  chan struct{}

	Fetch    func(ctx context.Context) ([]byte, error)                                        // the signed list from the release center
	Ready    func() bool                                                                      // the system runs from where it was set up to
	Has      func(name string) bool                                                           // a project or container has this name
	Folder   func() string                                                                    // where new apps go
	Host     func() string                                                                    // YesNAS's own address on this machine
	SavedEnv func(name string) map[string]string                                              // a project's .env from an earlier try
	Setup    func(ctx context.Context, name, title, yaml string, env map[string]string) error // deploy and wait
	Client   func(ctx context.Context, name string, redirects []string) (id, secret string, err error)
	AddWeb   func(ctx context.Context, a webapps.App) error
	Lang     func(ctx context.Context) string // the language the admins use

	mu     sync.Mutex
	adding sync.Mutex // one add at a time, so two don't overwrite each other's pick
	cached []App
	at     time.Time
}

func New(store Store, rec Recorder) *Service {
	return &Service{store: store, rec: rec, wake: make(chan struct{}, 1)}
}

// apps reads the list, from memory when it was read in the last ten minutes
func (s *Service) apps(ctx context.Context) ([]App, error) {
	s.mu.Lock()
	if s.cached != nil && time.Since(s.at) < 10*time.Minute {
		defer s.mu.Unlock()
		return s.cached, nil
	}
	s.mu.Unlock()
	b, err := s.Fetch(ctx)
	if err != nil {
		return nil, err
	}
	var l list
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, errors.New("The list of apps is malformed")
	}
	out := []App{}
	for _, a := range l.Apps {
		if validID.MatchString(a.ID) && a.Compose != "" && a.Name.In("en") != "" {
			out = append(out, a)
		}
	}
	s.mu.Lock()
	s.cached, s.at = out, time.Now()
	s.mu.Unlock()
	return out, nil
}

// Ours says id is one of the apps of the list, as last read; the list is read in the background when it hasn't been yet,
// so this never waits for the release center
func (s *Service) Ours(id string) bool {
	s.mu.Lock()
	apps := s.cached
	s.mu.Unlock()
	if apps == nil {
		go func() { _, _ = s.apps(context.Background()) }()
	}
	return slices.ContainsFunc(apps, func(a App) bool { return a.ID == id })
}

// Installing says id was picked and waits to be installed, or is being installed
func (s *Service) Installing(ctx context.Context, id string) bool {
	var p pending
	_ = s.store.Load(ctx, key, &p)
	return slices.Contains(p.Apps, id)
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/setup/apps", s.offer)
	mux.HandleFunc("POST /api/v1/setup/apps", s.pick)
	mux.HandleFunc("POST /api/v1/setup/apps/{id}", s.add)
}

// offer lists the apps for the setup page; none when the release center can't be reached, as they couldn't be installed anyway
func (s *Service) offer(w http.ResponseWriter, r *http.Request) {
	if !auth.IsAdmin(r.Context()) {
		httpx.Fail(w, http.StatusForbidden, "Only admins can do this")
		return
	}
	out := []Brief{}
	apps, err := s.apps(r.Context())
	if err != nil {
		slog.Warn("apps for setup", "err", err)
	}
	var p pending
	_ = s.store.Load(r.Context(), key, &p)
	for _, a := range apps {
		state := ""
		switch {
		case slices.Contains(p.Apps, a.ID):
			state = "installing"
		case s.Has(a.ID):
			state = "installed"
		}
		out = append(out, Brief{a.ID, a.Name, a.Desc, a.Size, a.Art, state})
	}
	httpx.JSON(w, out)
}

// add installs one app of the list after setup, from the App Store, in the background like the apps picked in setup
func (s *Service) add(w http.ResponseWriter, r *http.Request) {
	if !auth.IsAdmin(r.Context()) {
		httpx.Fail(w, http.StatusForbidden, "Only admins can do this")
		return
	}
	id := r.PathValue("id")
	apps, err := s.apps(r.Context())
	if err != nil {
		httpx.Fail(w, http.StatusBadGateway, "Couldn't reach the release center")
		return
	}
	if !slices.ContainsFunc(apps, func(a App) bool { return a.ID == id }) {
		httpx.Fail(w, http.StatusNotFound, "No such app")
		return
	}
	s.adding.Lock()
	defer s.adding.Unlock()
	var p pending
	if err := s.store.Load(r.Context(), key, &p); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "Saving failed")
		return
	}
	if !slices.Contains(p.Apps, id) {
		if s.Has(id) {
			httpx.Fail(w, http.StatusConflict, "Already installed")
			return
		}
		p.Apps = append(p.Apps, id)
		if err := s.store.Save(r.Context(), key, p); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "Saving failed")
			return
		}
	}
	s.poke()
	httpx.JSON(w, map[string]bool{"ok": true})
}

// pick saves the apps to install; they are installed once the system runs from where it was set up to
func (s *Service) pick(w http.ResponseWriter, r *http.Request) {
	if !auth.IsAdmin(r.Context()) {
		httpx.Fail(w, http.StatusForbidden, "Only admins can do this")
		return
	}
	var in pending
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || len(in.Apps) > 20 || len(in.Lang) > 8 {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	var keep []string
	for _, id := range in.Apps {
		if validID.MatchString(id) && !slices.Contains(keep, id) {
			keep = append(keep, id)
		}
	}
	if err := s.store.Save(r.Context(), key, pending{Apps: keep, Lang: in.Lang}); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "Saving failed")
		return
	}
	slog.Info("apps picked in setup", "apps", keep)
	s.poke()
	httpx.JSON(w, map[string]bool{"ok": true})
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run installs the picked apps once the system is ready, trying again later after a failure
func (s *Service) Run(ctx context.Context) error {
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-time.After(max(wait, 30*time.Second)):
		}
		var p pending
		if err := s.store.Load(ctx, key, &p); err != nil || len(p.Apps) == 0 || !s.Ready() {
			continue
		}
		if err := s.installAll(ctx, p); err != nil {
			wait = min(max(2*wait, time.Minute), time.Hour)
			slog.Warn("install apps picked in setup", "err", err, "again in", wait)
			continue
		}
		wait = 0
	}
}

// installAll installs the apps in order and forgets each one that is done. An app no longer in the list is dropped
func (s *Service) installAll(ctx context.Context, p pending) error {
	apps, err := s.apps(ctx)
	if err != nil {
		return err
	}
	lang := cmp.Or(s.Lang(ctx), p.Lang)
	left := slices.Clone(p.Apps)
	var failed error
	for _, id := range p.Apps {
		i := slices.IndexFunc(apps, func(a App) bool { return a.ID == id })
		if i >= 0 && (slices.Contains(p.Begun, id) || !s.Has(id)) {
			if !slices.Contains(p.Begun, id) {
				p.Begun = append(p.Begun, id)
				if err := s.store.Save(ctx, key, pending{Apps: left, Lang: p.Lang, Begun: p.Begun}); err != nil {
					return err
				}
			}
			if err := s.install(ctx, apps[i], lang); err != nil {
				s.rec.Record(events.Error, source, fmt.Sprintf("Couldn't install %s: %s. It will be tried again later", apps[i].Name.In(lang), err))
				failed = errors.Join(failed, err)
				continue
			}
		}
		left = slices.DeleteFunc(left, func(x string) bool { return x == id })
		if err := s.store.Save(ctx, key, pending{Apps: left, Lang: p.Lang, Begun: p.Begun}); err != nil {
			return err
		}
	}
	return failed
}

func (s *Service) install(ctx context.Context, a App, lang string) error {
	name := a.Name.In(lang)
	env := map[string]string{}
	old := s.SavedEnv(a.ID) // an earlier try: its database was made with these passwords
	token := ""
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k := range a.Env {
			if !yield(k) {
				return
			}
		}
	}) {
		if v, ok := old[k]; ok && v != "" {
			env[k] = v
		}
		switch a.Env[k] {
		case "secret", "import":
			if env[k] == "" {
				env[k] = rand.Text()
			}
			if a.Env[k] == "import" {
				token = env[k]
			}
		case "dir":
			env[k] = filepath.Join(s.Folder(), a.ID)
		case "host":
			env[k] = s.Host()
		case "client-id", "client-secret":
		default:
			return fmt.Errorf("unknown value %q for %s", a.Env[k], k)
		}
	}
	if a.Redirect != "" {
		idKey, secretKey := "", ""
		for k, v := range a.Env {
			switch v {
			case "client-id":
				idKey = k
			case "client-secret":
				secretKey = k
			}
		}
		if idKey != "" && secretKey != "" && (env[idKey] == "" || env[secretKey] == "") {
			id, secret, err := s.Client(ctx, name, []string{a.Redirect})
			if err != nil {
				return err
			}
			env[idKey], env[secretKey] = id, secret
		}
	}
	if err := s.Setup(ctx, a.ID, name, a.Compose, env); err != nil {
		return err
	}
	if a.Web != nil {
		if err := s.AddWeb(ctx, webapps.App{ID: a.ID, Name: name, Upstream: a.Web.Upstream, Search: a.Web.Search, ImportToken: token}); err != nil {
			return err
		}
	}
	s.rec.Record(events.OK, source, "Installed "+name)
	return nil
}
