package vm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yesnas/internal/sharing"
)

func TestVirtioArgs(t *testing.T) {
	dir := t.TempDir()
	disc := filepath.Join(dir, "virtio-win.iso")
	if err := os.WriteFile(disc, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Service{sockets: dir, state: dir}
	has := func(args []string, part string) bool {
		return slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, part) })
	}
	win := VM{ID: "abcd1234", Kind: "windows", CPU: 2, RAM: 4096, MAC: "52:54:00:00:00:01", Dir: dir}
	plain := s.args(win, false, "")
	if !has(plain, "ide-hd") || !has(plain, "e1000e") || has(plain, "virtio-win") {
		t.Fatal("Windows without virtio should keep IDE and e1000e")
	}
	win.Virtio, win.Drivers = true, disc
	fast := s.args(win, false, "")
	if has(fast, "ide-hd") || has(fast, "e1000e") || !has(fast, "virtio-blk-pci") || !has(fast, "virtio-net-pci") || !has(fast, "bus=ide.2,drive=drivers") {
		t.Fatalf("virtio Windows: %v", fast)
	}
}

type fakeVols []sharing.Volume

func (f fakeVols) Volumes() []sharing.Volume                { return f }
func (fakeVols) Grant(context.Context, int64, string) error { return nil }

func TestSpot(t *testing.T) {
	hdd, ssd, img := t.TempDir(), t.TempDir(), t.TempDir()
	kinds := map[string][]string{hdd: {"HDD", "SSD"}, ssd: {"NVMe"}, img: {"Virtual"}}
	s := &Service{vols: fakeVols{{Path: hdd, Free: 900}, {Path: img, Free: 500}, {Path: ssd, Free: 100}}, Drives: func(m string) []string { return kinds[m] }}
	if got := s.spot(Defaults{}); got != vmsIn(ssd) {
		t.Fatalf("picked %s, want the SSD pool", got)
	}
	kinds[ssd] = []string{"HDD"}
	if got := s.spot(Defaults{}); got != vmsIn(img) {
		t.Fatalf("picked %s, want the pool without a hard drive", got)
	}
	if got := s.spot(Defaults{Place: hdd}); got != hdd {
		t.Fatalf("picked %s, want the chosen folder", got)
	}
	if !s.slow(vmsIn(hdd)) || s.slow(img) {
		t.Fatal("slow is wrong")
	}
}
