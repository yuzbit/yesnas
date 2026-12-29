// Package webapps puts other web apps inside YesNAS. Each one is served through a reverse proxy at /apps/<id>/ on
// the YesNAS address, so its pages can sit in a frame under the YesNAS navigation, on the same site as YesNAS.
//
// The app is told where it sits with X-Forwarded-Prefix (/apps/<id>) and keeps its own sign-in (its own cookie);
// YesNAS's session cookie is never passed on. X-Host-User says who is signed in to YesNAS (the same number as "sub" in
// single sign-on, "0" for nobody), so an app can drop a sign-in left over from another YesNAS user. An app can also offer a search address that the ⌘K palette asks.
// Admins add apps; everyone signed in sees the list (without the upstream addresses).
package webapps

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"yesnas/internal/auth"
	"yesnas/internal/files"
	"yesnas/internal/httpx"
	"yesnas/internal/settings"
)

const key = "web_apps"

// App is one embedded web app
type App struct {
	ID       string `json:"id"`                 // the address segment: /apps/<id>/
	Name     string `json:"name"`               // shown in the navigation
	Upstream string `json:"upstream,omitempty"` // where it really runs, e.g. http://127.0.0.1:2283 (admins only)
	Search   string `json:"search,omitempty"`   // the app's search path for ⌘K, e.g. /api/search/brief
	// lets YesNAS add files to the app for its users (see import.go). It can be set, but is never sent back
	ImportToken string `json:"importToken,omitempty"`
	// tells the web page that a token is set; not stored
	CanImport bool `json:"canImport,omitempty"`
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func (a App) check() error {
	if !idPattern.MatchString(a.ID) {
		return errors.New("The ID can only use lowercase letters, digits and -")
	}
	if strings.TrimSpace(a.Name) == "" {
		return errors.New("Enter a name")
	}
	u, err := url.Parse(a.Upstream)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("The address must be like http://127.0.0.1:2283")
	}
	if a.Search != "" && (!strings.HasPrefix(a.Search, "/") || strings.HasPrefix(a.Search, "//")) {
		return errors.New("The search path must start with /")
	}
	if strings.ContainsFunc(a.ImportToken, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("The import token can't have spaces or special characters")
	}
	return nil
}

type Service struct {
	Open func(ctx context.Context, path string) (*files.Folder, error) // opens a folder the user may read in Files
	Jobs Jobs
	// for apps that read storage themselves (see sources.go): the context of a user by name, what that user may do in a folder, and their photos folder
	ActAs  func(ctx context.Context, name string) (context.Context, bool, error)
	Access func(ctx context.Context, path string) (files.Access, error)
	Home   func(ctx context.Context) (files.Home, error)
	// everyone there is and whether they may use an app, so that it keeps its own members in step
	People func(ctx context.Context, app string) (list []auth.AppPerson, last int64, err error)

	// User is the number of the user signed in to YesNAS in this browser, 0 for nobody and for someone who may not use this app;
	// ok is false when YesNAS doesn't ask for a sign-in
	User func(r *http.Request, app string) (id int64, ok bool)
	// May says the user signed in may use an app; the others aren't told about it
	May func(r *http.Request, app string) bool

	// the recognition service apps may use (see engine.go), and the names of the admins
	Engine func(context.Context) (Engine, bool)
	Admins func(ctx context.Context) []string
	// Gone says an app YesNAS installed itself has no Compose project any more, so it isn't listed: one deleted
	// before YesNAS removed its entry together with its project still had its place in the navigation
	Gone func(id string) bool

	ctx     context.Context // ends with the program
	store   *settings.Store
	turn    chan struct{} // held by the import that is running
	changed chan struct{} // recognition settings were changed
	mu      sync.Mutex
	apps    []App
	proxy   map[string]*httputil.ReverseProxy
	running map[string]bool // imports that are running or waiting
}

func New(ctx context.Context, s *settings.Store) (*Service, error) {
	svc := &Service{ctx: ctx, store: s, turn: make(chan struct{}, 1), changed: make(chan struct{}, 1), running: map[string]bool{}}
	var apps []App
	if err := s.Load(ctx, key, &apps); err != nil {
		return nil, err
	}
	svc.set(apps)
	return svc, nil
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/webapps", s.list)
	mux.HandleFunc("PUT /api/v1/webapps", s.save)
	mux.HandleFunc("POST /api/v1/webapps/{id}/import", s.importFolder)
	mux.HandleFunc("POST /api/v1/webapps/{id}/sources/check", s.checkSource)
	mux.HandleFunc("POST /api/v1/webapps/{id}/home", s.photosHome)
	mux.HandleFunc("POST /api/v1/webapps/{id}/members", s.members)
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		mux.HandleFunc(m+" /api/v1/webapps/{id}/api/{path...}", s.manage)
	}
	// one pattern per method: a bare "/apps/" would clash with the site's "GET /"
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		mux.HandleFunc(m+" /apps/", s.serve)
	}
}

// set swaps in a new list and builds a proxy for each app
func (s *Service) set(apps []App) {
	proxies := map[string]*httputil.ReverseProxy{}
	for _, a := range apps {
		u, err := url.Parse(a.Upstream)
		if err != nil {
			continue
		}
		proxies[a.ID] = newProxy(a.ID, u)
	}
	s.mu.Lock()
	s.apps, s.proxy = apps, proxies
	s.mu.Unlock()
}

func newProxy(id string, target *url.URL) *httputil.ReverseProxy {
	prefix := "/apps/" + id
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = target.Path + strings.TrimPrefix(pr.In.URL.Path, prefix)
			pr.Out.URL.RawPath = ""
			pr.Out.Host = pr.In.Host // the app builds its own addresses (sign-in callback) from the YesNAS address
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Prefix", prefix)
			// only YesNAS itself may act for a user (see tus.go)
			pr.Out.Header.Del("X-On-Behalf-Of")
			pr.Out.Header.Del("X-Import-Token")
			dropOwnCookies(pr.Out)
		},
		ModifyResponse: func(res *http.Response) error {
			// may sit in a YesNAS frame, never in another site's
			if res.Header.Get("X-Frame-Options") == "" {
				res.Header.Set("X-Frame-Options", "SAMEORIGIN")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Warn("web app unreachable", "app", id, "err", err)
			httpx.Fail(w, http.StatusBadGateway, "This app isn't running")
		},
	}
}

// dropOwnCookies removes YesNAS's session cookies from a request going to an app
func dropOwnCookies(r *http.Request) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if !auth.IsSessionCookie(c.Name) {
			r.AddCookie(c)
		}
	}
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	id, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/apps/"), "/")
	s.mu.Lock()
	p := s.proxy[id]
	s.mu.Unlock()
	if p == nil {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/apps/"+id {
		http.Redirect(w, r, "/apps/"+id+"/", http.StatusMovedPermanently)
		return
	}
	// the guard said DENY for YesNAS's own pages; the app's reply decides (SAMEORIGIN if it says nothing)
	w.Header().Del("X-Frame-Options")
	s.tellUser(r, id)
	p.ServeHTTP(w, r)
}

const userHeader = "X-Host-User"

// tellUser puts who is signed in to YesNAS on a request going to an app; what the browser sent under that name is dropped
func (s *Service) tellUser(r *http.Request, app string) {
	r.Header.Del(userHeader)
	if s.User == nil {
		return
	}
	if id, ok := s.User(r, app); ok {
		r.Header.Set(userHeader, strconv.FormatInt(id, 10))
	}
}

// public is the list as sent to the web page: the import tokens stay here
func public(apps []App) []App {
	out := append([]App{}, apps...)
	for i := range out {
		out[i].CanImport, out[i].ImportToken = out[i].ImportToken != "", ""
	}
	return out
}

// list is the apps for the navigation; only admins see where they run
func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	apps := public(s.apps)
	s.mu.Unlock()
	if s.Gone != nil {
		apps = slices.DeleteFunc(apps, func(a App) bool { return s.Gone(a.ID) })
	}
	if s.May != nil {
		apps = slices.DeleteFunc(apps, func(a App) bool { return !s.May(r, a.ID) })
	}
	if !auth.IsAdmin(r.Context()) {
		for i := range apps {
			apps[i].Upstream = ""
		}
	}
	httpx.JSON(w, apps)
}

// Add puts an app into the list, or replaces the one with the same ID.
func (s *Service) Add(ctx context.Context, a App) error {
	a.Name, a.Upstream, a.CanImport = strings.TrimSpace(a.Name), strings.TrimRight(strings.TrimSpace(a.Upstream), "/"), false
	if err := a.check(); err != nil {
		return err
	}
	s.mu.Lock()
	apps := slices.DeleteFunc(slices.Clone(s.apps), func(x App) bool { return x.ID == a.ID })
	s.mu.Unlock()
	apps = append(apps, a)
	if err := s.store.Save(ctx, key, apps); err != nil {
		return err
	}
	s.set(apps)
	slog.Info("web app added", "id", a.ID)
	return nil
}

// Remove takes an app out of the list; one that isn't there is no error
func (s *Service) Remove(ctx context.Context, id string) error {
	s.mu.Lock()
	apps := slices.DeleteFunc(slices.Clone(s.apps), func(x App) bool { return x.ID == id })
	same := len(apps) == len(s.apps)
	s.mu.Unlock()
	if same {
		return nil
	}
	if err := s.store.Save(ctx, key, apps); err != nil {
		return err
	}
	s.set(apps)
	slog.Info("web app removed", "id", id)
	return nil
}

func (s *Service) save(w http.ResponseWriter, r *http.Request) {
	var apps []App
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&apps); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	s.mu.Lock()
	old := s.apps
	s.mu.Unlock()
	seen := map[string]bool{}
	for i := range apps {
		apps[i].Name = strings.TrimSpace(apps[i].Name)
		apps[i].Upstream = strings.TrimRight(strings.TrimSpace(apps[i].Upstream), "/")
		if err := apps[i].check(); err != nil {
			httpx.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if seen[apps[i].ID] {
			httpx.Fail(w, http.StatusBadRequest, "Two apps can't use the same ID")
			return
		}
		seen[apps[i].ID] = true
		// the web page never gets the token, so without one the app keeps the one it had
		apps[i].CanImport = false
		if j := slices.IndexFunc(old, func(a App) bool { return a.ID == apps[i].ID }); j >= 0 && apps[i].ImportToken == "" {
			apps[i].ImportToken = old[j].ImportToken
		}
	}
	if apps == nil {
		apps = []App{}
	}
	if err := s.store.Save(r.Context(), key, apps); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "Saving failed")
		return
	}
	s.set(apps)
	slog.Info("web apps saved", "count", len(apps))
	httpx.JSON(w, public(apps))
}
