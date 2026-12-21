package system

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"yesnas/internal/admin"
	"yesnas/internal/storage"
)

type Status struct {
	Model      string   `json:"model"`
	Serial     string   `json:"serial"`
	Mdns       string   `json:"mdns"` // the .local name actually used on the LAN; becomes name-2.local when a device has the same name
	Timezone   string   `json:"timezone"`
	NTP        bool     `json:"ntp"`
	NTPServer  string   `json:"ntpServer"` // empty means system default
	NTPAt      int64    `json:"ntpAt"`     // last sync, milliseconds; 0 means not yet synced
	Ifaces     []Iface  `json:"ifaces"`
	DNS        []string `json:"dns"`
	DNSAuto    bool     `json:"dnsAuto"`
	SSH        bool     `json:"ssh"`
	SSHPort    int      `json:"sshPort"`
	SSHKeys    bool     `json:"sshKeys"` // SSH allows only key sign-in
	FTP        FTP      `json:"ftp"`
	Updates    Updates  `json:"updates"`
	Release    Release  `json:"release"` // YesNAS's own version and online upgrade
	Web        WebInfo  `json:"web"`
	LoginGuard bool     `json:"loginGuard"`
	Setup      string   `json:"setup"` // gives the install command when the root component is not running or needs updating
}

type Iface struct {
	ID      string `json:"id"`
	Speed   int    `json:"speed"` // Mbps, 0 means unknown
	Link    bool   `json:"link"`
	DHCP    bool   `json:"dhcp"`
	IP      string `json:"ip"`
	Prefix  int    `json:"prefix"`
	Gateway string `json:"gateway"`
	IPv6    bool   `json:"ipv6"`
	Addr6   string `json:"addr6"` // empty means only a link-local address
	Wifi    bool   `json:"wifi"`
	SSID    string `json:"ssid"`  // the connected wireless network
	Saved   bool   `json:"saved"` // a wireless network to connect to has been set
}

type Updates struct {
	Packages  []Package `json:"packages"`
	CheckedAt int64     `json:"checkedAt"`
	Auto      bool      `json:"auto"`     // automatic check
	Security  bool      `json:"security"` // automatically install security patches
	All       bool      `json:"all"`      // automatically install regular updates too
	Running   bool      `json:"running"`
	Reboot    bool      `json:"reboot"` // a reboot is needed to take effect after installing
}

type Package struct {
	Name     string `json:"name"`
	From     string `json:"from"` // empty means newly added
	To       string `json:"to"`
	Security bool   `json:"security"`
}

func output(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out))
}

func file(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func model() string {
	s := strings.TrimSpace(file("/sys/class/dmi/id/sys_vendor") + " " + file("/sys/class/dmi/id/product_name"))
	if l := strings.ToLower(s); strings.Contains(l, "default string") || strings.Contains(l, "to be filled") {
		return ""
	}
	return s
}

func (st *Status) readTime(ctx context.Context) {
	for l := range strings.Lines(output(ctx, "timedatectl", "show")) {
		switch k, v, _ := strings.Cut(strings.TrimSpace(l), "="); k {
		case "Timezone":
			st.Timezone = v
		case "NTP":
			st.NTP = v == "yes"
		}
	}
	if f := strings.Fields(file("/etc/chrony/sources.d/yesnas.sources")); len(f) > 1 {
		st.NTPServer = f[1]
	}
	// column 4 is the time of the last sync, 0 when it never synced
	if f := strings.Split(output(ctx, "chronyc", "-c", "tracking"), ","); st.NTP && len(f) > 3 {
		at, _ := strconv.ParseFloat(f[3], 64)
		st.NTPAt = int64(at * 1000)
	}
}

type link struct {
	Name         string
	CarrierState string
	DNS          []struct {
		Address      octets
		ConfigSource string
	}
	Addresses []struct {
		Family       int
		Address      octets
		PrefixLength int
		ConfigSource string
	}
	Routes []struct {
		Family                  int
		DestinationPrefixLength int
		Gateway                 octets
	}
}

// octets is the address from networkctl: a series of numbers, not the standard library's default base64.
type octets []byte

func (o *octets) UnmarshalJSON(b []byte) error {
	var n []int
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*o = make(octets, len(n))
	for i, x := range n {
		(*o)[i] = byte(x)
	}
	return nil
}

func (o octets) String() string {
	a, ok := netip.AddrFromSlice(o)
	if !ok {
		return ""
	}
	return a.String()
}

var ssid = regexp.MustCompile(`(?m)^\s*SSID: (.+)$`)

func (st *Status) readNetwork(ctx context.Context) {
	st.Ifaces, st.DNS = []Iface{}, []string{}
	dirs, _ := filepath.Glob("/sys/class/net/*/device")
	for _, d := range dirs {
		dir := filepath.Dir(d)
		f, dns, auto := parseLink(output(ctx, "networkctl", "status", "--json=short", filepath.Base(dir)))
		if f.ID == "" {
			continue
		}
		if n, _ := strconv.Atoi(file(dir + "/speed")); n > 0 && f.Link {
			f.Speed = n
		}
		if _, err := os.Stat(dir + "/phy80211"); err == nil {
			f.Wifi, f.Speed = true, 0
			_, err := os.Stat("/run/netplan/wpa-" + f.ID + ".conf")
			f.Saved = err == nil
			if m := ssid.FindStringSubmatch(output(ctx, "iw", "dev", f.ID, "link")); m != nil {
				f.SSID = admin.Unescape(m[1])
			}
		}
		st.Ifaces = append(st.Ifaces, f)
		if f.Gateway != "" && len(st.DNS) == 0 {
			st.DNS, st.DNSAuto = dns, auto
		}
	}
	// ones that can reach the internet go first
	slices.SortStableFunc(st.Ifaces, func(a, b Iface) int {
		rank := func(f Iface) int {
			switch {
			case f.Gateway != "" && !f.Wifi:
				return 0
			case f.Link:
				return 1
			case !f.Wifi:
				return 2
			}
			return 3
		}
		return rank(a) - rank(b)
	})
}

func parseLink(text string) (f Iface, dns []string, auto bool) {
	var l link
	if json.Unmarshal([]byte(text), &l) != nil {
		return f, nil, false
	}
	f = Iface{ID: l.Name, Link: l.CarrierState == "carrier", DHCP: true}
	for _, a := range l.Addresses {
		switch {
		case a.Family == 2 && f.IP == "":
			f.IP, f.Prefix, f.DHCP = a.Address.String(), a.PrefixLength, a.ConfigSource != "static"
		case a.Family == 10:
			f.IPv6 = true
			if ip, ok := netip.AddrFromSlice(a.Address); ok && !ip.IsLinkLocalUnicast() && (f.Addr6 == "" || !ip.IsPrivate()) {
				f.Addr6 = ip.String()
			}
		}
	}
	for _, r := range l.Routes {
		if r.Family == 2 && r.DestinationPrefixLength == 0 && len(r.Gateway) > 0 {
			f.Gateway = r.Gateway.String()
		}
	}
	dns, auto = []string{}, true
	for _, d := range l.DNS {
		dns = append(dns, d.Address.String())
		auto = auto && d.ConfigSource != "static"
	}
	return f, dns, auto
}

// FTP is the state of proftpd; Installed is false when not installed.
type FTP struct {
	Installed bool `json:"installed"`
	On        bool `json:"on"`
	Port      int  `json:"port"`
	From      int  `json:"from"` // passive port, 0 means system random
	To        int  `json:"to"`
	Managed   bool `json:"managed"` // already set up by YesNAS
}

var (
	ftpPortLine = regexp.MustCompile(`(?m)^Port\s+(\d+)`)
	ftpPassive  = regexp.MustCompile(`(?m)^PassivePorts\s+(\d+)\s+(\d+)`)
)

func (st *Status) readFTP(ctx context.Context) {
	main, err := os.ReadFile("/etc/proftpd/proftpd.conf")
	if err != nil {
		return
	}
	f := FTP{Installed: true, Port: 21, On: output(ctx, "systemctl", "is-active", "proftpd") == "active"}
	if m := ftpPortLine.FindSubmatch(main); m != nil {
		f.Port, _ = strconv.Atoi(string(m[1]))
	}
	if drop, err := os.ReadFile("/etc/proftpd/conf.d/yesnas.conf"); err == nil {
		f.Managed = true
		if m := ftpPassive.FindSubmatch(drop); m != nil {
			f.From, _ = strconv.Atoi(string(m[1]))
			f.To, _ = strconv.Atoi(string(m[2]))
		}
	}
	st.FTP = f
}

func (st *Status) readSSH(ctx context.Context) {
	st.SSH = output(ctx, "systemctl", "is-active", "ssh.socket") == "active" || output(ctx, "systemctl", "is-active", "ssh.service") == "active"
	st.SSHPort = 22
	if m := regexp.MustCompile(`:(\d+) \(Stream\)`).FindStringSubmatch(output(ctx, "systemctl", "show", "ssh.socket", "--property=Listen")); m != nil {
		st.SSHPort, _ = strconv.Atoi(m[1])
	}
	var r struct{ Text string }
	if storage.AskHelper(ctx, "system/sshd", []byte("{}"), &r) == nil {
		st.SSHKeys = strings.Contains(r.Text, "passwordauthentication no")
	}
}

// Inst bash [5.2-1] (5.2-2 Ubuntu:26.04/resolute-security [amd64])
var inst = regexp.MustCompile(`^Inst (\S+) (?:\[([^\]]+)\] )?\((\S+) ([^\[)]*)`)

func parseUpgrade(text string) []Package {
	out := []Package{}
	for l := range strings.Lines(text) {
		if m := inst.FindStringSubmatch(l); m != nil {
			out = append(out, Package{Name: m[1], From: m[2], To: m[3], Security: strings.Contains(m[4], "-security")})
		}
	}
	return out
}

func upgradeState(ctx context.Context) string {
	return output(ctx, "systemctl", "is-active", admin.UpgradeUnit)
}

// the package list in readUpdates takes a second or two to compute; when neither the package sources nor the installed software changed, the last result is used.
func (s *Service) readUpdates(ctx context.Context) (u Updates) {
	u.Auto = strings.Contains(output(ctx, "apt-config", "shell", "X", "APT::Periodic::Update-Package-Lists"), "'1'")
	u.Security = strings.Contains(output(ctx, "apt-config", "shell", "X", "APT::Periodic::Unattended-Upgrade"), "'1'")
	u.All = u.Security && allUpdates(output(ctx, "apt-config", "dump"))
	u.Running = slices.Contains([]string{"active", "activating"}, upgradeState(ctx))
	_, err := os.Stat("/run/reboot-required")
	u.Reboot = err == nil

	stamp := func(path string) int64 {
		i, err := os.Stat(path)
		if err != nil {
			return 0
		}
		return i.ModTime().UnixMilli()
	}
	lists, installed := stamp("/var/lib/apt/lists"), stamp("/var/lib/dpkg/status")
	u.CheckedAt = max(stamp("/var/lib/apt/periodic/update-success-stamp"), lists)
	s.mu.Lock()
	defer s.mu.Unlock()
	if key := [2]int64{lists, installed}; !u.Running && s.aptKey != key {
		s.aptKey, s.packages = key, parseUpgrade(output(ctx, "apt-get", "-s", "-o", "Debug::NoLocking=true", "--with-new-pkgs", "upgrade"))
	}
	u.Packages = s.packages
	return u
}

// Pending is how many security updates are not yet installed.
func (s *Service) Pending(ctx context.Context) int {
	n := 0
	for _, p := range s.readUpdates(ctx).Packages {
		if p.Security {
			n++
		}
	}
	return n
}

// allUpdates says whether unattended-upgrades also installs from the regular updates archive, not only security patches.
func allUpdates(dump string) bool {
	for line := range strings.SplitSeq(dump, "\n") {
		if strings.HasPrefix(line, "Unattended-Upgrade::Allowed-Origins::") && strings.Contains(line, "_codename}-updates\"") {
			return true
		}
	}
	return false
}
