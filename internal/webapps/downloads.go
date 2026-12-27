package webapps

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"yesnas/internal/tasks"
)

// The built-in Downloads app's downloads are listed with YesNAS's background tasks. YesNAS asks the app every few seconds.

const downloadsSource = "Downloads"

// tracker lists tasks that run somewhere else; the tasks service is one
type tracker interface {
	Track(source string, running []tasks.Progress, settle func(key string, start int64) error)
}

// download is one of the app's downloads, as it describes it
type download struct {
	ID, Name, State, Error, Owner string
	Total, Done, Down             int64
}

// progress is the download as a running background task; false once it has finished, failed or is only seeding
func (d download) progress() (tasks.Progress, bool) {
	p := tasks.Progress{Key: d.ID, Name: strings.TrimPrefix(d.Name, "[METADATA]"), By: d.Owner, Speed: uint64(max(d.Down, 0)), Left: -1}
	switch d.State {
	case "run":
	case "meta":
		p.Detail = "Finding the torrent's details"
	case "wait":
		p.Paused, p.Wait = true, "Queued"
	case "held":
		p.Paused, p.Wait = true, "Waits for the download hours"
	case "paused":
		p.Paused = true
	default:
		return p, false
	}
	if d.Total > 0 {
		p.Pct = float64(d.Done) / float64(d.Total) * 100
		if d.Down > 0 && d.State == "run" {
			p.Left = (d.Total - d.Done) / d.Down
		}
	}
	return p, true
}

// settled is how a download that is no longer running ended
func settled(list []download, key string) error {
	i := slices.IndexFunc(list, func(d download) bool { return d.ID == key })
	switch {
	case i < 0:
		return tasks.ErrGone // removed, or a magnet that became the download of its files
	case list[i].State == "fail":
		return errors.New(cmp.Or(list[i].Error, "Download failed"))
	}
	return nil
}

// trackDownloads keeps the background tasks in step with the Downloads app. While the app doesn't answer, what it said last stands.
func (s *Service) trackDownloads(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
		jobs, ok := s.Jobs.(tracker)
		app, found := s.app("downloads")
		if !ok || !found || app.ImportToken == "" {
			continue
		}
		list, err := s.downloads(ctx, app)
		if err != nil {
			continue
		}
		var running []tasks.Progress
		for _, d := range list {
			if p, ok := d.progress(); ok {
				running = append(running, p)
			}
		}
		jobs.Track(downloadsSource, running, func(key string, _ int64) error { return settled(list, key) })
	}
}

func (s *Service) downloads(ctx context.Context, app App) ([]download, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := ask(ctx, app, "", http.MethodGet, "progress", nil)
	if err != nil {
		return nil, err
	}
	var in struct{ Tasks []download }
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	return in.Tasks, nil
}
