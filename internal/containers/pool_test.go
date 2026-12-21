package containers

import (
	"path/filepath"
	"testing"
)

func TestBaseInPool(t *testing.T) {
	pool := t.TempDir()
	s := &Service{root: "/home/someone/docker"}
	if got := s.base(); got != "/home/someone/docker" {
		t.Errorf("no pool: base = %s", got)
	}
	s.Pool = func() string { return "" }
	if got := s.base(); got != "/home/someone/docker" {
		t.Errorf("empty pool: base = %s", got)
	}
	s.Pool = func() string { return pool }
	if got := s.base(); got != filepath.Join(pool, "docker") {
		t.Errorf("with a pool: base = %s", got)
	}
	kept := t.TempDir()
	s.Kept = func() string { return kept }
	if got := s.base(); got != filepath.Join(kept, "docker") {
		t.Errorf("a USB stick system's own pool comes first: base = %s", got)
	}
}
