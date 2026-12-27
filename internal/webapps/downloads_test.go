package webapps

import (
	"errors"
	"testing"

	"yesnas/internal/tasks"
)

func TestDownloadProgress(t *testing.T) {
	p, ok := download{ID: "a", Name: "x.iso", State: "run", Total: 1000, Done: 250, Down: 75, Owner: "dj"}.progress()
	if !ok || p.Pct != 25 || p.Left != 10 || p.Speed != 75 || p.By != "dj" || p.Paused {
		t.Errorf("running: %+v", p)
	}
	if p, ok := (download{State: "held"}).progress(); !ok || !p.Paused || p.Wait == "" || p.Left != -1 {
		t.Errorf("held: %+v", p)
	}
	for _, st := range []string{"seed", "done", "fail"} {
		if _, ok := (download{State: st}).progress(); ok {
			t.Errorf("%s is not running", st)
		}
	}
	list := []download{{ID: "d", State: "done"}, {ID: "s", State: "seed"}, {ID: "f", State: "fail", Error: "disk full"}}
	if settled(list, "d") != nil || settled(list, "s") != nil {
		t.Error("finished ones are done")
	}
	if err := settled(list, "f"); err == nil || err.Error() != "disk full" {
		t.Errorf("failed: %v", err)
	}
	if !errors.Is(settled(list, "gone"), tasks.ErrGone) {
		t.Error("a removed one is dropped")
	}
}

// A magnet is named with a mark in front until its details are there
func TestMagnetName(t *testing.T) {
	p, ok := download{Name: "[METADATA]Some files", State: "meta"}.progress()
	if !ok || p.Name != "Some files" {
		t.Fatal(ok, p.Name)
	}
}
