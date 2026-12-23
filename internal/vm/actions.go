package vm

// Power on/off, modify and delete.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/vmhost"
)

// Running says whether any VM is being prepared or is on, paused included.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.list, func(v VM) bool {
		state := s.at(v.ID).with(v).State
		return state != "stopped" && state != "failed"
	})
}

func (s *Service) find(id string) (VM, now, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.list, func(v VM) bool { return v.ID == id }); i >= 0 {
		return s.list[i], s.at(id).with(s.list[i]), nil
	}
	return VM{}, now{}, errors.New("VM not found")
}

// hold registers an operation in progress, only one at a time per VM; the returned function ends it.
func (s *Service) hold(id, state string, most time.Duration) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.at(id)
	if n.busy != "" && time.Now().Before(n.until) {
		return nil, errors.New("Another operation is in progress. Wait a moment.")
	}
	n.busy, n.until, n.State = state, time.Now().Add(most), state
	if state == "starting" {
		n.freed = false
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		n.busy = ""
	}, nil
}

func (s *Service) act(ctx context.Context, id, action string, b []byte) (err error) {
	v, n, err := s.find(id)
	if err != nil {
		return err
	}
	var q struct {
		On   bool   `json:"on"`
		Name string `json:"name"`
		Snap string `json:"snap"`
		Dev  string `json:"dev"`
		Path string `json:"path"`
		Size int    `json:"size"`
		Net  string `json:"net"`
		IP   string `json:"ip"`
		RO   bool   `json:"readonly"`
	}
	if len(b) > 0 && json.Unmarshal(b, &q) != nil {
		return errors.New("Invalid request")
	}
	defer func() {
		if err == nil {
			if level, msg := actNote(v, action, q.On, q.Path, q.Dev, q.Snap, strings.TrimSpace(q.IP)); msg != "" {
				s.rec.Record(level, source, msg)
			}
		}
	}()
	socket := s.run(id, "qmp")
	simple := func(cmds ...string) error {
		return qmp(ctx, socket, func(do func(string, any, any) error) error {
			for _, c := range cmds {
				if err := do(c, nil, nil); err != nil {
					return err
				}
			}
			return nil
		})
	}
	on := n.State == "running" || n.State == "paused"
	if v.Image != "" && action != "remove" && action != "retry" {
		return errors.New("The operating system isn't ready yet")
	}
	switch action {
	case "disk-add", "disk-remove", "nic-add", "nic-remove", "folder-add", "folder-remove":
		if v.live() && !(v.Kind == "windows" && strings.HasPrefix(action, "folder")) {
			return errLive
		}
	}
	switch action {
	case "retry":
		s.mu.Lock()
		defer s.mu.Unlock()
		if v.Image != "" {
			s.prepare(v)
		}
		return nil
	case "start":
		if on {
			return nil
		}
		return s.start(ctx, v, "")
	case "stop":
		if !on {
			return errOff
		}
		if _, err := s.hold(id, "stopping", 2*time.Minute); err != nil {
			return err
		}
		return simple("cont", "system_powerdown")
	case "kill":
		return s.kill(ctx, v)
	case "pause":
		return simple("stop")
	case "resume":
		return simple("cont")
	case "restart":
		if n.Pending { // restart for changed hardware to take effect
			if free := memFree() + int(n.Mem>>20); free < v.RAM+300 { // so it can still start after shutting down
				return fmt.Errorf("Not enough memory: needs %.1f GB, %.1f GB available after shutdown", float64(v.RAM)/1024, float64(free)/1024)
			}
			if err := s.kill(ctx, v); err != nil {
				return err
			}
			return s.start(ctx, v, "")
		}
		err := simple("cont", "system_reset")
		if err == nil {
			go s.press(v)
		}
		return err
	case "autostart":
		return s.edit(id, func(x *VM) { x.Auto = q.On })
	case "edit":
		return s.change(v, b)
	case "snapshot", "revert", "unsnap":
		return s.snaps(ctx, v, on, action, strings.TrimSpace(q.Name), q.Snap)
	case "attach":
		return s.attach(ctx, v, n, q.Dev)
	case "detach":
		return s.detach(ctx, v, n, q.Dev)
	case "remove":
		return s.remove(ctx, v, n)
	case "iso":
		return s.insert(ctx, v, on, q.Path)
	case "cd-first":
		return s.order(ctx, v, on, q.On)
	case "disk-add":
		return s.addDisk(ctx, v, q.Size, q.Path)
	case "disk-remove":
		return s.dropDisk(v, n, q.Dev)
	case "nic-add":
		return s.addNic(v, q.Net)
	case "nic-remove":
		return s.dropNic(ctx, v, n, q.Dev)
	case "ip":
		return s.fix(ctx, v, q.Dev, strings.TrimSpace(q.IP))
	case "folder-add":
		return s.addFolder(ctx, v, q.Path, q.RO)
	case "tools":
		if v.Kind != "windows" || n.State != "running" {
			return errors.New("Start the VM first")
		}
		return s.install(ctx, v)
	case "folder-remove":
		return s.dropFolder(ctx, v, q.Dev)
	}
	return errors.New("Unknown action")
}

func (s *Service) start(ctx context.Context, v VM, load string) error {
	if v.Tools && v.fromCD() { // must be installed again after reinstalling the system
		if err := s.edit(v.ID, func(x *VM) { x.Tools = false }); err != nil {
			return err
		}
	}
	done, err := s.hold(v.ID, "starting", 30*time.Second)
	if err != nil {
		return err
	}
	if err := s.launch(ctx, v, load); err != nil {
		done()
		return err
	}
	for range 40 {
		time.Sleep(250 * time.Millisecond)
		err := qmp(ctx, s.run(v.ID, "qmp"), func(do func(string, any, any) error) error { return nil })
		if err == nil {
			if load != "" {
				if err := s.load(ctx, v, load); err != nil {
					_ = s.kill(ctx, v)
					return err
				}
			}
			done()
			if load == "" {
				go s.press(v)
			}
			s.rec.Record(events.OK, source, v.Name+" started")
			return nil
		}
		if exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", unit(v.ID)).Run() != nil {
			break
		}
	}
	done()
	if w := why(ctx, v.ID); w != "" {
		return errors.New("Couldn't start: " + w)
	}
	return errors.New("Couldn't start")
}

// load returns, together with memory, to the snapshot created at power on.
func (s *Service) load(ctx context.Context, v VM, snap string) error {
	return qmp(ctx, s.run(v.ID, "qmp"), func(do func(string, any, any) error) error {
		if err := do("stop", nil, nil); err != nil {
			return err
		}
		if err := job(ctx, do, "snapshot-load", map[string]any{"tag": snap, "vmstate": "mem", "devices": v.nodes()}); err != nil {
			return err
		}
		return do("cont", nil, nil)
	})
}

// kill is like pulling the power plug.
func (s *Service) kill(ctx context.Context, v VM) error {
	_ = qmp(ctx, s.run(v.ID, "qmp"), func(do func(string, any, any) error) error { return do("quit", nil, nil) })
	for i := range 40 {
		c, err := net.Dial("unix", s.run(v.ID, "qmp"))
		if err != nil && exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", unit(v.ID)).Run() != nil {
			s.mu.Lock()
			s.at(v.ID).busy = ""
			s.mu.Unlock()
			return nil
		}
		if err == nil {
			_ = c.Close()
		}
		if i == 20 {
			_ = exec.CommandContext(ctx, "systemctl", "--user", "kill", "--signal=KILL", unit(v.ID)).Run()
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("Couldn't shut it down. Try again.")
}

// change changes the name and hardware; when running, hardware takes effect at the next start.
func (s *Service) change(v VM, b []byte) error {
	var q spec
	if json.Unmarshal(b, &q) != nil {
		return errors.New("Invalid request")
	}
	if err := s.check(&q, v.ID); err != nil {
		return err
	}
	if v.live() && (q.CPU != v.CPU || q.RAM != v.RAM || q.Net != v.Net) {
		return errLive
	}
	return s.edit(v.ID, func(x *VM) { x.Name, x.CPU, x.RAM, x.Net = q.Name, q.CPU, q.RAM, q.Net })
}

func (s *Service) remove(ctx context.Context, v VM, n now) error {
	if n.State != "stopped" && v.Image == "" {
		return errors.New("Shut down the VM first")
	}
	s.mu.Lock()
	if stop := s.cancel[v.ID]; stop != nil {
		stop()
	}
	err := s.save(slices.DeleteFunc(slices.Clone(s.list), func(x VM) bool { return x.ID == v.ID }))
	if err == nil {
		delete(s.live, v.ID)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.wipe(v)
	if v.connected() {
		if err := s.vols.Grant(ctx, 0, ""); err != nil {
			slog.Error("drop vm shares", "err", err)
		}
	}
	if len(v.pci()) > 0 {
		_ = ask(ctx, "release", vmhost.Request{ID: v.ID, Dev: v.pci()}, &vmhost.Reply{})
	}
	for _, id := range append([]string{v.ID}, v.nicIDs()...) {
		_ = ask(ctx, "remove", vmhost.Request{ID: id}, &vmhost.Reply{})
	}
	s.rec.Record(events.Warn, source, "Deleted VM "+v.Name)
	return nil
}

// actNote is the log entry for an action that has none of its own; empty when the action records itself or is not worth one.
func actNote(v VM, action string, on bool, path, dev, snap, ip string) (events.Level, string) {
	switch action {
	case "stop":
		return events.Info, fmt.Sprintf("Asked %s to shut down", v.Name)
	case "kill":
		return events.Warn, fmt.Sprintf("Forced %s to power off", v.Name)
	case "pause":
		return events.Info, fmt.Sprintf("Paused %s", v.Name)
	case "resume":
		return events.Info, fmt.Sprintf("Resumed %s", v.Name)
	case "restart":
		return events.Info, fmt.Sprintf("Restarted %s", v.Name)
	case "autostart":
		if on {
			return events.Info, fmt.Sprintf("%s: turned on start with the NAS", v.Name)
		}
		return events.Info, fmt.Sprintf("%s: turned off start with the NAS", v.Name)
	case "edit":
		return events.Info, fmt.Sprintf("Changed the settings of %s", v.Name)
	case "unsnap":
		for _, x := range v.Snaps {
			if x.ID == snap {
				return events.Warn, fmt.Sprintf("%s: deleted snapshot \"%s\"", v.Name, x.Name)
			}
		}
		return events.Warn, fmt.Sprintf("%s: deleted a snapshot", v.Name)
	case "iso":
		if path == "" {
			return events.Info, fmt.Sprintf("%s: ejected the disc", v.Name)
		}
		return events.Info, fmt.Sprintf("%s: inserted %s", v.Name, filepath.Base(path))
	case "cd-first":
		if on {
			return events.Info, fmt.Sprintf("%s: starts from the disc first", v.Name)
		}
		return events.Info, fmt.Sprintf("%s: starts from the drive first", v.Name)
	case "nic-add":
		return events.Info, fmt.Sprintf("%s: added a network adapter", v.Name)
	case "nic-remove":
		return events.Info, fmt.Sprintf("%s: removed a network adapter", v.Name)
	case "ip":
		if ip == "" {
			return events.Info, fmt.Sprintf("%s: gets its IP address automatically", v.Name)
		}
		return events.Info, fmt.Sprintf("%s: set the IP address to %s", v.Name, ip)
	case "folder-remove":
		for _, f := range v.Folders {
			if f.ID == dev {
				return events.Info, fmt.Sprintf("%s: stopped sharing folder %s", v.Name, f.Path)
			}
		}
		return events.Info, fmt.Sprintf("%s: stopped sharing a folder", v.Name)
	}
	return events.Info, ""
}
