package vm

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"
)

// Run keeps one VM running: it starts QEMU, and when the guest restarts it starts QEMU afresh instead of restarting inside the same process.
// A restart inside the same QEMU sometimes left the UEFI firmware stuck on a black screen (seen with Windows Setup restarting), while a fresh start never did.
// args: number of inherited network card files (from 3), security chip state folder and socket (both empty without one), the event socket, then the QEMU command.
func Run(args []string) int {
	if len(args) < 5 {
		return 2
	}
	n, err := strconv.Atoi(args[0])
	if err != nil {
		return 2
	}
	tpmDir, tpmSock, events, qemu := args[1], args[2], args[3], args[4:]
	gap := filepath.Join(filepath.Dir(events), "restarting")
	defer os.Remove(gap)
	files := make([]*os.File, n)
	for i := range files {
		files[i] = os.NewFile(uintptr(3+i), "tap"+strconv.Itoa(i))
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	for {
		if tpmDir != "" {
			// --terminate: the chip exits with QEMU, so it is started again for each start
			if err := exec.Command("swtpm", "socket", "--tpm2", "--tpmstate", "dir="+tpmDir, "--ctrl", "type=unixio,path="+tpmSock, "--terminate", "--daemon").Run(); err != nil {
				os.Stderr.WriteString("swtpm: " + err.Error() + "\n")
				return 1
			}
		}
		_ = os.Remove(events)
		cmd := exec.Command(qemu[0], append(qemu[1:], "-action", "reboot=shutdown", "-qmp", "unix:"+events+",server=on,wait=off")...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = os.Stdin, os.Stdout, os.Stderr, files
		if err := cmd.Start(); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			return 1
		}
		var again atomic.Bool
		go func() { again.Store(restarted(events, gap)) }()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		var werr error
		for waiting := true; waiting; {
			select {
			case s := <-stop:
				_ = cmd.Process.Signal(s)
				again.Store(false)
				signal.Stop(stop) // a second signal ends this too
			case werr = <-done:
				waiting = false
			}
		}
		if code := exitCode(werr); code != 0 || !again.Load() {
			return code
		}
		_ = os.WriteFile(gap, nil, 0o600)  // the VM still counts as running until the next QEMU answers
		time.Sleep(200 * time.Millisecond) // the event reader saw the end of the connection
	}
}

// restarted follows QEMU's events until it exits, and reports whether it stopped because the guest (or YesNAS) asked to restart.
func restarted(socket, gap string) bool {
	var c net.Conn
	for range 100 {
		var err error
		if c, err = net.Dial("unix", socket); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if c == nil {
		return false
	}
	defer c.Close()
	in := json.NewDecoder(c)
	var hello struct{ QMP json.RawMessage }
	if in.Decode(&hello) != nil || json.NewEncoder(c).Encode(map[string]any{"execute": "qmp_capabilities"}) != nil {
		return false
	}
	_ = os.Remove(gap)
	reset := false
	for {
		var m struct {
			Event string
			Data  struct{ Reason string }
		}
		if err := in.Decode(&m); err != nil {
			return reset
		}
		if m.Event == "SHUTDOWN" {
			reset = m.Data.Reason == "guest-reset" || m.Data.Reason == "host-qmp-system-reset"
		}
	}
}

func exitCode(err error) int {
	var e *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &e):
		if e.ExitCode() < 0 {
			return 1
		}
		return e.ExitCode()
	default:
		return 1
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
