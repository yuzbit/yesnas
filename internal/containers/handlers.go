package containers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
)

const (
	actTimeout = 2 * time.Minute
	logFlush   = 250 * time.Millisecond // interval for batching log messages
	logBatch   = 500
)

var actions = []string{"start", "stop", "restart"}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/containers", func(w http.ResponseWriter, _ *http.Request) { httpx.JSON(w, *s.current.Load()) })
	mux.HandleFunc("GET /api/v1/docker", s.engine)
	mux.HandleFunc("GET /api/v1/containers/ready", s.ready)
	s.manageRoutes(mux)
	s.keptRoutes(mux)
	s.prefsRoutes(mux)
	s.autoRoutes(mux)
	s.updateRoutes(mux)
	mux.HandleFunc("GET /api/v1/containers/{id}/logs", s.logs)
	mux.HandleFunc("POST /api/v1/containers/{id}/{action}", s.actContainer)
	mux.HandleFunc("POST /api/v1/projects/{name}/{action}", s.actProject)
}

func (s *Service) engine(w http.ResponseWriter, r *http.Request) {
	e, err := s.docker.Engine(r.Context())
	if err != nil {
		slog.Warn("docker engine", "err", err)
		httpx.Fail(w, http.StatusBadGateway, "Docker isn't responding")
		return
	}
	e.Compose, e.Root, e.Projects, e.Ifaces = s.compose, s.place(), s.projects(), ifaces()
	for i := range e.Projects {
		e.Projects[i].Reason = i18n.R(r, e.Projects[i].Reason)
	}
	e.Auto = s.prefs.Load().Auto
	httpx.JSON(w, e)
}

// known accepts only containers that really exist in the list, so foreign values are never built into Docker requests or command lines.
func (s *Service) known(match func(Container) bool) bool {
	return slices.ContainsFunc(*s.current.Load(), match)
}

func (s *Service) actContainer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := id
	for _, c := range *s.current.Load() {
		if c.ID == id {
			name = c.Name
		}
	}
	s.act(w, r, name, s.known(func(c Container) bool { return c.ID == id }), func(ctx context.Context, action string) error {
		return s.docker.Act(ctx, id, action)
	})
}

// actProject hands off to docker compose, which starts and stops in dependency order.
func (s *Service) actProject(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.act(w, r, name, name != "" && s.known(func(c Container) bool { return c.Project == name }), func(ctx context.Context, action string) error {
		cmd := exec.CommandContext(ctx, "docker", "compose", "--project-name="+name, action)
		cmd.Dir = "/" // unaffected by Compose files in the current directory
		out, err := cmd.CombinedOutput()
		if err != nil {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			return fmt.Errorf("%w: %s", err, lines[len(lines)-1])
		}
		return nil
	})
}

func (s *Service) act(w http.ResponseWriter, r *http.Request, name string, exists bool, do func(ctx context.Context, action string) error) {
	action := r.PathValue("action")
	if !exists || !slices.Contains(actions, action) {
		httpx.Fail(w, http.StatusNotFound, "Container or action not found")
		return
	}
	// closing the web page shouldn't leave the operation half done
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), actTimeout)
	defer cancel()
	if err := do(ctx, action); err != nil {
		slog.Warn("container action", "path", r.URL.Path, "err", err)
		httpx.Fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.rec.Record(events.Info, source, map[string]string{"start": "Started ", "stop": "Stopped ", "restart": "Restarted "}[action]+name)
	// return the newest list directly, so the web page needn't wait for the next push
	s.reload(ctx)
	httpx.JSON(w, *s.current.Load())
}

// logs pushes logs: several lines within a short time are merged into one message; end is sent when the container stops.
func (s *Service) logs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.known(func(c Container) bool { return c.ID == id }) {
		httpx.Fail(w, http.StatusNotFound, "Container not found")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	lines := make(chan LogLine, logBatch)
	go func() {
		defer close(lines)
		err := s.docker.Logs(ctx, id, func(l LogLine) {
			select {
			case lines <- l:
			case <-ctx.Done():
			}
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("container logs", "id", id, "err", err)
		}
	}()

	conn := httpx.NewSSE(w)
	var batch []LogLine
	flush := func(event string) error {
		frame, err := httpx.Frame(event, batch)
		batch = batch[:0]
		if err != nil {
			return err
		}
		return conn.Send(frame)
	}
	if conn.Send(httpx.Ping) != nil {
		return
	}
	tick := time.NewTicker(logFlush)
	defer tick.Stop()
	beat := time.NewTicker(20 * time.Second)
	defer beat.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case l, ok := <-lines:
			if !ok {
				_ = flush("end")
				return
			}
			if batch = append(batch, l); len(batch) >= logBatch {
				err = flush("lines")
			}
		case <-tick.C:
			if len(batch) > 0 {
				err = flush("lines")
			}
		case <-beat.C:
			err = conn.Send(httpx.Ping)
		}
		if err != nil {
			return
		}
	}
}
