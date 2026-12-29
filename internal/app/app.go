// Package app assembles the modules and manages their lifecycle.
package app

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"yesnas/internal/shares"

	"golang.org/x/sync/errgroup"

	"yesnas/internal/auth"
	"yesnas/internal/backup"
	"yesnas/internal/config"
	"yesnas/internal/containers"
	"yesnas/internal/events"
	"yesnas/internal/files"
	"yesnas/internal/hints"
	"yesnas/internal/host"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/metrics"
	"yesnas/internal/netfs"
	"yesnas/internal/notify"
	"yesnas/internal/postgres"
	"yesnas/internal/remote"
	"yesnas/internal/search"
	"yesnas/internal/security"
	"yesnas/internal/settings"
	"yesnas/internal/setup"
	"yesnas/internal/sharing"
	"yesnas/internal/snaps"
	"yesnas/internal/space"
	"yesnas/internal/starter"
	"yesnas/internal/storage"
	"yesnas/internal/stream"
	"yesnas/internal/system"
	"yesnas/internal/tasks"
	"yesnas/internal/terminal"
	"yesnas/internal/update"
	"yesnas/internal/vm"
	"yesnas/internal/webapps"
	"yesnas/web"
)

// Module is a business module: it registers its own endpoints and runs in the background until ctx ends.
// When external dependencies (Docker, network storage and so on) are temporarily unavailable, a module should retry on its own; returning an error makes the whole program exit.
type Module interface {
	Routes(mux *http.ServeMux)
	Run(ctx context.Context) error
}

func Run(ctx context.Context, cfg config.Config, version string) error {
	db, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	hub := stream.NewHub()
	hub.Local = map[string]func(any, string) any{
		"vms": localVMs, "deploys": localDeploys,
		"disks":   func(v any, lang string) any { return localAs(v, lang, storage.LayoutIn) },
		"volumes": func(v any, lang string) any { return localAs(v, lang, storage.VolumesIn) },
		"backups": func(v any, lang string) any { return localAs(v, lang, backup.JobsIn) },
	}
	// older versions stored these in Chinese; events are now recorded in English and translated when read
	for _, t := range []struct {
		table string
		cols  []string
	}{{"events", []string{"source", "message", "hint"}}, {"tasks", []string{"source", "name", "detail", "error"}}} {
		if err := events.English(ctx, db, t.table, "id", t.cols...); err != nil {
			slog.Warn("convert stored text to English", "table", t.table, "err", err)
		}
	}
	journal := events.New(events.NewStore(db), hub)
	jobs, err := tasks.New(ctx, tasks.NewStore(db), hub, journal)
	if err != nil {
		return err
	}
	prefs := settings.NewStore(db)
	journal.Prefs = prefs
	embedded, err := webapps.New(ctx, prefs)
	if err != nil {
		return err
	}
	alerts, err := notify.New(ctx, prefs)
	if alerts != nil {
		alerts.Rec = journal
	}
	if err != nil {
		return err
	}
	login := auth.New(auth.NewStore(db), prefs, journal)
	device := host.New(version, hub)
	disks := storage.New(hub, journal, jobs)
	share, err := sharing.New(ctx, prefs, login, disks, journal)
	if err != nil {
		return err
	}
	login.GroupPerm = share.GroupPerm
	share.Mail = alerts.SendHTML
	login.CanRecover, login.SendRecover = alerts.MailReady, share.SendRecover
	login.GroupsOf = share.GroupsOf
	login.FixedAdmin = cfg.Admin
	login.Storage = system.LiveStorage
	wizard := setup.New(login.Fresh, system.LiveStorage, disks, journal)
	disks.Fresh = login.Fresh
	login.Setting = wizard.Active
	login.Locked = shares.Owner
	if shares.Live() {
		login.Reserved = func(name string) error { return shares.NameFree(name, 0) }
	}
	if err := share.GiveApps(ctx); err != nil {
		slog.Warn("give the apps to those who had them", "err", err) // tried again on the next start
	}
	login.First = func(ctx context.Context, name string) {
		if !shares.Live() {
			return
		}
		// USB stick system: the account running the program has this name too (seen in the terminal); rename it on restart
		body, _ := json.Marshal(map[string]string{"name": name})
		if _, err := storage.CallHelper(ctx, "account", body); err != nil {
			slog.Warn("name the account", "err", err)
		}
	}
	hub.Topics = login.Topics
	history := snaps.NewService(disks, journal, jobs, share, prefs)
	mounts := netfs.NewService(journal, prefs, events.NewStore(db).First)
	share.Net = func() []sharing.Volume { return backupMounts(mounts.Online) }
	manager, err := files.New(ctx, prefs, places{share, history, mounts}, journal, jobs)
	if err != nil {
		return err
	}
	manager.Mail = alerts.SendFile
	embedded.Open, embedded.Jobs = manager.OpenFolder, jobs
	embedded.ActAs, embedded.Access, embedded.Home = login.ActAs, manager.AccessTo, manager.PhotosHome
	manager.Lang = login.LangOf
	safe, err := backup.New(ctx, prefs, share, journal, jobs, hub)
	if err != nil {
		return err
	}
	safe.Dated(ctx, events.NewStore(db).First)
	safe.Where = mounts.Where
	safe.Net = func() []sharing.Volume { return backupMounts(mounts.ForBackup) }
	safe.Configure, safe.Renew = mounts.Configure, mounts.Renew
	safe.Config = func(ctx context.Context, dir string) error { return export(ctx, cfg, dir) }
	docker, err := containers.New(ctx, containers.NewDocker(cfg.DockerSocket), hub, journal, jobs, prefs, cfg.Stacks)
	if err != nil {
		return err
	}
	docker.Kept, docker.Pool = share.KeptDir, share.PoolDir
	room, err := space.New(ctx, db, disks)
	if err != nil {
		return err
	}
	room.Docker, room.Snaps = docker.Space, history.Oldest
	disks.Wiped = room.Forget
	finder, err := search.New(ctx, db, prefs, manager, docker, jobs, mounts.Self)
	if finder != nil {
		finder.Rec = journal
	}
	if err != nil {
		return err
	}
	manager.Changed = finder.Changed
	embedded.Engine = func(ctx context.Context) (webapps.Engine, bool) {
		e := finder.Engine(ctx)
		return webapps.Engine(e), e.URL != ""
	}
	finder.Switched, finder.FaceWork = embedded.Follow, embedded.Faces
	embedded.People = login.AppPeople
	embedded.User = func(r *http.Request, app string) (int64, bool) { return login.AppUser(r, app), login.Guarded() }
	embedded.May = func(r *http.Request, app string) bool { return !login.Guarded() || login.MayUse(r, app) }
	embedded.Admins = func(ctx context.Context) (names []string) {
		list, _ := login.Users(ctx)
		for _, u := range list {
			if u.On && u.Role == auth.Admin {
				names = append(names, u.Name)
			}
		}
		return names
	}
	share.Personal = manager.PersonalBase
	auth.SharedDirs = share.SharedDirs
	manager.PersonalChanged = share.Resync
	manager.SystemDirs = func() []string { return []string{docker.Place()} }
	share.System = manager.SystemDirs
	manager.Users = func() []string {
		list, _ := login.Users(context.Background())
		names := make([]string, len(list))
		for i, u := range list {
			names[i] = u.Name
		}
		return names
	}
	// share links are checked against their creator on every use
	manager.Account = func(ctx context.Context, name string) (auth.User, auth.Perm, bool) {
		list, _ := login.Users(ctx)
		for _, u := range list {
			if u.Name == name {
				return u, login.Effective(u.ID, u.Role, u.Perm), true
			}
		}
		return auth.User{}, auth.Perm{}, false
	}
	jobs.Own = finder.Used
	machines, err := vm.New(ctx, prefs, share, journal, jobs, hub, cfg.State)
	if err != nil {
		return err
	}
	share.Guests = machines.Guests
	machines.Drives = func(mount string) (out []string) {
		l := disks.Layout()
		if l == nil {
			return nil
		}
		for _, p := range l.Pools {
			if p.Mount != mount {
				continue
			}
			for _, d := range l.Disks {
				if slices.Contains(p.Disks, d.ID) {
					if strings.HasPrefix(d.ID, "nbd") || strings.HasPrefix(d.ID, "loop") {
						d.Kind = "Virtual" // a disk image, as fast as wherever its file is
					}
					out = append(out, d.Kind)
				}
			}
		}
		return out
	}
	room.Keep = func() []string { return append(machines.Dirs(), cfg.State) }
	journal.Explain = (&hints.Service{Why: docker.Why}).Explain
	front := system.NewWeb(prefs, cfg.Addr, cfg.HTTPS)
	away, err := remote.New(ctx, prefs, journal, filepath.Join(cfg.State, "tunnel"), func() int { return front.Info().HTTPS })
	if err != nil {
		return err
	}
	front.Cert = away.Cert
	share.Outside = away.Site
	notify.Site = func() string { return cmp.Or(share.Inside(), away.Site()) }
	share.Inside = func() string {
		ip, port := storage.LanAddr(), front.Info().HTTP
		if ip == "" || port == 0 {
			return ""
		}
		return "http://" + net.JoinHostPort(ip, strconv.Itoa(port))
	}
	away.Inside = share.Inside
	login.My = func(in bool) any {
		if t := away.My.Tag(in); t != nil {
			return t
		}
		return nil
	}
	settingsPage := system.New(journal, jobs, device, login, front)
	settingsPage.Power = filepath.Join(cfg.State, "power.json")
	settingsPage.Busy = func() string {
		switch {
		case machines.Running():
			return "a virtual machine is running"
		case jobs.Running():
			return "a task is running"
		}
		return ""
	}
	settingsPage.Unsent = filepath.Join(cfg.State, "reports.json")
	settingsPage.Lang = func(ctx context.Context) string {
		list, _ := login.Users(ctx)
		lang := ""
		for _, u := range list { // an admin's choice first
			if l := login.LangOf(ctx, u.Name); l != "" && (lang == "" || u.Role == auth.Admin) {
				lang = l
			}
		}
		return lang
	}
	device.Release = settingsPage.LatestRelease
	// apps picked in the setup wizard, installed once the system runs from where it was set up to
	picked := starter.New(prefs, journal)
	picked.Fetch = func(ctx context.Context) ([]byte, error) { return update.Extra(ctx, "apps") }
	picked.Ready = func() bool { return (!update.Live() || update.Persistent()) && !wizard.Active() }
	picked.Has, picked.Folder, picked.SavedEnv, picked.Setup = docker.Has, docker.Folder, docker.SavedEnv, docker.Setup
	picked.Client, picked.AddWeb, picked.Lang = login.AddClient, embedded.Add, settingsPage.Lang
	picked.Host = func() string { return "http://127.0.0.1:" + strconv.Itoa(front.Info().HTTP) }
	// an app from the list goes from the navigation with its Compose project, so it can be installed again
	docker.Deleted = func(ctx context.Context, name string) {
		if picked.Ours(name) {
			if err := embedded.Remove(context.WithoutCancel(ctx), name); err != nil {
				slog.Warn("remove web app", "id", name, "err", err)
			}
		}
	}
	embedded.Gone = func(id string) bool {
		return picked.Ours(id) && !docker.Has(id) && !picked.Installing(context.Background(), id)
	}
	guard, err := security.New(ctx, prefs, journal)
	if err != nil {
		return err
	}
	guard.Admin = func() int { return front.Info().HTTPS }
	guard.Needed = func() []int { i := front.Info(); return []int{i.HTTP, i.HTTPS} }
	guard.SignOut = login.SignOut
	front.Changed = guard.AdminChanged
	away.Ports, away.AdminOpen, guard.OnPorts = guard.Ports, guard.AdminOpen, away.Refresh
	away.Protos = guard.Protos
	guard.Shared, guard.Places, guard.Audit = share.Shared, share.Places, share.Audit
	// a new system starts with the recommended protections on, internet access included: the admin page and website stay reachable
	first := login.First
	login.First = func(ctx context.Context, name string) {
		if first != nil {
			first(ctx, name)
		}
		go func() {
			if err := guard.Recommend(context.WithoutCancel(ctx)); err != nil {
				slog.Warn("recommended protections", "err", err)
			}
		}()
	}
	guard.Root, guard.Take, guard.Recover, guard.Plans = history.Root, history.Take, history.Recover, history.Plans
	guard.Users, guard.Guarded, guard.Guard = login.Users, login.Guarded, login.SetGuard
	guard.Backups, guard.Pending = safe.Brief, settingsPage.Pending
	guard.Tasks = jobs
	journal.Listen = func(e events.Event) {
		alerts.Offer(e)
		guard.Offer(e)
	}
	modules := []Module{
		hub,
		journal,
		login,
		jobs,
		device,
		alerts,
		settingsPage,
		wizard,
		picked,
		metrics.New(metrics.NewReader("/"), metrics.NewStore(db), hub),
		disks,
		share,
		history,
		mounts,
		manager,
		safe,
		docker,
		embedded,
		terminal.New(docker, journal, prefs),
		away,
		machines,
		finder,
		room,
		guard,
	}

	site, err := httpx.Static(web.Dist())
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", site)
	mux.HandleFunc("GET /api/", http.NotFound) // unknown endpoints return 404 instead of the web page
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.PingContext(r.Context()); err != nil {
			httpx.Fail(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		if login.Me(r) == "" { // the version only after sign-in, so it can't be used to find boxes with a known bug
			httpx.JSON(w, map[string]string{"status": "ok"})
			return
		}
		httpx.JSON(w, map[string]string{"status": "ok", "version": version, "build": update.Build})
	})

	allowed := func(host string) bool { return slices.Contains(cfg.Hosts, host) || away.Allowed(host) }
	inner := share.DAV(login.Require(mux))
	away.Handle(httpx.Guard(allowed, inner)) // the tunnel is already encrypted; no redirect to HTTPS

	g, ctx := errgroup.WithContext(ctx)
	for _, m := range modules {
		m.Routes(mux)
		g.Go(func() error { return m.Run(ctx) })
	}
	g.Go(func() error {
		return front.Serve(ctx, httpx.Guard(allowed, front.Force(inner)))
	})
	return g.Wait()
}

// localAs translates with f when v is a T, otherwise returns it as is
func localAs[T any](v any, lang string, f func(string, T) T) any {
	if x, ok := v.(T); ok {
		return f(lang, x)
	}
	return v
}

// localVMs translates the errors in the pushed VM list into lang
func localVMs(v any, lang string) any {
	list, ok := v.([]vm.View)
	if !ok || lang != i18n.Zh {
		return v
	}
	list = slices.Clone(list)
	for i := range list {
		list[i].Error = i18n.T(lang, list[i].Error)
	}
	return list
}

// localDeploys translates the pushed deployment progress into lang: each line and the error
func localDeploys(v any, lang string) any {
	all, ok := v.(map[string]containers.Deploy)
	if !ok || lang != i18n.Zh {
		return v
	}
	out := make(map[string]containers.Deploy, len(all))
	for k, d := range all {
		d.Lines = slices.Clone(d.Lines)
		for i := range d.Lines {
			d.Lines[i].S = i18n.T(lang, d.Lines[i].S)
		}
		d.Error = i18n.T(lang, d.Error)
		out[k] = d
	}
	return out
}

// places are the locations the file manager can open: storage pools, network storage, and snapshots that may be browsed.
type places struct {
	*sharing.Service
	snaps *snaps.Service
	net   *netfs.Service
}

func (p places) Places() []files.Place {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := p.Service.Places()
	for i := range out {
		out[i].Kind = "pool"
		if out[i].Root == "/" {
			out[i].Kind = "system"
		}
	}
	for _, m := range p.net.Online(ctx) {
		out = append(out, files.Place{Name: m.Name, Path: m.Mount, Free: m.Free, Kind: m.Kind})
	}
	all := p.snaps.Browsable(ctx)
	for _, name := range slices.Sorted(maps.Keys(all)) {
		out = append(out, files.Place{Name: name + " snapshots", Path: all[name], Kind: "snap"})
	}
	return out
}

// backupMounts is the network storage usable for backups; read-only ones can only serve as backup sources.
func backupMounts(list func(context.Context) []netfs.Mount) (out []sharing.Volume) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, m := range list(ctx) {
		out = append(out, sharing.Volume{Pool: m.ID, Path: m.Mount, Name: m.Name, Free: m.Free, Kind: m.Kind, ReadOnly: m.ReadOnly})
	}
	return out
}

// ResetLogin clears the admin account; used when the password is forgotten.
func ResetLogin(ctx context.Context, cfg config.Config) error {
	db, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	return auth.NewStore(db).Reset(ctx)
}
