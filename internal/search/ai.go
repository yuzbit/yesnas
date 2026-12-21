package search

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/gpu"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/tasks"
)

const (
	key     = "ai"
	threads = 4 // do not use all CPU when recognizing on CPU
)

// prefs are the settings of the recognition service. Apps on this machine can use it too, see Engine.
type prefs struct {
	Model   string `json:"model"`
	Token   string `json:"token"`
	Off     bool   `json:"off"`      // pause recognition
	NoFaces bool   `json:"no_faces"` // apps don't look for faces
	When    string `json:"when"`     // when to recognize: empty means any time, or night, idle
	Port    uint16 `json:"port"`     // port of the recognition service on this machine, 0 if not installed
	Pkg     string `json:"pkg"`      // the ONNX Runtime installed, so a newly installed graphics driver can be put to use
	Libs    string `json:"libs"`     // the libraries installed, so ones a newer version needs are added after an update
}

// fetched is the download progress.
type fetched struct {
	State string `json:"state"` // anything other than downloading means not downloading
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	Error string `json:"error"`
}

type model struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Label      string   `json:"label"`
	Size       int      `json:"size_mb"`
	Downloaded bool     `json:"downloaded"`
	Loaded     bool     `json:"loaded"`
	Progress   *fetched `json:"progress"`
}

var (
	errAway = errors.New("The recognition service isn't running")
	errWait = errors.New("Loading the model…")
)

func (s *Service) prefs() prefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ai
}

// port is the port of the recognition service on this machine, 0 if not running.
func (s *Service) port() uint16 {
	return s.prefs().Port
}

// Engine is how other apps on this machine use the recognition service: where it is, the search model in use, when pictures are
// recognized, and what is turned off.
type Engine struct {
	URL, Token, Model, When string
	Off, NoFaces            bool
}

// Engine is empty when the service isn't installed. Without the face model there are no faces to look for, and apps go on with the rest.
func (s *Service) Engine(ctx context.Context) Engine {
	p := s.prefs()
	if p.Token == "" || p.Model == "" || !s.installed() {
		return Engine{}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, _ := s.models(ctx) // when it's too busy to answer, the choice alone counts
	missing := slices.ContainsFunc(list, func(m model) bool { return m.ID == faces[p.Model] && !m.Downloaded })
	return Engine{fmt.Sprintf("http://127.0.0.1:%d", p.Port), p.Token, p.Model, p.When, p.Off, p.NoFaces || missing}
}

func (s *Service) ask(ctx context.Context, method, path, kind string, body io.Reader, out any) error {
	port := s.port()
	if port == 0 {
		return errAway
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.prefs().Token)
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.Join(errAway, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusServiceUnavailable {
		return errWait
	}
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("Recognition service: %d %s", res.StatusCode, b)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

type answer struct {
	Clip struct{ Embedding []float32 }
	Text struct{ Embedding []float32 } `json:"clip.text"`
	OCR  struct{ Text string }
}

func (s *Service) predict(ctx context.Context, pic []byte, jobs map[string]any) (a answer, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	want, _ := json.Marshal(jobs)
	_ = w.WriteField("tasks", string(want))
	if pic != nil {
		f, _ := w.CreateFormFile("image", "a.jpg")
		_, _ = f.Write(pic)
	}
	_ = w.Close()
	return a, s.ask(ctx, http.MethodPost, "/predict", w.FormDataContentType(), &b, &a)
}

// timeBoth times the same work on the graphics card and the CPU in the background, once both can be used and
// either has no time yet, at most every half hour; the times show in the settings.
func (s *Service) timeBoth(speed map[string]float64) {
	if speed["gpu"] > 0 && speed["cpu"] > 0 {
		return
	}
	s.mu.Lock()
	if time.Since(s.timed) < 30*time.Minute {
		s.mu.Unlock()
		return
	}
	s.timed = time.Now()
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		want, _ := json.Marshal(map[string]any{"clip": map[string]string{"model": s.prefs().Model}, "ocr": struct{}{}})
		_ = w.WriteField("tasks", string(want))
		_ = w.Close()
		if err := s.ask(ctx, http.MethodPost, "/bench", w.FormDataContentType(), &b, nil); err != nil {
			slog.Warn("timing the graphics card", "err", err)
		}
	}()
}

func (s *Service) models(ctx context.Context) ([]model, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var out struct{ Catalog []model }
	err := s.ask(ctx, http.MethodGet, "/models", "", nil, &out)
	return out.Catalog, err
}

// ready checks whether the model is usable; if not downloaded, starts the download.
func (s *Service) ready(ctx context.Context) (model, bool) {
	p := s.prefs()
	list, err := s.models(ctx)
	i := slices.IndexFunc(list, func(m model) bool { return m.ID == p.Model })
	if err != nil || i < 0 {
		return model{}, false
	}
	m := list[i]
	if !m.Downloaded && (m.Progress == nil || m.Progress.State != "downloading" && time.Since(s.fetched) > 5*time.Minute) {
		s.fetched = time.Now()
		if err := s.ask(ctx, http.MethodPost, "/models/"+m.ID+"/download", "", nil, nil); err != nil {
			slog.Warn("search model", "err", err)
		}
	}
	return m, m.Downloaded
}

// looking recognizes images one by one in the background, waiting first when memory is low.
func (s *Service) looking(ctx context.Context) {
	for wait := 20 * time.Second; pause(ctx, wait); {
		wait = 20 * time.Second
		if s.prefs().Model == "" {
			continue
		}
		if s.prefs().Off {
			wait = 2 * time.Second // start soon after "continue" is clicked
			continue
		}
		m, ok := s.ready(ctx)
		if !ok {
			continue
		}
		if s.hold() != "" {
			wait = 5 * time.Second
			continue
		}
		need := 900
		if !m.Loaded {
			need += m.Size * 5 / 4
		}
		if spare() < need {
			s.waitMemory(need)
			continue
		}
		s.waitMemory(0)
		// do not send again if the thread count is already this: the recognition service unloads the model when it receives settings
		var cfg struct{ Threads int }
		if err := s.ask(ctx, http.MethodGet, "/config", "", nil, &cfg); err != nil || cfg.Threads != threads {
			_ = s.ask(ctx, http.MethodPut, "/config", "application/json", strings.NewReader(fmt.Sprintf(`{"threads":%d}`, threads)), nil)
		}
		tried := map[string]bool{} // those that did not succeed this round
		for ctx.Err() == nil && s.hold() == "" && spare() > 500 && len(tried) < 50 {
			path, mtime, match, err := s.nextLook(ctx, tried)
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			if err != nil {
				slog.Warn("search look", "err", err)
				break
			}
			text, vec, ok, err := s.twin(ctx, path)
			if err != nil && ctx.Err() == nil {
				slog.Warn("search copies", "err", err)
			}
			if !ok {
				text, vec, err = s.look(ctx, path, match)
			}
			if errors.Is(err, errWait) {
				if !pause(ctx, 3*time.Second) {
					return
				}
				if _, ok := s.ready(ctx); !ok {
					break
				}
				continue
			}
			if errors.Is(err, errAway) || ctx.Err() != nil {
				break
			}
			if err != nil { // an image that cannot be opened now will not open later either
				slog.Info("search look", "path", path, "err", err)
				tried[path] = true
			}
			if match {
				err = s.matched(ctx, path, mtime, vec)
			} else {
				err = s.done(ctx, path, mtime, 0, text, vec)
			}
			if err != nil {
				slog.Warn("search look", "err", err)
				break
			}
		}
	}
}

// look recognizes an image, a video or the scanned pages of a PDF; with match the text in an image is not read.
func (s *Service) look(ctx context.Context, path string, match bool) (string, []byte, error) {
	if pdfExt.MatchString(path) {
		text, err := s.scans(ctx, path)
		return text, nil, err
	}
	pic, err := s.files.Picture(ctx, path)
	if err != nil {
		return "", nil, err
	}
	jobs := map[string]any{"clip": map[string]string{"model": s.prefs().Model}}
	if imageExt.MatchString(path) && !match {
		jobs["ocr"] = struct{}{}
	}
	a, err := s.predict(ctx, pic, jobs)
	if err != nil {
		return "", nil, err
	}
	return a.OCR.Text, pack(a.Clip.Embedding), nil
}

// scans recognizes the text in scanned PDFs and appends it to the existing text.
func (s *Service) scans(ctx context.Context, path string) (string, error) {
	dir, err := os.MkdirTemp("", "yesnas-pdf-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	doc, err := readPDF(ctx, path, dir)
	if err != nil {
		return "", err
	}
	text := doc.Text
	pages, _ := filepath.Glob(filepath.Join(dir, "*.jpg"))
	for _, p := range pages {
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		a, err := s.predict(ctx, b, map[string]any{"ocr": struct{}{}})
		if err != nil {
			return "", err
		}
		text += "\n" + a.OCR.Text
	}
	return text, nil
}

// spare is the memory available now, in MB.
// waitMemory records how much free memory recognition is waiting for, so settings can say why nothing happens.
func (s *Service) waitMemory(mb int) {
	s.mu.Lock()
	s.short = mb
	s.mu.Unlock()
}

func spare() int {
	b, _ := os.ReadFile("/proc/meminfo")
	for l := range strings.Lines(string(b)) {
		var kb int
		if n, _ := fmt.Sscanf(l, "MemAvailable: %d kB", &kb); n == 1 {
			return kb / 1024
		}
	}
	return 0
}

// The models must be visible before downloading too.
var catalog = []model{
	{ID: "clipstral-1b", Kind: "clip", Size: 2520},
	{ID: "chinese-clip-vit-b-16", Kind: "clip", Size: 750},
	{ID: "chinese-clip-vit-l-14", Kind: "clip", Size: 1630},
	{ID: "chinese-clip-vit-h-14", Kind: "clip", Size: 3900},
	{ID: "antelopev2", Kind: "face", Size: 344},
	{ID: "buffalo_l", Kind: "face", Size: 281},
}

// answered notes whether the running recognition service answered. One that hasn't for a while, say still on a port
// from before a reinstall, is restarted with the current settings, at most every few minutes.
// A service that is busy, such as loading models onto a graphics card for the first time, can take minutes to answer:
// only one that refuses the connection (nothing listening on its port) is restarted.
func (s *Service) answered(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	switch {
	case !errors.Is(err, syscall.ECONNREFUSED):
		s.silent = time.Time{}
	case s.silent.IsZero():
		s.silent = now
	case !s.inst.Busy && now.Sub(s.silent) > 90*time.Second && now.Sub(s.kicked) > 5*time.Minute:
		s.kicked = now
		go func() {
			if err := s.restart(context.Background()); err != nil {
				slog.Warn("restart the recognition service", "err", err)
			}
		}()
	}
}

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	p := s.prefs()
	out := struct {
		State  string             `json:"state"`  // none stopped starting on
		Setup  setupState         `json:"setup"`  // install progress
		Device string             `json:"device"` // what it computes with, e.g. "Intel GPU · OpenVINO"
		Use    string             `json:"use"`    // what the user chose to compute with: auto, gpu or cpu
		Gpu    bool               `json:"gpu"`    // a graphics card the service can use is there, so there is a choice
		Card   string             `json:"card"`   // the graphics card model, e.g. Intel UHD Graphics
		Link   string             `json:"link"`   // how it is connected, e.g. PCIe 4.0 ×16; empty for built-in graphics
		Speed  map[string]float64 `json:"speed"`
		CPU    string             `json:"cpu"`    // the processor model, e.g. Intel Core i5-1235U  // average milliseconds per image on gpu and cpu, those measured
		Hint   string             `json:"hint"`   // what to do when the GPU driver is not set up properly
		Driver *driverView        `json:"driver"` // the graphics card driver that can be installed here; null when not needed
		Model  string             `json:"model"`
		Face   string             `json:"face"` // the face model that goes with it, for apps
		Off    bool               `json:"off"`
		Faces  bool               `json:"faces"` // apps look for faces
		When   string             `json:"when"`
		Hold   string             `json:"hold"` // why nothing is being recognized now
		Models []model            `json:"models"`
		Memory int                `json:"memory"` // memory of this machine, MB
		Done   int                `json:"done"`
		Left   int                `json:"left"`
		Pace   float64            `json:"pace"` // items a minute lately, 0 when not known
		Files  int                `json:"files"`
	}{State: "none", Model: p.Model, Face: faces[p.Model], Off: p.Off, Faces: !p.NoFaces, When: p.When, Hold: s.hold(), Models: catalog, Memory: total()}
	s.mu.Lock()
	out.Setup = s.inst
	s.mu.Unlock()
	if s.installed() {
		out.State = "stopped"
		if running(r.Context()) {
			out.State = "starting"
			list, err := s.models(r.Context())
			s.answered(err)
			s.mu.Lock()
			if err == nil {
				s.okAt, s.list = time.Now(), list
			} else if !errors.Is(err, syscall.ECONNREFUSED) && time.Since(s.okAt) < 15*time.Minute {
				list, err = s.list, nil // busy rather than gone: it answered a moment ago
			}
			s.mu.Unlock()
			if err == nil {
				out.State, out.Models = "on", list
				// a busy service may not answer; the page should not wait for it
				ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
				defer cancel()
				var h struct{ Device string }
				if s.ask(ctx, http.MethodGet, "/health", "", nil, &h) == nil {
					out.Device = h.Device
				}
				var c struct {
					Device string
					Gpu    struct{ Available bool }
					Speed  map[string]float64
				}
				if s.ask(ctx, http.MethodGet, "/config", "", nil, &c) == nil {
					out.Use, out.Gpu, out.Card, out.Link, out.Speed = c.Device, c.Gpu.Available, gpu.Model(), gpu.Link(), c.Speed
					out.CPU = gpu.CPU()
					if c.Gpu.Available && !p.Off {
						s.timeBoth(c.Speed)
					}
				}
				out.Hint = detect().Hint
				out.Driver = s.driver(r)
			}
		}
	}
	s.mu.Lock()
	out.Pace = s.pace
	short := s.short
	s.mu.Unlock()
	if out.Hold == "" && short > 0 && out.State == "on" {
		out.Hold = fmt.Sprintf("Waiting for %.1f GB of free memory", float64(short)/1024)
	}
	out.Setup.Step, out.Setup.Error = i18n.R(r, out.Setup.Step), i18n.R(r, out.Setup.Error)
	out.Device, out.Hint, out.Hold = i18n.R(r, out.Device), i18n.R(r, out.Hint), i18n.R(r, out.Hold)
	err := s.db.QueryRowContext(r.Context(), `SELECT count(*) FILTER (WHERE vec IS NOT NULL), count(*) FILTER (WHERE todo >= 2), count(*) FILTER (WHERE NOT dir) FROM search`).Scan(&out.Done, &out.Left, &out.Files)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "Couldn't read the search index")
		return
	}
	httpx.JSON(w, out)
}

// setup installs the recognition service, changes the model, pauses and resumes, or changes when to recognize.
func (s *Service) setup(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Model *string
		Off   *bool
		Faces *bool
		When  *string
		Start bool    // restart the recognition service
		Use   *string // compute with the graphics card (gpu) or the processor (cpu)
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&b); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if b.Model != nil && !searchModel(*b.Model) {
		httpx.Fail(w, http.StatusBadRequest, "Unknown model")
		return
	}
	if b.Use != nil {
		if !slices.Contains([]string{"auto", "gpu", "cpu"}, *b.Use) {
			httpx.Fail(w, http.StatusBadRequest, "Unknown option")
			return
		}
		// kept by the recognition service itself; the models are loaded again with it on the next image
		body := fmt.Sprintf(`{"device":%q}`, *b.Use)
		if err := s.ask(r.Context(), http.MethodPut, "/config", "application/json", strings.NewReader(body), nil); err != nil {
			httpx.Fail(w, http.StatusConflict, "The recognition service isn't running")
			return
		}
		s.note(map[string]string{"auto": "Smart recognition picks the graphics card or processor itself", "gpu": "Smart recognition now uses the graphics card", "cpu": "Smart recognition now uses the processor"}[*b.Use])
		httpx.JSON(w, struct{}{})
		return
	}
	if b.When != nil && !tasks.ValidWhen(*b.When) {
		httpx.Fail(w, http.StatusBadRequest, "Unknown option")
		return
	}
	s.mu.Lock()
	old, p := s.ai, s.ai
	s.mu.Unlock()
	p.Token = cmp.Or(p.Token, strings.ToLower(rand.Text()))
	if b.Model != nil {
		p.Model, p.Off = *b.Model, false
	}
	if b.Off != nil {
		p.Off = *b.Off
	}
	if b.Faces != nil {
		p.NoFaces = !*b.Faces
	}
	if b.When != nil {
		p.When = *b.When
	}
	s.mu.Lock()
	busy := s.inst.Busy
	s.mu.Unlock()
	setup := !s.installed() && b.Model != nil
	if setup && busy {
		httpx.Fail(w, http.StatusConflict, "Installing…")
		return
	}
	if b.Start && s.installed() {
		if err := s.restart(r.Context()); err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
	}
	if err := s.store.Save(r.Context(), key, p); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "Couldn't save")
		return
	}
	s.mu.Lock()
	s.ai = p
	clear(s.asked)
	if setup {
		s.inst = setupState{Busy: true, Pct: 1, Step: "Starting installation"}
	}
	s.mu.Unlock()
	if setup {
		go s.install(p)
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
	if old.Model != "" && old.Model != p.Model {
		if err := s.forget(r.Context()); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "Couldn't save")
			return
		}
		s.dirty()
	}
	if s.Switched != nil {
		s.Switched()
	}
	switch {
	case setup:
		s.note("Started installing smart recognition")
	case old.Model != "" && old.Model != p.Model:
		s.note("Changed the smart recognition model. Files will be recognized again")
	case p.Off != old.Off && p.Off:
		s.note("Paused smart recognition")
	case p.Off != old.Off:
		s.note("Resumed smart recognition")
	case p.NoFaces != old.NoFaces && p.NoFaces:
		s.note("Turned off face recognition")
	case p.NoFaces != old.NoFaces:
		s.note("Turned on face recognition")
	case p.When != old.When:
		s.note("Changed when smart recognition runs")
	case b.Start:
		s.note("Restarted smart recognition")
	}
	httpx.JSON(w, struct{}{})
}

func (s *Service) note(msg string) {
	if s.Rec != nil && msg != "" {
		s.Rec.Record(events.Info, source, msg)
	}
}

func total() int {
	b, _ := os.ReadFile("/proc/meminfo")
	var kb int
	_, _ = fmt.Sscanf(string(b), "MemTotal: %d kB", &kb)
	return kb / 1024
}
