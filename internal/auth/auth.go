// Package auth manages login: the admin is created the first time the web page is opened, and after that every endpoint requires login.
package auth

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/postgres"
	"yesnas/internal/settings"
)

const (
	cookie     = "yesnas_web"
	tlsCookie  = "yesnas_tls" // the browser does not let HTTP overwrite a same-named HTTPS cookie, so they are separate
	guardKey   = "login-guard"
	prefix     = "/api/v1/auth"
	iterations = 600_000
	minLength  = 8
	recheck    = time.Minute // how long the login cache lasts before asking the database again
	maxLength  = 256

	longSession  = 30 * 24 * time.Hour
	shortSession = 24 * time.Hour

	maxFails    = 5  // pause login after this many consecutive wrong attempts from the same address
	maxAccount  = 10 // pause an account after this many wrong attempts from the internet; the home network is not paused
	lockFor     = 30 * time.Minute
	maxCounters = 10000
)

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type failures struct {
	n     int
	until time.Time
}

type Service struct {
	store *Store
	prefs *settings.Store
	rec   Recorder
	// OnLogin is called after the password is verified, to sync the share password; must not block
	OnLogin func(id int64, password string)
	// GroupPerm returns the permissions the user gets from their groups
	GroupPerm func(id int64) Perm
	// GroupsOf returns the user's self-made groups; single sign-on uses them to limit who can use which app
	GroupsOf GroupsOf
	op       provider
	// When FixedAdmin is not empty, the first admin can only be created with this name (from config.ini on a USB stick system)
	FixedAdmin string
	// Storage returns where a USB stick system keeps its changes, see system.LiveStorage; the web page shows a hint based on it
	Storage func() string
	// Reserved checks on a USB stick system whether the first admin's name can serve as a system account; empty when not a USB stick system
	Reserved func(name string) error
	// Locked says this username cannot be changed: a system account has the same name
	Locked func(name string) bool
	// First is called after the first admin is created
	First func(ctx context.Context, name string)
	// My is the ID used by go.yesnas.com, empty when not enabled; in means already logged in
	My func(in bool) any
	// Setting says the setup wizard is in progress, or finished and waiting for a restart
	Setting func() bool
	// OnPassword changes the share password first when a user changes their own password
	OnPassword func(ctx context.Context, id int64, password string) error
	// CanRecover says email can be sent, so the login page can recover passwords; SendRecover sends the reset link to the user's email
	CanRecover  func() bool
	SendRecover func(ctx context.Context, u User, token, lang string) error
	reset       recovery
	// PasswordChanged is called after a user changes their own password, to send a notification email; must not block
	PasswordChanged func(id int64)
	guard           atomic.Bool // pause login after too many wrong attempts
	// only one password is computed at a time: this prevents concurrent guessing and keeps floods of login requests from dragging down the CPU
	hashing  sync.Mutex
	fails    map[string]failures // protected by hashing
	ceremony ceremonies          // passkey requests waiting for the browser
	known    sync.Map            // passwords verified over WebDAV, see Verify

	mu    sync.RWMutex
	cache map[[32]byte]session

	links struct { // avatar links for lists, by user name; see AvatarLinks
		mu sync.Mutex
		m  map[string]string
	}
}

func New(s *Store, p *settings.Store, r Recorder) *Service {
	a := &Service{store: s, prefs: p, rec: r, fails: map[string]failures{}, cache: map[[32]byte]session{}}
	a.guard.Store(true)
	return a
}

func (s *Service) Run(ctx context.Context) error {
	on := true
	if err := s.prefs.Load(ctx, guardKey, &on); err != nil {
		return err
	}
	s.guard.Store(on)
	return nil
}

func (s *Service) Guarded() bool { return s.guard.Load() }

// SetGuard turns login protection on or off.
func (s *Service) SetGuard(ctx context.Context, on bool) error {
	if err := s.prefs.Save(ctx, guardKey, on); err != nil {
		return err
	}
	s.guard.Store(on)
	return nil
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+prefix, s.status)
	mux.HandleFunc("POST "+prefix+"/setup", s.setup)
	mux.HandleFunc("POST "+prefix+"/login", s.login)
	mux.HandleFunc("POST "+prefix+"/logout", s.logout)
	mux.HandleFunc("POST "+prefix+"/password", s.password)
	mux.HandleFunc("POST "+prefix+"/forgot", s.forgot)
	mux.HandleFunc("POST "+prefix+"/reset", s.resetPassword)
	mux.HandleFunc("POST "+prefix+"/two-on", s.twoOn)
	mux.HandleFunc("POST "+prefix+"/two-off", s.twoOff)
	mux.HandleFunc("POST "+prefix+"/avatar", s.setAvatar)
	mux.HandleFunc("GET "+prefix+"/profile", s.profile)
	mux.HandleFunc("POST "+prefix+"/profile", s.profile)
	mux.HandleFunc("POST "+prefix+"/ui", s.setUI)
	mux.HandleFunc("POST "+prefix+"/fav", s.setFav)
	s.ssoRoutes(mux)
	s.passkeyRoutes(mux)
}

// Fresh means there are no accounts yet and setup is happening for the first time.
func (s *Service) Fresh(ctx context.Context) bool {
	empty, err := s.store.empty(ctx)
	return err == nil && empty
}

// Require makes every endpoint except login require login first; the web files themselves contain no data and need no blocking.
func (s *Service) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		open := !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == prefix || strings.HasPrefix(r.URL.Path, prefix+"/") || appCall(r)
		if !open {
			got, err := s.member(r)
			if err != nil {
				unavailable(w, err)
				return
			}
			shares := got.sharesOnly() && sharesCall(r)
			if got.name == "" || !shares && !got.web() {
				httpx.Fail(w, http.StatusUnauthorized, "Sign in first")
				return
			}
			msg := s.far(r, got)
			if msg == "" && !shares {
				msg = s.allow(r, got)
			}
			if msg != "" {
				httpx.Fail(w, http.StatusForbidden, msg)
				return
			}
			// logs written while handling this request carry the operator
			defer events.Acting(got.name)()
			if shares {
				r = r.WithContext(sharesScope(r.Context(), got.name))
			} else {
				r = r.WithContext(scope(r.Context(), got.name, got.role, got.perm))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// scope puts the user and the folders they can use into the context, for Name, IsAdmin and CheckPath.
func scope(ctx context.Context, name, role string, perm Perm) context.Context {
	ctx = context.WithValue(ctx, nameKey{}, name)
	if role == Admin {
		return ctx
	}
	// your own personal folder is always usable; if the file is read-only, it is read-only too
	data := slices.Clone(perm.Data)
	if PersonalDir != nil {
		if p := PersonalDir(name); p != "" {
			data = append(data, Folder{Path: p, Write: perm.Apps["files"] >= Edit})
		}
	}
	// shared folders you can use are also usable on the web page, with the same read/write access as the share
	if SharedDirs != nil {
		for _, f := range SharedDirs(name) {
			data = append(data, Folder{Path: f.Path, Write: f.Write && perm.Apps["files"] >= Edit})
		}
	}
	return context.WithValue(ctx, pathKey{}, data)
}

// sharesScope is scope for a member without "Files": only the shared folders they can use, with the same read/write access as the share.
func sharesScope(ctx context.Context, name string) context.Context {
	data := []Folder{} // never nil: without a list everything would be allowed
	if SharedDirs != nil {
		data = append(data, SharedDirs(name)...)
	}
	return context.WithValue(context.WithValue(context.WithValue(ctx, nameKey{}, name), pathKey{}, data), sharesKey{}, true)
}

// who returns the current logged-in username, empty if not logged in.
func (s *Service) who(r *http.Request) (string, error) {
	got, err := s.session(r)
	return got.name, err
}

// CookieUser returns the user already logged in in the browser (including members who can only use shared folders); ok is false if there is none or it can't be used from here. Used when WebDAV is opened in a browser.
func (s *Service) CookieUser(r *http.Request) (id int64, name string, ok bool) {
	got, err := s.lookup(r)
	if err != nil || got.id == 0 || time.Now().After(got.expires) || !got.perm.Remote && !inside(r.Context(), visitor(r)) {
		return 0, "", false
	}
	return got.id, got.name, true
}

// AppUser is CookieUser for an embedded app: someone who may not use the app counts as nobody there.
func (s *Service) AppUser(r *http.Request, app string) int64 {
	id, _, ok := s.CookieUser(r)
	if !ok {
		return 0
	}
	if got, err := s.lookup(r); err != nil || !MayApp(got.role, got.perm, app) {
		return 0
	}
	return id
}

// MayUse says the user signed in may use an embedded app.
func (s *Service) MayUse(r *http.Request, app string) bool {
	got, err := s.lookup(r)
	return err == nil && MayApp(got.role, got.perm, app)
}

// Visitor is the visitor's address; when coming in through the local reverse proxy (remote access), it takes the address the proxy forwards.
func Visitor(r *http.Request) string { return visitor(r) }

// session returns the current logged-in user and permissions, with an empty name if not logged in. A member who can't use the web page counts as not logged in.
func (s *Service) session(r *http.Request) (session, error) {
	got, err := s.member(r)
	if err != nil || !got.web() {
		return session{}, err
	}
	return got, nil
}

// member returns the current logged-in user whether or not they can use the web page, with an empty name if not logged in. The mobile app also lets in members who can only use shared folders.
func (s *Service) member(r *http.Request) (session, error) {
	got, err := s.lookup(r)
	if err != nil || time.Now().After(got.expires) {
		return session{}, err
	}
	return got, nil
}

// lookup returns the logged-in user whether or not they can use the web page; with single sign-on, a member who can only use apps such as the photo album also counts as logged in.
func (s *Service) lookup(r *http.Request) (session, error) {
	c, err := r.Cookie(cookieName(r))
	if err != nil {
		return session{}, nil
	}
	token := sha256.Sum256([]byte(c.Value))
	s.mu.RLock()
	got, ok := s.cache[token]
	s.mu.RUnlock()
	if !ok || time.Since(got.checked) > recheck {
		got, err = s.store.session(r.Context(), token[:])
		if errors.Is(err, sql.ErrNoRows) {
			return session{}, nil
		}
		if err != nil {
			return session{}, err
		}
		got.perm = s.Effective(got.id, got.role, got.own)
		got.checked = time.Now()
		s.mu.Lock()
		s.cache[token] = got
		s.mu.Unlock()
	}
	return got, nil
}

type status struct {
	Name      string `json:"name"`                 // logged-in user; empty means not logged in
	Setup     bool   `json:"setup"`                // there are no accounts yet; one must be created first
	AdminName string `json:"admin_name,omitempty"` // fixed name when creating the admin
	Storage   string `json:"storage,omitempty"`    // USB stick system: temporary, unavailable, pending
	Wizard    bool   `json:"wizard,omitempty"`     // the web page opens the setup wizard
	My        any    `json:"my,omitempty"`
	// at login, the password was right, but
	Code   bool `json:"code,omitempty"`   // a verification code is also needed
	Member bool `json:"member,omitempty"` // can only access shared folders; can change the password here
	// when not logged in: whether the password can be recovered by email
	Recover bool `json:"recover,omitempty"`
	// avatar: empty means none; preset:name is a built-in cartoon avatar, data:image/... is an uploaded image (already shrunk)
	Avatar   string   `json:"avatar,omitempty"`
	FullName string   `json:"fullName,omitempty"` // only for the mobile app
	UI       *UI      `json:"ui,omitempty"`       // theme and language
	Fav      []string `json:"fav,omitempty"`      // home page shortcuts, the same on every device
	Admin    bool     `json:"admin,omitempty"`
	Perm     *Perm    `json:"perm,omitempty"` // actual permissions; the web page shows features accordingly
}

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	who := s.session
	if r.URL.Query().Has("app") {
		who = s.member
	}
	got, err := who(r)
	if err != nil {
		unavailable(w, err)
		return
	}
	name := got.name
	out := status{Name: name}
	if s.My != nil {
		out.My = s.My(name != "")
	}
	if s.Storage != nil {
		out.Storage = s.Storage()
	}
	if name != "" {
		_ = s.prefs.Load(r.Context(), avatarKey(name), &out.Avatar)
		if r.URL.Query().Has("app") {
			if out.FullName, err = s.store.fullName(r.Context(), got.id); err != nil {
				unavailable(w, err)
				return
			}
		}
		// send only what the user chose; if never chosen, the web page uses the browser's choice, not overridden by "follow system"
		_ = s.prefs.Load(r.Context(), uiKey(name), &out.UI)
		_ = s.prefs.Load(r.Context(), favKey(name), &out.Fav)
		out.Admin, out.Perm = got.role == Admin, &got.perm
		out.Wizard = out.Admin && s.Setting != nil && s.Setting()
	}
	if name == "" {
		out.Recover = s.recoverable()
		if out.Setup, err = s.store.empty(r.Context()); err != nil {
			unavailable(w, err)
			return
		}
		if out.Setup {
			out.AdminName = s.FixedAdmin
			out.Wizard = out.Storage == "temporary" || out.Storage == "unavailable"
		}
	}
	httpx.JSON(w, out)
}

type credentials struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
	Code     string `json:"code"`
	// logging in via a jump from another app: members who can only access shares may log in too
	OIDC bool `json:"oidc"`
	// logging in from the mobile app, which lets them open the shared folders
	App bool `json:"app"`
}

func read(w http.ResponseWriter, r *http.Request) (c credentials, ok bool) {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&c)
	c.Name = strings.TrimSpace(c.Name)
	if err != nil || c.Name == "" || utf8.RuneCountInString(c.Name) > 32 || c.Password == "" || len(c.Password) > maxLength {
		httpx.Fail(w, http.StatusBadRequest, "Enter a user name and password")
		return c, false
	}
	return c, true
}

func (s *Service) setup(w http.ResponseWriter, r *http.Request) {
	c, ok := read(w, r)
	if !ok {
		return
	}
	if !namePattern.MatchString(c.Name) {
		httpx.Fail(w, http.StatusBadRequest, nameRule)
		return
	}
	perm := Own{Remote: &yes}
	if s.Reserved != nil {
		if err := s.Reserved(c.Name); err != nil {
			httpx.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		perm.SSH = &yes // the terminal and SSH use this very account
	}
	if s.FixedAdmin != "" && c.Name != s.FixedAdmin {
		httpx.Fail(w, http.StatusBadRequest, "The admin user name must be "+s.FixedAdmin)
		return
	}
	if utf8.RuneCountInString(c.Password) < minLength {
		httpx.Fail(w, http.StatusBadRequest, "Password must be at least 8 characters")
		return
	}
	s.hashing.Lock()
	defer s.hashing.Unlock()
	empty, err := s.store.empty(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	if !empty {
		httpx.Fail(w, http.StatusConflict, "An admin already exists. Sign in instead")
		return
	}
	salt := newSalt()
	id, err := s.store.create(r.Context(), c.Name, "", Admin, perm, salt, derive(c.Password, salt), "")
	if err != nil {
		unavailable(w, err)
		return
	}
	s.rec.Record(events.OK, "Accounts", "Created admin "+c.Name)
	if s.First != nil {
		s.First(r.Context(), c.Name)
	}
	s.start(w, r, id, c)
}

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	c, ok := read(w, r)
	if !ok {
		return
	}
	s.hashing.Lock()
	defer s.hashing.Unlock()
	u, ok := s.check(w, r, c.Name, c.Password, "Incorrect user name or password")
	if !ok {
		return
	}
	if !u.on {
		httpx.Fail(w, http.StatusForbidden, "This account is disabled")
		return
	}
	perm := s.Effective(u.id, u.role, u.perm)
	if u.role != Admin && !perm.Web() && !c.OIDC && !c.App {
		httpx.JSON(w, status{Member: true})
		return
	}
	if !perm.Remote && !inside(r.Context(), visitor(r)) {
		s.rec.Record(events.Warn, "Accounts", fmt.Sprintf("%s was denied sign-in from the internet (%s): this account can only sign in from the local network", c.Name, visitor(r)))
		httpx.Fail(w, http.StatusForbidden, "This account can only sign in from the local network")
		return
	}
	if len(u.secret) > 0 {
		if c.Code == "" {
			httpx.JSON(w, status{Code: true})
			return
		}
		if err := s.checkCode(r.Context(), u, c.Code); err != nil {
			failCode(w, err)
			return
		}
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if err := s.store.seen(r.Context(), u.id, ip); err != nil {
		slog.Warn("save last login", "err", err)
	}
	done := events.Acting(c.Name) // record the operator as the logged-in person
	s.rec.Record(events.Info, "Accounts", fmt.Sprintf("%s signed in from %s", c.Name, ip))
	done()
	s.start(w, r, u.id, c)
}

// check verifies the password; if wrong, it has already replied wrong. Take hashing first.
func (s *Service) check(w http.ResponseWriter, r *http.Request, name, password, wrong string) (u user, ok bool) {
	ip := bucket(visitor(r))
	now := time.Now()
	f := s.counter(ip, now)
	// many addresses guessing one account: count by account too, but only from the internet, so the owner can still sign in at home
	far := !inside(r.Context(), visitor(r))
	acct := "@" + strings.ToLower(name)
	a := s.counter(acct, now)
	if s.guard.Load() && (f.n >= maxFails || far && a.n >= maxAccount) {
		httpx.Fail(w, http.StatusTooManyRequests, ErrLocked.Error())
		return u, false
	}
	u, err := s.store.find(r.Context(), name)
	if err != nil {
		unavailable(w, err)
		return u, false
	}
	// compute even when the account does not exist, so timing doesn't reveal whether it exists
	if subtle.ConstantTimeCompare(derive(password, u.salt), u.hash) != 1 {
		f.n, f.until = f.n+1, now.Add(lockFor)
		s.fails[ip] = f
		if f.n == maxFails && s.guard.Load() {
			s.rec.Record(events.Warn, "Accounts", ip+" entered wrong passwords too many times. Sign-in paused for 30 minutes")
		}
		if far && u.id != 0 {
			a.n, a.until = a.n+1, now.Add(lockFor)
			s.fails[acct] = a
			if a.n == maxAccount && s.guard.Load() {
				s.rec.Record(events.Warn, "Accounts", fmt.Sprintf("Wrong passwords for %s from many addresses. Sign-in from the internet paused for 30 minutes", u.name))
			}
		}
		httpx.Fail(w, http.StatusForbidden, wrong)
		return u, false
	}
	delete(s.fails, ip)
	return u, true
}

// counter returns the wrong attempts counted for key, empty once expired. Take hashing first.
func (s *Service) counter(key string, now time.Time) failures {
	if len(s.fails) > maxCounters { // keep memory bounded when many addresses are tried
		for k, v := range s.fails {
			if now.After(v.until) {
				delete(s.fails, k)
			}
		}
	}
	f := s.fails[key]
	if now.After(f.until) {
		f = failures{}
	}
	return f
}

func (s *Service) start(w http.ResponseWriter, r *http.Request, userID int64, c credentials) {
	token, life := rand.Text(), shortSession
	if c.Remember {
		life = longSession
	}
	sum := sha256.Sum256([]byte(token))
	if err := s.store.open(r.Context(), sum[:], userID, time.Now().Add(life)); err != nil {
		unavailable(w, err)
		return
	}
	ck := newCookie(r, token)
	if c.Remember {
		ck.MaxAge = int(life.Seconds())
	}
	http.SetCookie(w, ck)
	if s.OnLogin != nil && c.Password != "" { // a passkey sign-in has no password to sync
		s.OnLogin(userID, c.Password)
	}
	httpx.JSON(w, status{Name: c.Name})
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName(r)); err == nil {
		token := sha256.Sum256([]byte(c.Value))
		if err := s.store.close(r.Context(), token[:]); err != nil {
			unavailable(w, err)
			return
		}
		s.mu.Lock()
		delete(s.cache, token)
		s.mu.Unlock()
	}
	ck := newCookie(r, "")
	ck.MaxAge = -1
	http.SetCookie(w, ck)
	if name := events.Actor(); name != "" {
		s.rec.Record(events.Info, "Accounts", name+" signed out")
	}
	httpx.JSON(w, status{})
}

// sessionToken is the digest of the login token in the request, empty if none.
func sessionToken(r *http.Request) []byte {
	if r == nil {
		return []byte{}
	}
	c, err := r.Cookie(cookieName(r))
	if err != nil {
		return []byte{}
	}
	sum := sha256.Sum256([]byte(c.Value))
	return sum[:]
}

// IsSessionCookie reports whether a cookie is YesNAS's sign-in; the proxy for embedded apps never passes it on
func IsSessionCookie(name string) bool { return name == cookie || name == tlsCookie }

func cookieName(r *http.Request) string {
	if r.TLS != nil {
		return tlsCookie
	}
	return cookie
}

func newCookie(r *http.Request, value string) *http.Cookie {
	return &http.Cookie{Name: cookieName(r), Value: value, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
}

func derive(password string, salt []byte) []byte {
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		panic(err) // only happens when the arguments are wrong
	}
	return key
}

func unavailable(w http.ResponseWriter, err error) {
	if !postgres.Canceled(err) { // the web page was closed; not an error
		slog.Error("auth", "err", err)
	}
	httpx.Fail(w, http.StatusServiceUnavailable, "The database isn't available right now. Try again later.")
}

func avatarKey(name string) string { return "avatar/" + name }

// UI is each person's own interface settings. An empty theme means dark (the default), system follows the system; an empty language follows the system.
type UI struct {
	Theme string `json:"theme"` // light, dark, system
	Lang  string `json:"lang"`  // zh, en
}

func uiKey(name string) string { return "ui/" + name }

// UIOf returns the user's interface settings; if never set, everything follows the system.
func (s *Service) UIOf(ctx context.Context, name string) UI {
	var v UI
	_ = s.prefs.Load(ctx, uiKey(name), &v)
	return v
}

// LangOf returns the language the user chose; empty when following the system.
func (s *Service) LangOf(ctx context.Context, name string) string { return s.UIOf(ctx, name).Lang }

// setUI changes one's own theme and language.
func (s *Service) setUI(w http.ResponseWriter, r *http.Request) {
	name, err := s.who(r)
	if err != nil || name == "" {
		httpx.Fail(w, http.StatusUnauthorized, "Sign in first")
		return
	}
	var in UI
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || !slices.Contains([]string{"", "light", "dark", "system"}, in.Theme) || !slices.Contains([]string{"", "zh", "en"}, in.Lang) {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if err := s.prefs.Save(r.Context(), uiKey(name), in); err != nil {
		unavailable(w, err)
		return
	}
	httpx.JSON(w, in)
}

func favKey(name string) string { return "fav/" + name }

// setFav saves one's own home page shortcuts, so every device shows the same ones.
func (s *Service) setFav(w http.ResponseWriter, r *http.Request) {
	name, err := s.who(r)
	if err != nil || name == "" {
		httpx.Fail(w, http.StatusUnauthorized, "Sign in first")
		return
	}
	var in []string
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || len(in) > 32 {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	for _, k := range in {
		if k == "" || len(k) > 128 {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
	}
	if in == nil {
		in = []string{}
	}
	if err := s.prefs.Save(r.Context(), favKey(name), in); err != nil {
		unavailable(w, err)
		return
	}
	httpx.JSON(w, in)
}

// AvatarOf returns the user's avatar, empty if none.
func (s *Service) AvatarOf(ctx context.Context, name string) string {
	var v string
	_ = s.prefs.Load(ctx, avatarKey(name), &v)
	return v
}

// AvatarLinks returns each user's avatar for lists, read in one query: cartoon avatars as they are,
// uploaded images as a link to /api/v1/sharing/avatar/{name} so a long list doesn't carry every image.
// The link changes when the image does, so browsers can keep it cached.
// The results are kept in memory, so the images are read from the database only once.
func (s *Service) AvatarLinks(ctx context.Context, names []string) map[string]string {
	s.links.mu.Lock()
	defer s.links.mu.Unlock()
	if s.links.m == nil {
		s.links.m = map[string]string{}
	}
	var keys []string
	for _, n := range names {
		if _, ok := s.links.m[n]; !ok {
			keys = append(keys, avatarKey(n))
		}
	}
	if len(keys) > 0 {
		got, err := s.prefs.LoadMany(ctx, keys)
		if err != nil {
			slog.Warn("load avatars", "err", err)
			return map[string]string{}
		}
		for _, n := range names {
			if _, ok := s.links.m[n]; ok {
				continue
			}
			var v string
			_ = json.Unmarshal(got[avatarKey(n)], &v)
			if strings.HasPrefix(v, "data:") {
				h := fnv.New32a()
				h.Write([]byte(v))
				v = fmt.Sprintf("/api/v1/sharing/avatar/%s?v=%08x", url.PathEscape(n), h.Sum32())
			}
			s.links.m[n] = v // empty is kept too, so users without an avatar aren't asked for again
		}
	}
	out := make(map[string]string, len(names))
	for _, n := range names {
		if v := s.links.m[n]; v != "" {
			out[n] = v
		}
	}
	return out
}

// dropLinks forgets the avatar links after an avatar changed, moved or was deleted.
func (s *Service) dropLinks() {
	s.links.mu.Lock()
	s.links.m = nil
	s.links.mu.Unlock()
}

// AvatarImage returns an uploaded avatar as image bytes and its type; ok is false if the user has none.
func (s *Service) AvatarImage(ctx context.Context, name string) (typ string, img []byte, ok bool) {
	v := s.AvatarOf(ctx, name)
	head, data, found := strings.Cut(strings.TrimPrefix(v, "data:"), ";base64,")
	if !strings.HasPrefix(v, "data:image/") || !found {
		return "", nil, false
	}
	img, err := base64.StdEncoding.DecodeString(data)
	return head, img, err == nil
}

var presetAvatar = regexp.MustCompile(`^preset:[a-z]{1,16}$`)

// setAvatar changes one's own avatar; the image has already been shrunk to 256 pixels on the web page.
func (s *Service) setAvatar(w http.ResponseWriter, r *http.Request) {
	got, err := s.member(r) // the mobile app also has members who only use shared folders
	name := got.name
	if err != nil || name == "" {
		httpx.Fail(w, http.StatusUnauthorized, "Sign in first")
		return
	}
	var in struct {
		Avatar string `json:"avatar"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 300<<10)).Decode(&in); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Image is too large")
		return
	}
	ok := in.Avatar == "" || presetAvatar.MatchString(in.Avatar)
	for _, t := range []string{"data:image/jpeg;base64,", "data:image/png;base64,", "data:image/webp;base64,"} {
		ok = ok || strings.HasPrefix(in.Avatar, t)
	}
	if !ok {
		httpx.Fail(w, http.StatusBadRequest, "Unsupported avatar format")
		return
	}
	if err := s.prefs.Save(r.Context(), avatarKey(name), in.Avatar); err != nil {
		unavailable(w, err)
		return
	}
	s.dropLinks()
	httpx.JSON(w, map[string]string{"avatar": in.Avatar})
}

type (
	pathKey   struct{}
	nameKey   struct{}
	sharesKey struct{}
)

// PlainName says a username can be used directly as a folder name: not empty, ., or .., and without / or a null character
func PlainName(n string) bool {
	return n != "" && n != "." && n != ".." && !strings.ContainsAny(n, "/\x00")
}

// PersonalDir is a user's personal folder ("My files"), and PersonalBase is the level that holds all personal folders; the file manager wires them up, nil if not wired.
var PersonalDir, PersonalBase func(string) string

// SharedDirs returns the folders this user can use among the shared folders
var SharedDirs func(name string) []Folder

// Name is the current logged-in username; empty for background tasks.
func Name(ctx context.Context) string {
	n, _ := ctx.Value(nameKey{}).(string)
	return n
}

// SharesOnly says the current user has no "Files" permission and is only here for the shared folders: no personal folder, and nothing that passes files on to others.
func SharesOnly(ctx context.Context) bool {
	on, _ := ctx.Value(sharesKey{}).(bool)
	return on
}

// IsAdmin says the current caller is an admin or a background task, who can see all files.
func IsAdmin(ctx context.Context) bool {
	_, ok := ctx.Value(pathKey{}).([]Folder)
	return !ok
}

// CheckPath checks whether the current user can read or write this path; admins and background tasks can.
// Only an admin can enter another person's personal folder, even with permission on the storage pool it lives in.
func CheckPath(ctx context.Context, path string, write bool) error {
	data, ok := ctx.Value(pathKey{}).([]Folder)
	if !ok {
		return nil
	}
	if PersonalBase != nil {
		if base := PersonalBase(""); base != "" {
			// check both the literal path and the link-resolved one: a link someone else placed may point into another person's personal folder
			if !own(base, filepath.Clean(path), Name(ctx)) || !own(resolve(base), resolve(path), Name(ctx)) {
				return errors.New("This is someone else's personal folder. You don't have permission")
			}
		}
	}
	return Perm{Data: data}.CanPath(path, write)
}

// own says path is not in base, or is in name's own folder
func own(base, path, name string) bool {
	rest, in := strings.CutPrefix(path, base)
	if !in || rest != "" && rest[0] != '/' {
		return true
	}
	owner, _, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	return owner == name
}

// Folders returns the folders the current user can browse; all is true when all can be browsed (admin).
func Folders(ctx context.Context) (list []Folder, all bool) {
	data, ok := ctx.Value(pathKey{}).([]Folder)
	return data, !ok
}
