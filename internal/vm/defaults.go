package vm

// Defaults for new VMs, set under Settings → Virtual machines.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"yesnas/internal/httpx"
	"yesnas/internal/sharing"
)

const defaultsKey = "vm.defaults"

// Defaults are what the create dialog starts with.
type Defaults struct {
	Place  string `json:"place"`  // folder for new VMs; empty picks one: a pool on solid-state drives first, then the one with the most free space
	Net    string `json:"net"`    // nat or lan
	Virtio bool   `json:"virtio"` // Windows gets the faster virtio disk and network card, with their driver disc during setup
}

// virtioWin is the driver disc for Windows. Its site publishes no checksum for it, so a known version is pinned.
var virtioWin = remote{
	"https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/virtio-win-0.1.302-1/virtio-win-0.1.302.iso",
	"303f7ae40dad495d6ae474fdc571df58958a4dbc5c37a522d80f9a203867949d",
}

// virtioTools installs the virtio drivers inside Windows. The tools put only its memory (balloon) driver on, which tells the NAS how much
// memory Windows uses. Small, so every NAS keeps one; pinned like virtioWin.
var virtioTools = remote{
	"https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/virtio-win-0.1.302-1/virtio-win-gt-x64.msi",
	"4f4388468a7ac5286bd1f1924ef02e7281a60a600390a7cfcfd55809efc0889f",
}

// drivers marks a VM whose driver disc is still to download.
const drivers = "virtio-win"

func (s *Service) loadDefaults(ctx context.Context) error {
	d := Defaults{Net: "nat"}
	if err := s.store.Load(ctx, defaultsKey, &d); err != nil {
		return err
	}
	s.defaults = d
	return nil
}

// slow says the folder is on a pool with a hard drive in it; a mirror writes at the pace of its slowest drive.
func (s *Service) slow(dir string) bool {
	if s.Drives == nil {
		return false
	}
	v, ok := volume(s.vols.Volumes(), dir)
	return ok && slices.Contains(s.Drives(v.Path), "HDD")
}

// spot is where a new VM goes: the chosen folder while it is still there, otherwise the best pool.
func (s *Service) spot(d Defaults) string {
	if d.Place != "" {
		if i, err := os.Stat(d.Place); err == nil && i.IsDir() {
			return d.Place
		}
	}
	vols := s.places()
	if len(vols) == 0 {
		return ""
	}
	// solid-state drives only, then drives of other kinds, then a hard drive; within each, the most free space
	rank := func(v sharing.Volume) int {
		kinds := s.Drives(v.Path)
		switch {
		case slices.Contains(kinds, "HDD"):
			return 2
		case len(kinds) > 0 && !slices.ContainsFunc(kinds, func(k string) bool { return k != "NVMe" && k != "SSD" }):
			return 0
		}
		return 1
	}
	if s.Drives == nil {
		rank = func(sharing.Volume) int { return 0 }
	}
	best := slices.MinFunc(vols, func(a, b sharing.Volume) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.Free, a.Free))
	})
	return vmsIn(best.Path)
}

func (s *Service) saveDefaults(w http.ResponseWriter, r *http.Request) {
	var d Defaults
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&d) != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	err := func() error {
		if d.Net != "nat" && d.Net != "lan" {
			return errors.New("Invalid network type")
		}
		if d.Place != "" {
			d.Place = filepath.Clean(d.Place)
			if _, ok := volume(s.vols.Volumes(), d.Place); !ok {
				return errors.New("The location must be in a storage pool or a shared location on the system drive")
			}
		}
		if err := s.store.Save(r.Context(), defaultsKey, d); err != nil {
			return err
		}
		s.mu.Lock()
		s.defaults = d
		s.mu.Unlock()
		return nil
	}()
	if err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	httpx.JSON(w, translated(r, s.info(r.Context())))
}
