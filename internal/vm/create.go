package vm

// Create a VM: check parameters, download the system, prepare the disk.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
	"yesnas/internal/events"
	"yesnas/internal/sharing"
)

type spec struct {
	Name  string `json:"name"`
	Image string `json:"image"` // automatically downloaded system, or use an ISO
	ISO   string `json:"iso"`
	File  string `json:"file"` // imported VM file
	Kind  string `json:"kind"`
	CPU   int    `json:"vcpu"`
	RAM   int    `json:"ram"`
	Disk  int    `json:"disk"`
	Net   string `json:"net"`
	Place string `json:"place"` // folder to store the VM
	Auto  bool   `json:"autostart"`
	Start bool   `json:"start"`
}

func (s *Service) check(q *spec, id string) error {
	q.Name = strings.TrimSpace(q.Name)
	s.mu.Lock()
	taken := slices.ContainsFunc(s.list, func(v VM) bool { return v.ID != id && v.Name == q.Name })
	s.mu.Unlock()
	switch {
	case q.Name == "" || len(q.Name) > 60 || strings.ContainsAny(q.Name, "/\\:*?\"<>|%#;\x00\n\r") || strings.HasPrefix(q.Name, "."):
		return errors.New("Invalid name")
	case taken:
		return errors.New("A VM with this name already exists")
	case q.CPU < 1 || q.CPU > runtime.NumCPU():
		return errors.New("Invalid number of CPU cores")
	case q.RAM < 512 || q.RAM > meminfo("MemTotal"):
		return errors.New("The memory exceeds this NAS's total memory")
	case q.Net != "nat" && q.Net != "lan":
		return errors.New("Invalid network type")
	}
	return nil
}

func (s *Service) create(ctx context.Context, b []byte) error {
	var q spec
	if json.Unmarshal(b, &q) != nil {
		return errors.New("Invalid request")
	}
	if s.setup(ctx) != "" {
		return errors.New("The virtualization components aren't installed yet")
	}
	if err := s.check(&q, ""); err != nil {
		return err
	}
	if q.Disk < 4 || q.Disk > 4096 {
		return errors.New("Disk size must be 4–4096 GB")
	}
	place, err := s.place(q.Place)
	if err != nil {
		return err
	}
	id := newID()
	v := VM{ID: id, Name: q.Name, Kind: "linux", CPU: q.CPU, RAM: q.RAM, Disk: q.Disk, Net: q.Net, Auto: q.Auto, Start: q.Start,
		MAC: newMAC(), Dir: filepath.Join(place, q.Name+"-"+id)}
	if i := slices.IndexFunc(Images, func(x Image) bool { return x.ID == q.Image }); i >= 0 {
		v.OS, v.Image = Images[i].Name, q.Image
	} else if q.File != "" {
		p, err := s.checkImport(q.File)
		if err != nil {
			return err
		}
		name, _, _ := strings.Cut(filepath.Base(p), ".")
		v.Import, v.Image, v.OS, v.SATA = p, importing, name, foreign(filepath.Base(p))
		if q.Kind == "windows" {
			v.Kind = q.Kind
		}
	} else {
		p, err := s.checkISO(q.ISO)
		if err != nil {
			return err
		}
		v.ISO, v.OS = p, strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		if q.Kind == "windows" {
			v.Kind = q.Kind
		}
	}
	v.Unsafe = v.Kind == "windows"
	s.mu.Lock()
	fast := s.defaults.Virtio
	s.mu.Unlock()
	if fast && v.Kind == "windows" && v.ISO != "" {
		v.Virtio, v.Image = true, drivers // the driver disc downloads first, then the VM starts as usual
	}
	if err := makeDisk(ctx, v); err != nil {
		s.wipe(v)
		return err
	}
	s.mu.Lock()
	err = s.save(append(slices.Clone(s.list), v))
	if err == nil && v.Image != "" {
		s.prepare(v)
	}
	s.mu.Unlock()
	if err != nil {
		s.wipe(v)
		return err
	}
	s.rec.Record(events.Info, source, "Created VM "+v.Name)
	if v.Image == "" && v.Start {
		return s.act(context.WithoutCancel(ctx), id, "start", nil)
	}
	return nil
}

// place checks the folder to store the VM; creates the default one if missing.
func (s *Service) place(p string) (string, error) {
	p = filepath.Clean(p)
	if slices.ContainsFunc(s.places(), func(v sharing.Volume) bool { return p == vmsIn(v.Path) }) {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return "", err
		}
	}
	p, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", errors.New("Couldn't find the storage location folder")
	}
	v, ok := volume(s.vols.Volumes(), p)
	switch i, err := os.Stat(p); {
	case !ok:
		return "", errors.New("The location must be in a storage pool or a shared location on the system drive")
	case err != nil || !i.IsDir():
		return "", errors.New("The location must be a folder")
	case unix.Access(p, unix.W_OK|unix.X_OK) != nil:
		return "", errors.New("No permission to write to this folder")
	case v.Free < 5<<30:
		return "", errors.New("Not enough space at this location")
	}
	if s.owned(p+"/") != nil {
		return "", errors.New("Can't be inside another VM's folder")
	}
	return p, nil
}

// volume finds the storage volume p is on.
func volume(vols []sharing.Volume, p string) (out sharing.Volume, ok bool) {
	for _, v := range vols {
		if strings.HasPrefix(p+"/", strings.TrimSuffix(v.Path, "/")+"/") && len(v.Path) > len(out.Path) {
			out, ok = v, true
		}
	}
	return out, ok
}

// save needs mu first.
func (s *Service) save(next []VM) error {
	if err := s.store.Save(context.WithoutCancel(s.ctx), key, next); err != nil {
		return err
	}
	s.list = next
	return nil
}

func (s *Service) edit(id string, fn func(*VM)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.list)
	i := slices.IndexFunc(next, func(v VM) bool { return v.ID == id })
	if i < 0 {
		return errors.New("VM not found")
	}
	next[i].Snaps = slices.Clone(next[i].Snaps)
	fn(&next[i])
	return s.save(next)
}

// prepare downloads the system in the background, or imports the VM file; after a YesNAS restart the download continues, but an import starts over. mu is needed first.
func (s *Service) prepare(v VM) {
	i := slices.IndexFunc(Images, func(x Image) bool { return x.ID == v.Image })
	n := s.at(v.ID)
	if i < 0 && v.Image != importing && v.Image != drivers || s.cancel[v.ID] != nil {
		return
	}
	n.State, n.Error, n.Pct = "preparing", "", 0
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancel[v.ID] = cancel
	go func() {
		what := "Download " + v.OS
		switch v.Image {
		case importing:
			what = "Import " + v.OS
		case drivers:
			what = "Download the Windows virtio drivers"
		}
		step, gate, end := s.jobs.BeginGate(source, what, v.Name)
		gate.Allow(v.Image != importing) // a broken download can resume; an import cannot
		gate.OnStop(cancel)
		got, err := s.fetch(ctx, v, func(p float64) {
			step(p)
			s.mu.Lock()
			n.Pct = p
			s.mu.Unlock()
			gate.Wait(ctx)
		})
		stopped := ctx.Err() != nil
		cancel()
		if stopped && s.ctx.Err() == nil {
			err = errors.New("Canceled")
		}
		end(err)
		if err == nil {
			err = s.edit(v.ID, func(x *VM) {
				x.ISO, x.Image, x.Import, x.Disk, x.Disks, x.BIOS, x.Drivers = got.ISO, "", "", got.Disk, got.Disks, got.BIOS, got.Drivers
			})
		}
		s.mu.Lock()
		delete(s.cancel, v.ID)
		gone := !slices.ContainsFunc(s.list, func(x VM) bool { return x.ID == v.ID })
		n.State = "stopped"
		if err != nil {
			n.State, n.Error = "failed", err.Error()
		}
		s.mu.Unlock()
		if gone { // deleted halfway through an import; the file just written may remain
			s.wipe(v)
		}
		if err == nil && v.Start {
			if err := s.act(s.ctx, v.ID, "start", nil); err != nil {
				s.rec.Record(events.Warn, source, fmt.Sprintf("%s didn't start: %s", v.Name, err))
			}
		}
		s.poke()
	}()
}

// fetch returns the VM after it is prepared.
func (s *Service) fetch(ctx context.Context, v VM, step func(float64)) (VM, error) {
	if v.Image == importing {
		return s.bring(ctx, v, step)
	}
	vol, ok := volume(s.vols.Volumes(), v.Dir)
	if !ok {
		return v, errors.New("Couldn't find the VM's folder. The storage pool may not be mounted.")
	}
	dir := filepath.Join(vmsIn(vol.Path), "ISO")
	if v.Image == drivers {
		var err error
		v.Drivers, err = download(ctx, virtioWin, dir, step)
		return v, err
	}
	i := slices.IndexFunc(Images, func(x Image) bool { return x.ID == v.Image })
	r, err := Images[i].find(ctx)
	if err == nil {
		v.ISO, err = download(ctx, r, dir, step)
	}
	return v, err
}

// wipe deletes the VM's folder; only ones it created itself.
func (s *Service) wipe(v VM) {
	if v.ID != "" && strings.HasSuffix(v.Dir, "-"+v.ID) {
		if err := os.RemoveAll(v.Dir); err != nil {
			slog.Error("remove vm", "err", err)
		}
		_ = os.RemoveAll(filepath.Join(s.state, v.ID))
		_ = os.RemoveAll(s.run(v.ID, ""))
	}
}
