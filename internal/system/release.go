package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"syscall"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/storage"
	"yesnas/internal/update"
)

const releaseKey = "release"

// Release is YesNAS's own version and online upgrade state.
type Release struct {
	Version    string  `json:"version"`
	Build      int64   `json:"build"`
	Beta       bool    `json:"beta"`
	Auto       bool    `json:"auto"`       // installs new versions by itself
	Can        bool    `json:"can"`        // this device can upgrade online
	Why        string  `json:"why"`        // reason when it cannot
	Latest     *Latest `json:"latest"`     // when there is a new version
	CheckedAt  int64   `json:"checkedAt"`  // milliseconds
	Error      string  `json:"error"`      // reason the last check failed
	Installing bool    `json:"installing"` // downloading and installing
	Keeps      bool    `json:"keeps"`      // whether the new version persists after a reboot; false when running from memory and unable to save to the boot drive
}

type Latest struct {
	Version     string `json:"version"`
	Build       int64  `json:"build"`
	Notes       string `json:"notes"`
	PublishedAt string `json:"publishedAt"`
	Size        int64  `json:"size"`
	Required    bool   `json:"required"` // the current version is too old and must be upgraded
}

type releasePrefs struct {
	Beta bool `json:"beta"`
	Auto bool `json:"auto,omitempty"`
}

type releases struct {
	mu         sync.Mutex
	prefs      releasePrefs
	loaded     bool
	signed     *update.Signed
	latest     *Latest
	checkedAt  int64
	err        string
	installing bool
	told       int64 // build number already notified
}

// lang translates the reason when this device cannot update online
func (s *Service) releaseInfo(lang string) Release {
	r := &s.rel
	r.mu.Lock()
	defer r.mu.Unlock()
	can, why := update.Updatable()
	return Release{Version: update.Version, Build: update.Current(), Beta: r.prefs.Beta, Auto: r.prefs.Auto, Can: can, Why: i18n.T(lang, why),
		Latest: r.latest, CheckedAt: r.checkedAt, Error: r.err, Installing: r.installing, Keeps: update.Keeps()}
}

func (s *Service) loadRelease(ctx context.Context) {
	r := &s.rel
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded && s.web.store.Load(ctx, releaseKey, &r.prefs) == nil {
		r.loaded = true
	}
}

// checkRelease asks the release center whether there is a new version; when there is one and it has not been notified, writes it to the system events.
func (s *Service) checkRelease(ctx context.Context) error {
	s.loadRelease(ctx)
	r := &s.rel
	defer s.host.Refresh() // refresh the top bar after releasing the lock
	r.mu.Lock()
	channel := "stable"
	if r.prefs.Beta {
		channel = "beta"
	}
	r.mu.Unlock()
	signed, m, err := update.Check(ctx, channel, update.Device())
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checkedAt = time.Now().UnixMilli()
	if err != nil {
		r.err = err.Error()
		return err
	}
	r.err, r.signed, r.latest = "", nil, nil
	if m == nil || m.Build <= update.Current() {
		return nil
	}
	f, ok := m.File()
	if !ok {
		return nil
	}
	r.signed = signed
	r.latest = &Latest{Version: m.Version, Build: m.Build, Notes: m.Notes, PublishedAt: m.PublishedAt, Size: f.Size, Required: update.Current() < m.MinBuild}
	if r.told != m.Build {
		r.told = m.Build
		s.rec.Record(events.Info, source, fmt.Sprintf("YesNAS %s is available", m.Version))
	}
	return nil
}

// watchRelease checks once a minute after boot, then every 6 hours.
func (s *Service) watchRelease(ctx context.Context) {
	if can, _ := update.Updatable(); !can {
		return
	}
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := s.checkRelease(ctx); err != nil {
			slog.Info("release check", "err", err)
		}
		wait = 6 * time.Hour
	}
}

func (s *Service) releaseRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/system/release/check", func(w http.ResponseWriter, r *http.Request) {
		if err := s.checkRelease(r.Context()); err != nil {
			httpx.Fail(w, http.StatusBadGateway, err.Error())
			return
		}
		httpx.JSON(w, s.releaseInfo(i18n.Of(w)))
	})
	mux.HandleFunc("POST /api/v1/system/release/beta", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		s.loadRelease(r.Context())
		s.rel.mu.Lock()
		s.rel.prefs.Beta = in.On
		p := s.rel.prefs
		s.rel.mu.Unlock()
		if err := s.web.store.Save(r.Context(), releaseKey, p); err != nil {
			httpx.Fail(w, http.StatusServiceUnavailable, "The database isn't available right now. Try again later.")
			return
		}
		if in.On {
			s.rec.Record(events.Info, source, "Turned on beta updates")
		} else {
			s.rec.Record(events.Info, source, "Turned off beta updates")
		}
		_ = s.checkRelease(r.Context()) // the channel changed; check right away for a matching version; failing to connect does not affect saving
		httpx.JSON(w, s.releaseInfo(i18n.Of(w)))
	})
	mux.HandleFunc("POST /api/v1/system/release/auto", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		s.loadRelease(r.Context())
		s.rel.mu.Lock()
		p := s.rel.prefs
		s.rel.mu.Unlock()
		p.Auto = in.On
		if err := s.web.store.Save(r.Context(), releaseKey, p); err != nil {
			httpx.Fail(w, http.StatusServiceUnavailable, "The database isn't available right now. Try again later.")
			return
		}
		s.rel.mu.Lock()
		s.rel.prefs.Auto = in.On
		s.rel.mu.Unlock()
		if in.On {
			s.rec.Record(events.Info, source, "Turned on automatic YesNAS updates")
		} else {
			s.rec.Record(events.Info, source, "Turned off automatic YesNAS updates")
		}
		httpx.JSON(w, s.releaseInfo(i18n.Of(w)))
	})
	mux.HandleFunc("POST /api/v1/system/release/install", s.installRelease)
}

type installed struct {
	Version string `json:"version"`
	Lasting bool   `json:"lasting"`
}

func (s *Service) installRelease(w http.ResponseWriter, r *http.Request) {
	out, err := s.install(context.WithoutCancel(r.Context()))
	switch {
	case errors.Is(err, errNoHelper):
		httpx.Fail(w, http.StatusServiceUnavailable, "The system helper isn't running or needs an update: "+storage.SetupCommand())
	case err != nil:
		httpx.Fail(w, http.StatusConflict, err.Error())
	default:
		httpx.JSON(w, out)
	}
}

// install has the root component download and replace the program; on success this program exits shortly after and systemd restarts it with the new program.
func (s *Service) install(ctx context.Context) (out installed, err error) {
	if can, why := update.Updatable(); !can {
		return out, errors.New(why)
	}
	if !storage.HelperReady(ctx) {
		return out, errNoHelper
	}
	rel := &s.rel
	rel.mu.Lock()
	if rel.installing {
		rel.mu.Unlock()
		return out, errors.New("Installing updates…")
	}
	signed, latest := rel.signed, rel.latest
	if signed == nil || latest == nil {
		rel.mu.Unlock()
		return out, errors.New("No new version to install. Check for updates first")
	}
	rel.installing = true
	rel.mu.Unlock()

	body, _ := json.Marshal(signed)
	end := s.tasks.Begin(source, "Update YesNAS", "Download "+latest.Version)
	err = storage.AskHelper(ctx, "update", body, &out)
	end(err)
	if err != nil {
		s.rec.Record(events.Error, source, "Couldn't update YesNAS: "+err.Error())
		rel.mu.Lock()
		rel.installing = false
		rel.mu.Unlock()
		return out, err
	}
	msg := fmt.Sprintf("Updated YesNAS to %s. Restarting", out.Version)
	if !out.Lasting {
		msg += ". It runs from memory; after the computer restarts it goes back to the version on the USB stick"
	}
	s.rec.Record(events.Info, source, msg)
	// let the web page receive the result first, then exit normally; systemd starts the new program immediately
	time.AfterFunc(time.Second, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) })
	return out, nil
}

// LatestRelease is for the top bar: the version that can be updated to (empty when already latest), and whether the update is mandatory.
func (s *Service) LatestRelease() (string, bool) {
	s.rel.mu.Lock()
	defer s.rel.mu.Unlock()
	if s.rel.latest == nil {
		return "", false
	}
	return s.rel.latest.Version, s.rel.latest.Required
}
