// Package wifi lists the Wi-Fi networks this computer can see, so the user can pick the one the NAS should join.
package wifi

import "errors"

// Network is one network in range.
type Network struct {
	SSID    string `json:"ssid"`
	Signal  int    `json:"signal"` // 0-100
	Secure  bool   `json:"secure"`
	Current bool   `json:"current"` // the one this computer is on
}

// Error codes the UI translates.
var (
	ErrLocation = errors.New("location") // macOS hides network names until Location access is allowed
	ErrNoWifi   = errors.New("no_wifi")  // no Wi-Fi hardware, or it is turned off
)

// signal maps an RSSI in dBm to 0-100: -90 and below is 0, -30 and above is 100.
func signal(rssi int) int {
	v := (rssi + 90) * 100 / 60
	return max(0, min(100, v))
}
