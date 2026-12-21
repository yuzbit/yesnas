package storage

import (
	"cmp"
	"os"
	"slices"
	"strings"
)

// KeptPool is the storage pool (number) the USB stick system is saved to, chosen at setup; empty when not saved.
// Personal folders, apps and VMs are also placed there by default.
func KeptPool() string {
	state, _ := os.ReadFile("/run/live/yesnas-storage-status")
	pending, _ := os.ReadFile("/run/live/yesnas-persist-pending") // just chosen, takes effect after a reboot
	return kept(string(state), string(pending))
}

func kept(state, pending string) string {
	if f := strings.Fields(state); len(f) > 1 && f[0] == "active" {
		return f[1]
	}
	if f := strings.Fields(pending); len(f) > 0 {
		return f[0]
	}
	return ""
}

// a drive to install the system on must be at least this large: the system itself uses 2 GB, the rest holds accounts, settings and data.
const minSystem = 8e9

// BootDisk is the USB stick (or internal drive with the system installed) used for this boot; none when booted from a disc and already removed.
func BootDisk(tree []Block) (Block, bool) {
	for _, d := range tree {
		if d.Type == "disk" && slices.ContainsFunc(d.Children, func(b Block) bool {
			return b.Fstype == "vfat" && slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m == "/run/live/medium" || m == "/run/live/usb" })
		}) {
			return d, true
		}
	}
	return Block{}, false
}

// Spare is the unpartitioned space on the drive; 0 when too small or the partition table is full (MBR allows at most four).
func (d Block) Spare() uint64 {
	used := uint64(8 << 20)
	for _, c := range d.Children {
		used += c.Size
	}
	if len(d.Children) > 3 || d.Size < used+minSystem {
		return 0
	}
	return d.Size - used
}

// Installable says whether this drive can be wiped to install the system: internal, large enough, and nothing on it in use.
// One that had another system installed is fine, so System is not checked (having an EFI partition counts as a system drive).
func (d Block) Installable(tree []Block) bool {
	return d.Tran != "usb" && d.Size >= minSystem && d.Unused(tree)
}

// Unused means nothing on this drive is in use, so it can safely be wiped (its contents will be lost).
func (d Block) Unused(tree []Block) bool {
	if d.Type != "disk" || d.Ro {
		return false
	}
	var free func(b Block) bool
	free = func(b Block) bool {
		if b.Type != "disk" && b.Type != "part" || slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" }) {
			return false // being assembled into an array, LVM or encrypted, or mounted
		}
		if b.UUID != "" && b.Fstype == "btrfs" && busyFS(tree, b.UUID) {
			return false // Btrfs across several drives; the mount point shows on only one of them
		}
		return !slices.ContainsFunc(b.Children, func(c Block) bool { return !free(c) })
	}
	return free(d)
}

// StoppedArray is the name of the array this drive belongs to when that array isn't running, usually because its other drives
// are missing. Nothing on the drive is in use then, so it can be erased once the array is stopped completely; see StopArrays.
func (d Block) StoppedArray() string {
	if d.Type != "disk" || d.Ro || d.Tran == "usb" || d.Size < minSystem {
		return ""
	}
	name := ""
	var free func(b Block) bool
	free = func(b Block) bool {
		if slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" }) {
			return false
		}
		switch {
		case b.Type == "disk" || b.Type == "part":
			if b.Fstype == "linux_raid_member" && name == "" {
				_, name, _ = strings.Cut(b.Label, ":")
				name = cmp.Or(name, b.Label, "md")
			}
		case strings.HasPrefix(b.Type, "raid") || b.Type == "md":
			if !stopped(b) {
				return false
			}
		default:
			return false
		}
		return !slices.ContainsFunc(b.Children, func(c Block) bool { return !free(c) })
	}
	if !free(d) || name == "" {
		return ""
	}
	return name
}

// StoppedArrays lists the arrays on the drive that aren't running, to stop with mdadm --stop before erasing it.
func (d Block) StoppedArrays() []string {
	var out []string
	var walk func(b Block)
	walk = func(b Block) {
		if (strings.HasPrefix(b.Type, "raid") || b.Type == "md") && stopped(b) && !slices.Contains(out, b.Kname) {
			out = append(out, b.Kname)
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(d)
	return out
}

// stopped: an array that isn't running has no size and no file system, and the kernel says it is inactive
func stopped(b Block) bool {
	if b.Size != 0 || b.Fstype != "" {
		return false
	}
	if b.Kname == "" { // in tests
		return true
	}
	state, err := os.ReadFile("/sys/block/" + b.Kname + "/md/array_state")
	return err == nil && strings.TrimSpace(string(state)) == "inactive"
}

func busyFS(tree []Block, uuid string) bool {
	return slices.ContainsFunc(tree, func(b Block) bool {
		return b.UUID == uuid && slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" }) || busyFS(b.Children, uuid)
	})
}
