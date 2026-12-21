package search

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"yesnas/internal/host"
	"yesnas/internal/i18n"
	"yesnas/internal/tasks"
)

const (
	source = "Smart recognition"
	many   = 20 // a few new images now and then are not listed as a task
)

// report puts the progress of model download and image recognition into background tasks.
func (s *Service) report(ctx context.Context) {
	on := false
	var from time.Time // speed is calculated from when it started and how much was left
	var first int
	var recent []count // what was left over the last few minutes
	var look faceWork
	var known []model // the models as last read; the service restarts when settings change, and a moment without an answer isn't a stop
	var knownAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-time.After(5 * time.Second):
		}
		p := s.prefs()
		if p.Model == "" {
			continue
		}
		list, err := s.models(ctx)
		if err == nil {
			known, knownAt = list, time.Now()
		} else if time.Since(knownAt) < time.Minute {
			list, err = known, nil
		}
		i := slices.IndexFunc(list, func(m model) bool { return m.ID == p.Model })
		var running []tasks.Progress
		fetched, done, left := false, 0, 0
		if err == nil && i >= 0 {
			m := list[i]
			fetched = m.Downloaded
			if g := m.Progress; !m.Downloaded && g != nil && g.State == "downloading" && g.Total > 0 {
				running = append(running, tasks.Progress{Key: "model", Name: "Download recognition model", Detail: fmt.Sprintf("%.1f GB total", float64(m.Size)/1000), Pct: float64(g.Done) / float64(g.Total) * 100})
			}
		}
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE vec IS NOT NULL), count(*) FILTER (WHERE todo >= 2) FROM search`).Scan(&done, &left); err != nil {
			if ctx.Err() == nil {
				slog.Warn("search report", "err", err)
			}
			continue
		}
		on = fetched && left > 0 && (on || left >= many)
		hold := s.hold()
		if !on || hold != "" {
			from = time.Time{}
		}
		s.setPace(0)
		if !on || hold != "" {
			recent = nil
		} else {
			recent = keep(recent, count{time.Now(), left})
			s.setPace(pace(recent))
		}
		if on {
			if hold == "" && (from.IsZero() || left > first) {
				from, first = time.Now(), left
			}
			wait := int64(-1)
			if n := first - left; hold == "" && n >= 5 {
				wait = int64(time.Since(from).Seconds() / float64(n) * float64(left))
			}
			detail := fmt.Sprintf("%s items left", i18n.Thousands(left))
			if v := pace(recent); v >= 1 && hold == "" {
				wait = int64(float64(left) / v * 60)
			}
			running = append(running, tasks.Progress{Key: "look", Name: "Recognize photos and videos", Detail: detail, Pct: float64(done) / float64(done+left) * 100, Left: wait, Ref: "look", Paused: hold != "", Wait: hold, Off: p.Off, When: p.When})
		}
		ready := slices.ContainsFunc(list, func(m model) bool { return m.ID == faces[p.Model] && m.Downloaded })
		if look.read(ctx, s.FaceWork); ready && look.on {
			running = append(running, look.progress(tasks.Hold(p.NoFaces, p.When, host.Zone(), time.Now(), s.tasks.Idle()), p))
		}
		s.tasks.Track(source, running, func(key string, _ int64) error {
			if key == "model" && fetched || key == "look" && left == 0 || key == "faces" && look.ok && look.left == 0 {
				return nil
			}
			return tasks.ErrGone // the service stopped; listed again when it runs again
		})
	}
}

// faceWork is how far the Photos app got looking for faces. It does that by itself, with the model here.
type faceWork struct {
	done, left int
	pace       float64
	ok, on     bool // known; enough to list
	at         time.Time
}

// read asks the app. One that doesn't answer for a moment is busy or restarting, so what it said last stands for a minute.
func (f *faceWork) read(ctx context.Context, ask func(context.Context) (int, int, float64, bool)) {
	if ask == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if done, left, pace, ok := ask(ctx); ok {
		*f = faceWork{done, left, pace, true, left > 0 && (f.on || left >= many), time.Now()}
	} else if time.Since(f.at) > time.Minute {
		*f = faceWork{}
	}
}

func (f *faceWork) progress(hold string, p prefs) tasks.Progress {
	t := tasks.Progress{Key: "faces", Name: "Recognize faces", Detail: fmt.Sprintf("%s items left", i18n.Thousands(f.left)), Ref: "faces",
		Pct: float64(f.done) / float64(f.done+f.left) * 100, Left: -1, Paused: hold != "", Wait: hold, Off: p.NoFaces, When: p.When}
	if f.pace >= 1 && hold == "" {
		t.Left = int64(float64(f.left) / f.pace * 60)
	}
	return t
}

// count is how many items were left at one moment.
type count struct {
	at   time.Time
	left int
}

// paceOver is how far back the speed looks: long enough to even out slow and quick pictures, short enough to follow a change.
const paceOver = 5 * time.Minute

// keep adds now to the recent counts and drops the old ones. More left than before means new files were found, and the
// counting starts over.
func keep(recent []count, now count) []count {
	if n := len(recent); n > 0 && now.left > recent[n-1].left {
		recent = nil
	}
	recent = append(recent, now)
	for len(recent) > 1 && now.at.Sub(recent[0].at) > paceOver {
		recent = recent[1:]
	}
	return recent
}

// pace is the items recognized per minute, 0 until it has watched long enough to say.
func pace(recent []count) float64 {
	if len(recent) < 2 {
		return 0
	}
	first, last := recent[0], recent[len(recent)-1]
	span := last.at.Sub(first.at)
	if span < 30*time.Second {
		return 0
	}
	return float64(first.left-last.left) / span.Minutes()
}

func (s *Service) setPace(v float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pace = v
}
