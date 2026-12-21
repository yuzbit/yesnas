package containers

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"yesnas/internal/events"
)

// An app installed again under the name of one that was deleted with its data kept finds that data in its folder.
// The install form asks first: keep it (the new install reuses its passwords, see keepSecrets) or start over without it.

// leftFrom is the folder with data left by a deleted app or project of this name; "" when there is none, or something still uses it
func (s *Service) leftFrom(ctx context.Context, name string) (string, error) {
	if !validName.MatchString(name) || name == self {
		return "", nil
	}
	dir := filepath.Join(s.place(), name)
	if !s.ownDir(dir, true) {
		return "", nil
	}
	if names, err := os.ReadDir(dir); err != nil || len(names) == 0 {
		return "", nil
	}
	all, err := s.docker.List(ctx)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(all, func(c Container) bool {
		return c.Name == name || c.Project == name || slices.ContainsFunc(c.Mounts, func(m Mount) bool { return m.Type == "bind" && within(dir, m.Source) })
	}) {
		return "", nil
	}
	return dir, nil
}

func (s *Service) keptRoutes(mux *http.ServeMux) {
	s.handle(mux, "GET /api/v1/docker/kept/{name}", func(ctx context.Context, r *http.Request) (any, error) {
		dir, err := s.leftFrom(ctx, r.PathValue("name"))
		return map[string]string{"dir": dir}, err
	})
	s.handle(mux, "DELETE /api/v1/docker/kept/{name}", func(ctx context.Context, r *http.Request) (any, error) {
		dir, err := s.leftFrom(ctx, r.PathValue("name"))
		if err != nil {
			return nil, err
		}
		if dir == "" {
			return nil, errors.New("There is no data left from an earlier install")
		}
		if err := s.wipe(ctx, dir); err != nil {
			return nil, err
		}
		s.rec.Record(events.Warn, source, "Deleted folder "+dir)
		return nil, nil
	})
}
