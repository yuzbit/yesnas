package containers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	slow "yesnas/internal/steady"
)

const (
	keepRepo   = "yesnas-rollback" // tag kept for the old image during deployment; without a tag, Docker would clean it up
	steady     = 10 * time.Second  // running this long continuously counts as normal
	patience   = time.Minute       // when the database it depends on isn't ready, exiting a few times first is normal
	checkup    = 3 * time.Minute   // wait a bit longer for those with a health check
	manyStarts = 8
)

// before is how things looked before the deployment, used to roll back when the new version fails to start.
type before struct {
	good   map[string]bool   // services that were running normally
	images map[string]string // image name -> tag kept
	yaml   []byte
}

func (s *Service) members(ctx context.Context, project string) ([]Container, error) {
	all, err := s.docker.List(ctx)
	return slices.DeleteFunc(all, func(c Container) bool { return c.Project != project }), err
}

func (s *Service) remember(ctx context.Context, name string, yaml []byte) (before, error) {
	b := before{good: map[string]bool{}, images: map[string]string{}, yaml: yaml}
	list, err := s.members(ctx, name)
	if err != nil {
		return b, err
	}
	for _, c := range list {
		if c.service == "" || !c.Running() || c.Health == "unhealthy" {
			continue
		}
		b.good[c.service] = true
		if b.images[c.Image] != "" || strings.Contains(c.Image, "@") || strings.HasPrefix(c.Image, "sha256:") {
			continue // a pinned version doesn't change
		}
		tag := fmt.Sprintf("%s-%d", name, len(b.images))
		if err := s.docker.tag(ctx, c.ImageID, keepRepo, tag); err != nil {
			// most likely rebuilt locally and the old one is gone; deploy as usual, just can't roll back
			s.line(name, fmt.Sprintf("Couldn't keep the old image of %s, so this time it can't roll back automatically", c.Name), "dim", 0)
			b.good = map[string]bool{}
			return b, nil
		}
		b.images[c.Image] = keepRepo + ":" + tag
	}
	return b, nil
}

func (s *Service) forget(ctx context.Context, b before) {
	for _, ref := range b.images {
		_ = s.docker.call(ctx, http.MethodDelete, "/images/"+ref, nil, nil)
	}
}

func (d *Docker) tag(ctx context.Context, image, repo, tag string) error {
	return d.call(ctx, http.MethodPost, "/images/"+image+"/tag", url.Values{"repo": {repo}, "tag": {tag}}, nil)
}

// split divides an image name into repository and tag; a colon in the port doesn't count.
func split(ref string) (repo, tag string) {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

type health int

const (
	waiting health = iota
	fine
	broken
)

// judge decides how a just-deployed container is doing. waited is the time elapsed since deployment.
func judge(c Container, waited time.Duration, now time.Time) health {
	limit := patience
	switch c.State {
	case "exited", "dead":
		if c.ExitCode == 0 && c.Restart != "always" && c.Restart != "unless-stopped" {
			return fine // a one-off task that finished normally
		}
		if c.Restart == "" || c.Restart == "no" {
			return broken
		}
	case "paused":
		return fine
	case "running":
		if c.Health == "" && now.Sub(time.UnixMilli(c.StartedAt)) >= steady || c.Health == "healthy" {
			return fine
		}
		if c.Health != "" {
			limit = checkup
		}
	}
	if waited > limit || c.restarts >= manyStarts && c.State != "running" {
		return broken
	}
	return waiting
}

// await waits for these containers to stabilize and returns those that failed to start.
func (s *Service) await(ctx context.Context, match func(Container) bool) ([]Container, error) {
	start := time.Now()
	for {
		list, err := s.docker.List(ctx)
		if err != nil {
			return nil, err
		}
		var bad []Container
		wait := false
		for _, c := range list {
			if !match(c) {
				continue
			}
			switch judge(c, time.Since(start), time.Now()) {
			case waiting:
				wait = true
			case broken:
				bad = append(bad, c)
			}
		}
		if len(bad) > 0 || !wait {
			return bad, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// launch deploys the project and waits for it to stabilize. If a previously normal service fails to start, roll back along with the config.
func (s *Service) launch(ctx context.Context, p Project, old []byte, services []string, pull bool) (fixes []Fix, back bool, err error) {
	was, err := s.remember(ctx, p.Name, old)
	defer func() { s.forget(context.WithoutCancel(ctx), was) }()
	if err != nil {
		s.restoreFile(p, old)
		return nil, false, err
	}
	up := func(args ...string) error {
		return s.follow(compose(ctx, p, p.File, append([]string{"up", "--detach", "--remove-orphans"}, args...)...), p.Name, 2*len(services)+1)
	}
	args := []string{}
	if pull {
		args = append(args, "--pull=always")
	}
	// a brief registry failure while downloading images is tried again; what is already downloaded is kept
	for try := 0; ; try++ {
		if err = up(args...); err == nil || try == len(pullWaits) || !brief(err) || ctx.Err() != nil {
			break
		}
		s.line(p.Name, retryLine(try), "dim", 0)
		select {
		case <-ctx.Done():
		case <-time.After(pullWaits[try]):
		}
	}
	var bad []Container
	if err == nil {
		s.line(p.Name, "Waiting for the service to stabilize…", "dim", 95)
		if bad, err = s.await(ctx, func(c Container) bool { return c.Project == p.Name && slices.Contains(services, c.service) }); err == nil && len(bad) == 0 {
			return nil, false, nil
		}
	}
	lost := false
	for _, c := range bad {
		lost = lost || was.good[c.service]
	}
	if len(bad) > 0 {
		t, _ := s.diagnose(ctx, bad[0].ID)
		fixes = t.Fixes
		err = fmt.Errorf("%s couldn't start: %s", bad[0].Name, t.text())
	} else if list, e := s.members(ctx, p.Name); e == nil { // an error midway through deployment; see whether the originals are still there
		for svc := range was.good {
			lost = lost || !slices.ContainsFunc(list, func(c Container) bool { return c.service == svc && c.Running() })
		}
	}
	if !lost {
		return fixes, false, err
	}
	s.line(p.Name, err.Error(), "err", 0)
	s.line(p.Name, "Rolling back to the previous version…", "dim", 0)
	if e := s.revert(ctx, p, was, up); e != nil {
		return fixes, false, fmt.Errorf("%w. Rolling back to the previous version also failed: %w", err, e)
	}
	return fixes, true, fmt.Errorf("%w. Rolled back to the previous version.", err)
}

func (s *Service) revert(ctx context.Context, p Project, was before, up func(...string) error) error {
	s.restoreFile(p, was.yaml)
	for ref, kept := range was.images {
		repo, tag := split(ref)
		if err := s.docker.tag(ctx, kept, repo, tag); err != nil {
			return err
		}
	}
	if err := up("--pull=missing"); err != nil {
		return err
	}
	bad, err := s.await(ctx, func(c Container) bool { return c.Project == p.Name && was.good[c.service] })
	if err == nil && len(bad) > 0 {
		t, _ := s.diagnose(ctx, bad[0].ID)
		err = errors.New(bad[0].Name + " " + t.text())
	}
	return err
}

// restoreFile switches back to the original Compose file; the one that didn't succeed is kept as .failed.
func (s *Service) restoreFile(p Project, old []byte) {
	now, err := slow.ReadFile(p.File)
	if err != nil || len(old) == 0 || string(now) == string(old) {
		return
	}
	if err := save(p.File, now, string(old)); err == nil {
		_ = os.Rename(p.File+".bak", p.File+".failed")
	}
}
