package pools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"yesnas/internal/storage"
)

// Installing the system and choosing the run mode are used only on a USB-stick system.

// ProgressFile is how much of the system copy is done (0-100); the web page's install progress is read from here.
const ProgressFile = "/run/yesnas/setup-progress"

// bootMenu is in the boot partition, and GRUB picks the default entry by it: 0 loads the system into memory, 1 runs directly from the drive.
const bootMenu = "yesnas.cfg"

var accountName = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,23}$`)

var bootDefault = map[string]string{"memory": "0", "usb": "1", "disk": "1"}

// medium is where the boot drive's files are; when everything is loaded into memory, it is the copy in memory.
// InstalledMark says the system was just installed on an internal drive, so a restart should start from it.
const InstalledMark = "/run/yesnas-boot/installed"

func medium() (string, error) {
	for _, d := range []string{"/run/live/usb", "/run/live/medium"} {
		if _, err := os.Stat(d + "/live/filesystem.squashfs"); err == nil {
			return d, nil
		}
	}
	return "", errors.New("Boot USB not found. Plug it in and try again.")
}

func writeSync(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

// runMode writes the run mode to the boot USB stick, effective at the next boot.
func runMode(ctx context.Context, mode string) (err error) {
	if mode != "memory" && mode != "usb" {
		return errors.New("Unknown run mode")
	}
	dir, err := medium()
	if err != nil {
		return err
	}
	out, _ := exec.CommandContext(ctx, "findmnt", "-no", "FSTYPE", "--mountpoint", dir).Output()
	if strings.TrimSpace(string(out)) != "vfat" {
		return errors.New("The boot USB can't be written. Plug it in and try again.")
	}
	if err := run(ctx, "mount", "-o", "remount,rw", dir); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, run(context.WithoutCancel(ctx), "mount", "-o", "remount,ro", dir)) }()
	return writeSync(filepath.Join(dir, bootMenu), []byte("set default="+bootDefault[mode]+"\n"))
}

// accountFile records what the account running the program should be called, and account.sh renames it accordingly at boot.
const accountFile = "/etc/yesnas/account"

// nameAccount gives the system account that runs the program the same name as the administrator; if the name is not suitable for a system account, it does not rename.
func nameAccount(name string) error {
	if _, err := os.Stat(persistTool); err != nil {
		return errors.New("Only the USB system can rename its account")
	}
	name = strings.ToLower(name)
	if !accountName.MatchString(name) {
		return errors.New("This name can't be used for a system account")
	}
	return writeSync(accountFile, []byte(name+"\n"))
}

// part is the device name of the n-th partition of a drive, such as sda1, nvme0n1p1.
func part(disk string, n int) string {
	if c := disk[len(disk)-1]; c >= '0' && c <= '9' {
		return fmt.Sprintf("/dev/%sp%d", disk, n)
	}
	return fmt.Sprintf("/dev/%s%d", disk, n)
}

// waitPart waits for the kernel to recognize the new partition.
func waitPart(ctx context.Context, dev string) error {
	for range 20 {
		settle(ctx)
		if _, err := os.Stat(dev); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("The partitions weren't created. Restart and try again.")
}

func sfdisk(ctx context.Context, script string, args ...string) error {
	cmd := exec.CommandContext(ctx, "sfdisk", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return fmt.Errorf("sfdisk: %s", lines[len(lines)-1])
	}
	return nil
}

// install wipes an internal drive and installs the system: boot partition, system partition, and the rest is a storage pool holding the account, settings and data.
// The partitions are the same as on a USB stick, so the boot process and later upgrades are the same as on a USB-stick system.
func (m *Manager) install(ctx context.Context, tree []block, disk, name string) error {
	return m.installOn(ctx, tree, disk, name, false, true)
}

// bootDrive makes an internal drive the boot drive of a system already saved on a pool, so it starts without the USB stick.
// The saved system stays where it is; rest makes a storage pool in the space left on the drive.
func (m *Manager) bootDrive(ctx context.Context, tree []block, disk, name string, rest bool) error {
	return m.installOn(ctx, tree, disk, name, true, rest)
}

// installOn does both: kept means the system is already saved on a pool and the new drive only boots it; otherwise the changes since this boot are saved to the new pool on the drive.
func (m *Manager) installOn(ctx context.Context, tree []block, disk, name string, kept, rest bool) (err error) {
	_ = os.Remove(ProgressFile)
	defer func() {
		if err == nil { // the next start is from the drive, not the USB stick; see sameBoot in internal/admin
			_ = os.MkdirAll(filepath.Dir(InstalledMark), 0o700)
			_ = os.WriteFile(InstalledMark, nil, 0o600)
		}
	}()
	if _, err := os.Stat(persistTool); err != nil {
		return errors.New("Only the USB system can be installed to a drive")
	}
	if !kept && storage.KeptPool() != "" {
		return errors.New("The system is already saved on a pool")
	}
	if kept && storage.KeptPool() == "" {
		return errors.New("The system isn't saved on a pool yet")
	}
	if rest {
		if err := checkName(name, "btrfs"); err != nil {
			return err
		}
	}
	at := slices.IndexFunc(tree, func(b block) bool { return b.Kname == disk })
	if at < 0 {
		return errors.New("The selected drive wasn't found. Refresh and try again.")
	}
	d := tree[at]
	// the drive holding the pool the system is saved on: that pool gives up space at the end of the drive for the system
	room := false
	if kept && !d.Installable(tree) {
		if _, err := keptOn(tree, d); err == nil {
			room, rest = true, false
		}
	}
	if _, _, yesnas := Installed(d); yesnas && !room && !d.Installable(tree) {
		// a drive with YesNAS installed often has its storage pool mounted; formatting it for a fresh install unmounts that first
		if tree, err = unmountPools(ctx, tree, d); err != nil {
			return err
		}
		d = tree[slices.IndexFunc(tree, func(b block) bool { return b.Kname == disk })]
	}
	if !room && !d.Installable(tree) && d.IdleArray(tree) != "" {
		// left over from an array nothing uses, often one whose other drives are missing: stop it so the drive can be erased
		if tree, err = dropArray(ctx, d); err != nil {
			return err
		}
		d = tree[slices.IndexFunc(tree, func(b block) bool { return b.Kname == disk })]
	}
	if !room && !d.Installable(tree) {
		return errors.New("This drive is in use or too small for the system")
	}
	others := slices.DeleteFunc(slices.Clone(tree), func(b block) bool { return b.Kname == disk })
	if rest {
		if err := taken(others, name, ""); err != nil {
			return err
		}
	}
	src, err := medium()
	if err != nil {
		return err
	}
	efi := src + "/live/BOOTX64.EFI"
	if _, err := os.Stat(efi); err != nil {
		return errors.New("The boot USB is missing its boot file. Write it again.")
	}
	efiDev, sysDev := part(disk, 1), part(disk, 2)
	if room {
		if efiDev, sysDev, err = makeRoom(ctx, tree, d); err != nil {
			return err
		}
	} else if err := partition(ctx, d, rest); err != nil {
		return err
	}
	if err := run(ctx, "mkfs.fat", "-F", "32", "-n", "EFI", efiDev); err != nil {
		return err
	}
	if err := run(ctx, "mkfs.fat", "-F", "32", "-n", "YesNAS", sysDev); err != nil {
		return err
	}
	id := ""
	if rest {
		if id, err = m.poolOn(ctx, part(disk, 3), name); err != nil {
			return err
		}
	}

	tmp, err := os.MkdirTemp("/run", "yesnas-install-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	mounted := func(dev string, do func() error) error {
		if err := run(ctx, "mount", dev, tmp); err != nil {
			return err
		}
		return errors.Join(do(), run(context.WithoutCancel(ctx), "umount", tmp))
	}
	boot, err := pinnedBoot(ctx, efi, sysDev)
	if err != nil {
		return err
	}
	defer os.Remove(boot)
	if err := mounted(efiDev, func() error {
		if err := os.MkdirAll(tmp+"/EFI/BOOT", 0o755); err != nil {
			return err
		}
		return copyFiles(map[string]string{boot: tmp + "/EFI/BOOT/BOOTX64.EFI"}, nil)
	}); err != nil {
		return err
	}
	defer func() {
		if err == nil {
			bootFirst(context.WithoutCancel(ctx), efiDev)
		}
	}()
	return mounted(sysDev, func() error {
		if err := os.Mkdir(tmp+"/live", 0o755); err != nil {
			return err
		}
		files := map[string]string{}
		list, err := os.ReadDir(src + "/live")
		if err != nil {
			return err
		}
		for _, f := range list {
			if f.Type().IsRegular() {
				files[src+"/live/"+f.Name()] = tmp + "/live/" + f.Name()
			}
		}
		if err := copyFiles(files, report); err != nil {
			return err
		}
		if err := writeSync(filepath.Join(tmp, bootMenu), []byte("set default="+bootDefault["disk"]+"\n")); err != nil {
			return err
		}
		// the settings go in this drive's own config.ini; the one on the USB stick is left alone
		if kept {
			return persist(ctx, "--boot-config", tmp+"/config.ini")
		}
		return persist(ctx, id, "--config", tmp+"/config.ini")
	})
}

// partition wipes drive d and makes its boot and system partitions, and with rest a partition for a pool in the space left.
func partition(ctx context.Context, d block, rest bool) error {
	if err := wipeWhole(ctx, d); err != nil {
		return err
	}
	system := 4096
	if d.Size < 32e9 {
		system = 2048
	}
	script := fmt.Sprintf("label: gpt\nsize=64MiB, type=C12A7328-F81F-11D2-BA4B-00A0C93EC93B, name=EFI\nsize=%dMiB, type=EBD0A0A2-B9E5-4433-87C0-68B6B72699C7, name=YesNAS\n", system)
	parts := 2
	if rest {
		script += "type=0FC63DAF-8483-4772-8E79-3D69D8477DE4, name=Pool\n"
		parts = 3
	}
	if err := sfdisk(ctx, script, "--wipe=always", "--wipe-partitions=always", "/dev/"+d.Kname); err != nil {
		return err
	}
	for n := 1; n <= parts; n++ {
		if err := waitPart(ctx, part(d.Kname, n)); err != nil {
			return err
		}
	}
	return nil
}

// Installed finds an earlier YesNAS install on a drive: its boot partition and its system partition, neither in use.
// The storage pool after them, with the saved system, accounts and files, is not looked at.
func Installed(d block) (efi, sys string, ok bool) {
	if d.Type != "disk" || d.Tran == "usb" {
		return "", "", false
	}
	for _, c := range d.Children {
		if c.Fstype != "vfat" || slices.ContainsFunc(c.Mountpoints, func(m string) bool { return m != "" }) {
			continue
		}
		switch c.Label {
		case "EFI":
			efi = "/dev/" + c.Kname
		case "YesNAS":
			sys = "/dev/" + c.Kname
		}
	}
	return efi, sys, efi != "" && sys != ""
}

// unmountPools unmounts the storage pools on a drive, but not the one the system is saved on; it returns the drives read again.
// dropArray stops the arrays on a drive (nothing uses them) and wipes the drive's array membership, then reads the drives again.
func dropArray(ctx context.Context, d block) ([]block, error) {
	for _, md := range d.IdleArrays() {
		if err := run(ctx, "mdadm", "--stop", "/dev/"+md); err != nil {
			return nil, err
		}
	}
	var nodes []block
	var walk func(b block)
	walk = func(b block) {
		if b.Type == "part" {
			nodes = append(nodes, b)
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(d)
	if err := wipe(ctx, d, nodes...); err != nil {
		return nil, err
	}
	settle(ctx)
	return storage.ReadBlocks(ctx)
}

func unmountPools(ctx context.Context, tree []block, d block) ([]block, error) {
	seen := map[string]bool{}
	var walk func(b block) error
	walk = func(b block) error {
		if b.Fstype == "btrfs" && b.UUID != "" && !seen[b.UUID] {
			seen[b.UUID] = true
			if b.UUID == storage.KeptPool() {
				return errors.New("The system is saved on a storage pool on this drive, so it can't be formatted")
			}
			t, err := find(tree, b.UUID)
			if err != nil {
				return err
			}
			if len(t.mounts) > 0 {
				if err := unmount(ctx, t); err != nil {
					return err
				}
			}
		}
		for _, c := range b.Children {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(d); err != nil {
		return nil, err
	}
	return storage.ReadBlocks(ctx)
}

// updateSystem replaces the system on a drive with YesNAS installed by the one on this USB stick.
// Its settings, the saved system and the storage pool stay as they are: only the boot file and the system files change.
func updateSystem(ctx context.Context, tree []block, disk string) (err error) {
	at := slices.IndexFunc(tree, func(b block) bool { return b.Kname == disk })
	if at < 0 {
		return errors.New("The selected drive wasn't found. Refresh and try again.")
	}
	efiPart, sysPart, ok := Installed(tree[at])
	if !ok {
		return errors.New("This drive doesn't have YesNAS installed")
	}
	src, err := medium()
	if err != nil {
		return err
	}
	efi := src + "/live/BOOTX64.EFI"
	if _, err := os.Stat(efi); err != nil {
		return errors.New("The boot USB is missing its boot file. Write it again.")
	}
	_ = os.Remove(ProgressFile)
	tmp, err := os.MkdirTemp("/run", "yesnas-install-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	mounted := func(dev string, do func() error) error {
		if err := run(ctx, "mount", dev, tmp); err != nil {
			return err
		}
		return errors.Join(do(), run(context.WithoutCancel(ctx), "umount", tmp))
	}
	// each file is written next to the old one first and swapped in after, so a failure leaves the old system working
	swap := func(files map[string]string, step func(float64)) error {
		staged := map[string]string{}
		for from, to := range files {
			staged[from] = to + ".new"
		}
		if err := copyFiles(staged, step); err != nil {
			for _, to := range staged {
				_ = os.Remove(to)
			}
			return err
		}
		for _, to := range files {
			if err := os.Rename(to+".new", to); err != nil {
				return err
			}
		}
		return nil
	}
	if err := mounted(sysPart, func() error {
		if err := os.MkdirAll(tmp+"/live", 0o755); err != nil {
			return err
		}
		list, err := os.ReadDir(src + "/live")
		if err != nil {
			return err
		}
		files := map[string]string{}
		for _, f := range list {
			if f.Type().IsRegular() {
				files[src+"/live/"+f.Name()] = tmp + "/live/" + f.Name()
			}
		}
		return swap(files, report)
	}); err != nil {
		return err
	}
	boot, err := pinnedBoot(ctx, efi, sysPart)
	if err != nil {
		return err
	}
	defer os.Remove(boot)
	if err := mounted(efiPart, func() error {
		if err := os.MkdirAll(tmp+"/EFI/BOOT", 0o755); err != nil {
			return err
		}
		return swap(map[string]string{boot: tmp + "/EFI/BOOT/BOOTX64.EFI"}, nil)
	}); err != nil {
		return err
	}
	bootFirst(context.WithoutCancel(ctx), efiPart)
	// the next start is from the drive, not the USB stick; see sameBoot in internal/admin
	_ = os.MkdirAll(filepath.Dir(InstalledMark), 0o700)
	return os.WriteFile(InstalledMark, nil, 0o600)
}

// erase wipes a drive that is not in use, whether or not it has a storage pool; confirmed in the wizard.
func erase(ctx context.Context, tree []block, disk string) error {
	at := slices.IndexFunc(tree, func(b block) bool { return b.Kname == disk })
	if at < 0 {
		return errors.New("The selected drive wasn't found. Refresh and try again.")
	}
	if storage.KeptPool() != "" || !tree[at].Unused(tree) {
		return errors.New("This drive is in use and can't be erased")
	}
	return wipeWhole(ctx, tree[at])
}

// wipeWhole wipes a whole drive and waits for the system to recognize that it is empty.
func wipeWhole(ctx context.Context, d block) error {
	// an extended partition is only 1 KB and has no content
	parts := slices.DeleteFunc(slices.Clone(d.Children), func(b block) bool { return b.Size < 1<<20 })
	if err := wipe(ctx, d, parts...); err != nil {
		return err
	}
	_ = run(ctx, "blockdev", "--rereadpt", "/dev/"+d.Kname)
	refresh(ctx, "/dev/"+d.Kname)
	return nil
}

// poolOn creates a Btrfs storage pool on a partition and mounts it.
func (m *Manager) poolOn(ctx context.Context, dev, name string) (string, error) {
	id, err := newUUID()
	if err != nil {
		return "", err
	}
	if err := run(ctx, "wipefs", "--all", dev); err != nil {
		return "", err
	}
	cmd := spec{name: name, level: "Single drive", fs: "btrfs"}.mkfs(id, dev)
	if err := run(ctx, cmd[0], cmd[1:]...); err != nil {
		return "", err
	}
	refresh(ctx, dev)
	dir, err := m.mount(ctx, &target{uuid: id, label: name, fs: "btrfs"})
	if err != nil {
		return "", err
	}
	trimLater(ctx, dir)
	m.made = id
	return id, os.Chown(dir, m.UID, m.GID)
}

// stick makes the boot USB stick's unused space into a storage pool.
func (m *Manager) stick(ctx context.Context, tree []block, name string) error {
	if err := errors.Join(checkName(name, "btrfs"), taken(tree, name, "")); err != nil {
		return err
	}
	d, ok := storage.BootDisk(tree)
	if !ok || d.Spare() == 0 {
		return errors.New("The USB drive doesn't have enough free space")
	}
	n := len(d.Children) + 1
	// the USB stick is in use, so the kernel will not reread the whole partition table; just make it recognize the newly added one
	if err := sfdisk(ctx, ",,L\n", "--append", "--no-reread", "--force", "/dev/"+d.Kname); err != nil {
		return err
	}
	_ = run(ctx, "partx", "--add", "--nr", fmt.Sprint(n), "/dev/"+d.Kname)
	dev := part(d.Kname, n)
	if err := waitPart(ctx, dev); err != nil {
		return err
	}
	_, err := m.poolOn(ctx, dev, name)
	return err
}

// report writes progress for the web page to see.
func report(pct float64) {
	_ = os.WriteFile(ProgressFile, fmt.Appendf(nil, "%.0f", pct), 0o644)
}

// copyFiles copies files and writes them to disk; step receives the overall percentage, and may be nil.
func copyFiles(files map[string]string, step func(float64)) error {
	var total, done int64
	for from := range files {
		i, err := os.Stat(from)
		if err != nil {
			return err
		}
		total += i.Size()
	}
	one := func(from, to string) (err error) {
		in, err := os.Open(from)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(to)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, out.Close()) }()
		for {
			n, err := io.CopyN(out, in, 16<<20)
			done += n
			if err != nil && err != io.EOF {
				return err
			}
			// write each piece to disk, so progress is real
			if e := out.Sync(); e != nil {
				return e
			}
			if step != nil && total > 0 {
				step(float64(done) * 100 / float64(total))
			}
			if err == io.EOF {
				return nil
			}
		}
	}
	for from, to := range files {
		if err := one(from, to); err != nil {
			return err
		}
	}
	return nil
}
