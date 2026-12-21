// Package setup is the wizard for the first use of the USB-stick system: choose how to run and where to save, then install the system.
package setup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/pools"
	"yesnas/internal/storage"
	"yesnas/internal/update"
)

const source = "System"

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type Service struct {
	fresh func(context.Context) bool // no account yet
	live  func() string              // system.LiveStorage
	disks *storage.Service
	rec   Recorder
	ask   func(ctx context.Context, action string, body []byte, out any) error

	mu    sync.Mutex
	job   *job
	drive *job // installing to an internal drive from the settings, apart from the first-run wizard
}

func New(fresh func(context.Context) bool, live func() string, disks *storage.Service, rec Recorder) *Service {
	return &Service{fresh: fresh, live: live, disks: disks, rec: rec, ask: storage.AskHelper}
}

func (s *Service) Run(context.Context) error { return nil }

func (s *Service) Routes(mux *http.ServeMux) {
	// no login needed for this: it is hidden once an account exists
	mux.HandleFunc("GET /api/v1/auth/wizard", func(w http.ResponseWriter, r *http.Request) {
		if !s.open() || !s.fresh(r.Context()) {
			httpx.Fail(w, http.StatusForbidden, "Already set up")
			return
		}
		s.info(w, r)
	})
	// everything else is for administrators only
	// a new USB stick found a system saved earlier: start from it. Before any account exists, like the wizard itself
	mux.HandleFunc("POST /api/v1/auth/wizard/use", func(w http.ResponseWriter, r *http.Request) {
		if !s.open() || !s.fresh(r.Context()) {
			httpx.Fail(w, http.StatusForbidden, "Already set up")
			return
		}
		s.use(w, r)
	})
	mux.HandleFunc("POST /api/v1/auth/wizard/restart", func(w http.ResponseWriter, r *http.Request) {
		if !s.open() || !s.fresh(r.Context()) {
			httpx.Fail(w, http.StatusForbidden, "Already set up")
			return
		}
		s.restart(w, r)
	})
	mux.HandleFunc("POST /api/v1/auth/wizard/update", func(w http.ResponseWriter, r *http.Request) {
		if !s.open() || !s.fresh(r.Context()) {
			httpx.Fail(w, http.StatusForbidden, "Already set up")
			return
		}
		s.update(w, r)
	})
	mux.HandleFunc("POST /api/v1/setup/update", func(w http.ResponseWriter, r *http.Request) {
		if !s.open() {
			httpx.Fail(w, http.StatusConflict, "Already set up")
			return
		}
		s.update(w, r)
	})
	mux.HandleFunc("GET /api/v1/setup/info", s.info)
	mux.HandleFunc("GET /api/v1/setup/runmode", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, runModeNow(r.Context())) })
	mux.HandleFunc("GET /api/v1/setup/drive", s.driveStatus)
	mux.HandleFunc("POST /api/v1/setup/drive", s.toDrive)
	mux.HandleFunc("GET /api/v1/setup", s.status)
	mux.HandleFunc("POST /api/v1/setup", s.start)
}

// open means setup is possible: it is a USB-stick system and changes are still only in memory.
func (s *Service) open() bool {
	st := s.live()
	return st == "temporary" || st == "unavailable"
}

// Active means setup is in progress, failed, or done and waiting for a restart.
func (s *Service) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil
}

type disk struct {
	storage.Disk
	Install bool   `json:"install"`         // the system can be installed here
	YesNAS  bool   `json:"yesnas"`          // has YesNAS installed: its system can be updated, keeping its files and settings
	Room    bool   `json:"room"`            // holds the pool the system is saved on, which can give up space for the system
	Why     string `json:"why,omitempty"`   // holds that pool, but it can't give up space: the reason
	Used    bool   `json:"used"`            // has content; must be cleared before it can be used to create a storage pool
	Array   string `json:"array,omitempty"` // belongs to this array, which nothing uses (often its other drives are missing); it can be erased
}

// info is the drives and storage pools that can be chosen.
func (s *Service) info(w http.ResponseWriter, r *http.Request) {
	l := s.disks.Layout()
	tree, err := storage.ReadBlocks(r.Context())
	if l == nil || err != nil {
		httpx.Fail(w, http.StatusServiceUnavailable, "Still reading the drives. Try again shortly.")
		return
	}
	boot, usb := storage.BootDisk(tree)
	out := struct {
		Disks []disk         `json:"disks"`
		Pools []storage.Pool `json:"pools"`
		Parts []storage.Disk `json:"parts"` // drives used by existing storage pools, so people can tell which pool it is
		USB   bool           `json:"usb"`   // booted from a USB stick, which is still plugged in
		Spare uint64         `json:"spare"` // unused space on the USB stick
		Mem   uint64         `json:"mem"`
		Found []savedView    `json:"found"` // systems saved earlier, found at boot
		Lost  *lostView      `json:"lost,omitempty"`
		Ver   string         `json:"version"`
	}{Disks: []disk{}, Pools: []storage.Pool{}, Parts: []storage.Disk{}, USB: usb, Mem: memory(), Found: []savedView{}, Ver: update.Version}
	if usb {
		out.Spare = boot.Spare()
	}
	now := storage.LayoutIn(i18n.Lang(r), *l)
	for _, d := range now.Disks {
		at := slices.IndexFunc(tree, func(b storage.Block) bool { return b.Kname == d.ID })
		if at < 0 || usb && d.ID == boot.Kname {
			continue
		}
		_, _, yesnas := pools.Installed(tree[at])
		x := disk{Disk: d, Install: tree[at].Installable(tree), YesNAS: yesnas, Used: !d.Empty && (d.Old != nil || tree[at].Unused(tree))}
		if !x.Install {
			x.Array = tree[at].IdleArray(tree)
			x.Room, x.Why = pools.MakeRoom(tree, tree[at])
			if x.Why != "" {
				x.Why = i18n.T(i18n.Lang(r), x.Why)
			}
		}
		if x.Install || x.Used || x.YesNAS || x.Room || x.Why != "" || x.Array != "" || d.Empty {
			out.Disks = append(out.Disks, x)
		}
	}
	for _, p := range now.Pools {
		if p.FS == "btrfs" && !p.Enc && !p.System {
			out.Pools = append(out.Pools, p)
			for _, d := range now.Disks {
				if slices.Contains(p.Disks, d.ID) {
					out.Parts = append(out.Parts, d)
				}
			}
		}
	}
	others := 0
	for _, b := range tree {
		if _, _, ok := pools.Installed(b); ok && !(usb && b.Kname == boot.Kname) {
			others++
		}
	}
	out.Lost = s.lost(now.Pools, others)
	for _, f := range foundSystems() {
		v := savedView{Pool: f.pool, Used: f.used, Name: f.pool[:8]}
		if i := slices.IndexFunc(now.Pools, func(p storage.Pool) bool { return p.ID == f.pool }); i >= 0 {
			v.Name = now.Pools[i].Name
		}
		out.Found = append(out.Found, v)
	}
	httpx.JSON(w, out)
}

// foundFile lists the systems saved on pools that a new USB stick found at boot: "uuid directory last-used"
const foundFile = "/run/live/yesnas-found"

type saved struct {
	pool string
	used int64 // Unix seconds
}

type savedView struct {
	Pool string `json:"pool"`
	Name string `json:"name"`
	Used int64  `json:"used"`
}

func foundSystems() []saved {
	b, _ := os.ReadFile(foundFile)
	var out []saved
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 2 || len(f[0]) < 8 {
			continue
		}
		x := saved{pool: f[0]}
		if len(f) > 2 {
			x.used, _ = strconv.ParseInt(f[2], 10, 64)
		}
		out = append(out, x)
	}
	return out
}

// update puts this USB stick's system on a drive that already has YesNAS installed, then restarts from that drive.
// The drive keeps its own settings, accounts and files.
func (s *Service) update(w http.ResponseWriter, r *http.Request) {
	var in struct{ Disk string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || in.Disk == "" {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if !storage.HelperReady(ctx) {
		httpx.Fail(w, http.StatusServiceUnavailable, "The storage component isn't running. Try again shortly.")
		return
	}
	var out struct{ Message string }
	b, _ := json.Marshal(map[string][]string{"disks": {in.Disk}})
	if err := s.ask(ctx, "refresh", b, &out); err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	s.rec.Record(events.Info, source, out.Message)
	if _, err := storage.CallHelper(ctx, "system/reboot", []byte("{}")); err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	httpx.JSON(w, map[string]bool{"ok": true})
}

// use starts from a saved system that was found: write it to the boot USB stick and restart.
func (s *Service) use(w http.ResponseWriter, r *http.Request) {
	var in struct{ Pool string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if !slices.ContainsFunc(foundSystems(), func(f saved) bool { return f.pool == in.Pool }) {
		httpx.Fail(w, http.StatusNotFound, "This saved system wasn't found")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if !storage.HelperReady(ctx) {
		httpx.Fail(w, http.StatusServiceUnavailable, "The storage component isn't running. Try again shortly.")
		return
	}
	var out struct{ Message string }
	b, _ := json.Marshal(map[string]string{"pool": in.Pool})
	if err := s.ask(ctx, "adopt", b, &out); err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	s.rec.Record(events.Info, source, "Starting from the saved system. Restarting")
	if _, err := storage.CallHelper(ctx, "system/reboot", []byte("{}")); err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	httpx.JSON(w, map[string]bool{"ok": true})
}

// runModeView is how the USB-stick system runs now and from the next restart: memory, usb or disk (installed on an internal drive). Empty elsewhere.
type runModeView struct {
	Now  string `json:"now"`
	Next string `json:"next"`
	Kept bool   `json:"kept"` // the system is saved on a pool
}

// bootMenu on the boot drive picks the GRUB entry: default=0 loads the system into memory, default=1 runs from the drive.
const bootMenu = "yesnas.cfg"

func runModeNow(ctx context.Context) (out runModeView) {
	if _, err := os.Stat("/run/live/yesnas-storage-status"); err != nil {
		return out
	}
	cmdline, _ := os.ReadFile("/proc/cmdline")
	out.Now, out.Kept = "disk", storage.KeptPool() != ""
	// the drive started from carries the boot partition whether it is the USB stick or an installed internal drive
	var boot storage.Block
	found := false
	if tree, err := storage.ReadBlocks(ctx); err == nil {
		boot, found = storage.BootDisk(tree)
	}
	switch {
	case found && boot.Tran != "usb":
	case slices.Contains(strings.Fields(string(cmdline)), "toram"):
		out.Now = "memory"
	case found:
		out.Now = "usb"
	}
	out.Next = out.Now
	if out.Now == "disk" {
		return out
	}
	// with toram the USB stick itself is at /run/live/usb; /run/live/medium is then a copy in memory
	for _, dir := range []string{"/run/live/usb", "/run/live/medium"} {
		b, err := os.ReadFile(dir + "/" + bootMenu)
		if err != nil {
			continue
		}
		switch {
		case strings.Contains(string(b), "default=0"):
			out.Next = "memory"
		case strings.Contains(string(b), "default=1"):
			out.Next = "usb"
		}
		break
	}
	return out
}

func memory() uint64 {
	b, _ := os.ReadFile("/proc/meminfo")
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "MemTotal:" {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			return n * 1024
		}
	}
	return 0
}

// choice is what was chosen in the wizard.
type choice struct {
	Mode  string   `json:"mode"`  // disk installs to an internal drive; memory and usb run from memory or the USB stick
	Disk  string   `json:"disk"`  // which drive to install to
	Where string   `json:"where"` // where the system is kept: stick is the spare space on the USB stick, pool is an existing storage pool, new creates a new one
	Pool  string   `json:"pool"`
	Name  string   `json:"name"` // the new storage pool
	Level string   `json:"level"`
	Disks []string `json:"disks"`
	Fresh bool     `json:"fresh"` // erase the systems saved earlier first
}

func (c choice) check() error {
	switch c.Mode {
	case "disk":
		if c.Disk == "" {
			return errors.New("Choose a drive")
		}
		return nil
	case "memory", "usb":
		if c.Where == "stick" || c.Where == "pool" && c.Pool != "" || c.Where == "new" && len(c.Disks) > 0 {
			return nil
		}
		return errors.New("Choose where to keep the system")
	}
	return errors.New("Unknown run mode")
}

// The steps to do one by one; the web page shows them by name.
func (c choice) steps() []string {
	var out []string
	if c.Fresh && len(foundSystems()) > 0 {
		out = []string{"clean"}
	}
	switch {
	case c.Mode == "disk":
		return append(out, "prepare", "copy", "save")
	case c.Where == "pool":
		return append(out, "mode", "save")
	}
	return append(out, "mode", "pool", "save")
}

type job struct {
	Mode  string   `json:"mode"`
	Steps []string `json:"steps"`
	Step  int      `json:"step"` // which step is running, counting from 0
	Pct   float64  `json:"pct"`  // how much of this step is done; 0 when unknown
	Done  bool     `json:"done"`
	Error string   `json:"error,omitempty"`
}

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var out *job
	if s.job != nil {
		j := *s.job
		out = &j
	}
	s.mu.Unlock()
	if out == nil {
		httpx.JSON(w, job{Steps: []string{}})
		return
	}
	out.Error = i18n.T(i18n.Lang(r), out.Error)
	copied(out)
	httpx.JSON(w, out)
}

// copied fills in how much of the system the root component has copied while it installs to a drive in one go.
func copied(out *job) {
	if out.Mode != "disk" || out.Done || out.Error != "" {
		return
	}
	if b, err := os.ReadFile(pools.ProgressFile); err == nil {
		copying := slices.Index(out.Steps, "copy")
		pct, _ := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if out.Step, out.Pct = copying, pct; pct >= 100 {
			out.Step, out.Pct = copying+1, 0
		}
	}
}

func (s *Service) driveStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var out *job
	if s.drive != nil {
		j := *s.drive
		out = &j
	}
	s.mu.Unlock()
	if out == nil {
		httpx.JSON(w, job{Steps: []string{}})
		return
	}
	out.Error = i18n.T(i18n.Lang(r), out.Error)
	copied(out)
	httpx.JSON(w, out)
}

// toDrive installs the running USB system on an internal drive from the settings, so it starts without the stick.
// When the system is already saved on a pool it stays there; otherwise it is saved to a new pool on the drive.
func (s *Service) toDrive(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Disk string `json:"disk"`
		Name string `json:"name"` // the storage pool made in the space left on the drive
		Rest bool   `json:"rest"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || in.Disk == "" {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if now := runModeNow(ctx); now.Now != "memory" && now.Now != "usb" {
		httpx.Fail(w, http.StatusConflict, "Only the USB system can be installed to a drive")
		return
	}
	if !storage.HelperReady(ctx) {
		httpx.Fail(w, http.StatusServiceUnavailable, "The storage component isn't running. Try again shortly.")
		return
	}
	kept := storage.KeptPool() != ""
	if tree, err := storage.ReadBlocks(ctx); err == nil {
		in.Name = pools.Unique(tree, cmp.Or(in.Name, "System Drive"), in.Disk)
	}
	s.mu.Lock()
	if s.drive != nil && !s.drive.Done && s.drive.Error == "" {
		s.mu.Unlock()
		httpx.Fail(w, http.StatusConflict, "Already installing")
		return
	}
	j := &job{Mode: "disk", Steps: []string{"prepare", "copy", "save"}}
	s.drive = j
	s.mu.Unlock()
	go func() {
		action, body := "bootdrive", map[string]any{"disks": []string{in.Disk}, "name": in.Name, "rest": in.Rest}
		if !kept {
			action, body = "install", map[string]any{"disks": []string{in.Disk}, "name": in.Name}
		}
		b, _ := json.Marshal(body)
		var out struct{ Message string }
		err := s.ask(context.Background(), action, b, &out)
		s.disks.Poke()
		s.mu.Lock()
		if err != nil {
			j.Error = err.Error()
		} else {
			j.Done = true
		}
		s.mu.Unlock()
		if err != nil {
			s.rec.Record(events.Error, source, "Couldn't install to the internal drive: "+err.Error())
		} else {
			s.rec.Record(events.OK, source, out.Message+". Restart, then unplug the USB stick")
		}
	}()
	httpx.JSON(w, map[string]bool{"ok": true})
}

func (s *Service) start(w http.ResponseWriter, r *http.Request) {
	var c choice
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&c); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if err := c.check(); err != nil {
		httpx.Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.open() {
		httpx.Fail(w, http.StatusConflict, "Already set up")
		return
	}
	if !storage.HelperReady(r.Context()) {
		httpx.Fail(w, http.StatusServiceUnavailable, "The storage component isn't running. Try again shortly.")
		return
	}
	s.mu.Lock()
	if s.job != nil && s.job.Error == "" {
		s.mu.Unlock()
		httpx.Fail(w, http.StatusConflict, "Setup is already running")
		return
	}
	s.job = &job{Mode: c.Mode, Steps: c.steps()}
	s.mu.Unlock()
	go func() {
		err := s.do(context.Background(), c)
		s.disks.Poke()
		s.mu.Lock()
		if err != nil {
			s.job.Error = err.Error()
		} else {
			s.job.Done = true
		}
		s.mu.Unlock()
		if err != nil {
			s.rec.Record(events.Error, source, "Setup failed: "+err.Error())
		} else {
			s.rec.Record(events.OK, source, "Setup finished. Restart to apply.")
		}
	}()
	httpx.JSON(w, map[string]bool{"ok": true})
}

// at records which step has been reached.
func (s *Service) at(step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.job.Step = max(0, slices.Index(s.job.Steps, step))
}

func (s *Service) do(ctx context.Context, c choice) error {
	call := func(action string, body map[string]any) (id string, err error) {
		b, _ := json.Marshal(body)
		var out struct{ Message, ID string }
		if err := s.ask(ctx, action, b, &out); err != nil {
			return "", err
		}
		return out.ID, nil
	}
	// when a previously installed drive is still plugged in, the name may already be used
	unique := func(disk string) string {
		tree, err := storage.ReadBlocks(ctx)
		if err != nil {
			return c.Name
		}
		return pools.Unique(tree, c.Name, disk)
	}
	if c.Fresh {
		s.at("clean")
		for _, f := range foundSystems() {
			if _, err := call("forget", map[string]any{"pool": f.pool}); err != nil {
				return err
			}
		}
	}
	if c.Mode == "disk" {
		s.at("prepare")
		_, err := call("install", map[string]any{"disks": []string{c.Disk}, "name": unique(c.Disk)})
		return err
	}
	// do this first: if the USB stick cannot be written, we know at once, before touching any drive
	s.at("mode")
	if _, err := call("runmode", map[string]any{"mode": c.Mode}); err != nil {
		return err
	}
	id := c.Pool
	var err error
	switch c.Where {
	case "stick":
		s.at("pool")
		id, err = call("stick", map[string]any{"name": unique("")})
	case "new":
		s.at("pool")
		if err := s.clear(c.Disks, call); err != nil {
			return err
		}
		id, err = call("create", map[string]any{"name": unique(""), "level": c.Level, "disks": c.Disks, "fs": "btrfs"})
	case "pool":
		// one taken from another machine is not mounted yet; once mounted it is also mounted automatically at boot
		if l := s.disks.Layout(); l != nil && slices.ContainsFunc(l.Pools, func(p storage.Pool) bool { return p.ID == id && p.Mount == "" }) {
			_, err = call("mount", map[string]any{"pool": id})
		}
	}
	if err != nil {
		return err
	}
	s.at("save")
	_, err = call("system", map[string]any{"pool": id})
	return err
}

// clear clears the old content on the selected drives.
func (s *Service) clear(names []string, call func(string, map[string]any) (string, error)) error {
	for _, name := range names {
		tree, err := storage.ReadBlocks(context.Background())
		if err != nil {
			return err
		}
		i := slices.IndexFunc(tree, func(b storage.Block) bool { return b.Kname == name })
		if i < 0 || tree[i].Empty() { // drives in the same group were cleared together when the previous one was cleared
			continue
		}
		action := "wipe"
		if tree[i].Unused(tree) {
			action = "erase"
		}
		if _, err := call(action, map[string]any{"disks": []string{name}}); err != nil {
			return err
		}
	}
	return nil
}
