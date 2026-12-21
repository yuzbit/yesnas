package containers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"yesnas/internal/events"
)

// Leftovers are what nobody else uses after a container or project is deleted.
// Only the app's own folder is included (the same-named folder under the project directory); photos, videos and the like in a storage pool are never counted.
type Leftovers struct {
	Volumes  []string `json:"volumes"`
	Dirs     []string `json:"dirs"`
	Networks []string `json:"networks"`
	Images   []string `json:"images"` // as the containers name them, e.g. tomcat:latest
}

// leftovers finds what remains after gone is deleted. name is the name of the standalone container or project, empty for a single container inside a project.
func (s *Service) leftovers(ctx context.Context, name string, project bool, gone func(Container) bool) (Leftovers, error) {
	out := Leftovers{Volumes: []string{}, Dirs: []string{}, Networks: []string{}, Images: []string{}}
	all, err := s.docker.List(ctx)
	if err != nil {
		return out, err
	}
	e, err := s.docker.Engine(ctx)
	if err != nil {
		return out, err
	}
	volumes, networks, inside, images := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	var dirs []string
	for _, d := range s.places() {
		dirs = append(dirs, filepath.Join(d, name))
	}
	for _, c := range all { // first note what others are using
		if gone(c) {
			continue
		}
		images[c.ImageID] = true
		for _, m := range c.Mounts {
			volumes[m.Source] = true
			for _, dir := range dirs {
				// only a mount of the folder itself or something in it: one of a whole drive or pool above it (a download or file manager app) doesnt use the apps data
				if m.Type == "bind" && within(dir, m.Source) {
					inside[dir] = true
				}
			}
		}
		for _, n := range c.Networks {
			networks[n.Network] = true
		}
		if project {
			inside[c.Dir] = true
		}
	}
	mine := func(list *[]string, used map[string]bool, v string) {
		if v != "" && !used[v] && !strings.HasPrefix(v, self+"_") && !slices.Contains(*list, v) {
			*list = append(*list, v)
		}
	}
	for _, c := range all {
		if !gone(c) {
			continue
		}
		if c.ImageID != "" && !images[c.ImageID] {
			mine(&out.Images, nil, c.Image)
		}
		for _, m := range c.Mounts {
			if m.Type == "volume" {
				mine(&out.Volumes, volumes, m.Source)
			}
		}
		for _, n := range c.Networks {
			if name != "" && !project && !slices.Contains([]string{"bridge", "host", "none"}, n.Network) &&
				slices.ContainsFunc(e.Networks, func(x Network) bool { return x.Name == n.Network && x.Project == "" }) {
				mine(&out.Networks, networks, n.Network)
			}
		}
	}
	if project {
		for _, v := range e.Volumes {
			if v.Project == name {
				mine(&out.Volumes, volumes, v.Name)
			}
		}
	}
	for _, dir := range dirs {
		if name != "" && !inside[dir] && s.ownDir(dir, project) && s.usedBy(dir, project, all, gone) {
			out.Dirs = append(out.Dirs, dir)
		}
	}
	return out, nil
}

// usedBy, after the directory has been changed, accepts only the one the deleted app really uses: there may be old same-named data elsewhere.
func (s *Service) usedBy(dir string, project bool, all []Container, gone func(Container) bool) bool {
	if len(s.places()) == 1 {
		return true
	}
	return slices.ContainsFunc(all, func(c Container) bool {
		return gone(c) && (project && c.Dir == dir || slices.ContainsFunc(c.Mounts, func(m Mount) bool { return m.Type == "bind" && within(dir, m.Source) }))
	})
}

func within(dir, path string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }

// ownDir says this folder can be deleted entirely: it is under the project directory, not a link, and has no other storage mounted inside.
func (s *Service) ownDir(dir string, project bool) bool {
	if !validName.MatchString(filepath.Base(dir)) || !slices.Contains(s.places(), filepath.Dir(dir)) {
		return false
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err == nil && !project {
		return false // belongs to a same-named project
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if w := strings.Fields(sc.Text()); len(w) > 4 && within(dir, strings.ReplaceAll(w[4], `\040`, " ")) {
			return false
		}
	}
	return sc.Err() == nil
}

// clear deletes the selected parts. The container is already gone, so on error keep deleting the rest and report everything at the end.
func (s *Service) clear(ctx context.Context, l Leftovers, data, network, image bool) error {
	var errs []error
	if image {
		// by the name the container used: an image with other names only loses this one
		for _, i := range l.Images {
			errs = append(errs, s.docker.call(ctx, http.MethodDelete, "/images/"+url.PathEscape(i), nil, nil))
			s.rec.Record(events.Warn, source, "Deleted image "+i)
		}
	}
	if network {
		for _, n := range l.Networks {
			errs = append(errs, s.docker.call(ctx, http.MethodDelete, "/networks/"+url.PathEscape(n), nil, nil))
			s.rec.Record(events.Warn, source, "Deleted network "+n)
		}
	}
	if data {
		for _, v := range l.Volumes {
			errs = append(errs, s.docker.call(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(v), nil, nil))
			s.rec.Record(events.Warn, source, "Deleted volume "+v)
		}
		for _, d := range l.Dirs {
			errs = append(errs, s.wipe(ctx, d))
			s.rec.Record(events.Warn, source, "Deleted folder "+d)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return errors.New("Deleted, but some things couldn't be cleaned up: " + strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	return nil
}

// wipe deletes the app's folder. Files written as root inside the container can't be deleted by ourselves, so borrow the database's image to start a temporary container to delete them.
func (s *Service) wipe(ctx context.Context, dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	if err := s.asRoot(ctx, dir, "find", "/x", "-xdev", "-mindepth", "1", "-delete"); err != nil {
		return err
	}
	return os.Remove(dir)
}

// makeDir creates a folder owned by the current user; ones Docker creates automatically belong to root, and many apps can't write to them. Existing ones are left alone.
func (s *Service) makeDir(ctx context.Context, dir string) error {
	if offline(dir) {
		return errors.New("The storage holding " + dir + " isn't mounted")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) || os.MkdirAll(dir, 0o755) == nil {
		return nil
	}
	if s.asRoot(ctx, dir, "chown", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "/x") != nil {
		return errors.New("Couldn't create folder " + dir)
	}
	return nil
}

// helperLabel marks the temporary container; its start and stop are not recorded in the system log.
const helperLabel = "yesnas.helper"

// asRoot runs a command on dir mounted as /x; Docker creates dir if it doesn't exist.
func (s *Service) asRoot(ctx context.Context, dir string, cmd ...string) error {
	_, err := s.helper(ctx, object{"Binds": []string{dir + ":/x"}}, cmd...)
	if err != nil {
		return errors.New("No permission to change " + dir)
	}
	return nil
}

// helperBox is the small image the temporary root container uses when the system database doesn't run in a container.
const helperBox = "busybox:stable"

// helperImage is an image with the usual file tools: the database's when it runs in a container, else busybox, downloaded the first time.
func (s *Service) helperImage(ctx context.Context) (string, error) {
	if i := slices.IndexFunc(*s.current.Load(), func(c Container) bool { return c.Project == self }); i >= 0 {
		return (*s.current.Load())[i].ImageID, nil
	}
	var img struct{ ID string }
	if s.docker.get(ctx, "/images/"+url.PathEscape(helperBox)+"/json", nil, &img) == nil && img.ID != "" {
		return img.ID, nil
	}
	if err := s.docker.Pull(ctx, helperBox, func(float64) {}, nil); err != nil {
		return "", fmt.Errorf("Couldn't download %s: %w", helperBox, err)
	}
	return helperBox, nil
}

// helper starts a temporary container (see helperImage), runs a command as root, and returns the output.
func (s *Service) helper(ctx context.Context, host object, cmd ...string) (string, error) {
	image, err := s.helperImage(ctx)
	if err != nil {
		return "", err
	}
	host["NetworkMode"] = "none"
	res, err := s.docker.send(ctx, http.MethodPost, "/containers/create", nil, nil, object{
		"Image": image, "User": "0", "Tty": true, "Entrypoint": cmd[:1], "Cmd": cmd[1:],
		"Labels": object{helperLabel: "1"}, "HostConfig": host,
	})
	if err != nil {
		return "", err
	}
	defer res.Close()
	var made struct{ ID string }
	if err := json.NewDecoder(res).Decode(&made); err != nil {
		return "", err
	}
	defer func() {
		_ = s.docker.call(context.WithoutCancel(ctx), http.MethodDelete, "/containers/"+made.ID, url.Values{"force": {"1"}, "v": {"1"}}, nil)
	}()
	if err := s.docker.Act(ctx, made.ID, "start"); err != nil {
		return "", err
	}
	// the response headers arrive first; it's done only once the result is read
	done, err := s.docker.do(ctx, http.MethodPost, "/containers/"+made.ID+"/wait", nil)
	if err != nil {
		return "", err
	}
	defer done.Close()
	var exit struct{ StatusCode int }
	if err := json.NewDecoder(done).Decode(&exit); err != nil {
		return "", err
	}
	out, err := s.docker.do(ctx, http.MethodGet, "/containers/"+made.ID+"/logs", url.Values{"stdout": {"1"}, "tail": {"100"}})
	if err != nil {
		return "", err
	}
	defer out.Close()
	b, err := io.ReadAll(out)
	if err == nil && exit.StatusCode != 0 {
		err = fmt.Errorf("Exit code %d", exit.StatusCode)
	}
	return string(b), err
}
