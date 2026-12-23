package vm

// HTTP API: list, ISO, screen and console.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sys/unix"
	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/sharing"
	"yesnas/internal/steady"
	"yesnas/internal/storage"
	"yesnas/internal/vmhost"
)

func (s *Service) setup(ctx context.Context) string {
	s.mu.Lock()
	ok := s.ready
	s.mu.Unlock()
	if ok {
		return ""
	}
	for _, p := range []string{qemuBin, "qemu-img", "swtpm"} {
		if _, err := exec.LookPath(p); err != nil {
			return storage.SetupCommand()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ask(ctx, "check", vmhost.Request{}, &vmhost.Reply{}); err != nil {
		return storage.SetupCommand()
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return ""
}

/* —— API —— */

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/vms", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, translated(r, s.info(r.Context()))) })
	mux.HandleFunc("PUT /api/v1/vms/defaults", s.saveDefaults)
	mux.HandleFunc("GET /api/v1/vms/isos", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, s.search(r.Context(), func(n string) bool { return strings.EqualFold(filepath.Ext(n), ".iso") }))
	})
	mux.HandleFunc("GET /api/v1/vms/disks", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, s.search(r.Context(), isDisk)) })
	mux.HandleFunc("GET /api/v1/vms/imports", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, s.search(r.Context(), importable)) })
	mux.HandleFunc("GET /api/v1/vms/devices", func(w http.ResponseWriter, r *http.Request) {
		if err := ask(r.Context(), "release", vmhost.Request{ID: "00000000"}, &vmhost.Reply{}); err != nil { // an old system component does not have this operation
			httpx.Fail(w, http.StatusConflict, "Update the system components to use hardware passthrough")
			return
		}
		list := s.devices(r.Context())
		for i := range list {
			list[i].Busy = i18n.R(r, list[i].Busy)
		}
		httpx.JSON(w, list)
	})
	mux.HandleFunc("POST /api/v1/vms", func(w http.ResponseWriter, r *http.Request) {
		s.reply(w, r, func(b []byte) error { return s.create(r.Context(), b) })
	})
	mux.HandleFunc("POST /api/v1/vms/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		s.reply(w, r, func(b []byte) error {
			return s.act(context.WithoutCancel(r.Context()), r.PathValue("id"), r.PathValue("action"), b)
		})
	})
	s.dropRoutes(mux)
	mux.HandleFunc("GET /api/v1/vms/{id}/usage", s.usage)
	mux.HandleFunc("GET /api/v1/vms/{id}/screen", s.screen)
	mux.HandleFunc("GET /api/v1/vms/{id}/console", s.console)
	mux.HandleFunc("GET /api/v1/vms/{id}/sound", s.sound)
	mux.HandleFunc("GET /api/v1/vms/{id}/terminal", s.terminal)
}

func (s *Service) reply(w http.ResponseWriter, r *http.Request, fn func([]byte) error) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err == nil {
		err = fn(b)
	}
	s.publish()
	s.poke()
	if err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	httpx.JSON(w, s.info(r.Context()))
}

func (s *Service) info(ctx context.Context) Info {
	s.mu.Lock()
	d := s.defaults
	s.mu.Unlock()
	out := Info{VMs: s.views(), Setup: s.setup(ctx), Cores: runtime.NumCPU(), Memory: meminfo("MemTotal"), Free: memFree(), Images: Images, Places: []string{}, Slow: []string{}, Defaults: d}
	for _, v := range s.places() {
		p := vmsIn(v.Path)
		out.Places = append(out.Places, p)
		if s.slow(p) {
			out.Slow = append(out.Slow, p)
		}
	}
	out.Place = s.spot(d)
	return out
}

// translated translates text given by the system (error reasons, system image names) to the requested language; user data such as VM names is untouched.
func translated(r *http.Request, in Info) Info {
	in.Images = slices.Clone(in.Images)
	for i := range in.Images {
		in.Images[i].Name = i18n.R(r, in.Images[i].Name)
	}
	for i := range in.VMs {
		in.VMs[i].Error = i18n.R(r, in.VMs[i].Error)
	}
	return in
}

// places are where VMs can be put; ones without write permission (usually the system drive) do not count.
func (s *Service) places() []sharing.Volume {
	return slices.DeleteFunc(slices.Clone(s.vols.Volumes()), func(v sharing.Volume) bool { return unix.Access(v.Path, unix.W_OK) != nil })
}

type ISO struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// search looks for files in the storage pools and the shared locations of the system drive, for at most 5 seconds; it does not look in the VMs' own folders.
func (s *Service) search(ctx context.Context, fits func(name string) bool) []ISO {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	mine := map[string]bool{}
	s.mu.Lock()
	for _, v := range s.list {
		mine[v.Dir] = true
	}
	s.mu.Unlock()
	out := []ISO{}
	for _, v := range s.vols.Volumes() {
		depth := strings.Count(v.Path, "/")
		_ = filepath.WalkDir(v.Path, func(p string, d fs.DirEntry, err error) error {
			switch {
			case ctx.Err() != nil || len(out) >= 200:
				return fs.SkipAll
			case err != nil:
				return nil
			case d.IsDir() && p != v.Path && (mine[p] || strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || strings.Count(p, "/")-depth > 4):
				return fs.SkipDir
			case d.Type().IsRegular() && fits(d.Name()) && !slices.ContainsFunc(out, func(x ISO) bool { return x.Path == p }):
				if i, err := d.Info(); err == nil {
					out = append(out, ISO{p, d.Name(), i.Size()})
				}
			}
			return nil
		})
	}
	return out
}

var arm = regexp.MustCompile(`(?i)(arm64|aarch64|armhf)`)

func (s *Service) checkISO(p string) (string, error) {
	p, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		return "", errors.New("Couldn't find this ISO")
	}
	i, err := os.Stat(p)
	if err != nil || !i.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(p), ".iso") || !slices.ContainsFunc(s.vols.Volumes(), func(v sharing.Volume) bool { return strings.HasPrefix(p, strings.TrimSuffix(v.Path, "/")+"/") }) {
		return "", errors.New("Choose an ISO file in a storage pool")
	}
	if arm.MatchString(filepath.Base(p)) {
		return "", errors.New("This is an ARM system, which this NAS can't run. Download the amd64 (x86_64) version.")
	}
	f, err := steady.Open(p)
	if err != nil {
		return "", errors.New("No permission to read this ISO")
	}
	return p, f.Close()
}

/* —— Screen —— */

// screen is the current screen, used as the thumbnail in the list.
func (s *Service) screen(w http.ResponseWriter, r *http.Request) {
	v, _, err := s.find(r.PathValue("id"))
	to := s.run(v.ID, "screen-"+newID())
	if err == nil {
		err = qmp(r.Context(), s.run(v.ID, "qmp"), func(do func(string, any, any) error) error {
			return do("screendump", map[string]any{"filename": to, "format": "png"}, nil)
		})
	}
	defer os.Remove(to)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, to)
}

// console connects the web page to VNC.
func (s *Service) console(w http.ResponseWriter, r *http.Request) {
	v, _, err := s.find(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	vnc, err := net.Dial("unix", s.run(v.ID, "vnc"))
	if err != nil {
		httpx.Fail(w, http.StatusConflict, errOff.Error())
		return
	}
	defer vnc.Close()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(4 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.rec.Record(events.Info, source, fmt.Sprintf("Opened the console of %s", v.Name))
	c := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	go func() {
		defer cancel()
		_, _ = io.Copy(vnc, c)
	}()
	go func() {
		defer cancel()
		_, _ = io.Copy(c, vnc)
	}()
	<-ctx.Done()
}
