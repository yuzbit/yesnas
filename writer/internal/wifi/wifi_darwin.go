package wifi

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework CoreWLAN -framework CoreLocation -framework Foundation
#import <CoreWLAN/CoreWLAN.h>
#import <CoreLocation/CoreLocation.h>

// Location access: 0 not asked yet, 1 allowed, 2 refused. The class method asks locationd each time, so the
// answer to the prompt is seen at once (a manager's own property only changes through its delegate).
static CLLocationManager *manager;

static int locationState(void) {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
	CLAuthorizationStatus s = [CLLocationManager authorizationStatus];
#pragma clang diagnostic pop
	if (s == kCLAuthorizationStatusNotDetermined) return 0;
	return s == kCLAuthorizationStatusRestricted || s == kCLAuthorizationStatusDenied ? 2 : 1;
}

// askLocation shows the system prompt; the answer is read with locationState.
static void askLocation(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (!manager) manager = [[CLLocationManager alloc] init];
		[manager requestWhenInUseAuthorization];
	});
}

typedef struct { char *ssid; int rssi; int secure; int current; } net;

// scan fills out with up to cap networks and returns how many, or -1 without Wi-Fi. With cached set it returns the
// networks from the system's last scan at once instead of scanning, which takes several seconds.
static int scan(net *out, int cap, int cached) {
	@autoreleasepool {
		CWInterface *wi = [CWWiFiClient sharedWiFiClient].interface;
		if (!wi || !wi.powerOn) return -1;
		NSError *err = nil;
		NSSet<CWNetwork *> *found = cached ? [wi cachedScanResults] : [wi scanForNetworksWithName:nil error:&err];
		NSString *here = wi.ssid;
		int n = 0;
		for (CWNetwork *c in found) {
			if (n >= cap) break;
			if (c.ssid.length == 0) continue;
			out[n].ssid = strdup(c.ssid.UTF8String);
			out[n].rssi = (int)c.rssiValue;
			out[n].secure = ![c supportsSecurity:kCWSecurityNone];
			out[n].current = here && [here isEqualToString:c.ssid];
			n++;
		}
		return n;
	}
}
*/
import "C"

import (
	"context"
	"log"
	"sort"
	"time"
	"unsafe"
)

// List scans for networks, the strongest first, each name once. The first call asks for Location access, which
// macOS requires before it gives out network names; it waits up to a minute for the answer. quick returns the
// networks the system saw last instead of scanning again.
func List(ctx context.Context, quick bool) ([]Network, error) {
	log.Printf("wifi: list, location access %d", C.locationState())
	if C.locationState() == 0 {
		C.askLocation()
		deadline := time.Now().Add(time.Minute)
		for C.locationState() == 0 {
			if time.Now().After(deadline) {
				return nil, ErrLocation
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	if st := C.locationState(); st != 1 {
		log.Printf("wifi: location access %d", st)
		return nil, ErrLocation
	}
	start := time.Now()
	const max = 64
	buf := (*[max]C.net)(C.malloc(C.size_t(unsafe.Sizeof(C.net{})) * max))
	defer C.free(unsafe.Pointer(buf))
	q := C.int(0)
	if quick {
		q = 1
	}
	n := int(C.scan(&buf[0], max, q))
	log.Printf("wifi: scan (quick %v) found %d in %s", quick, n, time.Since(start).Round(time.Millisecond))
	if n < 0 {
		return nil, ErrNoWifi
	}
	best := map[string]Network{}
	for _, c := range buf[:n] {
		w := Network{SSID: C.GoString(c.ssid), Signal: signal(int(c.rssi)), Secure: c.secure != 0, Current: c.current != 0}
		C.free(unsafe.Pointer(c.ssid))
		if o, ok := best[w.SSID]; !ok || w.Signal > o.Signal {
			w.Current = w.Current || o.Current
			best[w.SSID] = w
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
		return out[a].Signal > out[b].Signal
	})
	return out, nil
}
