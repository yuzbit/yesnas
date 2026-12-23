package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"yesnas/internal/storage"
	"yesnas/internal/vmhost"
)

const (
	qemuBin   = "qemu-system-x86_64"
	ovmf      = "/usr/share/OVMF/"
	plainCode = ovmf + "OVMF_CODE_4M.fd"
	plainVars = ovmf + "OVMF_VARS_4M.fd"
	safeCode  = ovmf + "OVMF_CODE_4M.ms.fd" // supports secure boot, which Windows 11 checks at install
)

func unit(id string) string { return "yesnas-vm-" + id }

// run is where runtime sockets are, cleared after a reboot.
func (s *Service) run(id, name string) string { return filepath.Join(s.sockets, id, name) }

func (v VM) disk() string { return filepath.Join(v.Dir, "disk.qcow2") }

// vars are the motherboard settings; with no keys in it, system signatures are not checked.
func (v VM) vars() string {
	if v.Unsafe {
		return filepath.Join(v.Dir, "efi-open.qcow2")
	}
	return filepath.Join(v.Dir, "efi.qcow2")
}

// mem holds only the memory in snapshots. When a snapshot is created again after rollback, QEMU writes to disk for every block, so the largest block is used.
func (v VM) mem() string { return filepath.Join(v.Dir, "memory.qcow2") }

// nodes are the drives included in the snapshot taken at boot; with such a snapshot drives cannot be added or removed, so it is always the current ones.
func (v VM) nodes() []string {
	out := []string{"disk", "vars", "mem"}
	for _, d := range v.snapped(time.Now().UnixMilli()) {
		out = append(out, d.node())
	}
	return out
}

// tpm is put in the home directory: Ubuntu's AppArmor rules do not let swtpm use other places under /run/user.
func (s *Service) tpm(id string) string { return filepath.Join(s.state, id, "sock") }

func node(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *Service) args(v VM, tap bool, load string) []string {
	win := v.Kind == "windows"
	code, cpu, clock, disk, card := plainCode, "host", "utc", "virtio-blk-pci,drive=disk,bootindex=1", "virtio-net-pci"
	machine := "q35,accel=kvm"
	if !v.BIOS {
		machine += ",pflash0=code,pflash1=vars"
	}
	if (win || v.SATA) && !v.Virtio { // the Windows installer and systems from other VM software come with drivers for this hardware
		disk, card = "ide-hd,drive=disk,bus=ide.0,bootindex=1,rotation_rate=1", "e1000e"
	}
	if win {
		code, clock = safeCode, "localtime"
		cpu = "host,hv_relaxed,hv_vapic,hv_spinlocks=0x1fff,hv_vpindex,hv_runtime,hv_synic,hv_stimer,hv_time"
		machine += ",smm=on"
	}
	file := func(p string) map[string]any { return map[string]any{"driver": "file", "filename": p} }
	out := []string{qemuBin, "-name", unit(v.ID), "-nodefaults", "-no-user-config", "-display", "none",
		"-machine", machine, "-cpu", cpu, "-smp", fmt.Sprintf("%d,sockets=1,cores=%d", v.CPU, v.CPU), "-m", strconv.Itoa(v.RAM), "-rtc", "base=" + clock,
		"-blockdev", node(map[string]any{"node-name": "code", "driver": "raw", "read-only": true, "file": file(code)}),
		"-blockdev", node(map[string]any{"node-name": "vars", "driver": "qcow2", "file": file(v.vars())}),
		"-blockdev", node(map[string]any{"node-name": "disk", "driver": "qcow2", "discard": "unmap", "file": map[string]any{"driver": "file", "filename": v.disk(), "discard": "unmap"}}),
		"-blockdev", node(map[string]any{"node-name": "mem", "driver": "qcow2", "discard": "unmap", "file": map[string]any{"driver": "file", "filename": v.mem(), "discard": "unmap"}}),
	}
	// the integrated graphics must be at its original position for the driver to recognize it
	igd := func(a string) bool { return strings.HasSuffix(a, ":00:02.0") }
	for _, a := range v.pciFuncs() {
		if igd(a) {
			out = append(out, "-device", "vfio-pci,host="+a+",bus=pcie.0,addr=0x2")
		}
	}
	snd := ""
	if v.Sound {
		// nothing plays on the NAS itself; the web page gets it over VNC
		snd = ",audiodev=snd"
		out = append(out, "-audiodev", "none,id=snd")
	}
	out = append(out,
		"-device", disk,
		"-device", "VGA,vgamem_mb=32", "-vnc", "unix:"+s.run(v.ID, "vnc")+snd,
		"-device", "qemu-xhci,p2=15,p3=15", "-device", "usb-tablet", "-device", "usb-kbd",
		"-device", "virtio-rng-pci", "-device", "virtio-balloon-pci,id=balloon,free-page-reporting=on",
		"-device", card+",netdev=net,mac="+v.MAC+",romfile=",
		"-chardev", "socket,id=qmp,server=on,wait=off,path="+s.run(v.ID, "qmp"), "-mon", "chardev=qmp,mode=control",
		"-device", "virtio-serial-pci", "-chardev", "socket,id=agent,server=on,wait=off,path="+s.run(v.ID, "agent"), "-device", "virtserialport,chardev=agent,name=org.qemu.guest_agent.0",
		"-pidfile", s.run(v.ID, "pid"),
		"-sandbox", "on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny",
	)
	if v.Serial {
		out = append(out, "-chardev", "socket,id=tty,server=on,wait=off,path="+s.run(v.ID, "tty"), "-device", "virtconsole,chardev=tty")
	}
	if v.UART {
		// output is kept only as the last 64 KB in memory, not on disk
		out = append(out, "-chardev", "ringbuf,id=uart,size=65536", "-device", "isa-serial,chardev=uart")
	}
	for i, a := range v.pciFuncs() {
		if !igd(a) {
			out = append(out, "-device", fmt.Sprintf("pcie-root-port,id=pass%d,chassis=%d", i, i+1), "-device", fmt.Sprintf("vfio-pci,host=%s,bus=pass%d", a, i))
		}
	}
	fd := 3
	if tap {
		out = append(out, "-netdev", "tap,id=net,fd=3")
		fd++
	} else {
		out = append(out, "-netdev", "user,id=net")
	}
	cd := fmt.Sprintf("ide-cd,id=cd0,bus=ide.1,bootindex=%d", v.cdIndex())
	if _, err := os.Stat(v.ISO); v.ISO != "" && err == nil {
		cd += ",drive=cd"
		out = append(out, "-blockdev", node(map[string]any{"node-name": "cd", "driver": "raw", "read-only": true, "file": file(v.ISO)}))
	}
	out = append(out, "-device", cd)
	if _, err := os.Stat(v.Drivers); v.Virtio && v.Drivers != "" && err == nil { // Windows Setup loads the disk driver from it
		out = append(out, "-blockdev", node(map[string]any{"node-name": "drivers", "driver": "raw", "read-only": true, "file": file(v.Drivers)}),
			"-device", "ide-cd,id=cd1,bus=ide.2,drive=drivers")
	}
	if win {
		if !v.BIOS {
			out = append(out, "-global", "driver=cfi.pflash01,property=secure,value=on")
		}
		out = append(out, "-global", "ICH9-LPC.disable_s3=1",
			"-chardev", "socket,id=tpm,path="+s.tpm(v.ID), "-tpmdev", "emulator,id=tpm0,chardev=tpm", "-device", "tpm-crb,tpmdev=tpm0",
			"-blockdev", node(map[string]any{"node-name": "tools", "driver": "raw", "read-only": true, "file": file(s.run(v.ID, "tools.iso"))}),
			"-device", "usb-bot,id=toolsusb", "-device", "scsi-cd,id=tools,bus=toolsusb.0,lun=0,drive=tools")
	}
	out = append(out, v.extra(fd)...)
	if v.Sound {
		out = append(out, soundCard...)
	}
	if load != "" {
		out = append(out, "-S") // after starting, start loads the snapshot; -loadvm would look for memory in the EFI variables drive
	}
	return out
}

// launch starts the VM; it is in its own systemd unit, so a YesNAS restart or update does not affect it.
func (s *Service) launch(ctx context.Context, v VM, load string) error {
	if free := memFree(); free > 0 && free < v.RAM+300 {
		return fmt.Errorf("Not enough memory: needs %.1f GB, %.1f GB available now", float64(v.RAM)/1024, float64(free)/1024)
	}
	if _, err := os.Stat(v.disk()); err != nil {
		return errors.New("Couldn't find the virtual disk. The storage pool may not be mounted.")
	}
	for _, d := range v.Disks {
		if _, err := os.Stat(d.Path); err != nil {
			return fmt.Errorf("Couldn't find drive %s. You can remove it first.", d.Name)
		}
	}
	for _, f := range v.Folders {
		if _, err := os.Stat(f.Path); err != nil {
			return fmt.Errorf("Couldn't find shared folder %s. You can remove it first.", f.Path)
		}
	}
	if v.Kind == "linux" && (!v.Serial || !v.UART) && !v.live() {
		v.Serial, v.UART = true, true
		if err := s.edit(v.ID, func(x *VM) { x.Serial, x.UART = true, true }); err != nil {
			return err
		}
	}
	if !v.Sound && !v.live() {
		v.Sound = true
		if err := s.edit(v.ID, func(x *VM) { x.Sound = true }); err != nil {
			return err
		}
	}
	for _, id := range v.pci() {
		if err := vmhost.Unsafe(id); err != nil {
			return err
		}
	}
	// right after shutdown systemd is still finishing up; wait for it before starting again
	for range 50 {
		b, _ := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "ActiveState", "--value", unit(v.ID)).Output()
		if st := strings.TrimSpace(string(b)); st != "active" && st != "deactivating" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	var net vmhost.Reply
	s.hw.Lock()
	err := ask(ctx, "prepare", vmhost.Request{ID: v.ID, MAC: v.MAC, LAN: v.Net == "lan", IP: v.Fixed, Dev: v.pci()}, &net)
	s.hw.Unlock()
	taps := []string{net.Tap}
	for _, n := range v.Nics {
		if n.Net == "lan" && err == nil {
			var r vmhost.Reply
			err = ask(ctx, "prepare", vmhost.Request{ID: n.ID, MAC: n.MAC, LAN: true, IP: n.Fixed}, &r)
			taps = append(taps, r.Tap)
		}
	}
	if err != nil {
		return err
	}
	dir := s.run(v.ID, "")
	if err := errors.Join(os.RemoveAll(dir), os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "shape"), []byte(v.shape()), 0o600)); err != nil {
		return err
	}
	if v.Kind == "windows" {
		// the account and inbox exist before Windows boots, so the disc it reads already lets the tools connect
		if err := s.account(ctx, v); err != nil {
			slog.Warn("vm share", "vm", v.ID, "err", err)
		}
		if err := errors.Join(s.burn(v), s.post(v)); err != nil {
			return err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// first open the network cards, and for passthrough wait until the system allows locking memory, then switch to the runner (Run), which starts the security chip and QEMU
	script := `n=3; for t in $1; do eval "exec $n<>$t" || exit 1; n=$((n+1)); done; n=0; while [ "$2" != 0 ] && [ "$(ulimit -l)" != unlimited ] && [ "$(ulimit -l)" -lt "$2" ]; do n=$((n+1)); [ $n -lt 100 ] || exit 1; sleep .1; done; shift 2; exec "$@"`
	tpm, lock := "", 0
	if len(v.pci()) > 0 {
		lock = v.RAM + 1024
	}
	if v.Kind == "windows" {
		tpm = filepath.Join(s.state, v.ID)
		if err := os.MkdirAll(tpm, 0o700); err != nil {
			return err
		}
	}
	nics, tpmSock := strings.Fields(strings.Join(taps, " ")), ""
	if tpm != "" {
		tpmSock = s.tpm(v.ID)
	}
	_ = exec.CommandContext(ctx, "systemctl", "--user", "reset-failed", unit(v.ID)).Run()
	// Type=exec: return only once the process has really started, otherwise systemd would revert the memory limits lifted afterwards
	cmd := append([]string{"--user", "--quiet", "--collect", "--expand-environment=no", "--service-type=exec", "--unit=" + unit(v.ID), "--description=YesNAS VM " + v.ID,
		"--property=TimeoutStopSec=90", "--property=KillMode=mixed", "--property=ExecStop=" + exe + " vm-down " + s.run(v.ID, "qmp"),
		"--", "/bin/sh", "-c", script, "sh", strings.Join(nics, " "), strconv.Itoa(lock << 10),
		exe, "vm-run", strconv.Itoa(len(nics)), tpm, tpmSock, s.run(v.ID, "events")}, s.args(v, net.Tap != "", load)...)
	if b, err := exec.CommandContext(ctx, "systemd-run", cmd...).CombinedOutput(); err != nil {
		slog.Error("start vm", "err", err, "out", string(b))
		return errors.New("Couldn't start")
	}
	if lock == 0 {
		return nil
	}
	b, _ := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "MainPID", "--value", unit(v.ID)).Output()
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if err := ask(ctx, "unlock", vmhost.Request{ID: v.ID, PID: pid, Lock: lock}, &vmhost.Reply{}); err != nil {
		_ = exec.CommandContext(ctx, "systemctl", "--user", "kill", "--signal=KILL", unit(v.ID)).Run()
		return err
	}
	return nil
}

// why finds the reason QEMU exited in the log.
func why(ctx context.Context, id string) string {
	b, _ := exec.CommandContext(ctx, "journalctl", "--user", "-u", unit(id), "-n", "20", "-o", "cat", "--no-pager").Output()
	out := ""
	for l := range strings.Lines(string(b)) {
		for _, p := range []string{qemuBin, "swtpm"} {
			if msg, ok := strings.CutPrefix(l, p+": "); ok {
				out = strings.TrimSpace(msg)
			}
		}
	}
	return out
}

func img(ctx context.Context, args ...string) error {
	b, err := exec.CommandContext(ctx, "qemu-img", args...).CombinedOutput()
	if err != nil {
		slog.Error("qemu-img", "args", args, "out", string(b))
		return errors.New("Virtual disk operation failed: " + strings.TrimPrefix(strings.TrimSpace(string(b)), "qemu-img: "))
	}
	return nil
}

// makeDisk creates a disk; copy-on-write is turned off, otherwise it gets slower with use on Btrfs.
func makeDisk(ctx context.Context, v VM) error {
	if err := os.MkdirAll(v.Dir, 0o700); err != nil {
		return err
	}
	_ = exec.CommandContext(ctx, "chattr", "+C", v.Dir).Run() // other file systems do not need it
	if err := img(ctx, "convert", "-f", "raw", "-O", "qcow2", plainVars, v.vars()); err != nil {
		return err
	}
	if err := img(ctx, "create", "-q", "-f", "qcow2", "-o", "cluster_size=2M", v.mem(), "2M"); err != nil {
		return err
	}
	return img(ctx, "create", "-q", "-f", "qcow2", v.disk(), strconv.Itoa(v.Disk)+"G")
}

// cdIndex is the disc's boot order; the system drive is 1.
func (v VM) cdIndex() int {
	if v.CDFirst {
		return 0
	}
	return 2
}

func ask(ctx context.Context, action string, r vmhost.Request, out *vmhost.Reply) error {
	b, _ := json.Marshal(r)
	return storage.AskHelper(ctx, "vm/"+action, b, out)
}

// the unit of meminfo is MB.
func meminfo(key string) int {
	b, _ := os.ReadFile("/proc/meminfo")
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) > 1 && f[0] == key+":" {
			n, _ := strconv.Atoi(f[1])
			return n / 1024
		}
	}
	return 0
}

func memFree() int { return meminfo("MemAvailable") }
