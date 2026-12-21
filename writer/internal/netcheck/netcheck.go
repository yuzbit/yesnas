// Package netcheck looks at the local network before a fixed address is written to the drive: is this Mac on that
// network, does something already answer at the address, does the router answer. Nothing here needs root.
package netcheck

import (
	"context"
	"net"
	"net/netip"
	"sync"
)

// Result is what was found. When OnNetwork is false nothing else was checked.
type Result struct {
	OnNetwork    bool `json:"onNetwork"`
	Mine         bool `json:"mine"`
	InUse        bool `json:"inUse"`
	RouterSilent bool `json:"routerSilent"`
}

// Check looks at address (an IPv4 with /prefix) and, when given, the router. It returns nil when the address can't
// be read or this system has no way to probe.
func Check(ctx context.Context, address, router string) *Result {
	pre, err := netip.ParsePrefix(address)
	if err != nil || !pre.Addr().Is4() {
		return nil
	}
	ip, network := pre.Addr(), pre.Masked()
	r := &Result{}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		mine, ok := netip.AddrFromSlice(n.IP.To4())
		if !ok {
			continue
		}
		if network.Contains(mine) {
			r.OnNetwork = true
		}
		if mine == ip {
			r.Mine = true
		}
	}
	if !r.OnNetwork || !canProbe {
		return r
	}
	var wg sync.WaitGroup
	if !r.Mine {
		wg.Add(1)
		go func() { defer wg.Done(); r.InUse = answers(ctx, ip.String()) }()
	}
	if gw, err := netip.ParseAddr(router); err == nil && network.Contains(gw) {
		wg.Add(1)
		go func() { defer wg.Done(); r.RouterSilent = !answers(ctx, gw.String()) }()
	}
	wg.Wait()
	return r
}
