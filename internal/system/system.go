// Package system views and changes system settings; changes needing root are handed to yesnas-helper.
package system

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"yesnas/internal/admin"
	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/storage"
	"yesnas/internal/tasks"
	"yesnas/internal/update"
)

const source = "System"

var actions = []string{"hostname", "timezone", "ntp", "ntp-server", "ssh", "auto-update", "check-update", "upgrade", "iface", "dns", "ipv6", "wifi", "wifi-off", "keep", "reboot", "shutdown", "usb-boot", "ftp", "ssh-port", "ssh-keys", "ssh-pass", "logs-clean"}

type Recorder interface {
	Record(level events.Level, source, msg string)
	RecordAt(t int64, level events.Level, source, msg string)
}

type Tasks interface {
	Begin(source, name, detail string) (end func(error))
	Track(source string, running []tasks.Progress, settle func(key string, start int64) error)
}

type Host interface{ Refresh() }

// Login is the switch for login protection.
type Login interface {
	Guarded() bool
	Me(r *http.Request) string // who is signed in
	SetGuard(ctx context.Context, on bool) error
}

type Service struct {
	rec   Recorder
	tasks Tasks
	host  Host
	login Login
	web   *Web
	wake  chan struct{}
	// Lang is the language people use here, empty when nobody chose one
	Lang func(context.Context) string
	// Power is the file that tells the next boot how the NAS stopped
	Power string
	// Unsent is the file for reports that haven't reached the release center yet
	Unsent string
	// Busy says why YesNAS should not restart itself now, empty when it can
	Busy func() string

	mu       sync.Mutex
	aptKey   [2]int64
	packages []Package
	rel      releases
	reports  update.Reports
	reach    update.Reach

	memo struct { // the part of the status that runs commands, reused by GET for a few seconds
		mu sync.Mutex
		at time.Time
		st Status
	}
}

// statusFor is how long GET /api/v1/system reuses the part of the status that runs about ten commands.
// Changes made here reply with a fresh status and refresh it too.
const statusFor = 5 * time.Second

func New(r Recorder, t Tasks, h Host, l Login, w *Web) *Service {
	return &Service{rec: r, tasks: t, host: h, login: l, web: w, wake: make(chan struct{}, 1), packages: []Package{}}
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/system", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, s.recent(r.Context(), i18n.Of(w))) })
	mux.HandleFunc("GET /api/v1/system/probe", probe)
	mux.HandleFunc("GET /api/v1/system/stats", getStats)
	mux.HandleFunc("GET /api/v1/system/sticks", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, admin.Sticks(r.Context())) }) // USB drives to restart from
	mux.HandleFunc("GET /api/v1/system/procs", s.getProcs)
	mux.HandleFunc("POST /api/v1/system/procs/{pid}/trust", s.trustProc)
	mux.HandleFunc("POST /api/v1/system/procs/{pid}/isolate", s.isolateProc)
	mux.HandleFunc("POST /api/v1/system/web", s.saveWeb)
	mux.HandleFunc("POST /api/v1/system/wifi-scan", scanWifi)
	mux.HandleFunc("POST /api/v1/system/login-guard", s.saveGuard)
	s.releaseRoutes(mux)
	mux.HandleFunc("POST /api/v1/feedback", s.report)
	mux.HandleFunc("GET /api/v1/feedback", s.canReport)
	mux.HandleFunc("POST /api/v1/system/{action}", s.act)
}

// status reads everything now, for replies to changes.
func (s *Service) status(ctx context.Context, lang string) Status {
	st := s.slow(ctx)
	s.memo.mu.Lock()
	s.memo.st, s.memo.at = st, time.Now()
	s.memo.mu.Unlock()
	return s.quick(st, lang)
}

// recent reuses the slow part if it was read in the last few seconds; callers at the same time share one read.
func (s *Service) recent(ctx context.Context, lang string) Status {
	s.memo.mu.Lock()
	defer s.memo.mu.Unlock()
	if time.Since(s.memo.at) > statusFor {
		s.memo.st, s.memo.at = s.slow(context.WithoutCancel(ctx)), time.Now()
	}
	return s.quick(s.memo.st, lang)
}

// quick fills in the parts kept in memory, which are always current.
func (s *Service) quick(st Status, lang string) Status {
	st.Web, st.LoginGuard, st.Release = s.web.Info(), s.login.Guarded(), s.releaseInfo(lang)
	return st
}

// slow reads the parts that run commands or ask the root component.
func (s *Service) slow(ctx context.Context) Status {
	st := Status{Model: model()}
	if storage.HelperReady(ctx) {
		st.Serial = storage.HelperText(ctx, "serial")
	} else {
		st.Setup = storage.SetupCommand()
	}
	var wg sync.WaitGroup
	wg.Go(func() { st.readTime(ctx) })
	wg.Go(func() { st.readNetwork(ctx) })
	wg.Go(func() { st.readSSH(ctx) })
	wg.Go(func() { st.readFTP(ctx) })
	wg.Go(func() {
		// Avahi renames automatically when a device has the same name; take the name it actually uses here; the output is s "yesnas-2.local"
		out := output(ctx, "busctl", "call", "org.freedesktop.Avahi", "/", "org.freedesktop.Avahi.Server", "GetHostNameFqdn")
		st.Mdns = strings.Trim(strings.TrimPrefix(out, "s "), `"`)
	})
	wg.Go(func() { st.Updates = s.readUpdates(ctx) })
	wg.Wait()
	return st
}

func (s *Service) act(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if !slices.Contains(actions, action) {
		httpx.Fail(w, http.StatusNotFound, "Unknown action")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if !storage.HelperReady(ctx) {
		if action == "keep" { // called every time the web page opens, so not having the component is not an error
			httpx.JSON(w, map[string]bool{"pending": false})
			return
		}
		httpx.Fail(w, http.StatusServiceUnavailable, "The system helper isn't running or needs an update: "+storage.SetupCommand())
		return
	}
	end := func(error) {}
	if action == "check-update" {
		end = s.tasks.Begin(source, "Check for system updates", "Fetching the latest list from the package sources")
	}
	out, err := storage.CallHelper(ctx, "system/"+action, body)
	end(err)
	if err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	if out.Message != "" {
		s.rec.Record(events.Info, source, out.Message)
	}
	switch action {
	case "hostname", "timezone":
		s.host.Refresh()
	case "upgrade":
		select {
		case s.wake <- struct{}{}:
		default:
		}
	case "keep", "iface", "dns", "ipv6", "wifi", "wifi-off", "reboot", "shutdown", "usb-boot":
		if action == "reboot" || action == "shutdown" || action == "usb-boot" {
			s.askedStop()
		}
		httpx.JSON(w, map[string]bool{"pending": out.Pending})
		return
	}
	httpx.JSON(w, s.status(ctx, i18n.Of(w)))
}

func (s *Service) saveGuard(w http.ResponseWriter, r *http.Request) {
	var in struct{ On bool }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if err := s.login.SetGuard(r.Context(), in.On); err != nil {
		httpx.Fail(w, http.StatusServiceUnavailable, "The database isn't available right now. Try again later.")
		return
	}
	msg := "Turned off login protection"
	if in.On {
		msg = "Turned on login protection"
	}
	s.rec.Record(events.Info, source, msg)
	httpx.JSON(w, s.status(r.Context(), i18n.Of(w)))
}

// Run tracks updates being installed and notifies when new updates appear.
func (s *Service) Run(ctx context.Context) error {
	s.reports.File = s.Unsent
	go s.keepPower(ctx, s.booted())
	s.loadRelease(ctx) // so the page shows the saved choices right away
	go s.watchRelease(ctx)
	go s.autoUpdate(ctx)
	var hello sync.WaitGroup
	hello.Go(func() { update.Hello(ctx, s.about) })
	go s.reports.Run(ctx)
	defer hello.Wait()         // so the goodbye gets out
	var known map[Package]bool // empty means the program just started; do not notify
	var since time.Time        // when this installation started
	total := 0                 // number of packages to install at the start
	for {
		u := s.readUpdates(ctx)
		var running []tasks.Progress
		wait := time.Hour
		if u.Running {
			if since.IsZero() {
				since, total = time.Now().Add(-10*time.Second), len(u.Packages)
			}
			p := tasks.Progress{Key: "upgrade", Name: "Install system updates", Detail: fmt.Sprintf("%d packages", total), Pct: -1, Left: -1}
			if done := installedSince(since); total > 0 && done > 0 {
				p.Detail = fmt.Sprintf("Installed %d of %d packages", min(done, total), total)
				p.Pct = min(99, float64(done)*100/float64(total)) // new packages may be installed along the way, so it reaches 100 only at the end
			}
			running, wait = []tasks.Progress{p}, 5*time.Second
		} else {
			since = time.Time{}
		}
		s.tasks.Track(source, running, func(string, int64) error {
			if upgradeState(ctx) == "failed" {
				return errors.New("The installation didn't finish. See the server log: journalctl -u yesnas-upgrade")
			}
			return nil
		})
		if !u.Running {
			next, fresh := map[Package]bool{}, false
			for _, p := range u.Packages {
				next[p] = true
				fresh = fresh || known != nil && !known[p]
			}
			if fresh {
				s.rec.Record(events.Info, source, fmt.Sprintf("%d system updates are available", len(u.Packages)))
			}
			known = next
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

func scanWifi(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<10))
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if !storage.HelperReady(r.Context()) {
		httpx.Fail(w, http.StatusServiceUnavailable, "The system helper isn't running or needs an update: "+storage.SetupCommand())
		return
	}
	var out admin.Result
	if err := storage.AskHelper(r.Context(), "system/wifi-scan", body, &out); err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	httpx.JSON(w, map[string]any{"wifi": append([]admin.Wifi{}, out.Wifi...)})
}

// probe checks whether a device on the LAN is using an address: send a packet to trigger ARP, then see whether there is a response.
func probe(w http.ResponseWriter, r *http.Request) {
	ip, err := netip.ParseAddr(r.URL.Query().Get("ip"))
	if err != nil || !ip.Is4() {
		httpx.Fail(w, http.StatusBadRequest, "Invalid IP address")
		return
	}
	mac := ""
	for range 3 {
		if c, err := net.Dial("udp", net.JoinHostPort(ip.String(), "9")); err == nil {
			_, _ = c.Write([]byte{0})
			c.Close()
		}
		time.Sleep(400 * time.Millisecond)
		if mac = neighbour(ip.String()); mac != "" {
			break
		}
	}
	httpx.JSON(w, map[string]string{"mac": mac})
}

func neighbour(ip string) string {
	f, err := os.Open("/proc/net/arp")
	if err != nil {
		return ""
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		if c := strings.Fields(sc.Text()); len(c) > 3 && c[0] == ip && c[2] != "0x0" && c[3] != "00:00:00:00:00:00" {
			return c[3]
		}
	}
	return ""
}

// installedSince counts the packages in the dpkg log installed after t; a package may be logged several times and counts once.
func installedSince(t time.Time) int {
	f, err := os.Open("/var/log/dpkg.log")
	if err != nil {
		return 0
	}
	defer f.Close()
	seen := map[string]bool{}
	stamp := t.Format(time.DateTime)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if len(line) < 19 || line[:19] < stamp {
			continue
		}
		if f := strings.Fields(line); len(f) >= 5 && f[2] == "status" && f[3] == "installed" {
			seen[strings.SplitN(f[4], ":", 2)[0]] = true
		}
	}
	return len(seen)
}

// booted records a "NAS started" entry on the first start after boot, using the boot time, and says whether it did.
// The marker is in /run and is lost on reboot; restarting only this program does not record it again.
func (s *Service) booted() bool {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	mark := dir + "/yesnas-booted"
	if _, err := os.Stat(mark); err == nil {
		return false
	}
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return false
	}
	at := time.Now().UnixMilli()
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		for line := range strings.Lines(string(b)) {
			if v, ok := strings.CutPrefix(line, "btime "); ok {
				var n int64
				if _, err := fmt.Sscan(v, &n); err == nil {
					at = n * 1000
				}
			}
		}
	}
	if s.Power != "" { // how it stopped last time goes before the start
		if p, ok := s.readPower(); ok {
			s.lastStop(p)
		}
	}
	s.rec.RecordAt(at, events.OK, source, "NAS started")
	return true
}
