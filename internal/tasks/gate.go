package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/host"
	"yesnas/internal/httpx"
)

// Gate lets a task be paused. Only for tasks that are safe to stop halfway and can resume.
type Gate struct {
	s     *Service
	id    int64
	off   bool          // the user clicked pause
	when  string        // when to run
	sends bool          // uploads to other devices
	hold  chan struct{} // non-nil while stopped, closed on resume
	at    time.Time     // when it was paused
	lost  time.Duration // total time paused, not counted when estimating remaining time
	stop  func()        // ends the task when it is deleted while running; nil when it can't be
	gone  bool          // deleted while running: it ends now and its record goes with it
}

// BeginGate is the same as BeginProgress, and can also be paused.
func (s *Service) BeginGate(source, name, detail string) (step func(pct float64), g *Gate, end func(error)) {
	id, end := s.begin(source, "", name, detail)
	g = &Gate{s: s, id: id}
	g.edit(func(t *Task) { t.gate, t.Can = g, true })
	return func(pct float64) {
		g.edit(func(t *Task) {
			t.Pct, t.Left = pct, -1
			if g.hold == nil {
				t.Left = estimate(t.Start+g.lost.Milliseconds(), pct)
			}
		})
	}, g, end
}

func (g *Gate) edit(fn func(*Task)) {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	if i := slices.IndexFunc(g.s.list, func(t Task) bool { return t.ID == g.id && t.State == Run }); i >= 0 {
		fn(&g.s.list[i])
		g.s.publish()
	}
}

// Allow sets whether pausing is possible, for cases only known after starting.
func (g *Gate) Allow(on bool) {
	g.edit(func(t *Task) {
		if t.Can = on; !on {
			g.off, g.when = false, ""
			g.apply(t)
		}
	})
}

// Sends means this task itself uploads to other devices.
func (g *Gate) Sends() {
	g.edit(func(*Task) { g.sends = true })
}

// OnStop lets the task be deleted while it runs: stop must make it end soon, and its record goes once it has.
func (g *Gate) OnStop(stop func()) {
	g.edit(func(t *Task) { g.stop, t.Del = stop, true })
}

// Gone means it was deleted while running and must end now.
func (g *Gate) Gone() bool {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.gone
}

// Paused means it must stop now.
func (g *Gate) Paused() bool {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.hold != nil
}

// Wait blocks while paused until resumed; returns false when ctx is canceled.
func (g *Gate) Wait(ctx context.Context) bool {
	g.s.mu.Lock()
	hold := g.hold
	g.s.mu.Unlock()
	if hold == nil {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-hold:
		return true
	}
}

// why is the reason it is stopped now; empty means not stopped. All of the following need the lock first.
func (g *Gate) why() string {
	if g.gone {
		return ""
	}
	return Hold(g.off, g.when, host.Zone(), time.Now(), g.s.load.idle)
}

func (g *Gate) apply(t *Task) {
	why := g.why()
	switch {
	case why != "" && g.hold == nil:
		g.hold, g.at = make(chan struct{}), time.Now()
		t.Left = -1
	case why == "" && g.hold != nil:
		close(g.hold)
		g.hold = nil
		g.lost += time.Since(g.at)
	}
	t.Paused, t.Wait, t.Off, t.When = why != "", why, g.off, g.when
}

// kill ends a running task that can be deleted; false when no such task is running.
func (s *Service) kill(id int64) (bool, error) {
	s.mu.Lock()
	i := slices.IndexFunc(s.list, func(t Task) bool { return t.ID == id && t.State == Run })
	if i < 0 {
		s.mu.Unlock()
		return false, nil
	}
	t := &s.list[i]
	g := t.gate
	if g == nil || g.stop == nil {
		s.mu.Unlock()
		return true, errors.New("This task can't be deleted while it runs")
	}
	if !g.gone {
		g.gone = true
		g.apply(t) // a paused task wakes up, sees it is gone and ends
		s.publish()
		s.rec.Record(events.Info, t.Source, "Deleted "+t.Name)
	}
	stop := g.stop
	s.mu.Unlock()
	stop()
	return true, nil
}

// change is what is changed on the web page: pause or resume, and when to run.
type change struct {
	Off  *bool
	When *string
}

func (s *Service) set(id int64, c change) error {
	if c.When != nil && !ValidWhen(*c.When) {
		return errors.New("Unknown option")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.list, func(t Task) bool { return t.ID == id && t.State == Run })
	if i < 0 {
		return errors.New("The task has already finished")
	}
	t := &s.list[i]
	if t.gate == nil || !t.Can {
		return errors.New("This task can't be paused")
	}
	if c.Off != nil {
		t.gate.off = *c.Off
	}
	if c.When != nil {
		t.gate.when = *c.When
	}
	t.gate.apply(t)
	s.publish()
	switch {
	case c.Off != nil && *c.Off:
		s.rec.Record(events.Info, t.Source, "Paused "+t.Name)
	case c.Off != nil:
		s.rec.Record(events.Info, t.Source, "Resumed "+t.Name)
	case c.When != nil:
		s.rec.Record(events.Info, t.Source, "Changed when this runs: "+t.Name)
	}
	return nil
}

func (s *Service) serveSet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var c change
	if err != nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&c) != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if err := s.set(id, c); err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	httpx.JSON(w, struct{}{})
}
