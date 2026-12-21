package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"yesnas/writer/internal/disk"
	"yesnas/writer/internal/flash"
	"yesnas/writer/internal/netcheck"
	"yesnas/writer/internal/release"
	"yesnas/writer/internal/settings"
	"yesnas/writer/internal/wifi"
)

// App is what the window talks to. Paths never come from the page: the source is either the verified download
// or a file the user picked in the system dialog, and drives are named by the id from the last list.
type App struct {
	ctx context.Context

	mu      sync.Mutex
	rel     *release.Release
	older   []*release.Release // earlier releases, from Releases
	src     *Source
	drives  []disk.Drive
	cancel  context.CancelFunc
	working bool
	hello   sync.Once

	loading bool   // the release center is being asked for the latest image
	failed  string // why the last ask failed, "" if it didn't
}

// Source is the image that will be written.
type Source struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Official bool   `json:"official"` // matches a file published by the release center
	Version  string `json:"version"`
	Download bool   `json:"download"` // came from the release center rather than a local file
	path     string
	sha256   string
}

// Latest is the newest image in the release center.
type Latest struct {
	Version     string `json:"version"`
	Build       int64  `json:"build"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	PublishedAt string `json:"publishedAt"`
}

// Drive is a drive as the page shows it.
type Drive struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Bus      string `json:"bus"`
	TooSmall bool   `json:"tooSmall"`
}

// Progress is sent to the page as the "progress" event.
type Progress struct {
	Phase string  `json:"phase"` // check, download, hash, write, verify, eject
	Done  int64   `json:"done"`
	Total int64   `json:"total"`
	Rate  float64 `json:"rate"` // bytes per second
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.prefetch()
}

// LatestState is what the page knows about the newest image: the one known so far (from this start or saved from
// the last one), whether the release center is being asked right now, and why the last ask failed.
type LatestState struct {
	Latest  *Latest `json:"latest"`
	Loading bool    `json:"loading"`
	Error   string  `json:"error"`
}

func (a *App) state() LatestState {
	st := LatestState{Loading: a.loading, Error: a.failed}
	if a.rel != nil {
		st.Latest = latestOf(a.rel)
	}
	return st
}

// prefetch shows the image saved from the last start, then asks the release center in the background as soon as
// the app starts, so the network never holds up the window. Each answer reaches the page as the "latest" event.
func (a *App) prefetch() {
	if saved, err := release.Saved(release.Image); err == nil {
		a.rel = saved
	}
	a.RefreshLatest()
}

// RefreshLatest asks the release center again in the background (the Retry button); it returns at once.
func (a *App) RefreshLatest() {
	a.mu.Lock()
	if a.loading {
		a.mu.Unlock()
		return
	}
	a.loading, a.failed = true, ""
	a.mu.Unlock()
	runtime.EventsEmit(a.ctx, "latest", a.Latest())
	go func() {
		r, err := release.Latest(a.ctx, release.Image)
		a.mu.Lock()
		a.loading = false
		if err != nil {
			a.failed = code("latest", err).Error()
		} else {
			a.rel = r
		}
		st := a.state()
		a.mu.Unlock()
		runtime.EventsEmit(a.ctx, "latest", st)
	}()
}

func latestOf(r *release.Release) *Latest {
	return &Latest{Version: r.Version, Build: r.Build, Name: r.File.Name, Size: r.File.Size, PublishedAt: r.PublishedAt}
}

// codes are the errors the page knows how to explain; anything else is shown as a general failure.
var codes = []error{
	release.ErrOffline, release.ErrBadSignature, release.ErrNotFound, release.ErrDownload, release.ErrChecksum,
	disk.ErrUnsupported, disk.ErrGone, disk.ErrChanged, disk.ErrBusy,
	flash.ErrAuth, flash.ErrTooSmall, flash.ErrSourceChanged, flash.ErrVerify,
	errSettings, wifi.ErrLocation, wifi.ErrNoWifi, context.Canceled,
}

// errSettings means the image was written and verified but the network settings could not be put on the drive.
var errSettings = errors.New("settings")

// code turns an error into the short code sent to the page, logging the details.
func code(op string, err error) error {
	if err == nil {
		return nil
	}
	log.Printf("%s: %v", op, err)
	for _, c := range codes {
		if errors.Is(err, c) {
			if c == context.Canceled {
				return errors.New("cancelled")
			}
			return c
		}
	}
	return errors.New("failed")
}

// begin starts a long task that Cancel can stop; only one runs at a time.
func (a *App) begin() (context.Context, func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.working {
		return nil, nil, errors.New("busy")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.working, a.cancel = true, cancel
	return ctx, func() {
		cancel()
		a.mu.Lock()
		a.working, a.cancel = false, nil
		a.mu.Unlock()
	}, nil
}

// Cancel stops the download, check or write in progress.
func (a *App) Cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

func (a *App) reporter(phase string) func(done, total int64) {
	start, startDone := time.Now(), int64(-1)
	return func(done, total int64) {
		if startDone < 0 {
			startDone = done
		}
		rate := 0.0
		if s := time.Since(start).Seconds(); s > 0.3 {
			rate = float64(done-startDone) / s
		}
		runtime.EventsEmit(a.ctx, "progress", Progress{Phase: phase, Done: done, Total: total, Rate: rate})
	}
}

// Latest answers at once with what is known now; it never waits for the network.
func (a *App) Latest() LatestState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state()
}

// Update is a newer YesNAS Writer, for the link next to the version number.
type Update struct {
	Version string `json:"version"`
	URL     string `json:"url"`
}

// CheckUpdate is called once by the page with this copy's version (from wails.json) and its language. It tells
// the release center this copy started (once, no periodic messages) and answers whether a newer Writer exists.
// Any failure just means no link is shown.
func (a *App) CheckUpdate(version, lang string) *Update {
	a.hello.Do(func() { go release.Hello(a.ctx, version, lang) })
	r, err := release.Update(a.ctx, version)
	if err != nil || r == nil {
		if err != nil {
			log.Printf("update check: %v", err)
		}
		return nil
	}
	return &Update{Version: r.Version, URL: r.File.URL}
}

// Releases lists earlier releases than the latest, newest first, at most five, for the image list.
func (a *App) Releases() ([]Latest, error) {
	l, err := release.History(a.ctx, release.Image, 6)
	if err != nil {
		return nil, code("history", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var top int64
	if a.rel != nil {
		top = a.rel.Build
	} else if len(l) > 0 {
		top = l[0].Build
	}
	a.older = nil
	out := []Latest{}
	for _, r := range l {
		if r.Build < top && len(out) < 5 {
			a.older = append(a.older, r)
			out = append(out, *latestOf(r))
		}
	}
	return out, nil
}

// Download fetches (or re-checks the cached copy of) an image and makes it the source: the latest when version is
// empty, otherwise one of the earlier releases Releases listed.
func (a *App) Download(version string) (*Source, error) {
	a.mu.Lock()
	r := a.rel
	if version != "" && (r == nil || r.Version != version) {
		r = nil
		for _, o := range a.older {
			if o.Version == version {
				r = o
			}
		}
	}
	a.mu.Unlock()
	if r == nil {
		return nil, release.ErrOffline // the button is off until an image is known
	}
	ctx, end, err := a.begin()
	if err != nil {
		return nil, err
	}
	defer end()
	path, err := r.Download(ctx, a.reporter("check"), a.reporter("download"))
	if err != nil {
		return nil, code("download", err)
	}
	s := &Source{Name: r.File.Name, Size: r.File.Size, Official: true, Version: r.Version, Download: true, path: path, sha256: r.File.SHA256}
	a.setSource(s)
	return s, nil
}

// ChooseFile lets the user pick a local .img or .iso, hashes it and checks whether it is an official release.
// Returns nil when the dialog is cancelled.
func (a *App) ChooseFile(title string) (*Source, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   title,
		Filters: []runtime.FileFilter{{DisplayName: "Disk image (*.img, *.iso)", Pattern: "*.img;*.iso"}},
	})
	if err != nil || path == "" {
		return nil, nil
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return nil, errors.New("bad_file")
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".img" && ext != ".iso" {
		return nil, errors.New("bad_file")
	}
	ctx, end, err := a.begin()
	if err != nil {
		return nil, err
	}
	defer end()
	sum, err := release.HashFile(ctx, path, a.reporter("hash"))
	if err != nil {
		return nil, code("hash", err)
	}
	s := &Source{Name: filepath.Base(path), Size: fi.Size(), path: path, sha256: sum}
	s.Official, s.Version = a.official(ctx, sum, fi.Size())
	a.setSource(s)
	return s, nil
}

// official says whether a file is a published YesNAS image. It compares with the image already known first, then
// asks the release center for both platforms at once, waiting at most 5 seconds; without an answer it says no.
func (a *App) official(ctx context.Context, sum string, size int64) (bool, string) {
	a.mu.Lock()
	r := a.rel
	a.mu.Unlock()
	if r != nil && r.File.SHA256 == sum && r.File.Size == size {
		return true, r.Version
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found := make(chan string, 2)
	for _, p := range []string{release.Image, release.ISO} {
		go func(p string) {
			if r, err := release.Latest(ctx, p); err == nil && r.File.SHA256 == sum && r.File.Size == size {
				found <- r.Version
			} else {
				found <- ""
			}
		}(p)
	}
	for i := 0; i < 2; i++ {
		if v := <-found; v != "" {
			return true, v
		}
	}
	return false, ""
}

func (a *App) setSource(s *Source) {
	a.mu.Lock()
	a.src = s
	a.mu.Unlock()
}

// ClearSource forgets the chosen image.
func (a *App) ClearSource() { a.setSource(nil) }

// Drives lists the drives that can be written to.
func (a *App) Drives() ([]Drive, error) {
	a.mu.Lock()
	src := a.src
	a.mu.Unlock()
	var avoid []string
	if src != nil {
		avoid = append(avoid, src.path)
	}
	l, err := disk.List(a.ctx, avoid...)
	if err != nil {
		return nil, code("drives", err)
	}
	a.mu.Lock()
	a.drives = l
	a.mu.Unlock()
	out := make([]Drive, 0, len(l))
	for _, d := range l {
		out = append(out, Drive{ID: d.ID, Name: d.Name, Size: d.Size, Bus: d.Bus, TooSmall: src != nil && d.Size < src.Size})
	}
	return out, nil
}

// Written says how writing went.
type Written struct {
	Seconds float64 `json:"seconds"`
	Ejected bool    `json:"ejected"`
}

// Write erases the drive, writes the source, reads it back to verify and ejects it.
// net holds the network settings to put in config.ini on the drive; nil or empty leaves the file as released.
func (a *App) Write(id string, net *settings.Settings) (*Written, error) {
	a.mu.Lock()
	src := a.src
	var drv *disk.Drive
	for _, d := range a.drives {
		if d.ID == id {
			d := d
			drv = &d
		}
	}
	a.mu.Unlock()
	if src == nil || drv == nil {
		return nil, errors.New("failed")
	}
	if drv.Size < src.Size {
		return nil, flash.ErrTooSmall
	}
	if net != nil && net.Empty() {
		net = nil
	}
	if net != nil && net.Check() != nil {
		return nil, code("settings", fmt.Errorf("%w: %v", errSettings, net.Check()))
	}
	ctx, end, err := a.begin()
	if err != nil {
		return nil, err
	}
	defer end()
	start := time.Now()
	j := &job{Path: src.path, SHA256: src.sha256, Size: src.Size, Drive: *drv, Net: net}
	ejected, err := a.runJob(ctx, j, a.phases())
	if err != nil {
		if !errors.Is(err, flash.ErrAuth) && !errors.Is(err, disk.ErrChanged) && !errors.Is(err, errSettings) && !disk.Exists(context.Background(), *drv) {
			err = disk.ErrGone
		}
		return nil, code("write", err)
	}
	return &Written{Seconds: time.Since(start).Seconds(), Ejected: ejected}, nil
}

// phases turns a job's progress into "progress" events, each phase with its own rate.
func (a *App) phases() report {
	byPhase := map[string]func(done, total int64){}
	return func(phase string, done, total int64) {
		r, ok := byPhase[phase]
		if !ok {
			r = a.reporter(phase)
			byPhase[phase] = r
		}
		r(done, total)
	}
}

// report is how a job tells how far it has got: phase is write, verify, settings or eject.
type report func(phase string, done, total int64)

func (rep report) phase(phase string) flash.Progress {
	return func(done, total int64) { rep(phase, done, total) }
}

// job is one write with everything needed to do it, so that it can run in this process or, on Windows, in the
// elevated helper the app starts for it (see elevate_windows.go).
type job struct {
	Path   string             `json:"path"`
	SHA256 string             `json:"sha256"`
	Size   int64              `json:"size"`
	Drive  disk.Drive         `json:"drive"`
	Net    *settings.Settings `json:"net,omitempty"` // what to put in config.ini; nil leaves it as released
}

// run erases the drive, writes the image, reads it back to verify it, saves the network settings and ejects the
// drive. It reports whether the drive could be ejected.
func (j *job) run(ctx context.Context, rep report) (bool, error) {
	d := j.Drive
	if j.Net != nil && j.Net.Check() != nil {
		return false, fmt.Errorf("%w: %v", errSettings, j.Net.Check())
	}
	// the drive must still be the one the user picked, and still not hold the system or the image
	if err := disk.Recheck(ctx, d, j.Path); err != nil {
		return false, err
	}
	in, err := os.Open(j.Path)
	if err != nil {
		return false, err
	}
	defer in.Close()
	if fi, err := in.Stat(); err != nil || fi.Size() != j.Size {
		return false, flash.ErrSourceChanged
	}
	if err := disk.Unmount(ctx, d); err != nil {
		return false, err
	}
	awake := flash.KeepAwake()
	defer awake()
	out, err := flash.Open(ctx, d.Device)
	if err != nil {
		return false, err
	}
	defer out.Close()
	// on a Mac, volumes may have been mounted again while the password prompt was open; on Windows, Open itself
	// keeps every volume locked and dismounted until the drive is closed
	if goruntime.GOOS != "windows" {
		if err := disk.Unmount(ctx, d); err != nil {
			return false, err
		}
	}
	if _, err := flash.Write(ctx, in, out, j.Size, j.SHA256, rep.phase("write")); err != nil {
		return false, err
	}
	if err := flash.Verify(ctx, out, j.Size, j.SHA256, rep.phase("verify")); err != nil {
		return false, err
	}
	out.Close()
	if j.Net != nil {
		rep("settings", 0, 1)
		if err := saveSettings(ctx, d, *j.Net); err != nil {
			return false, fmt.Errorf("%w: %v", errSettings, err)
		}
	}
	rep("eject", 0, 1)
	if err := disk.Eject(ctx, d); err != nil {
		log.Printf("eject: %v", err) // written and verified; the user can still eject it themselves
		return false, nil
	}
	return true, nil
}

// saveSettings puts the network settings into config.ini on the drive's YesNAS volume, which the user can write
// once the system has mounted it, and makes sure the change is on the drive before it is ejected.
func saveSettings(ctx context.Context, d disk.Drive, net settings.Settings) error {
	dir, err := disk.Mount(ctx, d, settings.Label)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "config.ini")
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(settings.Apply(string(old), net)); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// WifiNetworks lists the Wi-Fi networks in range for the network settings page. quick answers at once with the
// networks the system saw last; the page asks again without it to scan.
// CheckAddress looks at a fixed address on the local network before it is saved (see netcheck). nil means it
// couldn't be checked.
func (a *App) CheckAddress(address, router string) *netcheck.Result {
	ctx, cancel := context.WithTimeout(a.ctx, 6*time.Second)
	defer cancel()
	return netcheck.Check(ctx, address, router)
}

func (a *App) WifiNetworks(quick bool) ([]wifi.Network, error) {
	l, err := wifi.List(a.ctx, quick)
	if err != nil {
		return nil, code("wifi", err)
	}
	return l, nil
}
