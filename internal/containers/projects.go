package containers

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"yesnas/internal/events"
	slow "yesnas/internal/steady"
)

const (
	topicDeploys  = "deploys"
	deployTimeout = time.Hour
	maxYAML       = 1 << 20
	self          = "yesnas" // the system's own database; may not be modified from the web page
)

// Project is a Compose project.
type Project struct {
	Name    string `json:"name"`
	Dir     string `json:"dir"`
	File    string `json:"file"`
	Reason  string `json:"reason"`           // why it can't be edited; empty means it can
	Keeper  string `json:"keeper,omitempty"` // the file is in this container, which can be taken over and managed
	Updated int64  `json:"updated"`
}

type DeployLine struct {
	T    int64  `json:"t"`
	S    string `json:"s"`
	Tone string `json:"tone,omitempty"` // ok err dim
}

// Deploy is the process of the latest deployment.
type Deploy struct {
	Lines []DeployLine `json:"lines"`
	Pct   int          `json:"pct"`
	Done  bool         `json:"done"`
	Error string       `json:"error,omitempty"`
	Back  bool         `json:"back,omitempty"` // the new version failed to start and has been rolled back
	Fixes []Fix        `json:"fixes,omitempty"`
}

// Checked is the check result for a Compose file.
type Checked struct {
	Error    string   `json:"error"`
	Line     int      `json:"line,omitempty"`
	Services []string `json:"services"`
	Digest   string   `json:"digest"` // same content gives the same digest; used to confirm formatting didn't change the meaning
}

var (
	validProject = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	composeFile  = regexp.MustCompile(`^(docker-)?compose[\w.-]*\.ya?ml$`)
	atLine       = regexp.MustCompile(`(?:line |L)(\d+)(?:\.C\d+)?`)
)

// projects lists the projects in use, plus those in the project directory that have no containers yet.
func (s *Service) projects() []Project {
	found := map[string]Project{}
	for _, c := range *s.current.Load() {
		if _, ok := found[c.Project]; ok || c.Project == "" {
			continue
		}
		p := describe(Project{Name: c.Project, Dir: c.Dir, File: c.file})
		if k, ok := s.keeper(p); ok && p.Reason != "" && p.Name != self {
			p.Keeper, p.Reason = k.Name, fmt.Sprintf("Its Compose file is in container %s and is managed by %s", k.Name, k.Name)
		}
		found[c.Project] = p
	}
	var files []string
	for _, d := range s.places() {
		list, _ := filepath.Glob(filepath.Join(d, "*", "compose.yaml"))
		files = append(files, list...)
	}
	for _, f := range files {
		dir := filepath.Dir(f)
		if name := filepath.Base(dir); validProject.MatchString(name) {
			if _, ok := found[name]; !ok {
				found[name] = describe(Project{Name: name, Dir: dir, File: f})
			}
		}
	}
	out := slices.Collect(maps.Values(found))
	slices.SortFunc(out, func(a, b Project) int { return strings.Compare(a.Name, b.Name) })
	return append([]Project{}, out...)
}

func describe(p Project) Project {
	st, err := os.Stat(p.File)
	switch {
	case p.Name == self:
		p.Reason = "This is YesNAS's own database and can't be changed here"
	case strings.Contains(p.File, ","):
		p.Reason = "This project consists of multiple files. Edit it on the server."
	case err != nil || !composeFile.MatchString(filepath.Base(p.File)):
		p.Reason = "Couldn't read its Compose file. It may be managed by another tool."
	default:
		p.Updated = st.ModTime().UnixMilli()
	}
	return p
}

func (s *Service) project(name string) (Project, error) {
	for _, p := range s.projects() {
		if p.Name == name {
			return p, nil
		}
	}
	return Project{}, errors.New("Project not found")
}

func compose(ctx context.Context, p Project, file string, args ...string) *exec.Cmd {
	base := []string{"compose", "--progress=plain", "--project-name=" + p.Name}
	if file != "" {
		base = append(base, "--project-directory="+p.Dir, "--file="+file)
	}
	cmd := exec.CommandContext(ctx, "docker", append(base, args...)...)
	cmd.WaitDelay, cmd.Dir = 5*time.Second, "/"
	return cmd
}

// check hands off to docker compose to parse, then looks at whether names and ports are already taken.
func (s *Service) check(ctx context.Context, name, yaml string) (out Checked, dirs []string) {
	p, err := s.project(name)
	if err != nil {
		p = Project{Name: name, Dir: filepath.Join(s.place(), name)}
	}
	return s.checkIn(ctx, p, yaml)
}

func (s *Service) checkIn(ctx context.Context, p Project, yaml string) (out Checked, dirs []string) {
	name := p.Name
	out.Services = []string{}
	lim, err := s.limit(ctx, p.Dir)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	args := []string{"config", "--format=json"}
	if lim != nil {
		args = append(args, "--no-env-resolution") // keeps env_file paths, to check them
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := compose(ctx, p, "-", args...)
	cmd.Stdin = strings.NewReader(yaml)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		out.Error = cmp.Or(lastLine(stderr.String()), err.Error())
		if m := atLine.FindAllStringSubmatch(out.Error, -1); m != nil { // the later one is where the error is
			out.Line, _ = strconv.Atoi(m[len(m)-1][1])
		}
		return out, nil
	}
	var conf struct {
		Services map[string]struct {
			Container string `json:"container_name"`
			Ports     []struct {
				Published, Protocol string
			}
			Volumes []struct{ Type, Source string }
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &conf); err != nil {
		out.Error = "Couldn't understand this file"
		return out, nil
	}
	out.Digest = fmt.Sprintf("%x", sha256.Sum256(stdout.Bytes()))
	out.Services = slices.Sorted(maps.Keys(conf.Services))
	if len(out.Services) == 0 {
		out.Error = "No services are defined under services"
		return out, nil
	}
	if lim != nil {
		if err := lim.compose(stdout.Bytes()); err != nil {
			out.Error = err.Error()
			return out, nil
		}
	}
	others, mine := []Container{}, map[string]bool{}
	for _, c := range *s.current.Load() {
		if c.Project != name {
			others = append(others, c)
			continue
		}
		for _, x := range c.Ports {
			mine[fmt.Sprintf("%d/%s", x.Host, x.Proto)] = true
		}
	}
	busy := listening()
	for _, svc := range out.Services {
		v := conf.Services[svc]
		for _, c := range others {
			if c.Name == cmp.Or(v.Container, name+"-"+svc+"-1") {
				out.Error = fmt.Sprintf("Container name %s is already in use", c.Name)
				return out, nil
			}
		}
		for _, x := range v.Ports {
			key := x.Published + "/" + cmp.Or(x.Protocol, "tcp")
			for _, c := range others {
				if slices.ContainsFunc(c.Ports, func(p Port) bool { return fmt.Sprintf("%d/%s", p.Host, p.Proto) == key }) {
					out.Error = fmt.Sprintf("Port %s is already used by %s", x.Published, c.Name)
					return out, nil
				}
			}
			if busy[key] && !mine[key] {
				out.Error = fmt.Sprintf("Port %s is already used by another program on the system", x.Published)
				return out, nil
			}
		}
		for _, x := range v.Volumes {
			if x.Type == "bind" {
				dirs = append(dirs, x.Source)
			}
		}
	}
	return out, dirs
}

// listening is the TCP ports the system is listening on.
func listening() map[string]bool {
	out := map[string]bool{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, _ := slow.ReadFile(f)
		for _, l := range strings.Split(string(b), "\n") {
			if w := strings.Fields(l); len(w) > 3 && w[3] == "0A" {
				if n, err := strconv.ParseUint(w[1][strings.LastIndex(w[1], ":")+1:], 16, 16); err == nil {
					out[fmt.Sprintf("%d/tcp", n)] = true
				}
			}
		}
	}
	return out
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// deploy saves the file and deploys in the background; an empty yaml means use the existing file.
func (s *Service) deploy(ctx context.Context, name, yaml string, pull bool) error {
	if !validProject.MatchString(name) {
		return errors.New("Project names can contain only lowercase letters, digits, - and _")
	}
	p, err := s.project(name)
	if err != nil {
		if yaml == "" {
			return err
		}
		dir := filepath.Join(s.place(), name)
		p = Project{Name: name, Dir: dir, File: filepath.Join(dir, "compose.yaml")}
	}
	if p.Reason != "" {
		return errors.New(p.Reason)
	}
	old, _ := slow.ReadFile(p.File)
	if len(old) == 0 && yaml != "" {
		// installed again into a folder whose data was kept: its database only opens with the passwords it was set up with
		if before, err := slow.ReadFile(p.File + ".deleted"); err == nil {
			yaml = keepSecrets(yaml, string(before))
		}
	}
	fresh := yaml != "" && yaml != string(old)
	if yaml == "" {
		yaml = string(old)
	}
	res, dirs := s.check(ctx, name, yaml)
	if res.Error != "" {
		return errors.New(res.Error)
	}
	if !fresh {
		return s.deployTo(p, old, "", res, dirs, pull)
	}
	return s.deployTo(p, old, yaml, res, dirs, pull)
}

// Setup writes a new Compose project's .env (its passwords, only the owner may read it), deploys it and waits until it is done.
// Progress shows like any deployment, under title (the app's name) when given. An existing .env is replaced.
func (s *Service) Setup(ctx context.Context, name, title, yaml string, env map[string]string) error {
	if !validProject.MatchString(name) {
		return errors.New("Project names can contain only lowercase letters, digits, - and _")
	}
	dir := filepath.Join(s.place(), name)
	if p, err := s.project(name); err == nil {
		dir = p.Dir
	}
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(env)) {
		if strings.ContainsAny(env[k], "\n\r") {
			return fmt.Errorf("The value of %s has a line break", k)
		}
		fmt.Fprintf(&b, "%s=%s\n", k, env[k])
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := slow.WriteFile(filepath.Join(dir, ".env"), []byte(b.String()), 0o600); err != nil {
		return err
	}
	if title != "" {
		s.titles.Store(name, title)
		defer s.titles.Delete(name)
	}
	if err := s.deploy(ctx, name, yaml, true); err != nil {
		return err
	}
	for {
		s.deploying.Lock()
		d := s.deploys[name]
		s.deploying.Unlock()
		if d.Done {
			if d.Error != "" {
				return errors.New(d.Error)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// SavedEnv reads a project's .env, so setting it up again keeps the passwords its data was made with.
func (s *Service) SavedEnv(name string) map[string]string {
	out := map[string]string{}
	dir := filepath.Join(s.place(), name)
	if p, err := s.project(name); err == nil {
		dir = p.Dir
	}
	b, _ := slow.ReadFile(filepath.Join(dir, ".env"))
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(strings.TrimSpace(k), "#") {
			out[strings.TrimSpace(k)] = v
		}
	}
	return out
}

// Has says whether a Compose project or a container already has this name.
func (s *Service) Has(name string) bool {
	_, ok := s.Named(name)
	return ok || slices.ContainsFunc(s.projects(), func(p Project) bool { return p.Name == name })
}

// deployTo deploys the checked content; an empty yaml means the file didn't change.
func (s *Service) deployTo(p Project, old []byte, yaml string, res Checked, dirs []string, pull bool) error {
	name := p.Name
	if !s.beginDeploy(name) {
		return errors.New("This project is being deployed")
	}
	if yaml != "" {
		if err := save(p.File, old, yaml); err != nil {
			s.endDeploy(name, err)
			return err
		}
	}
	label := name
	if t, ok := s.titles.Load(name); ok {
		label = t.(string)
	}
	_, report, end := s.tasks.BeginReport("Containers", "Deploy "+label, fmt.Sprintf("Compose project · %d services", len(res.Services)))
	s.deploying.Lock()
	s.reports[name] = report
	s.deploying.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), deployTimeout)
		defer cancel()
		var missing error
		for _, d := range dirs {
			if offline(d) {
				missing = errors.New("The storage holding " + d + " isn't mounted")
				continue
			}
			_ = s.makeDir(ctx, d)
		}
		var fixes []Fix
		back, err := false, missing
		if err == nil {
			fixes, back, err = s.launch(ctx, p, old, res.Services, pull)
		} else {
			s.restoreFile(p, old)
		}
		s.note(name, fixes, back)
		s.endDeploy(name, err)
		s.reload(ctx)
		end(err)
		if err != nil {
			s.rec.Record(events.Error, "Containers", fmt.Sprintf("Couldn't deploy Compose project %s: %s", name, err))
		} else {
			s.rec.Record(events.OK, "Containers", fmt.Sprintf("Deployed Compose project %s", name))
		}
	}()
	return nil
}

// save writes a temp file and then replaces; the version before the change is kept as .bak. The file may contain passwords, so only the owner may read it.
func save(file string, old []byte, yaml string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(file); err == nil {
		mode = st.Mode().Perm()
		if err := slow.WriteFile(file+".bak", old, mode); err != nil {
			return err
		}
	}
	tmp := file + ".new"
	if err := slow.WriteFile(tmp, []byte(yaml), mode); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// follow sends the output line by line to the web page.
func (s *Service) follow(cmd *exec.Cmd, name string, steps int) error {
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	s.line(name, "$ "+strings.Join(cmd.Args, " "), "dim", 0)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan string)
	go func() {
		last, n := "", 0
		sc := bufio.NewScanner(r)
		sc.Buffer(nil, maxYAML)
		for sc.Scan() {
			l := strings.TrimSpace(ansi.ReplaceAllString(sc.Text(), ""))
			if l == "" {
				continue
			}
			last = l
			tone := ""
			switch {
			case strings.HasSuffix(l, "Started"), strings.HasSuffix(l, "Healthy"), strings.HasSuffix(l, "Pulled"):
				tone, n = "ok", n+1
			case strings.HasSuffix(l, "Created"), strings.HasSuffix(l, "Running"):
				n++
			case strings.Contains(strings.ToLower(l), "error"):
				tone = "err"
			case strings.Contains(l, "Downloading"), strings.Contains(l, "Extracting"), strings.Contains(l, "Waiting"):
				continue // every layer has it every second, too many
			}
			s.line(name, l, tone, min(n*100/steps, 95))
		}
		_, _ = io.Copy(io.Discard, r)
		done <- last
	}()
	err := cmd.Wait()
	_ = w.Close()
	if last := <-done; err != nil {
		return errors.New(cmp.Or(last, err.Error()))
	}
	return nil
}

func (s *Service) beginDeploy(name string) bool {
	s.deploying.Lock()
	defer s.deploying.Unlock()
	if d, ok := s.deploys[name]; ok && !d.Done {
		return false
	}
	s.deploys[name] = Deploy{Lines: []DeployLine{}}
	s.pub.Publish(topicDeploys, maps.Clone(s.deploys))
	return true
}

func (s *Service) line(name, text, tone string, pct int) {
	s.deploying.Lock()
	defer s.deploying.Unlock()
	d := s.deploys[name]
	// a slice that has already been published must not be changed
	d.Lines = append(slices.Clone(d.Lines[max(0, len(d.Lines)-300):]), DeployLine{time.Now().UnixMilli(), text, tone})
	d.Pct = max(d.Pct, pct)
	s.deploys[name] = d
	s.pub.Publish(topicDeploys, maps.Clone(s.deploys))
	if report := s.reports[name]; report != nil && tone != "err" {
		report(float64(d.Pct), strings.TrimPrefix(text, "$ "))
	}
}

// note records how a failure can be fixed, and sends it to the web page along with the deployment result.
func (s *Service) note(name string, fixes []Fix, back bool) {
	s.deploying.Lock()
	defer s.deploying.Unlock()
	d := s.deploys[name]
	d.Fixes, d.Back = fixes, back
	s.deploys[name] = d
}

// installing: an install or deploy is still running, so images may be downloading
func (s *Service) installing() bool {
	s.deploying.Lock()
	defer s.deploying.Unlock()
	for _, d := range s.deploys {
		if !d.Done {
			return true
		}
	}
	return false
}

func (s *Service) endDeploy(name string, err error) {
	if err != nil {
		s.line(name, err.Error(), "err", 0)
	} else {
		s.line(name, "✓ Done", "ok", 100)
	}
	s.deploying.Lock()
	delete(s.reports, name)
	d := s.deploys[name]
	d.Done = true
	if err != nil {
		d.Error = err.Error()
	}
	s.deploys[name] = d
	s.pub.Publish(topicDeploys, maps.Clone(s.deploys))
	s.deploying.Unlock()
	if err == nil {
		s.sweepOldImages() // after this one counts as done, so it isn't taken for a running install
	}
}

// down removes the project's containers and networks; data and volumes are kept.
func (s *Service) down(ctx context.Context, name string) error {
	if name == self {
		return errors.New("This is YesNAS's own database and can't be deleted")
	}
	p, err := s.project(name)
	if err != nil {
		return err
	}
	if !s.beginDeploy(name) {
		return errors.New("This project is being deployed")
	}
	defer func() {
		s.deploying.Lock()
		defer s.deploying.Unlock()
		delete(s.deploys, name)
		s.pub.Publish(topicDeploys, maps.Clone(s.deploys))
	}()
	// without a file, find by the container's labels, so deletion works even if the file is gone
	if out, err := compose(ctx, p, "", "down").CombinedOutput(); err != nil {
		return errors.New(cmp.Or(lastLine(string(out)), err.Error()))
	}
	// remove self-made projects from the list: the file is renamed and kept, and data in the directory is untouched
	if slices.Contains(s.places(), filepath.Dir(filepath.Dir(p.File))) && p.File == filepath.Join(filepath.Dir(filepath.Dir(p.File)), name, "compose.yaml") {
		_ = os.Rename(p.File, p.File+".deleted")
	}
	s.rec.Record(events.Warn, "Containers", "Deleted Compose project "+name)
	if s.Deleted != nil {
		s.Deleted(ctx, name)
	}
	return nil
}
