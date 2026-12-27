package containers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"yesnas/internal/events"
)

var updateTime = "04:00" // changed with -ldflags in tests

// Auto-update is turned on per container or per whole Compose project; when on for a project, all containers in it are updated too.
func autoContainer(name string) string { return "container:" + name }
func autoProject(name string) string   { return "project:" + name }

var databases = regexp.MustCompile(`postgres|mariadb|mysql|mongo`)

// risky are databases without a fixed major version: after an automatic jump to a new major version, the data may be unreadable and can't be rolled back.
func risky(image string) bool {
	repo, tag := split(image)
	return databases.MatchString(repo) && !strings.ContainsAny(tag, "0123456789")
}

// changePrefs changes and saves the settings.
func (s *Service) changePrefs(ctx context.Context, edit func(*Prefs)) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	p := *s.prefs.Load()
	p.Auto, p.Failed = slices.Clone(p.Auto), maps.Clone(p.Failed)
	edit(&p)
	if err := s.store.Save(ctx, prefsKey, p); err != nil {
		return errors.New("The database isn't available right now. Try again later.")
	}
	s.prefs.Store(&p)
	return nil
}

func (s *Service) setAuto(ctx context.Context, key string, on bool) error {
	if slices.Contains(s.prefs.Load().Auto, key) == on {
		return nil
	}
	return s.changePrefs(ctx, func(p *Prefs) {
		p.Auto = slices.DeleteFunc(p.Auto, func(k string) bool { return k == key })
		if on {
			p.Auto = append(p.Auto, key)
		}
	})
}

func (s *Service) autoRoutes(mux *http.ServeMux) {
	type body struct{ On bool }
	s.handle(mux, "PUT /api/v1/containers/{id}/auto", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := read[body](r)
		if err != nil {
			return nil, err
		}
		c, err := s.own(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if in.On && risky(c.Image) {
			return nil, errors.New("This database isn't pinned to a major version. After an automatic update, its data might become unreadable.")
		}
		if err := s.setAuto(ctx, autoContainer(c.Name), in.On); err != nil {
			return nil, err
		}
		s.autoNote(c.Name, in.On)
		return nil, nil
	})
	s.handle(mux, "PUT /api/v1/projects/{name}/auto", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := read[body](r)
		if err != nil {
			return nil, err
		}
		name := r.PathValue("name")
		if _, err := s.project(name); err != nil || name == self {
			return nil, errors.New("Project not found")
		}
		if err := s.setAuto(ctx, autoProject(name), in.On); err != nil {
			return nil, err
		}
		s.autoNote(name, in.On)
		return nil, nil
	})
}

func (s *Service) autoNote(name string, on bool) {
	if on {
		s.rec.Record(events.Info, source, "Turned on automatic updates for "+name)
	} else {
		s.rec.Record(events.Info, source, "Turned off automatic updates for "+name)
	}
}

// autoWaits are the pauses before looking again at what couldn't be downloaded. Registries are at their busiest on the hour,
// when everyone's updates start.
var autoWaits = []time.Duration{10 * time.Minute, 30 * time.Minute, time.Hour}

// updateAll updates everything with auto-update on, and tries again a few times for what the registry didn't give out.
func (s *Service) updateAll(ctx context.Context) {
	if !s.updating.TryLock() {
		return
	}
	defer s.updating.Unlock()
	keys := s.prefs.Load().Auto
	for try := 0; ; try++ {
		last := try == len(autoWaits)
		keys = s.updateSome(ctx, keys, last)
		if len(keys) == 0 || ctx.Err() != nil {
			return
		}
		if last {
			for _, k := range keys {
				_, name, _ := strings.Cut(k, ":")
				s.rec.Record(events.Warn, source, fmt.Sprintf("Couldn't download the new version of %s. It'll be tried again tomorrow", name))
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(autoWaits[try]):
		}
	}
}

// updateSome updates the containers and projects with these keys, and returns the ones with an image that couldn't be downloaded now.
func (s *Service) updateSome(ctx context.Context, keys []string, last bool) (held []string) {
	auto, projects := s.prefs.Load().Auto, map[string][]Container{} // it may have been turned off while waiting
	on := func(key string) bool { return slices.Contains(keys, key) && slices.Contains(auto, key) }
	for _, c := range *s.current.Load() {
		switch key := autoContainer(c.Name); {
		case c.Project == self:
		case c.Project != "" && slices.Contains(auto, autoProject(c.Project)):
			if on(autoProject(c.Project)) {
				projects[c.Project] = append(projects[c.Project], c)
			}
		case on(key) && c.Running():
			id, err := s.newer(ctx, c)
			if err != nil {
				held = append(held, key)
			} else if id != "" {
				s.renew(ctx, c, id)
			}
		}
	}
	for name, list := range projects {
		if !s.updateProject(ctx, name, list, last) {
			held = append(held, autoProject(name))
		}
	}
	return held
}

// updateProject updates a project's containers together. When an image can't be downloaded now it changes nothing and returns false,
// so the project isn't restarted once for every image; the last time it goes on with the ones it has.
func (s *Service) updateProject(ctx context.Context, name string, list []Container, last bool) (got bool) {
	// redeploying starts all services, but leave alone any that were stopped manually; except run-once tasks
	if slices.ContainsFunc(list, func(c Container) bool { return !c.Running() && c.Restart != "" && c.Restart != "no" }) {
		return true
	}
	got = true
	found := map[string]string{}
	var changed []Container
	for _, c := range list {
		id, err := s.newer(ctx, c)
		if err != nil {
			got = false
		} else if id != "" {
			found[c.Image] = id
			changed = append(changed, c)
		}
	}
	if !got && !last {
		return false
	}
	p, err := s.project(name)
	if len(changed) == 0 || err != nil {
		return got
	}
	if p.Reason != "" { // the file is in another tool; rebuild each one with its original config
		for _, c := range changed {
			s.renew(ctx, c, found[c.Image])
		}
		return got
	}
	if err := s.deploy(ctx, name, "", false); err != nil {
		slog.Warn("auto update", "project", name, "err", err)
		return got
	}
	for ctx.Err() == nil {
		time.Sleep(time.Second)
		s.deploying.Lock()
		d, ok := s.deploys[name]
		s.deploying.Unlock()
		if !ok || d.Done && d.Error == "" {
			return got
		}
		if d.Done {
			s.failed(ctx, found)
			return got
		}
	}
	return got
}

// newer pulls the image and returns the new version's ID; returns empty if there is no new version, or the last attempt failed to start.
// An error means it couldn't be downloaded now, but likely can be in a while.
func (s *Service) newer(ctx context.Context, c Container) (string, error) {
	if strings.Contains(c.Image, "@") || strings.HasPrefix(c.Image, "sha256:") || risky(c.Image) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, deployTimeout)
	defer cancel()
	if err := s.docker.Pull(ctx, c.Image, func(float64) {}, nil); err != nil { // images built locally can't be pulled; that's normal
		slog.Info("auto update", "image", c.Image, "err", err)
		if later(err) {
			return "", err
		}
		return "", nil
	}
	id, err := s.docker.imageID(ctx, c.Image)
	if err != nil || id == c.ImageID {
		return "", nil
	}
	if s.prefs.Load().Failed[c.Image] == id {
		// point the tag back at the one in use, so a manual deploy doesn't switch to one that fails to start
		repo, tag := split(c.Image)
		_ = s.docker.tag(ctx, c.ImageID, repo, tag)
		return "", nil
	}
	return id, nil
}

func (s *Service) renew(ctx context.Context, c Container, id string) {
	if err := s.replace(ctx, c); err != nil {
		s.failed(ctx, map[string]string{c.Image: id})
	}
}

// failed notes a version that fails to start and waits until a newer one appears before trying again, so it doesn't interrupt every day.
func (s *Service) failed(ctx context.Context, images map[string]string) {
	if err := s.changePrefs(ctx, func(p *Prefs) {
		if p.Failed == nil {
			p.Failed = map[string]string{}
		}
		maps.Copy(p.Failed, images)
	}); err != nil {
		slog.Warn("auto update", "err", err)
	}
}
