package pools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"yesnas/internal/storage"
)

// pv is an LVM physical volume; volume groups with the same name may come from different machines, so only the ID is trusted.
type pv struct{ dev, vg string }

func readPVs(ctx context.Context) ([]pv, error) {
	// do not look at the device list; drives brought from another machine are not in it
	out, err := exec.CommandContext(ctx, "pvs", "--devicesfile", "", "--reportformat", "json", "-o", "pv_name,vg_uuid").Output()
	if errors.Is(err, exec.ErrNotFound) {
		// the system ships without LVM tools, so no volume group can be active here; an LVM member left from
		// another machine (such as a UGREEN or Synology drive) is then only old data
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r struct {
		Report []struct {
			PV []struct {
				Name string `json:"pv_name"`
				VG   string `json:"vg_uuid"`
			}
		}
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	var list []pv
	for _, x := range r.Report {
		for _, p := range x.PV {
			if real, err := filepath.EvalSymlinks(p.Name); err == nil {
				list = append(list, pv{filepath.Base(real), p.VG})
			}
		}
	}
	return list, nil
}

// each visits the device and every layer on it in turn.
func each(b block, visit func(block)) {
	visit(b)
	for _, c := range b.Children {
		each(c, visit)
	}
}

var oldNames = []struct{ fs, name string }{{"linux_raid_member", "RAID"}, {"isw_raid_member", "Motherboard RAID"}, {"ddf_raid_member", "RAID card"}, {"LVM2_member", "LVM"}, {"zfs_member", "ZFS"}, {"crypto_LUKS", "Encrypted partition"}}

// old says what is left on the drive and confirms that clearing it will not affect anything else:
// it is not the system drive, nothing on it is mounted, and it is not in the same LVM group as a drive in use. What can be deleted normally in a storage pool is not handled here.
func old(tree []block, d block, pvs func() ([]pv, error)) (*storage.Old, error) {
	switch {
	case d.Type != "disk" || d.Ro:
		return nil, errors.New("This drive can't be written to")
	case d.System():
		return nil, errors.New("This is the system drive and can't be erased")
	case d.Empty():
		return nil, errors.New("This drive is already empty")
	}
	out := &storage.Old{With: []string{}}
	parts, kinds, mine := 0, map[string]bool{}, map[string]bool{}
	var err error
	each(d, func(b block) {
		mine[b.Kname] = true
		kinds[b.Fstype] = true
		if b.Type == "part" {
			parts++
		}
		if slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" }) {
			err = errors.New("This drive is in use and can't be erased")
		}
		// only what the storage page lists as a pool can be deleted there; a member of an array that isn't running
		// shares the array's ID too, but nothing is listed for it, so it is wiped here
		if err != nil || !b.Listed() {
			return
		}
		t, e := find(tree, b.UUID)
		if e != nil {
			return
		}
		if len(t.mounts) > 0 { // when btrfs spans several drives, the mount point shows on only one of them
			err = errors.New("This drive is in use and can't be erased")
		} else if t.erasable() == nil {
			err = errors.New("This drive belongs to a storage pool. Delete it from the pool instead.")
		}
	})
	if err != nil {
		return nil, err
	}

	groups := map[string]bool{}
	var list []pv
	if kinds["LVM2_member"] {
		if list, err = pvs(); err != nil {
			return nil, errors.New("Can't read LVM information, so it can't be confirmed safe")
		}
		for _, p := range list {
			if mine[p.dev] && p.vg != "" {
				groups[p.vg] = true
			}
		}
	}
	for _, o := range tree {
		if o.Kname == d.Kname {
			continue
		}
		linked, busy := false, o.System()
		each(o, func(b block) {
			linked = linked || mine[b.Kname] || slices.ContainsFunc(list, func(p pv) bool { return p.dev == b.Kname && groups[p.vg] })
			busy = busy || slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" })
		})
		if linked && busy {
			return nil, fmt.Errorf("It's grouped with drive %s, which is in use, so it can't be erased", o.Kname)
		}
		if linked {
			out.With = append(out.With, o.Kname)
		}
	}

	var what []string
	for _, n := range oldNames {
		if kinds[n.fs] {
			what = append(what, n.name)
		}
	}
	if len(what) > 0 {
		out.What = "Old " + strings.Join(what, ", ")
	}
	if parts > 0 {
		if out.What != "" {
			out.What += " · "
		}
		out.What += fmt.Sprintf("%d partitions", parts)
	}
	if out.What == "" {
		out.What = "Leftover data"
	}
	return out, nil
}

// wipeOld stops the old array and LVM, then wipes the drive. None use --force: it refuses if still in use.
func wipeOld(ctx context.Context, tree []block, name string) error {
	at := slices.IndexFunc(tree, func(b block) bool { return b.Kname == name })
	if at < 0 {
		return errors.New("Drive not found. Refresh and try again.")
	}
	d := tree[at]
	if _, err := old(tree, d, func() ([]pv, error) { return readPVs(ctx) }); err != nil {
		return err
	}
	// for ones mounted before, delete the boot mount and unlock services together
	var err error
	each(d, func(b block) {
		if t, e := find(tree, b.UUID); err == nil && e == nil {
			err = unmount(ctx, t)
		}
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = run(ctx, "udevadm", "trigger", "--settle", "/dev/"+name)
		settle(ctx)
	}()
	// lock the drive, otherwise the just stopped array is automatically reassembled by the system right away
	lock, err := hold(name)
	if err != nil {
		return err
	}
	defer lock.Close()
	for _, p := range d.Children {
		if p.Type == "part" {
			if err := release(ctx, p.Kname); err != nil {
				return err
			}
		}
	}
	if err := release(ctx, name); err != nil {
		return err
	}
	var parts []block
	for _, p := range d.Children {
		if p.Type == "part" && p.Size >= 1<<20 { // an extended partition is only 1 KB and has no content
			parts = append(parts, p)
		}
	}
	if err := wipe(ctx, d, parts...); err != nil {
		return err
	}
	return clean(ctx, d)
}

// hold locks the whole drive following the systemd convention, during which udev does not handle it and its partitions.
func hold(name string) (*os.File, error) {
	f, err := os.Open("/dev/" + name)
	if err != nil {
		return nil, err
	}
	for range 50 {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return f, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	f.Close()
	return nil, errors.New("The drive is busy. Try again later.")
}

// release stops the arrays, LVM and encryption layers built on this device from top to bottom. lsblk does not always list an array that did not fully start, so look at the kernel's records.
func release(ctx context.Context, name string) error {
	dir := "/sys/class/block/" + name
	kids, _ := os.ReadDir(dir + "/holders")
	for _, k := range kids {
		h := k.Name()
		at := "/sys/class/block/" + h
		if _, err := os.Stat(at); err != nil {
			continue // already stopped in the previous step
		}
		subs, _ := filepath.Glob(at + "/" + h + "*/partition")
		for _, p := range subs {
			if err := release(ctx, filepath.Base(filepath.Dir(p))); err != nil {
				return err
			}
		}
		if err := release(ctx, h); err != nil {
			return err
		}
		var err error
		if label, e := os.ReadFile(at + "/dm/name"); e == nil {
			err = run(ctx, "dmsetup", "remove", "--retry", strings.TrimSpace(string(label)))
		} else if _, e := os.Stat(at + "/md"); e == nil {
			err = run(ctx, "mdadm", "--stop", "/dev/"+h)
		} else {
			err = errors.New(h)
		}
		if err != nil {
			return fmt.Errorf("An old array or LVM on the drive is still in use: %w", err)
		}
	}
	return nil
}
