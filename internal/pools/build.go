package pools

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// build creates a storage pool on empty drives and mounts it, returning its ID; on failure midway it restores the drives to empty.
func (m *Manager) build(ctx context.Context, disks []block, s spec) (id string, err error) {
	if err := s.check(len(disks)); err != nil {
		return "", err
	}
	for _, d := range disks {
		if err := clean(ctx, d); err != nil {
			return "", err
		}
	}
	if id, err = newUUID(); err != nil {
		return "", err
	}
	t := &target{uuid: id, label: s.name, fs: s.fs, enc: s.enc}
	dev := "/dev/" + disks[0].Kname
	if s.dir != "" {
		m.state(func(st *state) { st.Dirs[id] = s.dir })
	}
	defer func() {
		if err == nil {
			return
		}
		m.state(func(st *state) { delete(st.Dirs, id) })
		// it may have failed because of the timeout
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = unmount(ctx, t)
		_ = run(ctx, "wipefs", "--all", dev)
		if len(disks) > 1 {
			_ = run(ctx, "mdadm", "--stop", dev)
		}
		for _, d := range disks {
			_ = run(ctx, "wipefs", "--all", "/dev/"+d.Kname)
		}
		_ = os.Remove(t.keyFile())
		settle(ctx)
	}()

	if raid := levels[s.level].raid; raid != "" {
		dev = "/dev/md/yesnas-" + id[:8]
		args := []string{"--create", dev, "--run", "--force", "--metadata=1.2", "--level=" + raid, "--raid-devices=" + strconv.Itoa(len(disks))}
		if raid != "0" {
			args = append(args, "--bitmap=internal") // after a power loss only the changed parts need syncing
		}
		if raid == "1" {
			// a mirror need not be aligned across the whole drive first: where written, the two drives are certainly the same, and where not written no file is stored; this saves tens of minutes of sync and protection exists right after creation
			args = append(args, "--assume-clean")
		}
		for _, d := range disks {
			args = append(args, "/dev/"+d.Kname)
		}
		if err = run(ctx, "mdadm", args...); err != nil {
			return "", err
		}
		settle(ctx)
		// on error dev must keep the array's name, so cleanup can stop it
		real, e := filepath.EvalSymlinks(dev)
		if err = e; err != nil {
			return "", err
		}
		dev = real
		// the start of the array may happen to land on old data
		if err = run(ctx, "wipefs", "--all", dev); err != nil {
			return "", err
		}
		refresh(ctx, dev)
	}

	target := dev
	if s.enc {
		if err = t.newKey(); err != nil {
			return "", err
		}
		if err = run(ctx, "cryptsetup", "luksFormat", "--batch-mode", "--type", "luks2", "--uuid", id, "--label", s.name, "--key-file", t.keyFile(), dev); err != nil {
			return "", err
		}
		refresh(ctx, dev)
		if err = t.unlock(ctx); err != nil {
			return "", err
		}
		target = t.device()
	}

	// with encryption the ID belongs to the outer layer, and the file system inside is generated separately
	fsID := id
	if s.enc {
		if fsID, err = newUUID(); err != nil {
			return "", err
		}
	}
	cmd := s.mkfs(fsID, target)
	if err = run(ctx, cmd[0], cmd[1:]...); err != nil {
		return "", err
	}
	refresh(ctx, target)
	if s.enc {
		t.inner = "unlocked"
	}
	dir, err := m.mount(ctx, t)
	if err != nil {
		return "", err
	}
	if levels[s.level].raid == "" {
		trimLater(ctx, dir)
	}
	return id, os.Chown(dir, m.UID, m.GID)
}

// trimLater tells the flash drive under a new pool that all of it is free, after the pool is ready. Done while formatting
// it holds up creating by a minute on a large drive in a slow slot; mounted, fstrim only sends what the file system doesn't use.
func trimLater(ctx context.Context, dir string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Hour)
		defer cancel()
		_ = exec.CommandContext(ctx, "fstrim", dir).Run() // a drive without TRIM (a hard drive, some USB) just says no
	}()
}

// mkfs is the format command. It sends no flash TRIM: over a whole drive that takes up to a minute on a large one in a slow slot,
// and on an array the array splits it into many small pieces sent to each drive, which takes minutes for several TB and waits on
// the sync. A single drive is trimmed once mounted, in the background (trimLater); files deleted later are trimmed by the file system.
func (s spec) mkfs(id, dev string) []string {
	if s.fs == "ext4" {
		return []string{"mkfs.ext4", "-q", "-m", "1", "-E", "nodiscard", "-L", s.name, "-U", id, dev}
	}
	return []string{"mkfs.btrfs", "--quiet", "--nodiscard", "--label", s.name, "--uuid", id, "--data", "single", "--metadata", "dup", dev}
}

// clean reads the drive directly to confirm there are no file system or partition marks, without relying on the system cache.
func clean(ctx context.Context, d block) error {
	out, err := exec.CommandContext(ctx, "wipefs", "--noheadings", "/dev/"+d.Kname).Output()
	if err != nil {
		return fmt.Errorf("Can't read drive %s", d.Kname)
	}
	if strings.TrimSpace(string(out)) != "" {
		return fmt.Errorf("Drive %s isn't empty", d.Kname)
	}
	return nil
}

// erase wipes the storage pool from the inside out, turning the drives back into empty drives. None use --force: a device still in use is refused.
func (t *target) erase(ctx context.Context) error {
	if t.md != "" {
		if err := run(ctx, "wipefs", "--all", "/dev/"+t.dev); err != nil {
			return fmt.Errorf("The drive may still be in use. Stop the containers using it first: %w", err)
		}
		if err := run(ctx, "mdadm", "--stop", "/dev/"+t.md); err != nil {
			return err
		}
	}
	for _, m := range t.members {
		if err := wipe(ctx, m.disk, m.node); err != nil {
			return err
		}
	}
	if t.enc {
		_ = os.Remove(t.keyFile())
	}
	settle(ctx)
	return nil
}

func wipe(ctx context.Context, disk block, nodes ...block) error {
	for _, n := range nodes {
		if n.Kname == disk.Kname {
			continue
		}
		if err := run(ctx, "wipefs", "--all", "/dev/"+n.Kname); err != nil {
			return fmt.Errorf("The drive may still be in use. Stop the containers using it first: %w", err)
		}
	}
	if err := run(ctx, "wipefs", "--all", "/dev/"+disk.Kname); err != nil {
		return fmt.Errorf("The drive may still be in use. Stop the containers using it first: %w", err)
	}
	return nil
}

// newKey generates a random key using only letters and digits, easy to copy down or type on another computer.
func (t *target) newKey() error {
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(t.keyFile(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(rand.Text() + rand.Text())
	return errors.Join(err, f.Sync(), f.Close())
}

func newUUID() (string, error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/uuid")
	return strings.TrimSpace(string(id)), err
}
