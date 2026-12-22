// Package containers views and starts and stops Docker containers.
package containers

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"yesnas/internal/admin"
	"yesnas/internal/events"
)

const (
	topic      = "containers" // config and status; pushed only on change
	topicUsage = "usage"      // usage; pushed every 2 seconds while someone is watching
	usageEvery = 2 * time.Second
	settle     = 200 * time.Millisecond // one deployment triggers many events in a row; merge them into one refresh
	retryAfter = 5 * time.Second
)

type Publisher interface {
	Publish(topic string, v any)
	Watched() bool
}

type Recorder interface {
	Record(level events.Level, source, msg string)
}

// Tasks registers background tasks.
type Tasks interface {
	Begin(source, name, detail string) (end func(error))
	BeginProgress(source, name, detail string) (step func(pct float64), end func(error))
	BeginReport(source, name, detail string) (id int64, step func(pct float64, detail string), end func(error))
}

type Store interface {
	Load(ctx context.Context, key string, v any) error
	Save(ctx context.Context, key string, v any) error
}

type Service struct {
	Kept func() string // a USB stick system keeps its own storage pool directory, where new apps go by default; empty means none
	Pool func() string // otherwise the first storage pool, so app data sits with the user's storage and not on the system drive; empty means none
	// Deleted is told a Compose project was deleted, so what was set up with it (its page inside YesNAS) goes too
	Deleted func(ctx context.Context, name string)

	docker    *Docker
	pub       Publisher
	rec       Recorder
	tasks     Tasks
	store     Store
	root      string // newly created Compose projects go here
	missing   bool   // already reported that the data directory is missing
	compose   string
	prefs     atomic.Pointer[Prefs]
	saving    sync.Mutex // when modifying prefs
	updating  sync.Mutex // during auto-update
	sweeping  sync.Mutex // while removing untagged old images
	measuring sync.Mutex
	measured  map[string]sized                     // space used by mounts, protected by measuring
	editing   sync.Mutex                           // rebuild only one container at a time
	moving    sync.Mutex                           // when moving apps
	shifting  atomic.Pointer[admin.EngineProgress] // how far moving Docker's own data is; nil when it isn't
	copyDir   func(ctx context.Context, from, to string) error

	deploying sync.Mutex
	titles    sync.Map // project name to the title its deploy task shows (see Setup)
	deploys   map[string]Deploy
	reports   map[string]func(pct float64, detail string) // each running deploy's background task, which shows its latest line

	meter   meter
	icons   *icons
	loading sync.Mutex // ensures the later-queried list is published later
	changed chan struct{}
	current atomic.Pointer[[]Container] // not modified after publishing
	ups     updates
}

func New(ctx context.Context, d *Docker, p Publisher, r Recorder, t Tasks, st Store, root string) (*Service, error) {
	s := &Service{icons: newIcons(), docker: d, pub: p, rec: r, tasks: t, store: st, root: root, deploys: map[string]Deploy{}, reports: map[string]func(float64, string){}, changed: make(chan struct{}, 1)}
	s.current.Store(&[]Container{})
	s.ups.images, s.ups.remote = map[string]imageInfo{}, map[string]string{}
	s.copyDir = s.copyAsRoot
	prefs := Prefs{Off: []string{}, PruneEvery: "weekly", Auto: []string{}}
	if err := st.Load(ctx, prefsKey, &prefs); err != nil {
		return nil, err
	}
	s.prefs.Store(&prefs)
	s.measured = map[string]sized{}
	if out, err := exec.CommandContext(ctx, "docker", "compose", "version", "--short").Output(); err == nil {
		s.compose = strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
	}
	p.Publish(topicDeploys, map[string]Deploy{})
	return s, nil
}

// Run learns of changes from Docker events and does not poll; usage is collected only while someone is watching.
func (s *Service) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	if !s.resumeEngine(ctx) {
		s.recover(ctx)
	}
	wg.Go(func() { s.watch(ctx) })
	wg.Go(func() { s.tend(ctx) })
	wg.Go(func() { s.checkUpdates(ctx) })
	defer wg.Wait()

	tick := time.NewTicker(usageEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.changed:
			s.reload(ctx)
			s.measure()
		case <-tick.C:
			if s.pub.Watched() {
				s.measure()
			}
		}
	}
}

func (s *Service) reload(ctx context.Context) {
	s.loading.Lock()
	defer s.loading.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := s.docker.List(ctx)
	if err != nil {
		slog.Warn("list containers", "err", err)
		list = []Container{}
	}
	s.versions(ctx, list)
	s.current.Store(&list)
	s.pub.Publish(topic, list)
}

func (s *Service) measure() {
	s.pub.Publish(topicUsage, s.meter.read(*s.current.Load(), time.Now()))
}

// watch keeps the event connection; after a disconnect it reconnects and refreshes everything once to make up for missed changes.
func (s *Service) watch(ctx context.Context) {
	later := time.AfterFunc(0, func() {
		select {
		case s.changed <- struct{}{}:
		default:
		}
	})
	defer later.Stop()
	for ctx.Err() == nil {
		later.Reset(settle)
		err := s.docker.Watch(ctx, func(e dockerEvent) {
			s.record(e)
			later.Reset(settle)
		})
		if ctx.Err() == nil {
			slog.Warn("docker events", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(retryAfter):
		}
	}
}

func (s *Service) record(e dockerEvent) {
	if e.Actor.Attributes[helperLabel] != "" {
		return
	}
	name := e.Actor.Attributes["name"]
	switch e.Action {
	case "start":
		s.rec.Record(events.OK, "Containers", name+" started")
	case "health_status: unhealthy":
		s.rec.Record(events.Warn, "Containers", name+" failed its health check")
	case "die":
		// a normal exit, or termination by a stop signal, isn't abnormal
		switch code := e.Actor.Attributes["exitCode"]; code {
		case "0", "130", "137", "143":
			s.rec.Record(events.Info, "Containers", name+" stopped")
		default:
			s.rec.Record(events.Warn, "Containers", fmt.Sprintf("%s exited unexpectedly (code %s)", name, code))
		}
	}
}
