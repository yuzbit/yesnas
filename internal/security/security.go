// Package security is security protection: health check, automatic bans, ransomware protection, remote access and intrusion monitoring.
package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/files"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/settings"
	"yesnas/internal/storage"
	"yesnas/internal/tasks"
)

const (
	key        = "security"
	source     = "Security"
	banFor     = 60 // minutes; first ban of an internet IP
	repeat     = 3  // how many bans in a day before it is banned permanently
	maxBans    = 500
	maxHistory = 20
)

type Ban struct {
	IP    string `json:"ip"`
	Why   string `json:"why"`
	At    int64  `json:"at"`
	Until int64  `json:"until"` // milliseconds; 0 means banned permanently
}

type state struct {
	Ransom    bool                `json:"ransom"`
	Bans      []Ban               `json:"bans"`
	Strikes   []Ban               `json:"strikes"` // bans in the last day, used to tell repeat offenders
	Incidents []Incident          `json:"incidents"`
	Check     *Report             `json:"check,omitempty"`
	Open      []int               `json:"open"`            // the only ports the internet can reach; nil means never set
	UDP       []int               `json:"udp,omitempty"`   // of those, the ones the router also passes UDP to
	NoTCP     []int               `json:"noTcp,omitempty"` // of those, the ones the router passes no TCP to: UDP only
	NoAdmin   bool                `json:"noAdmin"`         // the internet cannot reach the admin page; reachable by default
	Monitor   bool                `json:"monitor"`         // intrusion monitoring
	Base      *Base               `json:"base,omitempty"`  // approved state
	Alerts    []Alert             `json:"alerts"`          // changes waiting for the user to confirm
	Places    map[string][]string `json:"places"`          // user → internet locations they have logged in from
	Virus     Virus               `json:"virus"`
	Shut      []int               `json:"shut"` // blocked ports
}

type Recorder interface {
	Record(level events.Level, source, msg string)
}

// Service's fields must be set before Run.
type Service struct {
	Admin   func() int // current HTTPS port of the admin page, 0 if none
	OnPorts func()     // called after the ports reachable from the internet change
	store   *settings.Store
	rec     Recorder

	Shared  func() []files.Place                     // all shared folders
	Places  func() []files.Place                     // all storage: the data directories of each storage pool and the system drive, used by virus scanning
	Audit   func(ctx context.Context, on bool) error // switch share auditing and decoy files on or off
	Root    func(path string) string                 // the storage pool containing path that supports snapshots
	Take    func(ctx context.Context, path, name string) error
	Recover func(ctx context.Context, root string, before int64, files, drop []string) (string, error)
	Plans   func(ctx context.Context) map[string]bool
	Users   func(ctx context.Context) ([]auth.User, error)
	Guarded func() bool
	Guard   func(ctx context.Context, on bool) error // switch login protection on or off
	Backups func(ctx context.Context) any
	Pending func(ctx context.Context) int // security updates not installed
	Tasks   *tasks.Service
	SignOut func(ctx context.Context, name string, keep *http.Request) error // sign a user out of all sessions
	Needed  func() []int                                                     // ports used by the admin page, which cannot be blocked

	acting sync.Mutex // held while handling alerts
	mu     sync.Mutex
	st     state
	wake   chan struct{}
	watch  *watcher
	rescan chan struct{}
	last   *Snapshot // result of the latest intrusion monitoring
	closed bool      // the firewall limits the internet to the allowed ports
	av     avRun
}

func New(ctx context.Context, s *settings.Store, r Recorder) (*Service, error) {
	x := &Service{store: s, rec: r, wake: make(chan struct{}, 1), rescan: make(chan struct{}, 1), Admin: func() int { return 0 }}
	if err := s.Load(ctx, key, &x.st); err != nil {
		return nil, err
	}
	// convert old-version new-account alerts to the current format
	for i := range x.st.Alerts {
		if a := &x.st.Alerts[i]; a.Kind == "account" && strings.HasPrefix(a.Title, "New account that can sign in") {
			a.Title, a.Subject, a.Text = "New login account detected", a.Key, "If you didn't authorize it, disable the account and check the activity log."
		}
	}
	return x, nil
}

func (s *Service) save(ctx context.Context) {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	if err := s.store.Save(ctx, key, st); err != nil {
		slog.Error("save security", "err", err)
	}
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run restores bans after boot (a restart clears the firewall) and switches ransomware monitoring on or off per the settings.
func (s *Service) Run(ctx context.Context) error {
	s.prune()
	s.mu.Lock()
	bans := slices.Clone(s.st.Bans)
	s.mu.Unlock()
	for _, b := range bans {
		left := 0
		if b.Until > 0 {
			left = max(1, int(time.Until(time.UnixMilli(b.Until)).Minutes()))
		}
		if err := firewall(ctx, "ban", b.IP, left); err != nil {
			slog.Warn("restore ban", "ip", b.IP, "err", err)
		}
	}
	if err := s.restrict(ctx); err != nil {
		slog.Warn("restrict internet access", "err", err)
		s.rec.Record(events.Error, source, "Couldn't restore the remote access restriction after startup: "+err.Error())
	}
	s.mu.Lock()
	shut := slices.Clone(s.st.Shut)
	s.mu.Unlock()
	if len(shut) > 0 {
		if err := s.setShut(ctx, shut); err != nil {
			slog.Warn("restore shut ports", "err", err)
		}
	}
	go s.monitor(ctx)
	go s.avLoop(ctx)
	s.poke()
	// A saved health check may come from an older version whose items changed; check again once the other services are up
	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
			// the admin page may not have had its HTTPS port yet at startup
			if err := s.restrict(ctx); err != nil {
				slog.Warn("restrict internet access", "err", err)
			}
			s.mu.Lock()
			had := s.st.Check != nil
			s.mu.Unlock()
			if had {
				s.check(ctx)
			}
		}
	}()
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.stopWatch()
			return nil
		case <-tick.C:
			s.prune()
			// puts it back if it couldn't be set at startup or something cleared the firewall
			if err := s.restrict(ctx); err != nil {
				slog.Warn("restrict internet access", "err", err)
			}
		case <-s.wake:
			s.mu.Lock()
			on := s.st.Ransom
			s.mu.Unlock()
			if on {
				s.startWatch(ctx)
			} else {
				s.stopWatch()
			}
		}
	}
}

// prune removes expired bans and records older than a day.
func (s *Service) prune() {
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Bans = slices.DeleteFunc(s.st.Bans, func(b Ban) bool { return b.Until > 0 && b.Until < now })
	s.st.Strikes = slices.DeleteFunc(s.st.Strikes, func(b Ban) bool { return b.At < now-24*3600_000 })
}

/* -- bans -- */

func firewall(ctx context.Context, action, ip string, minutes int) error {
	if !storage.HelperReady(ctx) {
		return errors.New("The system helper needs an update: " + storage.SetupCommand())
	}
	body, _ := json.Marshal(map[string]any{"value": ip, "prefix": minutes})
	_, err := storage.CallHelper(ctx, "system/"+action, body)
	return err
}

// Banned is true when ip is currently banned, and the web page also denies it access.
func (s *Service) Banned(ip string) bool {
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.st.Bans, func(b Ban) bool { return b.IP == ip && (b.Until == 0 || b.Until > now) })
}

// ban bans ip; with minutes 0 it is banned permanently.
func (s *Service) ban(ctx context.Context, ip, why string, minutes int) error {
	if err := firewall(ctx, "ban", ip, minutes); err != nil {
		return err
	}
	b := Ban{IP: ip, Why: why, At: time.Now().UnixMilli()}
	if minutes > 0 {
		b.Until = b.At + int64(minutes)*60_000
	}
	s.mu.Lock()
	s.st.Bans = slices.DeleteFunc(s.st.Bans, func(x Ban) bool { return x.IP == ip })
	s.st.Bans = append(s.st.Bans[max(0, len(s.st.Bans)-maxBans+1):], b)
	s.mu.Unlock()
	s.save(ctx)
	return nil
}

var (
	sshFails = regexp.MustCompile(`^SSH sign-in failed from (\S+), (\d+) more times? in 10 minutes`)
	webFails = regexp.MustCompile(`^(\S+) entered wrong (?:WebDAV )?passwords too many times`)
)

// public is an internet address; wrong passwords from devices at home do not get firewall bans, the web page pauses login by itself.
func public(ip string) bool {
	a := net.ParseIP(ip)
	return a != nil && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !a.IsUnspecified()
}

var loginMsg = regexp.MustCompile(`^(\S+) signed in( to SSH)? from (\S+)$`)

// Offer receives every event: bans an internet IP in the firewall after repeated wrong passwords, and alerts on a login from a never-seen internet address. Must not block.
func (s *Service) Offer(e events.Event) {
	if e.Source != "Accounts" {
		return
	}
	if m := loginMsg.FindStringSubmatch(e.Message); m != nil {
		if public(m[3]) {
			go s.login(m[1], m[3], m[2] != "")
		}
		return
	}
	if s.Guarded == nil || !s.Guarded() {
		return
	}
	ip := ""
	if m := sshFails.FindStringSubmatch(e.Message); m != nil {
		if n, _ := strconv.Atoi(m[2]); n >= 4 {
			ip = m[1]
		}
	} else if m := webFails.FindStringSubmatch(e.Message); m != nil {
		ip = m[1]
	}
	if !public(ip) || s.Banned(ip) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		now := time.Now().UnixMilli()
		s.mu.Lock()
		s.st.Strikes = append(s.st.Strikes, Ban{IP: ip, At: now})
		n := 0
		for _, b := range s.st.Strikes {
			if b.IP == ip && b.At > now-24*3600_000 {
				n++
			}
		}
		s.mu.Unlock()
		minutes, why := banFor, "Too many wrong passwords"
		if n >= repeat {
			minutes, why = 0, "Too many wrong passwords in one day"
		}
		if err := s.ban(ctx, ip, why, minutes); err != nil {
			slog.Warn("ban", "ip", ip, "err", err)
			return
		}
		if minutes == 0 {
			s.rec.Record(events.Warn, source, ip+" entered wrong passwords too many times in one day and is now permanently blocked in the firewall")
		} else {
			s.rec.Record(events.Warn, source, ip+" entered wrong passwords too many times and is blocked in the firewall for 1 hour")
		}
	}()
}

/* -- API -- */

type view struct {
	Ransom    bool       `json:"ransom"`
	Guard     bool       `json:"guard"`
	Bans      []Ban      `json:"bans"`
	Incidents []Incident `json:"incidents"`
	Check     *Report    `json:"check"`
	Watching  bool       `json:"watching"` // ransomware monitoring is running
	Problem   string     `json:"problem,omitempty"`
	Open      []int      `json:"open"`
	UDP       []int      `json:"udp"`
	NoTCP     []int      `json:"noTcp"`
	Admin     int        `json:"admin"`   // HTTPS port of the admin page
	AdminOn   bool       `json:"adminOn"` // the internet can reach the admin page
	Monitor   bool       `json:"monitor"`
	Alerts    []Alert    `json:"alerts"`
	Virus     AvView     `json:"virus"`
	Shut      []int      `json:"shut"`
}

func (s *Service) view() view {
	v := s.locked()
	if v.Open == nil { // read outside the lock: reading the listening ports takes a while
		v.Open = defaultOpen()
	}
	return v
}

func (s *Service) locked() view {
	s.prune()
	s.mu.Lock()
	defer s.mu.Unlock()
	v := view{Ransom: s.st.Ransom, Bans: slices.Clone(s.st.Bans), Incidents: []Incident{}, Check: s.st.Check, Watching: s.watch != nil, Open: s.st.Open, UDP: orEmpty(s.st.UDP), NoTCP: orEmpty(s.st.NoTCP), Admin: s.Admin(), AdminOn: !s.st.NoAdmin, Monitor: s.st.Monitor, Alerts: slices.Clone(s.st.Alerts)}
	if v.Alerts == nil {
		v.Alerts = []Alert{}
	}
	slices.Reverse(v.Alerts)
	v.Virus = s.avView()
	v.Shut = append([]int{}, s.st.Shut...)
	for i := range v.Alerts {
		v.Alerts[i].How = v.Alerts[i].how()
	}
	if s.Guarded != nil {
		v.Guard = s.Guarded()
	}
	if v.Bans == nil {
		v.Bans = []Ban{}
	}
	for _, x := range slices.Backward(s.st.Incidents) {
		x.Changes = nil // too many; only needed on restore
		v.Incidents = append(v.Incidents, x)
	}
	if s.watch != nil {
		v.Problem = s.watch.problem()
	}
	return v
}

// viewFor is the view translated into the request's language: health check, alerts and ban reasons are text the backend writes in English;
// filled-in names and numbers are matched too, so "nas-1 became an admin" turns into Chinese like the rest.
func (s *Service) viewFor(r *http.Request) view {
	v, lang := s.view(), i18n.Lang(r)
	if lang != i18n.Zh {
		return v
	}
	t := func(x string) string { return events.Text(lang, x) }
	if v.Check != nil {
		c := *v.Check
		c.Items = slices.Clone(c.Items)
		for i := range c.Items {
			c.Items[i].Title, c.Items[i].Text = t(c.Items[i].Title), t(c.Items[i].Text)
		}
		v.Check = &c
	}
	for i := range v.Alerts {
		v.Alerts[i].Title, v.Alerts[i].Text = t(v.Alerts[i].Title), t(v.Alerts[i].Text)
	}
	for i := range v.Bans {
		v.Bans[i].Why = t(v.Bans[i].Why)
	}
	for i := range v.Incidents {
		v.Incidents[i].Why = t(v.Incidents[i].Why)
	}
	v.Problem = t(v.Problem)
	if v.Virus.Last != nil {
		l := *v.Virus.Last
		l.Error = t(l.Error)
		v.Virus.Last = &l
	}
	return v
}

func (s *Service) Routes(mux *http.ServeMux) {
	s.portRoutes(mux)
	s.refuseRoutes(mux)
	mux.HandleFunc("GET /api/v1/security", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, s.viewFor(r)) })
	mux.HandleFunc("PUT /api/v1/security/ransom", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		if err := s.setRansom(context.WithoutCancel(r.Context()), in.On); err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("PUT /api/v1/security/outside", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Ports []int
			UDP   []int // of Ports, the ones the router also passes UDP to
			NoTCP []int // of Ports, the ones it passes only UDP to
			Admin *bool // nil means no change
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		if public(visitor(r)) {
			httpx.Fail(w, http.StatusConflict, "You're connected from the internet, so changing this may cut you off. Change it from your local network or through Tailscale")
			return
		}
		adminNote := ""
		undo := func() {}
		if in.Admin != nil {
			s.mu.Lock()
			was := !s.st.NoAdmin
			s.st.NoAdmin = !*in.Admin
			s.mu.Unlock()
			undo = func() {
				s.mu.Lock()
				s.st.NoAdmin = !was
				s.mu.Unlock()
			}
			if was != *in.Admin {
				if *in.Admin {
					adminNote = "Allowed opening the admin page from the internet"
				} else {
					adminNote = "Blocked opening the admin page from the internet"
				}
			}
		}
		for _, p := range in.NoTCP {
			if !slices.Contains(in.UDP, p) {
				undo()
				httpx.Fail(w, http.StatusBadRequest, "Pick TCP, UDP or both for each port")
				return
			}
		}
		if err := s.saveOutside(context.WithoutCancel(r.Context()), in.Ports, in.UDP, in.NoTCP); err != nil {
			undo()
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		if adminNote != "" {
			s.rec.Record(events.Info, source, adminNote)
		}
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("PUT /api/v1/security/monitor", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		if in.On && !storage.HelperReady(r.Context()) {
			httpx.Fail(w, http.StatusConflict, "The system helper needs an update: "+storage.SetupCommand())
			return
		}
		s.setMonitor(r.Context(), in.On)
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("PUT /api/v1/security/virus/paths", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Paths []string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		if err := s.setScanPaths(context.WithoutCancel(r.Context()), in.Paths); err != nil {
			httpx.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("PUT /api/v1/security/virus", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On    bool
			Every string
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		if err := s.setVirus(context.WithoutCancel(r.Context()), in.On, in.Every); err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("POST /api/v1/security/virus/{action}", func(w http.ResponseWriter, r *http.Request) {
		var err error
		switch a := r.PathValue("action"); a {
		case "scan":
			s.mu.Lock()
			on := s.st.Virus.On
			s.mu.Unlock()
			switch {
			case !on:
				err = errors.New("Virus scan is off")
			case s.avBusy():
				err = errors.New("Busy right now. Try scanning again in a moment")
			default:
				s.startScan(context.WithoutCancel(r.Context()))
				s.rec.Record(events.Info, source, "Started a virus scan")
				time.Sleep(200 * time.Millisecond) // let the web page see the scan started right away
			}
		case "stop":
			s.av.mu.Lock()
			if s.av.cancel != nil {
				s.av.cancel()
			}
			s.av.mu.Unlock()
		default:
			err = s.release(context.WithoutCancel(r.Context()), a)
		}
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("POST /api/v1/security/alerts/{id}/accept", func(w http.ResponseWriter, r *http.Request) {
		s.accept(r.Context(), r.PathValue("id"))
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("POST /api/v1/security/check", func(w http.ResponseWriter, r *http.Request) {
		select { // also run an intrusion check right away
		case s.rescan <- struct{}{}:
		default:
		}
		s.check(r.Context())
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("POST /api/v1/security/fix/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.fix(context.WithoutCancel(r.Context()), r.PathValue("id")); err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.check(r.Context())
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("DELETE /api/v1/security/bans/{ip}", func(w http.ResponseWriter, r *http.Request) {
		ip := r.PathValue("ip")
		if err := firewall(r.Context(), "unban", ip, 0); err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.mu.Lock()
		s.st.Bans = slices.DeleteFunc(s.st.Bans, func(b Ban) bool { return b.IP == ip })
		s.st.Strikes = slices.DeleteFunc(s.st.Strikes, func(b Ban) bool { return b.IP == ip })
		s.mu.Unlock()
		s.save(r.Context())
		s.rec.Record(events.Info, source, "Unblocked "+ip)
		httpx.JSON(w, s.viewFor(r))
	})
	mux.HandleFunc("POST /api/v1/security/incidents/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		var err error
		switch r.PathValue("action") {
		case "restore":
			err = s.restore(context.WithoutCancel(r.Context()), r.PathValue("id"))
		case "dismiss":
			s.dismiss(r.Context(), r.PathValue("id"))
		default:
			err = errors.New("Unknown action")
		}
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		httpx.JSON(w, s.viewFor(r))
	})
}

func (s *Service) setRansom(ctx context.Context, on bool) error {
	if s.Audit == nil {
		return errors.New("Not ready yet")
	}
	if err := s.Audit(ctx, on); err != nil {
		return err
	}
	s.mu.Lock()
	s.st.Ransom = on
	s.mu.Unlock()
	s.save(ctx)
	s.poke()
	if on {
		s.rec.Record(events.Info, source, "Turned on ransomware protection")
	} else {
		s.rec.Record(events.Warn, source, "Turned off ransomware protection")
	}
	return nil
}

/* -- remote access -- */

// defaultOpen is the ports the internet can reach by default: the ports of websites in use.
func defaultOpen() []int {
	return webPorts(listeningPorts())
}

// webPorts is never nil: the page reads it as a list.
func webPorts(open map[string]bool) []int {
	out := []int{}
	for _, p := range []int{80, 443} {
		if open[strconv.Itoa(p)] {
			out = append(out, p)
		}
	}
	return out
}

// Ports is the ports the user set as reachable from the internet, not including the admin page port.
func (s *Service) Ports() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.st.Open)
}

// AdminOpen tells whether the admin page is reachable from the internet.
func (s *Service) AdminOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.st.NoAdmin
}

// withAdmin adds the HTTPS port of the admin page: it is what remote access to the admin page (DDNS) uses, and it follows when the port changes.
func (s *Service) withAdmin(ports []int) []int {
	out := slices.Clone(ports)
	s.mu.Lock()
	no := s.st.NoAdmin
	s.mu.Unlock()
	if p := s.Admin(); p > 0 && !no && !slices.Contains(out, p) {
		out = append(out, p)
	}
	return out
}

// AdminChanged is called after the admin page changes its port, so the new port is opened.
func (s *Service) AdminChanged(ctx context.Context) {
	if err := s.restrict(ctx); err != nil {
		s.rec.Record(events.Error, source, "Couldn't allow the new admin page port: "+err.Error())
	}
}

// restrict makes the firewall match the settings: the internet always reaches only the ports allowed, there is no switch.
func (s *Service) restrict(ctx context.Context) error {
	open := s.Ports()
	if open == nil { // never set: the website ports, even if nothing listens on them yet
		open = []int{80, 443}
	}
	err := setOutside(ctx, s.withAdmin(open))
	s.mu.Lock()
	s.closed = err == nil
	s.mu.Unlock()
	return err
}

func setOutside(ctx context.Context, ports []int) error {
	if !storage.HelperReady(ctx) {
		return errors.New("The system helper needs an update: " + storage.SetupCommand())
	}
	body, _ := json.Marshal(map[string]any{"on": true, "ports": ports})
	_, err := storage.CallHelper(ctx, "system/outside", body)
	return err
}

// Protos tells which protocols the router passes on to a port reachable from the internet: TCP unless set otherwise.
// The firewall on this NAS lets both in for every such port.
func (s *Service) Protos(port int) (tcp, udp bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !slices.Contains(s.st.NoTCP, port), slices.Contains(s.st.UDP, port)
}

func orEmpty(l []int) []int {
	if l == nil {
		return []int{}
	}
	return slices.Clone(l)
}

// within keeps the ports of l that are in ports, sorted, once each
func within(l, ports []int) []int {
	out := []int{}
	for _, p := range l {
		if slices.Contains(ports, p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

func (s *Service) saveOutside(ctx context.Context, ports, udp, noTCP []int) error {
	if ports == nil {
		ports = []int{}
	}
	slices.Sort(ports)
	ports = slices.Compact(ports)
	udp, noTCP = within(udp, ports), within(noTCP, ports)
	if err := setOutside(ctx, s.withAdmin(ports)); err != nil {
		return err
	}
	s.mu.Lock()
	s.st.Open, s.st.UDP, s.st.NoTCP, s.closed = ports, udp, noTCP, true
	s.mu.Unlock()
	s.save(ctx)
	if s.OnPorts != nil {
		s.OnPorts()
	}
	list := make([]string, len(ports))
	for i, p := range ports {
		list[i] = strconv.Itoa(p)
	}
	s.rec.Record(events.Info, source, "Changed the ports reachable from the internet to: "+orNone(list))
	return nil
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "None"
	}
	return strings.Join(list, ", ")
}

// visitor is the device visiting the web page; behind the local reverse proxy, the address the proxy forwards is used.
func visitor(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	// a proxy on this machine or in a container appends the real peer last; earlier entries come from the client and can be forged
	if a := net.ParseIP(ip); a != nil && (a.IsLoopback() || a.IsPrivate()) {
		if l := strings.Split(r.Header.Get("X-Forwarded-For"), ","); net.ParseIP(strings.TrimSpace(l[len(l)-1])) != nil {
			return strings.TrimSpace(l[len(l)-1])
		}
	}
	return ip
}

/* -- login locations -- */

// place is the rough location: for IPv4 the first two segments, for IPv6 the first 48 bits; a changed IP at home is usually still in the same place.
func place(ip string) string {
	a := net.ParseIP(ip)
	if a == nil {
		return ip
	}
	if v4 := a.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d", v4[0], v4[1])
	}
	return a.Mask(net.CIDRMask(48, 128)).String()
}

// login records which internet locations the user has logged in from; alerts on a location seen for the first time.
func (s *Service) login(user, ip string, ssh bool) {
	at := place(ip)
	s.mu.Lock()
	if !s.st.Monitor || slices.Contains(s.st.Places[user], at) {
		s.mu.Unlock()
		return
	}
	if s.st.Places == nil {
		s.st.Places = map[string][]string{}
	}
	list := append(s.st.Places[user], at)
	s.st.Places[user] = list[max(0, len(list)-30):]
	how := "the web page"
	if ssh {
		how = "SSH"
	}
	a := Alert{ID: newID(), Kind: "login", Key: user + "@" + at, Level: "warn", At: time.Now().UnixMilli(),
		Title: fmt.Sprintf("%s signed in to %s from a new internet address", user, how), Text: ip + ". If this wasn't you, change your password now and check which devices have signed in"}
	s.st.Alerts = append(s.st.Alerts, a)
	s.st.Alerts = s.st.Alerts[max(0, len(s.st.Alerts)-maxAlerts):]
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.save(ctx)
	s.rec.Record(events.Warn, source, a.line())
}
