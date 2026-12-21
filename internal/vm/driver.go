package vm

import (
	"context"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"time"
)

// driver is where the memory driver installer is kept, for the tools disc.
func (s *Service) driver() string { return filepath.Join(s.state, path.Base(virtioTools.url)) }

// keepDriver downloads the memory driver installer once, trying again hourly while offline.
func (s *Service) keepDriver(ctx context.Context) {
	for {
		_, err := download(ctx, virtioTools, s.state, func(float64) {})
		if err == nil {
			return
		}
		slog.Warn("download the Windows memory driver", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// withDriver reports whether the VM's tools disc carries the memory driver: it was made before the download finished.
func (s *Service) withDriver(id string) bool {
	i, err := os.Stat(s.run(id, "tools.iso"))
	return err == nil && i.Size() > 1<<20
}
