package search

// The recognition service runs directly on this machine: a Python virtual environment plus a systemd user service, no container, so the GPU can be used.
// The matching ONNX Runtime is installed per GPU: CUDA build for NVIDIA, MIGraphX for AMD, OpenVINO for Intel, the plain build if none.

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"yesnas/internal/gpu"
)

const (
	unit   = "yesnas-ai.service"
	python = "3.13" // onnxruntime-openvino has no build for Python 3.14 yet
	first  = 39003  // the recognition service's port is searched from here for a free one; the common 3003 is avoided so it does not clash with other apps
)

// The libraries are kept below their next major version: a new one may change its API and stop the service on new
// installs (tokenizers 1.0 dropped BertWordPieceTokenizer and from_file). Raise a bound once the code runs on the new one.
// Known to work: fastapi 0.168, uvicorn 0.58, python-multipart 0.0.37, numpy 2.5, opencv 5.1, pillow 13, tokenizers 0.23,
// rapidocr 3.10, onnxruntime 1.24.
var basePkgs = []string{"fastapi>=0.115,<1", "uvicorn>=0.32,<1", "python-multipart>=0.0.18,<0.1", "numpy>=2.0,<3", "opencv-python-headless>=4.10,<6", "pillow>=11,<14", "tokenizers>=0.20,<1", "rapidocr>=3.0,<4"}

// runtimeBound keeps ONNX Runtime, whichever build, below 2.0 like the libraries above
const runtimeBound = "<2"

// need is the libraries the runtime environment should have: the shared ones, then the ONNX Runtime chosen for the graphics card.
func need(pkg string) []string {
	if pkg == "" { // installed before the choice was kept; leave its ONNX Runtime as it is
		return basePkgs
	}
	return append(slices.Clone(basePkgs), pkg+runtimeBound)
}

// runtime is the ONNX Runtime to install for this machine's graphics card, and what to do when its driver is not set up.
type runtime struct {
	Pkg  string
	Hint string
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// member is whether the user running YesNAS is in this group (by /etc/group, so a just-added membership counts).
func member(group string) bool {
	g, err := user.LookupGroup(group)
	if err != nil {
		return false
	}
	u, err := user.Current()
	if err != nil {
		return false
	}
	ids, _ := u.GroupIds()
	return slices.Contains(ids, g.Gid)
}

func detect() runtime {
	v := gpu.Vendors()
	name := "dj"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	switch {
	case v[gpu.NVIDIA]:
		if !gpu.Ready("nvidia") {
			return runtime{"onnxruntime", "An NVIDIA graphics card was found. Download its driver to recognize with it"}
		}
		return runtime{"onnxruntime-gpu[cuda,cudnn]", ""}
	case v[gpu.AMD] && exists("/dev/kfd") && exists("/opt/rocm"):
		if !member("render") {
			return runtime{"onnxruntime-migraphx", fmt.Sprintf("Add %[1]s to the render group to use the AMD graphics card: sudo usermod -aG render,video %[2]s", name, name)}
		}
		return runtime{"onnxruntime-migraphx", ""}
	case gpu.Card() == "intel":
		if !gpu.Ready("intel") {
			return runtime{"onnxruntime", "Download the Intel graphics driver to recognize with the graphics card"}
		}
		return runtime{"onnxruntime-openvino", ""}
	}
	if v[gpu.AMD] {
		return runtime{"onnxruntime", "An AMD graphics card was found. Install ROCm, then reinstall the recognition service to use GPU acceleration."}
	}
	return runtime{Pkg: "onnxruntime"}
}

// home is the recognition service's folder: virtual environment and models are here; delete it and everything is clean.
func home() string {
	if s := os.Getenv("YESNAS_STATE"); s != "" {
		return filepath.Join(s, "ai")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local/share/yesnas/ai")
}

func venvPython() string { return filepath.Join(home(), "venv/bin/python") }
func unitFile() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config/systemd/user", unit)
}

// installed is whether it is installed.
func (s *Service) installed() bool {
	return s.prefs().Port != 0 && exists(venvPython()) && exists(unitFile())
}

func userctl(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// running is whether the recognition service is running.
func running(ctx context.Context) bool {
	out, _ := userctl(ctx, "is-active", unit)
	return out == "active" || out == "activating"
}

// uv finds or downloads uv (used to install Python and dependencies). The USB image has it next to this program.
func (s *Service) uv(ctx context.Context) (string, error) {
	local := filepath.Join(home(), "bin/uv")
	h, _ := os.UserHomeDir()
	for _, p := range []string{filepath.Join(s.exe, "uv"), local, filepath.Join(h, ".local/bin/uv")} {
		if exists(p) {
			return p, nil
		}
	}
	if p, err := exec.LookPath("uv"); err == nil {
		return p, nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", "curl -LsSf https://astral.sh/uv/install.sh | sh")
	cmd.Env = append(os.Environ(), "UV_UNMANAGED_INSTALL="+filepath.Dir(local), "UV_NO_MODIFY_PATH=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("Couldn't download uv: %s", last(out, err))
	}
	return local, nil
}

func last(out []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}

// freePort finds an unused port.
func freePort() uint16 {
	for p := first; p < first+10; p++ {
		if l, err := net.Listen("tcp", ":"+strconv.Itoa(p)); err == nil {
			_ = l.Close()
			return uint16(p)
		}
	}
	return 0
}

// writeUnit writes the systemd user service. Right after joining the render group, the already running systemd does not have the group yet, so sg is used to bring it in.
func (s *Service) writeUnit(ctx context.Context, p prefs) error {
	code := codeDir()
	if _, err := putCode(); err != nil {
		return fmt.Errorf("Couldn't write the recognition service program: %s", err)
	}
	run := venvPython() + " -m yesnas_ai"
	if g, err := user.LookupGroup("render"); err == nil && member("render") {
		have, _ := os.Getgroups()
		gid, _ := strconv.Atoi(g.Gid)
		if sg, err := exec.LookPath("sg"); err == nil && !slices.Contains(have, gid) {
			run = sg + ` render -c "exec ` + run + `"`
		}
	}
	const desc = "YesNAS smart recognition" // description of the systemd service
	text := fmt.Sprintf(`[Unit]
Description=%s

[Service]
WorkingDirectory=%s
Environment=YESNAS_AI_HOST=127.0.0.1
Environment=YESNAS_AI_PORT=%d
Environment=YESNAS_AI_TOKEN=%s
Environment=YESNAS_AI_MODEL_DIR=%s
ExecStart=%s
SyslogIdentifier=yesnas-ai
Restart=always
RestartSec=5
Nice=10

[Install]
WantedBy=default.target
`, desc, code, p.Port, p.Token, filepath.Join(home(), "models"), run)
	if err := os.MkdirAll(filepath.Dir(unitFile()), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(unitFile(), []byte(text), 0o600); err != nil {
		return err
	}
	_, err := userctl(ctx, "daemon-reload")
	return err
}

// setupState is the install progress.
type setupState struct {
	Busy  bool   `json:"busy"`
	Pct   int    `json:"pct"`
	Step  string `json:"step"`
	Error string `json:"error"`
}

func (s *Service) step(pct int, text string) {
	s.mu.Lock()
	s.inst = setupState{Busy: true, Pct: pct, Step: text}
	s.mu.Unlock()
}

// install installs and starts the recognition service in the background.
func (s *Service) install(p prefs) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	err := s.installNow(ctx, p)
	s.mu.Lock()
	s.inst = setupState{}
	if err != nil {
		s.inst.Error = err.Error()
	}
	s.mu.Unlock()
}

func (s *Service) installNow(ctx context.Context, p prefs) error {
	g := detect()
	s.step(5, "Preparing installation tools")
	bin, err := s.uv(ctx)
	if err != nil {
		return err
	}
	run := func(fail string, args ...string) error {
		out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf(fail, last(out, err))
		}
		return nil
	}
	// the USB image has Python next to this program; elsewhere uv downloads it
	py := filepath.Join(s.exe, "python/bin/python"+python)
	if !exists(py) {
		s.step(15, fmt.Sprintf("Installing Python %s", python))
		if err := run("Couldn't install Python: %s", "python", "install", python); err != nil {
			return err
		}
		py = python
	}
	// a running service still holds its port and its libraries: stop it, or a reinstall (after a graphics driver is
	// installed) picks a new port the old process never moves to, and the page waits for it forever
	_, _ = userctl(ctx, "stop", unit)
	s.step(30, "Creating the runtime environment")
	if err := run("Couldn't create the runtime environment: %s", "venv", "-q", "--clear", "--python", py, filepath.Join(home(), "venv")); err != nil {
		return err
	}
	s.step(40, "Downloading libraries for the recognition service")
	if err := run("Couldn't download dependencies: %s", append([]string{"pip", "install", "-q", "--python", venvPython()}, need(g.Pkg)...)...); err != nil {
		return err
	}
	s.step(90, "Starting the recognition service")
	// move over models downloaded earlier by the container; no need to download again
	models := filepath.Join(home(), "models")
	if old := filepath.Join(s.docker.Folder(), "yesnas-ai", "models"); !exists(models) && exists(old) {
		_ = os.Rename(old, models)
	}
	if err := os.MkdirAll(models, 0o755); err != nil {
		return err
	}
	if p.Port = freePort(); p.Port == 0 {
		return fmt.Errorf("Ports %d to %d are all in use", first, first+9)
	}
	if err := s.writeUnit(ctx, p); err != nil {
		return err
	}
	if out, err := userctl(ctx, "enable", unit); err != nil {
		return fmt.Errorf("Couldn't start the recognition service: %s", out)
	}
	if out, err := userctl(ctx, "restart", unit); err != nil {
		return fmt.Errorf("Couldn't start the recognition service: %s", out)
	}
	s.mu.Lock()
	s.ai.Port, s.ai.Pkg, s.ai.Libs = p.Port, g.Pkg, strings.Join(need(g.Pkg), " ")
	p = s.ai
	s.mu.Unlock()
	return s.store.Save(ctx, key, p)
}

// topUp adds the libraries a newer version needs to an environment set up by an older one, so its code can start after an online update.
// It tells whether anything was installed. On failure the environment stays as it was, and it is tried again at the next start.
func (s *Service) topUp(ctx context.Context) bool {
	p := s.prefs()
	want := strings.Join(need(p.Pkg), " ")
	if p.Libs == want {
		return false
	}
	s.mu.Lock()
	if s.inst.Busy {
		s.mu.Unlock()
		return false
	}
	s.inst = setupState{Busy: true, Pct: 50, Step: "Updating libraries for the recognition service"}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inst = setupState{}
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	bin, err := s.uv(ctx)
	if err == nil {
		if out, e := exec.CommandContext(ctx, bin, append([]string{"pip", "install", "-q", "--python", venvPython()}, need(p.Pkg)...)...).CombinedOutput(); e != nil {
			err = fmt.Errorf("%s", last(out, e))
		}
	}
	if err != nil {
		slog.Warn("recognition service libraries", "err", err)
		return false
	}
	s.mu.Lock()
	s.ai.Libs = want
	p = s.ai
	s.mu.Unlock()
	_ = s.store.Save(ctx, key, p)
	return true
}

// restart restarts the recognition service (and rewrites the service file from the current settings).
func (s *Service) restart(ctx context.Context) error {
	if err := s.writeUnit(ctx, s.prefs()); err != nil {
		return err
	}
	if out, err := userctl(ctx, "restart", unit); err != nil {
		return fmt.Errorf("Couldn't start the recognition service: %s", out)
	}
	return nil
}

// movePort moves a recognition service installed earlier on a common port (from 3003) to an uncommon port.
func (s *Service) movePort(ctx context.Context) {
	p := s.prefs()
	if !s.installed() {
		return
	}
	// other devices could connect before; change it to local use only
	old, _ := os.ReadFile(unitFile())
	if p.Port >= first && strings.Contains(string(old), "YESNAS_AI_HOST=") {
		return
	}
	if p.Port < first {
		if p.Port = freePort(); p.Port == 0 {
			return
		}
	}
	if err := s.writeUnit(ctx, p); err != nil {
		slog.Warn("recognition service port change", "err", err)
		return
	}
	if out, err := userctl(ctx, "restart", unit); err != nil {
		slog.Warn("recognition service port change", "err", out)
		return
	}
	s.mu.Lock()
	s.ai.Port = p.Port
	p = s.ai
	s.mu.Unlock()
	_ = s.store.Save(ctx, key, p)
}

// MainPID is the process ID of the recognition service, 0 when not running.
func (s *Service) MainPID() int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, _ := userctl(ctx, "show", "-p", "MainPID", "--value", unit)
	n, _ := strconv.Atoi(out)
	return n
}
