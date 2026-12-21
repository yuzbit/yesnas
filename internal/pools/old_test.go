package pools

import (
	"errors"
	"slices"
	"testing"

	"yesnas/internal/storage"
)

func TestOld(t *testing.T) {
	type B = storage.Block
	root := B{Kname: "dm-0", Type: "lvm", UUID: "root-1", Fstype: "ext4", Mountpoints: []string{"/"}}
	used := B{Kname: "dm-7", Type: "lvm", UUID: "used-1", Fstype: "ext4", Mountpoints: []string{"/data"}}
	lv := B{Kname: "dm-5", Type: "lvm", UUID: "nas-data", Fstype: "btrfs"}
	md := B{Kname: "md2", Type: "raid1", UUID: "md-pv", Fstype: "LVM2_member", Children: []B{lv}}
	nas := func(d string) B {
		return B{Kname: d, Type: "disk", Children: []B{{Kname: d + "1", Type: "part", Fstype: "linux_raid_member"}, {Kname: d + "2", Type: "part", Fstype: "linux_raid_member", Children: []B{md}}}}
	}
	tree := []B{
		{Kname: "sda", Type: "disk", Children: []B{{Kname: "sda1", Type: "part", Fstype: "LVM2_member", Children: []B{root}}}},
		{Kname: "sdb", Type: "disk", Fstype: "LVM2_member"}, // a volume group added to the system, not yet used
		nas("sdc"), nas("sdd"),
		{Kname: "sde", Type: "disk", Fstype: "linux_raid_member"},
		{Kname: "sdf", Type: "disk", UUID: "pool-1", Fstype: "btrfs"},
		{Kname: "sdg", Type: "disk"},
		{Kname: "sdh", Type: "disk", Fstype: "LVM2_member", Children: []B{used}},
		{Kname: "sdi", Type: "disk", Children: []B{{Kname: "sdi1", Type: "part", UUID: "multi", Fstype: "btrfs"}, {Kname: "sdi2", Type: "part", Fstype: "ext4"}}},
		{Kname: "sdj", Type: "disk", UUID: "multi", Fstype: "btrfs", Mountpoints: []string{"/mnt/x"}},
		{Kname: "sdk", Type: "disk", Fstype: "LVM2_member"}, // a volume group with the same name on another machine
	}
	pvs := func() ([]pv, error) {
		return []pv{{"sda1", "system"}, {"sdb", "system"}, {"md2", "nas"}, {"sdh", "used"}, {"sdk", "other"}}, nil
	}
	// sdm holds the pool the USB stick system is saved on
	tree = append(tree, B{Kname: "sdm", Type: "disk", UUID: "kept-pool", Fstype: "btrfs", Mountpoints: []string{"/mnt/pool1"}})
	keptPool = func() string { return "kept-pool" }
	t.Cleanup(func() { keptPool = storage.KeptPool })
	// a drive from an earlier install: its EFI partition and a member of an array that isn't running
	tree = append(tree, B{Kname: "sdl", Type: "disk", Children: []B{
		{Kname: "sdl1", Type: "part", UUID: "AB12-CD34", Fstype: "vfat", Parttypename: "EFI System"},
		{Kname: "sdl2", Type: "part", UUID: "stopped-md", Fstype: "linux_raid_member"}}})
	for name, ok := range map[string]bool{"sdl": true, "sdm": false, "sda": false, "sdb": false, "sdc": true, "sdd": true, "sde": true, "sdf": true, "sdg": false, "sdh": true, "sdi": false, "sdj": true, "sdk": true} {
		d := tree[slices.IndexFunc(tree, func(b B) bool { return b.Kname == name })]
		got, err := old(tree, d, pvs)
		if (err == nil) != ok {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if name == "sdc" && (got.What != "Old RAID, LVM · 2 partitions" || !slices.Equal(got.With, []string{"sdd"})) {
			t.Errorf("sdc: %+v", got)
		}
	}
	if _, err := old(tree, tree[10], func() ([]pv, error) { return nil, errors.New("x") }); err == nil {
		t.Error("wiped without LVM information")
	}
}
