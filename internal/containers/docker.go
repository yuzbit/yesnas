package containers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

const (
	labelProject = "com.docker.compose.project"
	labelService = "com.docker.compose.service"
	labelDir     = "com.docker.compose.project.working_dir"
	labelFile    = "com.docker.compose.project.config_files"
)

// inspectors is the upper limit of concurrent container detail queries.
const inspectors = 8

var errNotFound = errors.New("not found")

// Docker calls the Docker API through the local socket; it uses only a few endpoints and doesn't pull in the huge official SDK.
type Docker struct {
	http *http.Client
	dial func(ctx context.Context) (net.Conn, error)
}

func NewDocker(socket string) *Docker {
	dial := func(ctx context.Context) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", socket)
	}
	via := func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }
	return &Docker{&http.Client{Transport: &http.Transport{DialContext: via, MaxIdleConnsPerHost: inspectors, IdleConnTimeout: time.Minute}}, dial}
}

func (d *Docker) do(ctx context.Context, method, path string, query url.Values) (io.ReadCloser, error) {
	return d.send(ctx, method, path, query, nil, nil)
}

func (d *Docker) send(ctx context.Context, method, path string, query url.Values, head http.Header, body any) (io.ReadCloser, error) {
	var data io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		data = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path+"?"+query.Encode(), data)
	if err != nil {
		return nil, err
	}
	for k, v := range head {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	// 304 means it is already in the target state, for example stopping a stopped container
	if res.StatusCode < 300 || res.StatusCode == http.StatusNotModified {
		return res.Body, nil
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, errNotFound
	}
	var fail struct{ Message string }
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&fail)
	return nil, errors.New(cmp.Or(fail.Message, res.Status))
}

// call sends a request and doesn't care about the returned content.
func (d *Docker) call(ctx context.Context, method, path string, query url.Values, body any) error {
	res, err := d.send(ctx, method, path, query, nil, body)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, res)
	return res.Close()
}

func (d *Docker) get(ctx context.Context, path string, query url.Values, into any) error {
	body, err := d.do(ctx, http.MethodGet, path, query)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := json.NewDecoder(body).Decode(into); err != nil {
		return fmt.Errorf("docker %s: %w", path, err)
	}
	return nil
}

// Act performs start, stop or restart on a container and returns only when done.
func (d *Docker) Act(ctx context.Context, id, action string) error {
	body, err := d.do(ctx, http.MethodPost, "/containers/"+id+"/"+action, nil)
	if err != nil {
		return err
	}
	return body.Close()
}

// List returns all containers, running ones first, then sorted by name.
func (d *Docker) List(ctx context.Context) ([]Container, error) {
	var ids []struct{ ID string }
	if err := d.get(ctx, "/containers/json", url.Values{"all": {"1"}}, &ids); err != nil {
		return nil, err
	}
	out := make([]Container, len(ids))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(inspectors)
	for i, c := range ids {
		g.Go(func() error {
			var raw inspected
			err := d.get(ctx, "/containers/"+c.ID+"/json", nil, &raw)
			if errors.Is(err, errNotFound) { // just deleted
				return nil
			}
			out[i] = raw.container()
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	out = slices.DeleteFunc(out, func(c Container) bool { return c.ID == "" })
	slices.SortFunc(out, func(a, b Container) int {
		return cmp.Or(rank(a)-rank(b), strings.Compare(a.Name, b.Name))
	})
	return out, nil
}

func rank(c Container) int {
	if c.Running() {
		return 0
	}
	return 1
}

// inspected is the part of the container details returned by Docker that is used.
type inspected struct {
	ID, Name, Image string
	Created         time.Time
	RestartCount    int
	State           struct {
		Status    string
		ExitCode  int
		Pid       int
		StartedAt time.Time
		Health    *struct{ Status string }
	}
	Config struct {
		Image  string
		Env    []string
		Labels map[string]string
	}
	HostConfig struct {
		Memory        uint64
		RestartPolicy struct{ Name string }
		NetworkMode   string
		PortBindings  map[string][]struct{ HostIP, HostPort string }
	}
	Mounts []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	NetworkSettings struct {
		Ports    map[string][]struct{ HostIP, HostPort string }
		Networks map[string]struct{ IPAddress string }
	}
}

func (r inspected) container() Container {
	c := Container{
		ID: r.ID, Name: strings.TrimPrefix(r.Name, "/"), Image: r.Config.Image, ImageID: r.Image,
		State: r.State.Status, ExitCode: r.State.ExitCode,
		Project: r.Config.Labels[labelProject], Dir: r.Config.Labels[labelDir], file: r.Config.Labels[labelFile], service: r.Config.Labels[labelService], Service: r.Config.Labels[labelService], restarts: r.RestartCount, pid: r.State.Pid,
		Restart: r.HostConfig.RestartPolicy.Name, MemLimit: r.HostConfig.Memory,
		CreatedAt: r.Created.UnixMilli(),
		Ports:     []Port{}, Mounts: []Mount{}, Networks: []Address{}, Env: []string{},
	}
	if c.Running() {
		c.StartedAt = r.State.StartedAt.UnixMilli()
		if r.State.Health != nil {
			c.Health = r.State.Health.Status
		}
	}
	for spec, binds := range r.NetworkSettings.Ports {
		num, proto, _ := strings.Cut(spec, "/")
		for _, b := range binds {
			ip := net.ParseIP(b.HostIP)
			p := Port{Host: port(b.HostPort), Container: port(num), Proto: proto, Local: ip != nil && ip.IsLoopback()}
			if !slices.Contains(c.Ports, p) { // IPv4 and IPv6 each have one
				c.Ports = append(c.Ports, p)
			}
		}
	}
	// on the host network nothing is published: the app is reached at the ports given when it was set up (an image's own list isn't
	// trusted, as many apps are told to listen elsewhere)
	if r.HostConfig.NetworkMode == "host" {
		for spec := range r.HostConfig.PortBindings {
			num, proto, _ := strings.Cut(spec, "/")
			if p := (Port{Host: port(num), Container: port(num), Proto: cmp.Or(proto, "tcp")}); !slices.Contains(c.Ports, p) {
				c.Ports = append(c.Ports, p)
			}
		}
	}
	slices.SortFunc(c.Ports, func(a, b Port) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), strings.Compare(a.Proto, b.Proto))
	})
	for _, m := range r.Mounts {
		c.Mounts = append(c.Mounts, Mount{Type: m.Type, Source: cmp.Or(m.Name, m.Source), Target: m.Destination, RO: !m.RW})
	}
	slices.SortFunc(c.Mounts, func(a, b Mount) int { return strings.Compare(a.Target, b.Target) })
	for name, n := range r.NetworkSettings.Networks {
		c.Networks = append(c.Networks, Address{name, n.IPAddress})
	}
	slices.SortFunc(c.Networks, func(a, b Address) int { return strings.Compare(a.Network, b.Network) })
	for _, kv := range r.Config.Env {
		name, _, _ := strings.Cut(kv, "=")
		c.Env = append(c.Env, name)
	}
	slices.Sort(c.Env)
	return c
}

func port(s string) uint16 {
	n, _ := strconv.ParseUint(s, 10, 16)
	return uint16(n)
}

// Engine queries version, images, volumes and networks together.
func (d *Docker) Engine(ctx context.Context) (Engine, error) {
	var version struct{ Version string }
	var images []struct {
		ID       string
		RepoTags []string
		Size     uint64
		Created  int64
	}
	var volumes struct {
		Volumes []struct {
			Name, Driver, Mountpoint string
			CreatedAt                time.Time
			Labels                   map[string]string
		}
	}
	var networks []struct {
		ID, Name, Driver string
		Internal         bool
		Labels, Options  map[string]string
		IPAM             struct {
			Config []struct{ Subnet, Gateway, IPRange string }
		}
	}
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error { return d.get(ctx, "/version", nil, &version) })
	g.Go(func() error { return d.get(ctx, "/images/json", nil, &images) })
	g.Go(func() error { return d.get(ctx, "/volumes", nil, &volumes) })
	g.Go(func() error { return d.get(ctx, "/networks", nil, &networks) })
	if err := g.Wait(); err != nil {
		return Engine{}, err
	}

	e := Engine{Version: version.Version, Images: []Image{}, Volumes: []Volume{}, Networks: []Network{}}
	for _, i := range images {
		tags := slices.DeleteFunc(i.RepoTags, func(t string) bool { return t == "<none>:<none>" })
		e.Images = append(e.Images, Image{ID: i.ID, Tags: append([]string{}, tags...), Size: i.Size, CreatedAt: i.Created * 1000})
	}
	for _, v := range volumes.Volumes {
		e.Volumes = append(e.Volumes, Volume{v.Name, v.Driver, v.Mountpoint, v.CreatedAt.UnixMilli(), v.Labels[labelProject]})
	}
	for _, n := range networks {
		net := Network{ID: n.ID, Name: n.Name, Driver: n.Driver, Internal: n.Internal, Project: n.Labels[labelProject], Parent: n.Options["parent"]}
		if len(n.IPAM.Config) > 0 {
			net.Subnet, net.Gateway, net.IPRange = n.IPAM.Config[0].Subnet, n.IPAM.Config[0].Gateway, n.IPAM.Config[0].IPRange
		}
		e.Networks = append(e.Networks, net)
	}
	slices.SortFunc(e.Images, func(a, b Image) int { return cmp.Compare(b.Size, a.Size) })
	slices.SortFunc(e.Volumes, func(a, b Volume) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(e.Networks, func(a, b Network) int { return strings.Compare(a.Name, b.Name) })
	return e, nil
}

type dockerEvent struct {
	Action string
	Actor  struct{ Attributes map[string]string }
}

// Watch keeps receiving container events until the connection drops.
func (d *Docker) Watch(ctx context.Context, each func(dockerEvent)) error {
	body, err := d.do(ctx, http.MethodGet, "/events", url.Values{"filters": {
		`{"type":["container"],"event":["create","start","die","destroy","pause","unpause","rename","update","health_status"]}`}})
	if err != nil {
		return err
	}
	defer body.Close()
	for dec := json.NewDecoder(body); ; {
		var e dockerEvent
		if err := dec.Decode(&e); err != nil {
			return err
		}
		each(e)
	}
}
