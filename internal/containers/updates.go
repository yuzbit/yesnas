package containers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Each container shows its image's version and whether the registry has a newer image for its tag. Only the digest is
// asked for, nothing is downloaded; this runs shortly after start and every few hours, and when someone asks to update.

const checkEvery = 6 * time.Hour

var checkAfter = time.Minute // after start, once the container list is loaded; changed in tests

type imageInfo struct {
	version string
	built   int64    // Unix milliseconds
	digests []string // repo@sha256:… the image was pulled by; empty for images built here
}

type updates struct {
	mu     sync.Mutex
	images map[string]imageInfo // by image ID
	remote map[string]string    // image reference to the digest the registry has for it now
}

// inspectImage reads what an image says about itself.
func (d *Docker) inspectImage(ctx context.Context, id string) (imageInfo, error) {
	var img struct {
		Created     time.Time
		RepoDigests []string
		Config      struct{ Labels map[string]string }
	}
	if err := d.get(ctx, "/images/"+id+"/json", nil, &img); err != nil {
		return imageInfo{}, err
	}
	return imageInfo{version: img.Config.Labels["org.opencontainers.image.version"], built: img.Created.UnixMilli(), digests: img.RepoDigests}, nil
}

// remoteDigest asks the registry which image its tag points at now, without downloading it.
func (d *Docker) remoteDigest(ctx context.Context, ref string) (string, error) {
	if name := ref[strings.LastIndex(ref, "/")+1:]; !strings.ContainsAny(name, ":@") {
		ref += ":latest"
	}
	head := http.Header{}
	if a := registryAuth(ref); a != "" {
		head["X-Registry-Auth"] = []string{a}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	body, err := d.send(ctx, http.MethodGet, "/distribution/"+ref+"/json", nil, head, nil)
	if err != nil {
		return "", err
	}
	defer body.Close()
	var out struct{ Descriptor struct{ Digest string } }
	if err := json.NewDecoder(body).Decode(&out); err != nil {
		return "", err
	}
	return out.Descriptor.Digest, nil
}

// checkable is whether a newer image can be looked for: pulled from a registry by tag, and safe to move to.
func checkable(c Container, info imageInfo) bool {
	return c.Project != self && len(info.digests) > 0 && !strings.Contains(c.Image, "@") && !strings.HasPrefix(c.Image, "sha256:") && !risky(c.Image)
}

// pulledAs is whether the image was pulled as this digest.
func (i imageInfo) pulledAs(digest string) bool {
	return slices.ContainsFunc(i.digests, func(d string) bool { return strings.HasSuffix(d, "@"+digest) })
}

// versions fills in each container's version and whether a newer image is out, reading images it hasn't seen yet.
func (s *Service) versions(ctx context.Context, list []Container) {
	s.ups.mu.Lock()
	known := s.ups.images
	s.ups.mu.Unlock()
	fresh := make(map[string]imageInfo, len(known))
	for _, c := range list {
		if _, ok := fresh[c.ImageID]; ok || c.ImageID == "" {
			continue
		}
		info, ok := known[c.ImageID]
		if !ok {
			var err error
			if info, err = s.docker.inspectImage(ctx, c.ImageID); err != nil {
				continue
			}
		}
		fresh[c.ImageID] = info
	}
	s.ups.mu.Lock()
	defer s.ups.mu.Unlock()
	s.ups.images = fresh // images no container uses any more drop out
	for i := range list {
		c := &list[i]
		info := fresh[c.ImageID]
		c.Version, c.Built = info.version, info.built
		d := s.ups.remote[c.Image]
		c.Newer = d != "" && checkable(*c, info) && !info.pulledAs(d)
	}
}

// lookUp asks the registry about the images of these containers; returns whether any is newer, and whether any answer came.
func (s *Service) lookUp(ctx context.Context, list []Container) (newer, known bool) {
	s.ups.mu.Lock()
	images := s.ups.images
	s.ups.mu.Unlock()
	found := map[string]string{}
	for _, c := range list {
		info, ok := images[c.ImageID]
		if !ok || !checkable(c, info) {
			continue
		}
		d, ok := found[c.Image]
		if !ok {
			var err error
			if d, err = s.docker.remoteDigest(ctx, c.Image); err != nil {
				slog.Info("check for updates", "image", c.Image, "err", err)
				continue
			}
			found[c.Image] = d
		}
		known = true
		newer = newer || !info.pulledAs(d)
	}
	s.ups.mu.Lock()
	for ref, d := range found {
		s.ups.remote[ref] = d
	}
	s.ups.mu.Unlock()
	s.poke()
	return newer, known
}

// checkUpdates looks for newer images of all containers now and then.
func (s *Service) checkUpdates(ctx context.Context) {
	wait := checkAfter
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = checkEvery
		list := *s.current.Load()
		s.lookUp(ctx, list)
		// forget images no container uses any more
		s.ups.mu.Lock()
		for ref := range s.ups.remote {
			if !slices.ContainsFunc(list, func(c Container) bool { return c.Image == ref }) {
				delete(s.ups.remote, ref)
			}
		}
		s.ups.mu.Unlock()
	}
}

// poke asks for the container list to be read again.
func (s *Service) poke() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *Service) updateRoutes(mux *http.ServeMux) {
	type answer struct {
		Newer bool `json:"newer"`
		Known bool `json:"known"` // false when the registry couldn't be asked, or the image was built here
	}
	s.handle(mux, "POST /api/v1/containers/{id}/newer", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.find(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		newer, known := s.lookUp(ctx, []Container{c})
		return answer{newer, known}, nil
	})
	s.handle(mux, "POST /api/v1/projects/{name}/newer", func(ctx context.Context, r *http.Request) (any, error) {
		name := r.PathValue("name")
		list := slices.DeleteFunc(slices.Clone(*s.current.Load()), func(c Container) bool { return c.Project != name })
		newer, known := s.lookUp(ctx, list)
		return answer{newer, known}, nil
	})
}
