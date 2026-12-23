// Package vm is virtual machines: each is a QEMU process running as an ordinary user, with the web console over VNC.
package vm

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"yesnas/internal/i18n"

	"yesnas/internal/events"
	"yesnas/internal/settings"
	"yesnas/internal/shares"
	"yesnas/internal/sharing"
	"yesnas/internal/tasks"
	"yesnas/internal/vmhost"
)

// vmsIn is the folder in a storage pool that holds VMs: VMs, or the Chinese one where an older version already made it
func vmsIn(pool string) string {
	if old := filepath.Join(pool, i18n.DiskVMs); !shares.Live() {
		if st, err := os.Stat(old); err == nil && st.IsDir() {
			return old
		}
	}
	return filepath.Join(pool, "VMs")
}

const (
	key     = "vms"
	bootKey = "vms-boot"
	topic   = "vms"
	source  = "Virtual machines"
)

type Snap struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	T    int64  `json:"t"`
	Live bool   `json:"live"` // including memory; keeps running after rollback
}

type VM struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	OS    string `json:"os"`
	Kind  string `json:"kind"` // windows linux
	CPU   int    `json:"vcpu"`
	RAM   int    `json:"ram"`  // MB
	Disk  int    `json:"disk"` // GB
	Net   string `json:"net"`  // nat: shares the NAS's network; lan: has its own IP on the LAN
	MAC   string `json:"mac"`
	Auto  bool   `json:"autostart"`
	Dir   string `json:"dir"`
	ISO   string `json:"iso"`
	Image string `json:"image"` // system still to download; empty once prepared
	Start bool   `json:"start"` // start after it is prepared
	Snaps []Snap `json:"snapshots"`
	Devs  []Dev  `json:"devices"`

	Fixed   string   `json:"fixed"` // manually set IP
	Disks   []Disk   `json:"disks"`
	Nics    []Nic    `json:"nics"`
	Folders []Folder `json:"folders"`
	Shares  int      `json:"shares,omitempty"` // last allocated shareN number; deleted numbers are not reused
	// has a text console. Cannot be added when there is a snapshot created at boot, otherwise rollback fails, so it is recorded
	Serial bool `json:"serial"`
	// has the standard serial port ttyS0; only systems whose kernel parameters have console=ttyS0 can start. Like Serial, cannot be added when there is a snapshot created at boot
	UART bool `json:"uart,omitempty"`
	// has a sound card. Like Serial, cannot be added when there is a snapshot created at boot
	Sound bool `json:"sound"`

	Import  string `json:"import"`            // file still to import; empty once imported
	CDFirst bool   `json:"cdFirst"`           // boot from the disc first
	Unsafe  bool   `json:"unsafe"`            // Windows does not check the system signature, and modified images can also boot; ones created earlier do not have it
	BIOS    bool   `json:"bios"`              // legacy boot, not UEFI
	Tools   bool   `json:"tools"`             // the shared folder tools are already installed in Windows
	ToolsV  int    `json:"toolsV"`            // version of the tools
	Inbox   bool   `json:"inbox"`             // can receive text and files from the console
	SATA    bool   `json:"sata"`              // system drive uses SATA and network card uses Intel; always so for Windows unless Virtio
	Virtio  bool   `json:"virtio,omitempty"`  // Windows with the virtio disk and network card (see Defaults)
	Drivers string `json:"drivers,omitempty"` // the virtio driver disc, inserted as a second disc
}

// now is the running state.
type now struct {
	State   string            `json:"state"` // preparing failed stopped starting running paused stopping
	Load    float64           `json:"cpu"`
	IP      string            `json:"ip"`
	IPs     map[string]string `json:"ips"` // IPs of the additional network cards
	Since   int64             `json:"startedAt"`
	Used    int64             `json:"used"`  // actual disk usage
	Mem     int64             `json:"mem"`   // memory actually used on the NAS, bytes
	Guest   int64             `json:"guest"` // memory the system inside says it uses, bytes; 0 when it doesn't say
	Pct     float64           `json:"pct"`
	Error   string            `json:"error"`
	Pending bool              `json:"pending"` // hardware changes need a restart to take effect
	Desk    bool              `json:"desk"`    // Windows has reached its desktop since it started; until then its shortcuts and the tools can't work
	TTY     bool              `json:"tty"`     // the text console is usable
	busy    string            // the state matching the operation in progress
	until   time.Time
	ticks   float64
	at      time.Time
	asked   time.Time
	started bool
	freed   bool   // hardware was returned to the NAS after shutdown
	shape   string // hardware at start
	usage   usage
}

// with computes Pending from the current configuration.
func (n now) with(v VM) now {
	shape := v.shape()
	if !strings.Contains(n.shape, "|") { // ones started earlier did not record CPU, memory and network
		shape, _, _ = strings.Cut(shape, "|")
	}
	n.Pending = (n.State == "running" || n.State == "paused") && n.shape != shape
	return n
}

type View struct {
	VM
	now
}

type Info struct {
	VMs      []View   `json:"vms"`
	Setup    string   `json:"setup"` // command when not yet installed
	Cores    int      `json:"cores"`
	Memory   int      `json:"memory"` // MB
	Images   []Image  `json:"images"`
	Places   []string `json:"places"` // default folders to store VMs
	Slow     []string `json:"slow"`   // the places on a pool with a hard drive
	Place    string   `json:"place"`  // where a new VM goes
	Free     int      `json:"free"`   // memory the NAS has available now, MB
	Defaults Defaults `json:"defaults"`
}

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type Jobs interface {
	BeginGate(source, name, detail string) (step func(pct float64), g *tasks.Gate, end func(error))
}

type Publisher interface{ Publish(topic string, v any) }

type Volumes interface {
	Volumes() []sharing.Volume
	Grant(ctx context.Context, id int64, password string) error
}

type Service struct {
	Drives func(mount string) []string // kinds of the drives under a pool (NVMe, SSD, HDD, USB); nil when unknown

	store   *settings.Store
	vols    Volumes
	rec     Recorder
	jobs    Jobs
	pub     Publisher
	ctx     context.Context
	sockets string
	state   string // security chip data
	wake    chan struct{}

	boxes   sync.Mutex       // opening the inbox; before typing
	typing  sync.Mutex       // typing for the user
	granted map[string]bool  // VMs whose inbox account was set up in this run; under boxes
	desks   map[string]int64 // Windows VMs whose desktop has appeared, with the start they belong to; under mu

	hw sync.Mutex // handing over passthrough hardware; before mu

	ttyMu sync.Mutex
	ttys  map[string]*tty

	mu     sync.Mutex
	list   []VM
	live   map[string]*now
	cancel map[string]context.CancelFunc
	ready  bool
	last   []byte

	defaults Defaults
}

func New(ctx context.Context, p *settings.Store, v Volumes, r Recorder, j Jobs, pub Publisher, state string) (*Service, error) {
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		run = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	s := &Service{store: p, vols: v, rec: r, jobs: j, pub: pub, ctx: ctx, sockets: filepath.Join(run, "yesnas-vm"), state: filepath.Join(state, "vm"), wake: make(chan struct{}, 1), live: map[string]*now{}, ttys: map[string]*tty{}, cancel: map[string]context.CancelFunc{}}
	if err := s.loadDefaults(ctx); err != nil {
		return nil, err
	}
	return s, p.Load(ctx, key, &s.list)
}

func newID() string { return strings.ToLower(rand.Text()[:8]) }

/* —— State —— */

func (s *Service) Run(ctx context.Context) error {
	s.mu.Lock()
	for _, v := range s.list {
		if v.Image != "" {
			s.prepare(v)
		}
	}
	s.mu.Unlock()
	go s.boot(ctx)
	go s.keepDriver(ctx)
	go s.watchDesks(ctx)
	for {
		s.look(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-time.After(3 * time.Second):
		}
	}
}

// boot starts the VMs set to autostart after the NAS boots; not done when only YesNAS restarts.
func (s *Service) boot(ctx context.Context) {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	id, old := strings.TrimSpace(string(b)), ""
	if err := s.store.Load(ctx, bootKey, &old); err != nil || old == id {
		return
	}
	if err := s.store.Save(ctx, bootKey, id); err != nil {
		slog.Error("save boot", "err", err)
		return
	}
	s.mu.Lock()
	list := slices.Clone(s.list)
	s.mu.Unlock()
	for _, v := range list {
		if !v.Auto || v.Image != "" {
			continue
		}
		var err error
		for range 30 { // storage pools and system components may not be ready yet
			if err = s.act(ctx, v.ID, "start", nil); err == nil || ctx.Err() != nil {
				break
			}
			time.Sleep(10 * time.Second)
		}
		if err != nil && ctx.Err() == nil {
			s.rec.Record(events.Error, source, fmt.Sprintf("%s didn't start automatically: %s", v.Name, err))
		}
	}
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) at(id string) *now {
	n := s.live[id]
	if n == nil {
		n = &now{State: "stopped"}
		s.live[id] = n
	}
	return n
}

// look checks how each VM is doing now and pushes changes.
func (s *Service) look(ctx context.Context) {
	s.mu.Lock()
	list := slices.Clone(s.list)
	s.mu.Unlock()
	near := vmhost.Neighbors()
	for _, v := range list {
		if v.Image != "" {
			continue
		}
		state := "stopped"
		var st struct{ Status string }
		var disks blocks
		var guest int64
		err := qmp(ctx, s.run(v.ID, "qmp"), func(do func(string, any, any) error) error {
			if err := do("query-status", nil, &st); err != nil {
				return err
			}
			if err := do("query-blockstats", nil, &disks); err != nil {
				return err
			}
			guest = guestMem(do)
			return nil
		})
		switch {
		case err == nil && (st.Status == "paused" || st.Status == "suspended"):
			state = "paused"
		case err == nil:
			state = "running"
		case !errors.Is(err, errOff): // busy, such as saving a snapshot
			state = ""
		case exists(s.run(v.ID, "restarting")): // restarting: the next QEMU is starting (see Run)
			state = ""
		}
		term := state == "running" && v.Serial && s.watchTTY(v.ID)
		var used int64
		files := []string{v.disk(), v.mem()}
		for _, d := range v.Disks {
			files = append(files, d.Path)
		}
		for _, f := range files {
			if i, err := os.Stat(f); err == nil {
				used += i.Sys().(*syscall.Stat_t).Blocks * 512
			}
		}
		s.mu.Lock()
		n := s.at(v.ID)
		was := n.State
		n.Used = used
		if state == "" {
			state = was
		}
		if n.busy == "starting" && (state == "running" || state == "paused") || n.busy == "stopping" && state == "stopped" || time.Now().After(n.until) {
			n.busy = ""
		}
		if n.busy != "" {
			state = n.busy
		}
		n.State = state
		shape, _ := os.ReadFile(s.run(v.ID, "shape"))
		n.shape = string(shape)
		n.TTY = term
		lan := state == "running" && v.Net == "lan"
		if ip := near[v.MAC]; lan && ip != "" {
			n.IP, n.asked = ip, time.Now()
		}
		before := n.IPs
		n.IPs = map[string]string{}
		for _, c := range v.Nics {
			if state == "running" && c.Net == "lan" {
				n.IPs[c.ID] = cmp.Or(near[c.MAC], before[c.ID])
			}
		}
		askIP := lan && time.Since(n.asked) > 15*time.Second
		if state == "stopped" {
			if n.started && was != "stopped" {
				s.rec.Record(events.Info, source, v.Name+" shut down")
			}
			n.Load, n.Mem, n.Guest, n.IP, n.Since, n.ticks, n.started = 0, 0, 0, "", 0, 0, false
			n.usage = usage{}
		} else if state == "running" || state == "paused" {
			n.started, n.freed = true, false
			n.measure(s.run(v.ID, "pid"), v.CPU)
			n.Desk = v.Kind == "windows" && s.desks[v.ID] == n.Since && n.Since != 0
			if err == nil {
				n.Guest = guest
				n.usage.add(time.Now(), disks.count(v), n.Load, cmp.Or(n.Guest, n.Mem))
			}
		}
		s.mu.Unlock()
		if askIP {
			ip := guestIP(ctx, s.run(v.ID, "agent"), v.MAC)
			s.mu.Lock()
			n.IP, n.asked = ip, time.Now()
			s.mu.Unlock()
		}
		s.hardware(ctx, v.ID)
	}
	s.publish()
}

// measure computes load from the time the process used; using all cores fully is 100.
func (n *now) measure(pidfile string, cores int) {
	pid, _ := os.ReadFile(pidfile)
	b, err := os.ReadFile("/proc/" + strings.TrimSpace(string(pid)) + "/stat")
	if err != nil {
		return
	}
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 22 {
		return
	}
	pages, _ := strconv.ParseInt(f[21], 10, 64)
	n.Mem = pages * int64(os.Getpagesize())
	u, _ := strconv.ParseFloat(f[11], 64)
	k, _ := strconv.ParseFloat(f[12], 64)
	t := time.Now()
	if n.ticks > 0 {
		n.Load = float64(int(min(100, max(0, (u+k-n.ticks)/t.Sub(n.at).Seconds()/float64(cores)))))
	}
	n.ticks, n.at = u+k, t
	if n.Since == 0 {
		born, _ := strconv.ParseFloat(f[19], 64)
		up, _ := os.ReadFile("/proc/uptime")
		if l := strings.Fields(string(up)); len(l) > 0 {
			sec, _ := strconv.ParseFloat(l[0], 64)
			n.Since = t.Add(-time.Duration((sec - born/100) * float64(time.Second))).Round(time.Second).UnixMilli()
		}
	}
}

func (s *Service) views() []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []View{}
	for _, v := range s.list {
		v.Snaps, v.Devs = append([]Snap{}, v.Snaps...), append([]Dev{}, v.Devs...)
		v.Disks, v.Nics, v.Folders = append([]Disk{}, v.Disks...), append([]Nic{}, v.Nics...), append([]Folder{}, v.Folders...)
		out = append(out, View{v, s.at(v.ID).with(v)})
	}
	return out
}

func (s *Service) publish() {
	l := s.views()
	b, _ := json.Marshal(l)
	s.mu.Lock()
	same := bytes.Equal(b, s.last)
	s.last = b
	s.mu.Unlock()
	if !same {
		s.pub.Publish(topic, l)
	}
}
