package wifi

import (
	"context"
	"encoding/binary"
	"errors"
	"log"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Networks come from the WLAN API (wlanapi.dll), which any user may call. Since Windows 11 24H2 it answers only to
// apps allowed to use Location ("Let desktop apps access your location"); without that it refuses with
// ERROR_ACCESS_DENIED, which is ErrLocation here.

var (
	wlanapi                         = windows.NewLazySystemDLL("wlanapi.dll")
	procWlanOpenHandle              = wlanapi.NewProc("WlanOpenHandle")
	procWlanCloseHandle             = wlanapi.NewProc("WlanCloseHandle")
	procWlanEnumInterfaces          = wlanapi.NewProc("WlanEnumInterfaces")
	procWlanScan                    = wlanapi.NewProc("WlanScan")
	procWlanGetAvailableNetworkList = wlanapi.NewProc("WlanGetAvailableNetworkList")
	procWlanFreeMemory              = wlanapi.NewProc("WlanFreeMemory")
)

const (
	interfaceInfoSize = 16 + 512 + 4 // WLAN_INTERFACE_INFO: GUID, WCHAR[256] description, state
	networkSize       = 628          // WLAN_AVAILABLE_NETWORK
	flagConnected     = 0x1          // WLAN_AVAILABLE_NETWORK_CONNECTED
)

// List returns the networks in range. quick answers with what Windows saw last; otherwise each Wi-Fi adapter is
// asked to scan first, which takes up to four seconds.
func List(ctx context.Context, quick bool) ([]Network, error) {
	if wlanapi.Load() != nil { // Windows without the WLAN service's library, such as Server Core
		return nil, ErrNoWifi
	}
	var version uint32
	var h windows.Handle
	if r, _, _ := procWlanOpenHandle.Call(2, 0, uintptr(unsafe.Pointer(&version)), uintptr(unsafe.Pointer(&h))); r != 0 {
		log.Printf("wifi: open: %v", windows.Errno(r))
		return nil, ErrNoWifi // ERROR_SERVICE_NOT_ACTIVE: WLAN AutoConfig isn't running, as on a PC with no Wi-Fi
	}
	defer procWlanCloseHandle.Call(uintptr(h), 0)

	ifaces, err := interfaces(h)
	if err != nil || len(ifaces) == 0 {
		return nil, ErrNoWifi
	}
	if !quick {
		for i := range ifaces {
			if r, _, _ := procWlanScan.Call(uintptr(h), uintptr(unsafe.Pointer(&ifaces[i])), 0, 0, 0); windows.Errno(r) == windows.ERROR_ACCESS_DENIED {
				return nil, ErrLocation
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(4 * time.Second): // drivers must finish a scan within 4 s
		}
	}
	var all []Network
	for i := range ifaces {
		l, err := available(h, &ifaces[i])
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil, ErrLocation
		}
		if err != nil {
			log.Printf("wifi: list: %v", err)
			continue
		}
		all = append(all, l...)
	}
	return tidy(all), nil
}

// interfaces lists the Wi-Fi adapters by GUID.
func interfaces(h windows.Handle) ([]windows.GUID, error) {
	var p unsafe.Pointer
	if r, _, _ := procWlanEnumInterfaces.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&p))); r != 0 {
		return nil, windows.Errno(r)
	}
	defer procWlanFreeMemory.Call(uintptr(p))
	n := *(*uint32)(p)
	out := make([]windows.GUID, n)
	for i := range out {
		out[i] = *(*windows.GUID)(unsafe.Add(p, 8+i*interfaceInfoSize))
	}
	return out, nil
}

// available reads WLAN_AVAILABLE_NETWORK_LIST for one adapter.
func available(h windows.Handle, iface *windows.GUID) ([]Network, error) {
	var p unsafe.Pointer
	if r, _, _ := procWlanGetAvailableNetworkList.Call(uintptr(h), uintptr(unsafe.Pointer(iface)), 0, 0, uintptr(unsafe.Pointer(&p))); r != 0 {
		return nil, windows.Errno(r)
	}
	defer procWlanFreeMemory.Call(uintptr(p))
	n := *(*uint32)(p)
	out := make([]Network, 0, n)
	le := binary.LittleEndian
	for i := 0; i < int(n); i++ {
		b := unsafe.Slice((*byte)(unsafe.Add(p, 8+i*networkSize)), networkSize)
		ssidLen := min(le.Uint32(b[512:]), 32)
		out = append(out, Network{
			SSID:    string(b[516 : 516+ssidLen]),
			Signal:  int(min(le.Uint32(b[604:]), 100)),
			Secure:  le.Uint32(b[608:]) != 0,
			Current: le.Uint32(b[620:])&flagConnected != 0,
		})
	}
	return out, nil
}
