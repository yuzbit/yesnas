// Package settings puts the network settings chosen in the app into config.ini on a freshly written YesNAS drive,
// which the system reads when it starts. Only the keys that were set change; every other line and comment stays.
package settings

import (
	"errors"
	"regexp"
	"strings"
)

// Settings mirrors the Preset the page sends.
type Settings struct {
	Hostname string `json:"hostname"`
	Wired    Wired  `json:"wired"`
	Wifi     Wifi   `json:"wifi"`
}

// Wired is the Ethernet address.
type Wired struct {
	Mode    string `json:"mode"` // dhcp or static
	Address string `json:"address"`
	Gateway string `json:"gateway"`
	DNS     string `json:"dns"`
}

// Wifi is the network the NAS joins.
type Wifi struct {
	Enabled  bool   `json:"enabled"`
	SSID     string `json:"ssid"`
	Password string `json:"password"`
	Country  string `json:"country"`
	Hidden   bool   `json:"hidden"`
}

// Label is the volume config.ini is on.
const Label = "YesNAS-USB"

// ErrInvalid means a value could not be stored; the page checks the same rules, so it only follows a bug.
var ErrInvalid = errors.New("settings")

var (
	host    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	cidr    = regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}/\d{1,2}$`)
	ip      = regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}$`)
	country = regexp.MustCompile(`^[A-Z]{2}$`)
)

// Empty says whether nothing would change.
func (s Settings) Empty() bool {
	return s.Hostname == "" && s.Wired.Mode != "static" && !s.Wifi.Enabled
}

// Check applies the rules YesNAS applies when it reads the file, so a drive never starts with settings it rejects.
func (s Settings) Check() error {
	bad := func(v string) bool { return strings.ContainsAny(v, "\r\n\x00") }
	if s.Hostname != "" && !host.MatchString(s.Hostname) {
		return ErrInvalid
	}
	if s.Wired.Mode == "static" {
		if !cidr.MatchString(s.Wired.Address) || (s.Wired.Gateway != "" && !ip.MatchString(s.Wired.Gateway)) {
			return ErrInvalid
		}
		for _, d := range dns(s.Wired.DNS) {
			if !ip.MatchString(d) {
				return ErrInvalid
			}
		}
	}
	if w := s.Wifi; w.Enabled {
		n := len(w.Password)
		if w.SSID == "" || len(w.SSID) > 32 || bad(w.SSID) || bad(w.Password) || (n > 0 && (n < 8 || n > 63)) {
			return ErrInvalid
		}
		// configparser drops spaces around a value, so such a name or password could not be read back as typed
		if w.SSID != strings.TrimSpace(w.SSID) || w.Password != strings.TrimSpace(w.Password) {
			return ErrInvalid
		}
		if w.Country != "" && !country.MatchString(w.Country) {
			return ErrInvalid
		}
	}
	return nil
}

func dns(v string) []string {
	return strings.Fields(strings.ReplaceAll(v, ",", " "))
}

// Apply returns config.ini with the settings in it.
func Apply(ini string, s Settings) string {
	lines := strings.Split(strings.ReplaceAll(ini, "\r\n", "\n"), "\n")
	set := func(section, key, value string) { lines = put(lines, section, key, value) }
	if s.Wired.Mode == "static" {
		set("network", "mode", "static")
		set("network", "address", s.Wired.Address)
		if s.Wired.Gateway != "" {
			set("network", "gateway", s.Wired.Gateway)
		}
		if d := dns(s.Wired.DNS); len(d) > 0 {
			set("network", "dns", strings.Join(d, " "))
		}
	}
	if w := s.Wifi; w.Enabled {
		set("wifi", "enabled", "true")
		set("wifi", "ssid", w.SSID)
		set("wifi", "password", w.Password)
		if w.Country != "" {
			set("wifi", "country", w.Country)
		}
		if w.Hidden {
			set("wifi", "hidden", "true")
		}
	}
	if s.Hostname != "" {
		set("system", "hostname", s.Hostname)
	}
	return strings.Join(lines, "\n")
}

// put sets key in section: the line that holds it is replaced, or a new one goes after the section's last setting
// (comments that show an example of the key stay where they are).
func put(lines []string, section, key, value string) []string {
	line := key + " = " + value
	start, end := -1, len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			if start >= 0 {
				end = i
				break
			}
			if strings.EqualFold(strings.TrimSpace(t[1:len(t)-1]), section) {
				start = i
			}
		}
	}
	if start < 0 {
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
		return append(lines, "", "["+section+"]", line, "")
	}
	last := start
	for i := start + 1; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || t[0] == '#' || t[0] == ';' {
			continue
		}
		last = i
		k, _, ok := strings.Cut(t, "=")
		if !ok {
			k, _, ok = strings.Cut(t, ":")
		}
		if ok && strings.EqualFold(strings.TrimSpace(k), key) {
			lines[i] = line
			return lines
		}
	}
	out := append([]string{}, lines[:last+1]...)
	out = append(out, line)
	return append(out, lines[last+1:]...)
}
