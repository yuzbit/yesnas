// Package admin is the part of the root component that changes system settings: name, time, network, SSH, updates and power.
package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"yesnas/internal/own"
	"yesnas/internal/pools"
	"yesnas/internal/procinfo"
	"yesnas/internal/sys"
)

// UpgradeUnit is the systemd unit used to install updates; it stays in the failed state on failure and disappears on success.
const UpgradeUnit = "yesnas-upgrade.service"

type Request struct {
	On       bool     `json:"on"`
	Value    string   `json:"value"`
	Iface    string   `json:"iface"`
	DHCP     bool     `json:"dhcp"`
	IP       string   `json:"ip"`
	Prefix   int      `json:"prefix"`
	Gateway  string   `json:"gateway"`
	DNS      []string `json:"dns"` // empty means automatic
	SSID     string   `json:"ssid"`
	Pass     Secret   `json:"pass"`
	Check    bool     `json:"check"`
	Security bool     `json:"security"`
	All      *bool    `json:"all,omitempty"` // also install regular updates automatically; nil leaves it as it is
	Docker   *Daemon  `json:"docker,omitempty"`
	Root     string   `json:"root"` // Docker data directory; empty means the system default
	Ports    []int    `json:"ports"`
	Port     int      `json:"port"`
	From     int      `json:"from"` // FTP passive ports
	To       int      `json:"to"`
	PID      int      `json:"pid"`
}

type Result struct {
	Message string          `json:"message"` // written to the system log; empty means not logged
	Pending bool            `json:"pending"` // a network change is still waiting for confirmation
	Wifi    []Wifi          `json:"wifi,omitempty"`
	Text    string          `json:"text,omitempty"`
	Watch   *Watch          `json:"watch,omitempty"`
	Procs   []procinfo.Proc `json:"procs,omitempty"`
}

type Manager struct {
	mu  sync.Mutex
	net network
}

func New() *Manager {
	m := &Manager{}
	m.net.lock = &m.mu
	return m
}

// Serial is the device serial number; if none was written, the vendor leaves placeholder text.
func Serial() string {
	b, _ := os.ReadFile("/sys/class/dmi/id/product_serial")
	s := strings.TrimSpace(string(b))
	if strings.Contains(strings.ToLower(s), "default") || strings.Contains(strings.ToLower(s), "filled") || strings.Trim(s, "0") == "" {
		return ""
	}
	return s
}

func (m *Manager) Do(ctx context.Context, action string, r Request) (Result, error) {
	if action == "check-update" { // takes a minute or two; don't hold the lock, or network changes could not be confirmed in time
		return Result{}, sys.Run(ctx, "apt-get", "-q", "update")
	}
	if action == "archiver" { // downloads; don't hold the lock
		return Result{}, archiver(ctx)
	}
	if action == "procs" { // runs every 5 seconds; don't hold the lock
		return Result{Procs: procinfo.List(ctx, true)}, nil
	}
	if action == "isolate" {
		return Result{}, procinfo.Pause(r.PID, r.Value, r.On)
	}
	if action == "proc-end" {
		return Result{}, procinfo.End(r.PID, r.Value)
	}
	if action == "wifi-scan" {
		list, err := scan(ctx, r.Iface)
		return Result{Wifi: list}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains([]string{"watch", "file-undo", "file-redo", "file-diff", "account-off"}, action) {
		defer own.Track()()
	}
	switch action {
	case "hostname":
		return Result{Message: "Changed device name to " + r.Value}, hostname(ctx, r.Value)
	case "timezone":
		return Result{Message: "Changed time zone to " + r.Value}, timezone(ctx, r.Value)
	case "ntp":
		return Result{Message: onOff(r.On) + " automatic time sync"}, sys.Run(ctx, "timedatectl", "set-ntp", fmt.Sprint(r.On))
	case "ntp-server":
		if r.Value == "" {
			return Result{Message: "Reset time server to the system default"}, ntpServer(ctx, "")
		}
		return Result{Message: "Changed time server to " + r.Value}, ntpServer(ctx, r.Value)
	case "ssh":
		return Result{Message: onOff(r.On) + " SSH"}, ssh(ctx, r.On)
	case "auto-update":
		return Result{Message: "Changed automatic update settings"}, autoUpdate(r.Check, r.Security, r.All)
	case "upgrade":
		return Result{Message: "Started installing system updates"}, upgrade(ctx)
	case "iface", "dns", "ipv6", "wifi", "wifi-off":
		msg, err := m.net.change(ctx, action, r)
		return Result{Message: msg, Pending: err == nil}, err
	case "keep":
		pending, msg := m.net.keep()
		return Result{Pending: pending, Message: msg}, nil
	case "docker":
		if r.Docker == nil {
			return Result{}, errors.New("Settings are missing")
		}
		return Result{Message: "Changed Docker settings"}, docker(ctx, *r.Docker)
	case "docker-root":
		return Result{Message: "Changed Docker data folder"}, dockerRoot(ctx, r.Root)
	case "logs-clean":
		msg, err := cleanLogs(ctx)
		return Result{Message: msg}, err
	case "docker-start":
		return Result{}, startEngine(ctx)
	case "ban":
		return Result{}, ban(ctx, r.Value, r.Prefix)
	case "unban":
		return Result{}, unban(ctx, r.Value)
	case "sshd":
		out, err := exec.CommandContext(ctx, "sshd", "-T").Output()
		return Result{Text: sshdKeys(string(out))}, err
	case "ssh-root":
		return Result{Message: "Blocked root from signing in over SSH"}, sshdSet(ctx, map[string]string{"PermitRootLogin": "no"})
	case "ftp":
		return Result{Message: fmt.Sprintf("FTP %s, port %d", onOff(r.On), r.Port)}, ftp(ctx, r)
	case "ssh-port":
		return Result{Message: fmt.Sprintf("Changed SSH port to %d", r.Port)}, sshPort(ctx, r.Port)
	case "ssh-keys":
		return Result{Message: "SSH now allows only key sign-in"}, keysOnly(ctx)
	case "ssh-pass":
		return Result{Message: "SSH allows password sign-in again"}, sshdSet(ctx, map[string]string{"PasswordAuthentication": "yes"})
	case "outside":
		return Result{}, outside(ctx, r.On, r.Ports)
	case "file-undo":
		id, err := fileUndo(ctx, r.Value, r.Root)
		return Result{Text: id}, err
	case "file-redo":
		return Result{}, fileRedo(ctx, r.Value, r.Root)
	case "file-diff":
		text, err := fileDiff(ctx, r.Value, r.Root)
		return Result{Text: text}, err
	case "account-off":
		return Result{}, accountOff(ctx, r.Value, r.On)
	case "port-shut":
		return Result{}, shut(ctx, r.Ports)
	case "watch":
		w, err := watch(ctx)
		return Result{Watch: w}, err
	case "reboot":
		return Result{Message: "Restart requested from the web interface"}, later("reboot")
	case "shutdown":
		return Result{Message: "Shutdown requested from the web interface"}, later("poweroff")
	case "usb-boot":
		return Result{Message: "Restart from a USB drive requested from the web interface"}, stickBoot(ctx, r.Value)
	}
	return Result{}, errors.New("Unknown action")
}

func onOff(on bool) string {
	if on {
		return "Turn on"
	}
	return "Turn off"
}

var hostPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func hostname(ctx context.Context, name string) error {
	if !hostPattern.MatchString(name) {
		return errors.New("Names can contain only letters, numbers, and -, and can't start or end with -")
	}
	b, err := os.ReadFile("/etc/hosts")
	if err != nil {
		return err
	}
	if err := sys.Run(ctx, "hostnamectl", "set-hostname", name); err != nil {
		return err
	}
	return write("/etc/hosts", hosts(string(b), name))
}

// hosts points 127.0.1.1 at the new name and leaves other lines alone.
func hosts(old, name string) string {
	lines, found := strings.Split(strings.TrimRight(old, "\n"), "\n"), false
	for i, l := range lines {
		if strings.HasPrefix(l, "127.0.1.1") {
			lines[i], found = "127.0.1.1 "+name, true
		}
	}
	if !found {
		lines = append(lines, "127.0.1.1 "+name)
	}
	return strings.Join(lines, "\n") + "\n"
}

var zonePattern = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)

func timezone(ctx context.Context, zone string) error {
	if !zonePattern.MatchString(zone) || strings.HasPrefix(zone, "-") {
		return errors.New("Unknown time zone")
	}
	return sys.Run(ctx, "timedatectl", "set-timezone", zone)
}

const (
	ntpFile    = "/etc/chrony/sources.d/yesnas.sources"
	ntpDefault = "/etc/chrony/sources.d/ubuntu-ntp-pools.sources"
)

var domain = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// ntpServer switches to the given time server, disabling the system's own first; empty restores the system's own.
func ntpServer(ctx context.Context, server string) error {
	if _, err := os.Stat("/etc/chrony/sources.d"); err != nil {
		return errors.New("Only systems that sync time with chrony are supported")
	}
	if server == "" {
		_ = os.Rename(ntpDefault+".off", ntpDefault)
		_ = os.Remove(ntpFile)
	} else {
		if !domain.MatchString(server) {
			return errors.New("Invalid time server address")
		}
		if err := write(ntpFile, "server "+server+" iburst\n"); err != nil {
			return err
		}
		if _, err := os.Stat(ntpDefault); err == nil {
			_ = os.Rename(ntpDefault, ntpDefault+".off")
		}
	}
	// chrony is not running while time sync is off; it reads the new settings once enabled
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "chrony").Run() != nil {
		return nil
	}
	return sys.Run(ctx, "chronyc", "reload", "sources")
}

// ssh turns command-line login on or off; sessions already connected are unaffected when turned off.
func ssh(ctx context.Context, on bool) error {
	if on {
		// a USB stick system has no keys; generate them the first time it is enabled, and keep existing ones
		if err := sys.Run(ctx, "ssh-keygen", "-A"); err != nil {
			return err
		}
		return sys.Run(ctx, "systemctl", "enable", "--now", "ssh.socket")
	}
	if err := sys.Run(ctx, "systemctl", "disable", "--now", "ssh.socket"); err != nil {
		return err
	}
	return sys.Run(ctx, "systemctl", "stop", "ssh.service")
}

// AllUpdatesFile adds the regular updates archive to what unattended-upgrades installs; without it only security patches are installed.
const AllUpdatesFile = "/etc/apt/apt.conf.d/51yesnas-all-updates"

func autoUpdate(check, security bool, all *bool) error {
	n := func(on bool) int {
		if on {
			return 1
		}
		return 0
	}
	if all != nil {
		if *all && check && security {
			if err := write(AllUpdatesFile, "// Written by YesNAS: also install regular updates automatically\nUnattended-Upgrade::Allowed-Origins { \"${distro_id}:${distro_codename}-updates\"; };\n"); err != nil {
				return err
			}
		} else if err := os.Remove(AllUpdatesFile); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return write("/etc/apt/apt.conf.d/20auto-upgrades", fmt.Sprintf("APT::Periodic::Update-Package-Lists \"%d\";\nAPT::Periodic::Unattended-Upgrade \"%d\";\n", n(check), n(check && security)))
}

// upgrade hands off to systemd: the update may restart this program. It keeps config files the user changed and does not reboot automatically.
func upgrade(ctx context.Context) error {
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", UpgradeUnit).Run() == nil {
		return errors.New("Installing updates…")
	}
	_ = exec.CommandContext(ctx, "systemctl", "reset-failed", UpgradeUnit).Run()
	return sys.Run(ctx, "systemd-run", "--quiet", "--unit="+UpgradeUnit, "--setenv=DEBIAN_FRONTEND=noninteractive", "--setenv=NEEDRESTART_MODE=l",
		"apt-get", "-q", "-y", "-o", "DPkg::Lock::Timeout=300", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "--with-new-pkgs", "upgrade")
}

// later runs after a short wait so the web page gets the result first.
func later(verb string) error {
	if verb == "reboot" {
		sameBoot()
	}
	time.AfterFunc(2*time.Second, func() {
		if err := sys.Run(context.Background(), "systemctl", verb); err != nil {
			slog.Error(verb, "err", err)
		}
	})
	return nil
}

// sameBoot makes the next start use the boot entry this one came from, when that was a USB stick.
// A stick is often picked in a one-time boot menu; restarting by the firmware's own order may then start
// an older YesNAS installed on an internal drive. Not after installing on a drive, which should start next.
func sameBoot() {
	if _, err := os.Stat(pools.InstalledMark); err == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	src := ""
	for _, dir := range []string{"/run/live/usb", "/run/live/medium"} {
		if out, err := exec.CommandContext(ctx, "findmnt", "-no", "SOURCE", "--mountpoint", dir).Output(); err == nil && strings.HasPrefix(string(out), "/dev/") {
			src = strings.TrimSpace(string(out))
			break
		}
	}
	if src == "" {
		return
	}
	if tran, err := exec.CommandContext(ctx, "lsblk", "-sno", "TRAN", src).Output(); err != nil || !strings.Contains(string(tran), "usb") {
		return
	}
	out, err := exec.CommandContext(ctx, "efibootmgr").Output()
	if err != nil {
		return
	}
	for line := range strings.Lines(string(out)) {
		if cur, ok := strings.CutPrefix(strings.TrimSpace(line), "BootCurrent: "); ok {
			if err := exec.CommandContext(ctx, "efibootmgr", "--bootnext", cur).Run(); err != nil {
				slog.Warn("set the next boot entry", "err", err)
			}
		}
	}
}

// write writes a temp file and then renames it, so a power loss never leaves half a file.
func write(path, text string) error {
	if err := os.WriteFile(path+".yesnas", []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".yesnas", path)
}
