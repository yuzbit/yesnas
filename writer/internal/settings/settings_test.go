package settings

import (
	"strings"
	"testing"
)

const template = `[network]
mode = dhcp
# address = 192.168.1.50/24
# gateway = 192.168.1.1

[wifi]
enabled = false
ssid =
password =
mode = dhcp
# country = US
# hidden = true

[ssh]
enabled = false

[system]
hostname = yesnas
`

func TestApply(t *testing.T) {
	var s Settings
	s.Hostname = "nas2"
	s.Wired.Mode = "static"
	s.Wired.Address = "192.168.1.60/24"
	s.Wired.Gateway = "192.168.1.1"
	s.Wired.DNS = "1.1.1.1, 8.8.8.8"
	s.Wifi.Enabled = true
	s.Wifi.SSID = "Home Net #2"
	s.Wifi.Password = "pa=ss word"
	s.Wifi.Country = "CN"
	s.Wifi.Hidden = true
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	got := Apply(template, s)
	want := `[network]
mode = static
address = 192.168.1.60/24
gateway = 192.168.1.1
dns = 1.1.1.1 8.8.8.8
# address = 192.168.1.50/24
# gateway = 192.168.1.1

[wifi]
enabled = true
ssid = Home Net #2
password = pa=ss word
mode = dhcp
country = CN
hidden = true
# country = US
# hidden = true

[ssh]
enabled = false

[system]
hostname = nas2
`
	if got != want {
		t.Fatalf("got\n%s", got)
	}
}

func TestUntouched(t *testing.T) {
	var s Settings
	s.Wired.Mode = "dhcp"
	if !s.Empty() || Apply(template, s) != template {
		t.Fatal("nothing set should change nothing")
	}
}

func TestMissingSection(t *testing.T) {
	var s Settings
	s.Hostname = "box"
	if got := Apply("[network]\nmode = dhcp\n", s); !strings.HasSuffix(got, "[system]\nhostname = box\n") {
		t.Fatalf("got %q", got)
	}
}

func TestCheck(t *testing.T) {
	for _, f := range []func(*Settings){
		func(s *Settings) { s.Hostname = "Bad_Name" },
		func(s *Settings) { s.Wifi.Enabled = true },
		func(s *Settings) { s.Wifi.Enabled, s.Wifi.SSID, s.Wifi.Password = true, "x", "short" },
		func(s *Settings) { s.Wifi.Enabled, s.Wifi.SSID = true, "a\nenabled = false" },
		func(s *Settings) { s.Wifi.Enabled, s.Wifi.SSID = true, " x" },
		func(s *Settings) { s.Wired.Mode, s.Wired.Address = "static", "192.168.1.5" },
		func(s *Settings) { s.Wired.Mode, s.Wired.Address, s.Wired.DNS = "static", "10.0.0.2/8", "dns.example" },
	} {
		var s Settings
		f(&s)
		if s.Check() == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
}
