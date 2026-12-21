package netcheck

import (
	"context"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

const canProbe = true

var procSendARP = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SendARP")

// answers reports whether a device is at ip by asking for its hardware address (SendARP), which works without
// administrator rights and finds devices that ignore ping. Windows gives up after about three seconds.
func answers(ctx context.Context, ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return false
	}
	b := a.As4()
	dest := *(*uint32)(unsafe.Pointer(&b)) // IPAddr: the address bytes in network order
	got := make(chan bool, 1)
	go func() {
		var mac [8]byte
		n := uint32(len(mac))
		r, _, _ := procSendARP.Call(uintptr(dest), 0, uintptr(unsafe.Pointer(&mac[0])), uintptr(unsafe.Pointer(&n)))
		got <- r == 0 && n > 0
	}()
	select {
	case ok := <-got:
		return ok
	case <-ctx.Done():
		return false
	}
}
