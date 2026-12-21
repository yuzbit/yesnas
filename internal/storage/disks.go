package storage

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Disk is a physical drive.
type Disk struct {
	ID     string `json:"id"` // kernel name, e.g. nvme0n1
	Model  string `json:"model"`
	Serial string `json:"serial"`
	Size   uint64 `json:"size"`  // bytes
	Kind   string `json:"kind"`  // NVMe / SSD / HDD / USB
	Temp   int    `json:"temp"`  // °C, 0 means unreadable
	Empty  bool   `json:"empty"` // can be used to create a storage pool
	System bool   `json:"system"`
	Bay    string `json:"bay"` // position, e.g. NVMe 1
	Iface  string `json:"iface"`
	// how fast the slot can actually run (GB/s); when much slower than the drive supports, Full is the interface the drive supports, e.g. PCIe 4.0 ×4
	Rate  float64 `json:"rate,omitempty"`
	Full  string  `json:"full,omitempty"`
	Smart *Smart  `json:"smart"` // empty when there is no root component
	Old   *Old    `json:"old"`   // when not empty it can be wiped
}

// Pool is a file system on local drives, possibly spanning several drives (btrfs, RAID, LVM).
type Pool struct {
	ID       string    `json:"id"` // file system UUID
	Name     string    `json:"name"`
	FS       string    `json:"fs"`
	Disks    []string  `json:"disks"`
	System   bool      `json:"system"`
	Kept     bool      `json:"kept"`  // the USB stick system is saved here; it cannot be unmounted, formatted or deleted
	Mount    string    `json:"mount"` // empty means not mounted, in which case there is no used or available
	Size     uint64    `json:"size"`
	Used     uint64    `json:"used"`
	Free     uint64    `json:"free"`
	Level    string    `json:"level"` // single drive, RAID 5, etc.
	Enc      bool      `json:"enc"`
	Array    bool      `json:"array"` // mdadm array; drives can be replaced and hot spares set
	Spare    string    `json:"spare"`
	Degraded bool      `json:"degraded"`
	Action   string    `json:"action"` // what the array is doing: resync recover reshape check
	Pct      float64   `json:"pct"`
	Why      string    `json:"why"`             // why it is doing it
	Left     float64   `json:"left"`            // seconds remaining, -1 means cannot be computed
	Need     uint64    `json:"need"`            // a new member must be at least this large
	Width    int       `json:"width,omitempty"` // number of members the array should have; during a replacement both old and new drives are in Disks
	Info     *PoolInfo `json:"info"`
	Doing    string    `json:"doing"` // being created, formatted or deleted; see job
	md       string
	array    Array // array state; empty when not an array
}

type Layout struct {
	Disks []Disk `json:"disks"`
	Pools []Pool `json:"pools"`
	Setup string `json:"setup"` // gives the install command when the root component is not running
}

// Block is a device reported by lsblk; Children are the partitions, LVM or RAID on it.
type Block struct {
	Kname, Type, Model, Serial, Tran, Fstype, Label, UUID, Parttypename, Pttype string
	Size                                                                        uint64
	Rota, Ro                                                                    bool
	Mountpoints                                                                 []string
	Children                                                                    []Block
}

// Empty means the whole drive has no partitions and no file system.
func (b Block) Empty() bool {
	return b.Fstype == "" && len(b.Children) == 0 && !slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" })
}

// members are only components or partitions that hold no files; the real file system is one layer above them.
var members = []string{"", "swap", "LVM2_member", "linux_raid_member"}

// ReadBlocks reads all physical drives.
func ReadBlocks(ctx context.Context) ([]Block, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsblk", "--json", "--bytes", "--tree", "--output",
		"NAME,KNAME,TYPE,MODEL,SERIAL,TRAN,FSTYPE,LABEL,UUID,PARTTYPENAME,PTTYPE,SIZE,ROTA,RO,MOUNTPOINTS").Output()
	if err != nil {
		return nil, err
	}
	blocks, err := parseBlocks(out)
	if err == nil {
		if info, e := os.ReadFile("/proc/self/mountinfo"); e == nil {
			addMounts(blocks, mountsByDevice(string(info)))
		}
	}
	return blocks, err
}

// mountsByDevice lists all mount points by source device (kernel name such as /dev/md127). lsblk sometimes gives only one (for Btrfs on RAID mounted in several places it reports only the last),
// while the kernel's mount table is complete. Do not match by device number: Btrfs uses its own virtual device numbers in the mount table.
func mountsByDevice(info string) map[string][]string {
	out := map[string][]string{}
	for line := range strings.Lines(info) {
		left, right, ok := strings.Cut(line, " - ")
		l, r := strings.Fields(left), strings.Fields(right)
		if !ok || len(l) < 5 || len(r) < 2 || !strings.HasPrefix(r[1], "/dev/") {
			continue
		}
		src := unescape.Replace(r[1])
		if real, err := filepath.EvalSymlinks(src); err == nil {
			src = real
		}
		out[filepath.Base(src)] = append(out[filepath.Base(src)], unescape.Replace(l[4]))
	}
	return out
}

func addMounts(blocks []Block, by map[string][]string) {
	for i := range blocks {
		b := &blocks[i]
		for _, m := range by[b.Kname] {
			if !slices.Contains(b.Mountpoints, m) {
				b.Mountpoints = append(b.Mountpoints, m)
			}
		}
		addMounts(b.Children, by)
	}
}

func parseBlocks(b []byte) ([]Block, error) {
	var tree struct{ Blockdevices []Block }
	if err := json.Unmarshal(b, &tree); err != nil {
		return nil, err
	}
	dropPhantoms(tree.Blockdevices)
	return slices.DeleteFunc(tree.Blockdevices, func(d Block) bool {
		return d.Type != "disk" || d.Size == 0 || strings.HasPrefix(d.Kname, "zram")
	}), nil
}

// dropPhantoms removes fake partitions on encrypted devices: the encryption header contains random data that the kernel occasionally mistakes for an Atari partition table.
func dropPhantoms(blocks []Block) {
	for i := range blocks {
		b := &blocks[i]
		if b.Fstype == "crypto_LUKS" {
			b.Children = slices.DeleteFunc(b.Children, func(c Block) bool { return c.Type == "part" })
		}
		dropPhantoms(b.Children)
	}
}

// Mounted returns the mounted storage pools (excluding the system drive): number → directory.
func Mounted(ctx context.Context) (map[string]string, error) {
	blocks, err := ReadBlocks(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, p := range layout(blocks).Pools {
		if p.Mount != "" && !p.System {
			out[p.ID] = p.Mount
		}
	}
	return out, nil
}

func readLayout(ctx context.Context) (Layout, error) {
	blocks, err := ReadBlocks(ctx)
	if err != nil {
		return Layout{}, err
	}
	l := layout(blocks)
	if !HelperReady(ctx) {
		l.Setup = SetupCommand()
	}
	var info Info
	if l.Setup == "" {
		info = readInfo(ctx)
	}
	positions(l.Disks)
	for i, d := range l.Disks {
		l.Disks[i].Temp, l.Disks[i].Smart, l.Disks[i].Old = diskTemp(d.ID), info.Disks[d.ID], info.Old[d.ID]
		l.Disks[i].Iface = link(d.ID)
		l.Disks[i].Rate, l.Disks[i].Full = linkRate(d.ID)
		if s := info.Disks[d.ID]; s != nil && l.Disks[i].Iface == "" {
			l.Disks[i].Iface = s.Iface
		}
	}
	kept := KeptPool()
	for i, p := range l.Pools {
		l.Pools[i].Kept = kept != "" && p.ID == kept
		if v := statfs(Volume{ID: p.Mount}); p.Mount != "" && v.Online {
			l.Pools[i].Size, l.Pools[i].Used, l.Pools[i].Free = v.Total, v.Used, v.Free
		}
		l.Pools[i].Info = info.Pools[p.ID]
		l.Pools[i].describe()
	}
	// the pool the system is saved on comes first, as the system drive does
	slices.SortStableFunc(l.Pools, func(a, b Pool) int { return cmp.Compare(btoi(b.Kept), btoi(a.Kept)) })
	for i, p := range l.Pools {
		if p.Action != "" {
			l.Pools[i].Why, l.Pools[i].Left = l.reason(p), float64(cmp.Or(p.array.Left, -1))
		}
	}
	return l, nil
}

// describe adds the array level and state.
func (p *Pool) describe() {
	a, ok := ReadArray(p.md)
	switch {
	case p.md != "" && ok:
		p.Array = a.Level == "raid1" || a.Level == "raid5" || a.Level == "raid6"
		p.Level = cmp.Or(levelNames[a.Level], a.Level)
		p.Degraded, p.Action, p.Pct, p.Need, p.Width = a.Degraded, a.Action, a.Pct, a.Need, a.Disks
		p.array = a
		for dev, role := range a.Members {
			if role == "spare" {
				p.Spare = dev
				p.Disks = slices.DeleteFunc(p.Disks, func(d string) bool { return d == dev })
			}
		}
	case len(p.Disks) > 1 && p.FS == "btrfs":
		p.Level = btrfsLevel(p.ID)
	default:
		p.Level = "Single drive"
	}
}

// System means something on the drive is used by the system; any wipe operation must be refused.
func (b Block) System() bool {
	for _, m := range b.Mountpoints {
		if m == "/" || m == "[SWAP]" || m == "/boot" || strings.HasPrefix(m, "/boot/") {
			return true
		}
	}
	// a boot partition counts only when the running system uses it: one left on a drive from an earlier install,
	// another system, or a YesNAS USB stick the system didn't start from doesn't make that drive the system drive
	// mounted where the system uses it; under /mnt it is only a storage pool an earlier version mounted
	if b.boot() && slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" && !strings.HasPrefix(m, "/mnt/") }) {
		return true
	}
	return slices.ContainsFunc(b.Children, Block.System)
}

// boot is a boot partition: the EFI partition (named differently on GPT and MBR), the FAT partition of a system installed on a drive,
// or the USB stick system's own FAT partition (mounted under /run/live).
// A USB stick that didn't start the system shows its FAT partition as a normal drive; the storage pool the USB stick system saves to is Btrfs and does not count here.
func (b Block) boot() bool {
	if b.Parttypename == "EFI System" || strings.HasPrefix(b.Parttypename, "EFI (") || b.Fstype == "vfat" && b.Label == "YesNAS" {
		return true
	}
	return b.Fstype == "vfat" && slices.ContainsFunc(b.Mountpoints, func(m string) bool { return strings.HasPrefix(m, "/run/live/") })
}

func layout(blocks []Block) Layout {
	l := Layout{Disks: []Disk{}, Pools: []Pool{}}
	pools := map[string]*Pool{}
	seen := map[string]bool{} // RAID appears once under each member drive
	for _, d := range blocks {
		l.Disks = append(l.Disks, Disk{ID: d.Kname, Model: cmp.Or(strings.TrimSpace(d.Model), d.Kname), Serial: d.Serial, Size: d.Size, Kind: kind(d), Empty: d.Empty(), System: d.System()})
		collect(d, d.Kname, "", pools, seen)
	}
	for _, p := range pools {
		l.Pools = append(l.Pools, *p)
	}
	slices.SortFunc(l.Disks, func(a, b Disk) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(l.Pools, func(a, b Pool) int {
		return cmp.Or(rank(a)-rank(b), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return l
}

// Listed says whether this layer shows up as a storage pool of its own: a file system (or a locked encrypted one) that
// holds nothing else and isn't a boot partition. Array and LVM members, swap and empty partitions don't.
func (b Block) Listed() bool {
	return len(b.Children) == 0 && !slices.Contains(members, b.Fstype) && !b.boot()
}

func collect(b Block, disk, md string, pools map[string]*Pool, seen map[string]bool) {
	if strings.HasPrefix(b.Type, "raid") {
		md = b.Kname
	}
	// an encrypted storage pool uses the outer number and name, with the file system inside; the inner layer is absent until unlocked
	enc := b.Fstype == "crypto_LUKS"
	if enc {
		for _, c := range b.Children {
			b.Fstype, b.Mountpoints = c.Fstype, c.Mountpoints
			if len(c.Children) > 0 { // inside is LVM or the like; not treated as an ordinary encrypted storage pool
				collect(c, disk, md, pools, seen)
				return
			}
		}
		b.Children = nil
	}
	for _, c := range b.Children {
		collect(c, disk, md, pools, seen)
	}
	mount := shortest(b.Mountpoints)
	boot := b.boot() || mount == "/boot" || strings.HasPrefix(mount, "/boot/")
	if len(b.Children) > 0 || slices.Contains(members, b.Fstype) || boot {
		return
	}
	id := cmp.Or(b.UUID, b.Kname)
	p := pools[id]
	if p == nil {
		p = &Pool{ID: id, Name: cmp.Or(b.Label, strings.ToUpper(b.Fstype)+" partition"), FS: b.Fstype, Enc: enc, md: md}
		if b.Fstype == "crypto_LUKS" {
			p.FS, p.Name = "", cmp.Or(b.Label, "Encrypted partition")
		}
		pools[id] = p
	}
	if !slices.Contains(p.Disks, disk) {
		p.Disks = append(p.Disks, disk)
	}
	if !seen[b.Kname] {
		seen[b.Kname] = true
		p.Size += b.Size
	}
	// for a multi-drive storage pool the mount points seen differ per drive (plus subdirectories mounted by Docker etc.); pick the most suitable across all drives
	if better(mount, p.Mount) {
		p.Mount = mount
	}
	if mount == "/" {
		p.System, p.Name = true, "System drive"
	}
}

func shortest(mounts []string) (out string) {
	for _, m := range mounts {
		if better(m, out) {
			out = m
		}
	}
	return out
}

// better means mount point a is more suitable than b to show and open: system-internal directories (the USB stick system's /run/live, Docker's /var/lib) go last, then shorter is better.
func better(a, b string) bool {
	if !strings.HasPrefix(a, "/") {
		return false
	}
	if b == "" {
		return true
	}
	if ia, ib := internalMount(a), internalMount(b); ia != ib {
		return ib
	}
	return len(a) < len(b)
}

func internalMount(m string) bool {
	return strings.HasPrefix(m, "/run/") || strings.HasPrefix(m, "/var/lib/")
}

func rank(p Pool) int {
	switch {
	case p.System:
		return 0
	case p.Mount != "":
		return 1
	default:
		return 2
	}
}

func kind(b Block) string {
	switch {
	case b.Tran == "nvme":
		return "NVMe"
	case b.Tran == "usb":
		return "USB"
	case b.Rota:
		return "HDD"
	default:
		return "SSD"
	}
}

func diskTemp(name string) int {
	for _, pattern := range []string{"device/hwmon*/temp1_input", "device/hwmon/hwmon*/temp1_input"} {
		files, _ := filepath.Glob("/sys/block/" + name + "/" + pattern)
		for _, f := range files {
			b, err := os.ReadFile(f)
			if n, e := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && e == nil {
				return (n + 500) / 1000
			}
		}
	}
	return 0
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
