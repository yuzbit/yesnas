// Package wifi lists the Wi-Fi networks this computer can see, so the user can pick the one the NAS should join.
package wifi

import (
	"errors"
	"sort"
)

// Network is one network in range.
type Network struct {
	SSID    string `json:"ssid"`
	Signal  int    `json:"signal"` // 0-100
	Secure  bool   `json:"secure"`
	Current bool   `json:"current"` // the one this computer is on
}

// Error codes the UI translates.
var (
	ErrLocation = errors.New("location") // macOS and Windows 11 hide network names until Location access is allowed
	ErrNoWifi   = errors.New("no_wifi")  // no Wi-Fi hardware, or it is turned off
)

// signal maps an RSSI in dBm to 0-100: -90 and below is 0, -30 and above is 100.
func signal(rssi int) int {
	v := (rssi + 90) * 100 / 60
	return max(0, min(100, v))
}

// tidy keeps one entry per network name, the strongest, marks it current if any entry was, and sorts the list:
// the current network first, then by signal. Networks without a name (hidden ones) are left out.
func tidy(l []Network) []Network {
	best := map[string]Network{}
	for _, w := range l {
		if w.SSID == "" {
			continue
		}
		o, ok := best[w.SSID]
		if !ok || w.Signal > o.Signal {
			w.Current = w.Current || o.Current
			best[w.SSID] = w
		} else if w.Current {
			o.Current = true
			best[w.SSID] = o
		}
	}
	out := make([]Network, 0, len(best))
	for _, w := range best {
		out = append(out, w)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Current != out[b].Current {
			return out[a].Current
		}
		if out[a].Signal != out[b].Signal {
			return out[a].Signal > out[b].Signal
		}
		return out[a].SSID < out[b].SSID
	})
	return out
}
