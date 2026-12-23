package system

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/host"
	"yesnas/internal/update"
)

// quietHour is when YesNAS updates itself: between 6 and 7 AM, the same time as Ubuntu's automatic updates.
const quietHour = 6

// night remembers how far today's automatic update has come.
type night struct {
	done string // the day that needs no more tries
	busy string // why it had to wait, so it can be said when the hour is over
}

type step int

const (
	rest    step = iota
	try          // look for a new version and install it
	skipped      // the hour is over and it never got the chance
)

// next decides what to do at this time; busy is only asked during the hour.
func (n *night) next(now time.Time, busy func() string) (step, string) {
	day := now.Format(time.DateOnly)
	if now.Hour() != quietHour {
		why := n.busy
		n.busy = ""
		if why != "" && n.done != day {
			return skipped, why
		}
		return rest, ""
	}
	if n.done == day {
		return rest, ""
	}
	if n.busy = busy(); n.busy != "" {
		return rest, ""
	}
	return try, ""
}

// localNow uses the system's current time zone; time.Local is read only once at program start.
func localNow() time.Time {
	if name := host.Zone(); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return time.Now().In(loc)
		}
	}
	return time.Now()
}

// autoUpdate installs new versions of YesNAS by itself when the user turned that on. Not when running from memory
// without a drive to save to: every restart would bring the old version back.
func (s *Service) autoUpdate(ctx context.Context) {
	if can, _ := update.Updatable(); !can || !update.Keeps() {
		return
	}
	var n night
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
		s.loadRelease(ctx)
		s.rel.mu.Lock()
		on := s.rel.prefs.Auto
		s.rel.mu.Unlock()
		if !on {
			n = night{}
			continue
		}
		now := localNow()
		what, why := n.next(now, s.busy)
		switch what {
		case skipped:
			if v, _ := s.LatestRelease(); v != "" {
				s.rec.Record(events.Info, source, fmt.Sprintf("YesNAS %s wasn't installed automatically because %s. Trying again tomorrow", v, why))
			}
		case try:
			if err := s.checkRelease(ctx); err != nil {
				slog.Info("automatic update", "err", err)
				continue // the release center may answer in a few minutes
			}
			n.done = now.Format(time.DateOnly)
			if v, _ := s.LatestRelease(); v == "" {
				continue
			}
			if _, err := s.install(ctx); err != nil { // install records the failure; tried again tomorrow
				slog.Warn("automatic update", "err", err)
			}
		}
	}
}

// busy says why now is a bad time to restart YesNAS.
func (s *Service) busy() string {
	if s.Busy == nil {
		return ""
	}
	return s.Busy()
}

// errNoHelper is for a missing or outdated root component.
var errNoHelper = errors.New("helper not ready")
