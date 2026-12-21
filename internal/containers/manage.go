package containers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	slow "yesnas/internal/steady"
)

const source = "Containers"

type handler func(ctx context.Context, r *http.Request) (any, error)

// handle processes modifying requests uniformly: it finishes even if the web page is closed, then refreshes the list.
func (s *Service) handle(mux *http.ServeMux, pattern string, h handler) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 2*maxYAML)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
		defer cancel()
		out, err := h(ctx, r)
		if r.Method != http.MethodGet {
			s.reload(ctx)
		}
		if err != nil {
			slog.Warn("containers", "path", r.URL.Path, "err", err)
			if errors.Is(err, errNotFound) {
				err = errors.New("It no longer exists. Refresh and try again.")
			}
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		if out == nil {
			out = struct{}{}
		}
		httpx.JSON(w, out)
	})
}

func read[T any](r *http.Request) (v T, err error) {
	if json.NewDecoder(r.Body).Decode(&v) != nil {
		return v, errors.New("Invalid request")
	}
	return v, nil
}

func (s *Service) manageRoutes(mux *http.ServeMux) {
	s.handle(mux, "GET /api/v1/containers/{id}/config", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.find(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		d, err := s.docker.inspect(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		return d.form(), nil
	})
	s.handle(mux, "POST /api/v1/containers", s.createContainer)
	s.handle(mux, "PUT /api/v1/containers/{id}", s.editContainer)
	s.handle(mux, "DELETE /api/v1/containers/{id}", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.own(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		// shown in Background tasks: deleting data or images can take a while
		end := s.tasks.Begin(source, "Delete container "+c.Name, "")
		err = func() error {
			left, err := s.after(ctx, c)
			if err != nil {
				return err
			}
			if err := s.docker.remove(ctx, c.ID); err != nil {
				return err
			}
			s.rec.Record(events.Warn, source, "Deleted container "+c.Name)
			_ = s.setAuto(ctx, autoContainer(c.Name), false)
			q := r.URL.Query()
			return s.clear(ctx, left, q.Has("data"), q.Has("network"), q.Has("image"))
		}()
		end(err)
		return nil, err
	})
	s.handle(mux, "GET /api/v1/containers/{id}/leftovers", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.own(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return s.after(ctx, c)
	})
	s.handle(mux, "POST /api/v1/apps", func(ctx context.Context, r *http.Request) (any, error) {
		a, err := read[App](r)
		if err != nil {
			return nil, err
		}
		if err := s.vet(ctx, a.Name, a.spec()); err != nil {
			return nil, err
		}
		return nil, s.install(a)
	})
	mux.HandleFunc("GET /api/v1/icon", s.icon)
	s.handle(mux, "GET /api/v1/containers/{id}/sizes", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.find(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return s.sizes(ctx, c), nil
	})
	s.handle(mux, "GET /api/v1/docker/binds", func(ctx context.Context, _ *http.Request) (any, error) { return s.binds(ctx), nil })
	s.handle(mux, "GET /api/v1/containers/{id}/trouble", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.find(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		t, err := s.diagnose(ctx, c.ID)
		t.Reason = i18n.R(r, t.Reason)
		return t, err
	})
	s.handle(mux, "POST /api/v1/containers/{id}/fix", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.own(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		in, err := read[struct{ Fixes []Fix }](r)
		if err != nil {
			return nil, err
		}
		// do only what the log says; accept no other changes
		t, err := s.diagnose(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		if len(in.Fixes) == 0 || !slices.Equal(in.Fixes, t.Fixes) {
			return nil, errors.New("Something changed. Reopen this container and try again.")
		}
		if c.Project != "" {
			return nil, s.fixProject(ctx, c.Project, in.Fixes, false)
		}
		if err := s.fixContainer(ctx, c, in.Fixes); err != nil {
			return nil, err
		}
		s.rec.Record(events.OK, source, fmt.Sprintf("Fixed the settings of %s and recreated it", c.Name))
		return nil, nil
	})
	s.handle(mux, "POST /api/v1/containers/{id}/perms", func(ctx context.Context, r *http.Request) (any, error) {
		c, err := s.own(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		in, err := read[struct{ Dirs []string }](r)
		if err != nil {
			return nil, err
		}
		return nil, s.fixPerms(ctx, c, in.Dirs)
	})
	s.handle(mux, "POST /api/v1/containers/{id}/update", func(_ context.Context, r *http.Request) (any, error) {
		c, err := s.own(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return nil, s.update(c)
	})

	s.handle(mux, "GET /api/v1/images/search", func(ctx context.Context, r *http.Request) (any, error) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(q) < 2 || len(q) > 100 {
			return nil, errors.New("Enter 2–100 characters")
		}
		return s.docker.search(ctx, q)
	})
	// ports and data directories that the image ships with, used to prefill the form after an image is chosen
	s.handle(mux, "GET /api/v1/images/defaults", func(ctx context.Context, r *http.Request) (any, error) {
		ref := r.URL.Query().Get("ref")
		var img struct {
			Config struct {
				ExposedPorts map[string]struct{}
				Volumes      map[string]struct{}
			}
		}
		if err := s.docker.get(ctx, "/images/"+ref+"/json", nil, &img); err != nil {
			return nil, err
		}
		out := imageDefaults{Apps: s.place(), Ports: []string{}, Volumes: []string{}}
		for p := range img.Config.ExposedPorts {
			out.Ports = append(out.Ports, p)
		}
		for v := range img.Config.Volumes {
			out.Volumes = append(out.Volumes, v)
		}
		slices.Sort(out.Ports)
		slices.Sort(out.Volumes)
		return out, nil
	})
	s.handle(mux, "POST /api/v1/images/pull", func(_ context.Context, r *http.Request) (any, error) {
		in, err := read[struct{ Ref string }](r)
		if err != nil {
			return nil, err
		}
		if !validRef.MatchString(in.Ref) || strings.Contains(in.Ref, "..") {
			return nil, errors.New("Invalid image name")
		}
		go func() { _ = s.pull(in.Ref, func(string, int) {}) }()
		return nil, nil
	})
	s.handle(mux, "POST /api/v1/images/prune", func(ctx context.Context, _ *http.Request) (any, error) {
		freed, err := s.pruneImages(ctx)
		return map[string]uint64{"freed": freed}, err
	})
	s.handle(mux, "POST /api/v1/docker/builds/prune", func(ctx context.Context, _ *http.Request) (any, error) {
		freed, err := s.pruneBuilds(ctx)
		return map[string]uint64{"freed": freed}, err
	})
	s.handle(mux, "POST /api/v1/images/remove", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := read[struct{ Ref string }](r)
		if err != nil {
			return nil, err
		}
		if !validRef.MatchString(in.Ref) || strings.Contains(in.Ref, "..") {
			return nil, errors.New("Invalid image name")
		}
		if err := s.docker.call(ctx, http.MethodDelete, "/images/"+in.Ref, nil, nil); err != nil {
			return nil, err
		}
		s.rec.Record(events.Info, source, "Deleted image "+in.Ref)
		return nil, nil
	})

	s.handle(mux, "GET /api/v1/docker/space", func(ctx context.Context, _ *http.Request) (any, error) { return s.docker.space(ctx) })
	s.handle(mux, "POST /api/v1/docker/volumes", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := read[struct{ Name string }](r)
		if err != nil {
			return nil, err
		}
		if !validName.MatchString(in.Name) {
			return nil, errors.New("Use 2–63 characters: letters, digits, _ . -, starting with a letter or digit")
		}
		if err := s.docker.call(ctx, http.MethodPost, "/volumes/create", nil, object{"Name": in.Name}); err != nil {
			return nil, err
		}
		s.rec.Record(events.Info, source, "Created volume "+in.Name)
		return nil, nil
	})
	// delete the ones confirmed; Docker refuses those in use
	s.handle(mux, "POST /api/v1/docker/volumes/remove", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := read[struct{ Names []string }](r)
		if err != nil {
			return nil, err
		}
		for _, n := range in.Names {
			if !validVolume.MatchString(n) || strings.HasPrefix(n, self+"_") {
				return nil, errors.New("Can't delete volume " + n)
			}
			if err := s.docker.call(ctx, http.MethodDelete, "/volumes/"+n, nil, nil); err != nil {
				return nil, err
			}
			s.rec.Record(events.Warn, source, "Deleted volume "+n)
		}
		return nil, nil
	})
	s.handle(mux, "POST /api/v1/docker/networks", s.createNetwork)
	s.handle(mux, "DELETE /api/v1/docker/networks/{name}", func(ctx context.Context, r *http.Request) (any, error) {
		name := r.PathValue("name")
		if !validName.MatchString(name) {
			return nil, errors.New("Network not found")
		}
		if err := s.docker.call(ctx, http.MethodDelete, "/networks/"+name, nil, nil); err != nil {
			return nil, err
		}
		s.rec.Record(events.Warn, source, "Deleted network "+name)
		return nil, nil
	})

	type file struct {
		Name string `json:"name"`
		YAML string `json:"yaml"`
		Pull bool   `json:"pull"`
	}
	s.handle(mux, "GET /api/v1/projects/{name}/file", func(_ context.Context, r *http.Request) (any, error) {
		p, err := s.project(r.PathValue("name"))
		if err == nil && p.Reason != "" {
			err = errors.New(p.Reason)
		}
		if err != nil {
			return nil, err
		}
		b, err := slow.ReadFile(p.File)
		return file{Name: p.Name, YAML: string(b)}, err
	})
	mux.HandleFunc("POST /api/v1/compose/check", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 2*maxYAML)
		in, err := read[file](r)
		if err != nil || !validProject.MatchString(in.Name) {
			httpx.Fail(w, http.StatusBadRequest, "Project names can contain only lowercase letters, digits, - and _")
			return
		}
		out, _ := s.check(r.Context(), in.Name, in.YAML)
		out.Error = i18n.R(r, out.Error)
		httpx.JSON(w, out)
	})
	s.handle(mux, "PUT /api/v1/projects/{name}", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := read[file](r)
		if err != nil {
			return nil, err
		}
		return nil, s.deploy(ctx, r.PathValue("name"), in.YAML, in.Pull)
	})
	// after rolling back to the old version, fix the config according to the cause found then, and upgrade once more
	s.handle(mux, "POST /api/v1/projects/{name}/fix", func(ctx context.Context, r *http.Request) (any, error) {
		name := r.PathValue("name")
		s.deploying.Lock()
		d := s.deploys[name]
		s.deploying.Unlock()
		if !d.Done || !d.Back || len(d.Fixes) == 0 {
			return nil, errors.New("Nothing to fix")
		}
		return nil, s.fixProject(ctx, name, d.Fixes, true)
	})
	s.handle(mux, "DELETE /api/v1/projects/{name}", func(ctx context.Context, r *http.Request) (any, error) {
		name := r.PathValue("name")
		left, err := s.leftovers(ctx, name, true, func(c Container) bool { return c.Project == name })
		if err != nil {
			return nil, err
		}
		end := s.tasks.Begin(source, "Delete project "+name, "")
		err = func() error {
			members, err := s.members(ctx, name)
			if err != nil {
				return err
			}
			if err := s.down(ctx, name); err != nil {
				return err
			}
			_ = s.setAuto(ctx, autoProject(name), false)
			for _, c := range members {
				_ = s.setAuto(ctx, autoContainer(c.Name), false)
			}
			return s.clear(ctx, left, r.URL.Query().Has("data"), false, r.URL.Query().Has("image"))
		}()
		end(err)
		return nil, err
	})
	s.handle(mux, "POST /api/v1/projects/{name}/adopt", func(ctx context.Context, r *http.Request) (any, error) {
		if err := s.adopt(ctx, r.PathValue("name")); err != nil {
			return nil, err
		}
		s.rec.Record(events.Info, source, "Took over Compose project "+r.PathValue("name"))
		return nil, nil
	})
	s.handle(mux, "GET /api/v1/projects/{name}/leftovers", func(ctx context.Context, r *http.Request) (any, error) {
		name := r.PathValue("name")
		if _, err := s.project(name); err != nil || name == self {
			return nil, errors.New("Project not found")
		}
		return s.leftovers(ctx, name, true, func(c Container) bool { return c.Project == name })
	})
}

// after is what remains after a container is deleted.
func (s *Service) after(ctx context.Context, c Container) (Leftovers, error) {
	name := c.Name
	if c.Project != "" {
		name = "" // folders and networks belong to the whole project
	}
	return s.leftovers(ctx, name, false, func(x Container) bool { return x.ID == c.ID })
}

func (s *Service) find(id string) (Container, error) {
	for _, c := range *s.current.Load() {
		if c.ID == id {
			return c, nil
		}
	}
	return Container{}, errors.New("Container not found")
}

// own returns the containers that can be modified.
func (s *Service) own(id string) (Container, error) {
	c, err := s.find(id)
	if err == nil && c.Project == self {
		err = errors.New("This is YesNAS's own database and can't be changed")
	}
	return c, err
}

// dependents checks whether other containers borrow its network; after a rebuild they would lose connectivity.
func (s *Service) dependents(ctx context.Context, c Container) error {
	for _, x := range *s.current.Load() {
		if x.ID == c.ID || len(x.Networks) > 0 {
			continue
		}
		d, err := s.docker.inspect(ctx, x.ID)
		if err != nil {
			return err
		}
		if mode := d.network(); mode == "container:"+c.ID || mode == "container:"+c.Name {
			return fmt.Errorf("%s shares its network. Redeploy with Compose.", x.Name)
		}
	}
	return nil
}

func (s *Service) createContainer(ctx context.Context, r *http.Request) (any, error) {
	f, err := read[Form](r)
	if err != nil {
		return nil, err
	}
	f.Network = cmp.Or(f.Network, "bridge")
	if err := f.check(); err != nil {
		return nil, err
	}
	conf := object{"HostConfig": object{}, "NetworkingConfig": object{}}
	f.apply(conf, Form{Restart: "no"})
	if err := s.vet(ctx, f.Name, conf); err != nil {
		return nil, err
	}
	// an image filled in from a docker run command may not be downloaded yet: pull before creating
	var img struct{ ID string }
	if err := s.docker.get(ctx, "/images/"+f.Image+"/json", nil, &img); err != nil {
		if err := s.pull(f.Image, func(string, int) {}); err != nil {
			return nil, fmt.Errorf("Couldn't pull image %s: %w", f.Image, err)
		}
	}
	id, err := s.docker.create(ctx, f.Name, conf)
	if err != nil {
		return nil, err
	}
	s.rec.Record(events.Info, source, fmt.Sprintf("Created container %s (%s)", f.Name, f.Image))
	if f.Start {
		if err := s.docker.Act(ctx, id, "start"); err != nil {
			// most likely the port is in use; leaving behind a container that can't start would only make creating one with the same name fail next time
			_ = s.docker.remove(ctx, id)
			return nil, err
		}
	}
	return map[string]string{"id": id}, nil
}

func (s *Service) editContainer(ctx context.Context, r *http.Request) (any, error) {
	c, err := s.own(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	f, err := read[Form](r)
	if err != nil {
		return nil, err
	}
	if err := f.check(); err != nil {
		return nil, err
	}
	if f.Image != c.Image {
		return nil, errors.New("The image can't be changed. Create a new container instead.")
	}
	if err := s.dependents(ctx, c); err != nil {
		return nil, err
	}
	s.editing.Lock()
	defer s.editing.Unlock()
	d, err := s.docker.inspect(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	conf := d.spec()
	f.apply(conf, d.form())
	if err := s.vet(ctx, c.Name, conf); err != nil {
		return nil, err
	}
	if err := s.docker.swap(ctx, d, f.Name, conf, f.Start, true); err != nil {
		return nil, err
	}
	s.rec.Record(events.Info, source, fmt.Sprintf("Changed the settings of container %s and recreated it", f.Name))
	if key := autoContainer(c.Name); f.Name != c.Name && slices.Contains(s.prefs.Load().Auto, key) {
		_ = s.setAuto(ctx, key, false)
		_ = s.setAuto(ctx, autoContainer(f.Name), true)
	}
	return nil, nil
}

func (s *Service) pull(ref string, say func(string, int)) error {
	ctx, cancel := context.WithTimeout(context.Background(), deployTimeout)
	defer cancel()
	step, end := s.tasks.BeginProgress(source, "Pull image "+ref[strings.LastIndex(ref, "/")+1:], ref)
	pct := 0
	say("$ docker pull "+ref, 0)
	err := s.docker.Pull(ctx, ref, func(p float64) {
		step(p)
		pct = int(p * 0.8)
		say("", pct)
	}, func(l string) { say(l, pct) })
	end(err)
	if err != nil {
		s.rec.Record(events.Warn, source, fmt.Sprintf("Couldn't pull image %s: %s", ref, err))
		return err
	}
	s.rec.Record(events.OK, source, fmt.Sprintf("Image %s is up to date", ref))
	s.reload(ctx)
	return nil
}

// update pulls the image in the background and rebuilds the container if there is a new version; progress is shown in the container details.
func (s *Service) update(c Container) error {
	if strings.Contains(c.Image, "@") || strings.HasPrefix(c.Image, "sha256:") {
		return errors.New("This container is pinned to an image version")
	}
	key := autoContainer(c.Name)
	if !s.beginDeploy(key) {
		return errors.New(c.Name + " is already being updated")
	}
	go func() {
		err := s.renewNow(c, key)
		s.endDeploy(key, err)
	}()
	return nil
}

func (s *Service) renewNow(c Container, key string) error {
	err := s.pull(c.Image, func(l string, pct int) {
		if l == "" {
			s.progress(key, pct)
		} else {
			s.line(key, l, "dim", pct)
		}
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	id, err := s.docker.imageID(ctx, c.Image)
	if err != nil {
		return err
	}
	if id == c.ImageID {
		s.line(key, "Already up to date. The container wasn't changed.", "", 95)
		return nil
	}
	s.line(key, "New version available. Recreating "+c.Name+" with the same settings", "", 85)
	s.line(key, "Waiting for the new container to stabilize…", "dim", 90)
	return s.replace(ctx, c)
}

// replace rebuilds with the new image using the original config, and switches back to the original if it fails to start.
func (s *Service) replace(ctx context.Context, c Container) (err error) {
	end := s.tasks.Begin(source, "Update "+c.Name, "Recreate with the new image and the same settings")
	defer func() {
		end(err)
		if err != nil {
			s.rec.Record(events.Error, source, fmt.Sprintf("Couldn't update %s: %s", c.Name, err))
		} else {
			s.rec.Record(events.OK, source, c.Name+" updated to the new version")
			s.sweepOldImages()
		}
		s.reload(ctx)
	}()
	if err := s.dependents(ctx, c); err != nil {
		return err
	}
	s.editing.Lock()
	defer s.editing.Unlock()
	d, err := s.docker.inspect(ctx, c.ID)
	if err != nil {
		return err
	}
	return s.docker.swap(ctx, d, c.Name, d.spec(), d.State.Status == "running", true)
}

// sweepOldImages deletes the untagged leftovers of an update in the background, so old versions don't pile up.
func (s *Service) sweepOldImages() {
	if !s.sweeping.TryLock() {
		return
	}
	go func() {
		defer s.sweeping.Unlock()
		// pruning while an image downloads also removes the half-unpacked image, and that install fails
		// ("failed to commit snapshot … lease does not exist"); the next install that finishes sweeps instead
		if s.installing() || !pulling.TryLock() {
			return
		}
		defer pulling.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		freed, err := s.docker.pruneUntagged(ctx)
		switch {
		case err != nil:
			slog.Warn("remove old images", "err", err)
		case freed > 0:
			s.rec.Record(events.Info, source, fmt.Sprintf("Removed old image versions, freed %.1f GB", float64(freed)/1e9))
			s.reload(ctx)
		}
	}()
}

func (s *Service) pruneImages(ctx context.Context) (uint64, error) {
	freed, err := s.docker.prune(ctx)
	if err == nil {
		s.rec.Record(events.Info, source, fmt.Sprintf("Cleaned up unused images, freed %.1f GB", float64(freed)/1e9))
	}
	return freed, err
}

// Iface is a network card that can be given a LAN address for a container.
type Iface struct {
	Name    string `json:"name"`
	Subnet  string `json:"subnet"`
	Gateway string `json:"gateway"`
}

func ifaces() []Iface {
	out := []Iface{}
	routes, _ := slow.ReadFile("/proc/net/route")
	list, _ := net.Interfaces()
	for _, i := range list {
		if _, err := os.Stat("/sys/class/net/" + i.Name + "/device"); err != nil {
			continue // virtual network card
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Addr().Is4() {
				continue
			}
			f := Iface{Name: i.Name, Subnet: p.Masked().String()}
			for _, l := range strings.Split(string(routes), "\n") {
				var dst, gw uint32
				if w := strings.Fields(l); len(w) > 2 && w[0] == i.Name {
					_, _ = fmt.Sscanf(w[1]+" "+w[2], "%x %x", &dst, &gw)
					if dst == 0 && gw != 0 { // little-endian
						f.Gateway = netip.AddrFrom4([4]byte{byte(gw), byte(gw >> 8), byte(gw >> 16), byte(gw >> 24)}).String()
					}
				}
			}
			out = append(out, f)
			break
		}
	}
	return out
}

func (s *Service) createNetwork(ctx context.Context, r *http.Request) (any, error) {
	n, err := read[Network](r)
	if err != nil {
		return nil, err
	}
	sub, err := netip.ParsePrefix(n.Subnet)
	gw, err2 := netip.ParseAddr(n.Gateway)
	switch {
	case !validName.MatchString(n.Name):
		return nil, errors.New("Use 2–63 characters: letters, digits, _ . -, starting with a letter or digit")
	case n.Driver != "bridge" && n.Driver != "macvlan":
		return nil, errors.New("This network type isn't supported")
	case err != nil || err2 != nil || !sub.Contains(gw):
		return nil, errors.New("Invalid subnet or gateway")
	}
	conf := object{"Subnet": n.Subnet, "Gateway": n.Gateway}
	body := object{"Name": n.Name, "Driver": n.Driver, "IPAM": object{"Config": []object{conf}}}
	if n.Driver == "macvlan" {
		if !slices.ContainsFunc(ifaces(), func(f Iface) bool { return f.Name == n.Parent }) {
			return nil, errors.New("Network adapter not found")
		}
		if p, err := netip.ParsePrefix(n.IPRange); err != nil || !sub.Contains(p.Addr()) || p.Contains(gw) {
			return nil, errors.New("Invalid IP range for containers")
		}
		conf["IPRange"], body["Options"] = n.IPRange, object{"parent": n.Parent}
	}
	if err := s.docker.call(ctx, http.MethodPost, "/networks/create", url.Values{}, body); err != nil {
		return nil, err
	}
	s.rec.Record(events.Info, source, fmt.Sprintf("Created network %s (%s)", n.Name, n.Subnet))
	return nil, nil
}

type imageDefaults struct {
	Apps    string   `json:"apps"`
	Ports   []string `json:"ports"`
	Volumes []string `json:"volumes"`
}
