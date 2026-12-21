package vm

import (
	"math"
	"time"
)

// balloon is the memory balloon device's path, for the memory figures the system inside reports through it.
const balloon = "/machine/peripheral/balloon"

// guestMem is the memory the system inside is using, as its balloon driver reports it: built into Linux, and part of the virtio drivers on Windows.
// The VM's own figure on the NAS is often higher: Windows touches all its memory once at startup, and it stays held until the driver gives it back.
// 0 when unknown: no driver yet, or the stats haven't arrived.
func guestMem(do func(string, any, any) error) int64 {
	var every int
	if do("qom-get", map[string]any{"path": balloon, "property": "guest-stats-polling-interval"}, &every) != nil {
		return 0
	}
	if every == 0 { // the driver sends figures only once asked to, every few seconds from then on
		_ = do("qom-set", map[string]any{"path": balloon, "property": "guest-stats-polling-interval", "value": 3}, nil)
		return 0
	}
	var g struct {
		Stats map[string]uint64 `json:"stats"`
		Last  int64             `json:"last-update"`
	}
	if do("qom-get", map[string]any{"path": balloon, "property": "guest-stats"}, &g) != nil || time.Since(time.Unix(g.Last, 0)) > 30*time.Second {
		return 0
	}
	return guestUsed(g.Stats)
}

// guestUsed is total minus available, as Windows Task Manager counts "In use". A figure the driver doesn't give is all ones.
func guestUsed(st map[string]uint64) int64 {
	known := func(k string) (uint64, bool) { v, ok := st[k]; return v, ok && v != math.MaxUint64 }
	total, ok := known("stat-total-memory")
	if !ok {
		return 0
	}
	free, ok := known("stat-available-memory")
	if !ok {
		if free, ok = known("stat-free-memory"); !ok {
			return 0
		}
	}
	if free > total {
		return 0
	}
	return int64(total - free)
}
