package security

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"yesnas/internal/i18n"

	"yesnas/internal/events"
	"yesnas/internal/files"
	"yesnas/internal/shares"
)

// Virus scanning uses the official ClamAV image and is not resident: a temporary container is started to update the virus database and to scan, and removed after use.
const (
	avImage = "clamav/clamav:stable_base" // no virus database included; it is downloaded separately to avDB
	avDB    = "yesnas-clamav-db"
	avBox   = "yesnas-clamav"
	// helperLabel keeps the scanner, a container YesNAS starts for itself, out of the system log like other temporary helpers
	helperLabel = "yesnas.helper=1"
	quarantine  = ".yesnas-quarantine"
	maxFound    = 200
	updateEvery = 20 * time.Hour
)

// Virus is the settings and results of virus scanning.
type Virus struct {
	On      bool       `json:"on"`
	Every   string     `json:"every"` // week day manual
	Updated int64      `json:"updated"`
	Version string     `json:"version"` // virus database version
	Last    *Scan      `json:"last,omitempty"`
	Found   []Infected `json:"found"`
	Allowed []string   `json:"allowed"` // files the user restored; not scanned again
	Paths   []string   `json:"paths"`   // scan only these storage pools or folders; empty means all
}

type Scan struct {
	Start   int64  `json:"start"`
	End     int64  `json:"end"`
	Files   int    `json:"files"`
	Found   int    `json:"found"`
	Error   string `json:"error,omitempty"`
	Stopped bool   `json:"stopped,omitempty"`
}

// Infected is a virus file found. Held is its location in quarantine, empty if it could not be quarantined.
type Infected struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Sig      string `json:"sig"`
	At       int64  `json:"at"`
	Held     string `json:"held"`
	Restored bool   `json:"restored,omitempty"`
}

// avRun is what is being done now; not saved.
type avRun struct {
	mu     sync.Mutex
	phase  string // download, update or scan
	files  int
	found  int
	cancel context.CancelFunc
}

func (r *avRun) set(phase string) {
	r.mu.Lock()
	r.phase = phase
	r.mu.Unlock()
}

// AvView is for the web page.
type AvView struct {
	Virus
	Phase string `json:"phase"`
	Files int    `json:"files"`
	Next  int64  `json:"next,omitempty"`
}

func (s *Service) avView() AvView {
	v := AvView{Virus: s.st.Virus}
	if v.Found == nil {
		v.Found = []Infected{}
	}
	v.Found = slices.Clone(v.Found)
	slices.Reverse(v.Found)
	s.av.mu.Lock()
	v.Phase, v.Files = s.av.phase, s.av.files
	s.av.mu.Unlock()
	if n := nextScan(s.st.Virus, time.Now()); !n.IsZero() {
		v.Next = n.UnixMilli()
	}
	return v
}

// nextScan is the time of the next scheduled scan: 3 a.m. every day or every Sunday.
func nextScan(v Virus, now time.Time) time.Time {
	if !v.On || v.Every == "manual" {
		return time.Time{}
	}
	from := now
	if v.Last != nil {
		from = time.UnixMilli(v.Last.Start)
	}
	t := time.Date(from.Year(), from.Month(), from.Day(), 3, 0, 0, 0, from.Location())
	for !t.After(from) || v.Every == "week" && t.Weekday() != time.Sunday {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

func docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		return string(out), fmt.Errorf("%s", cmpOr(msg, err.Error()))
	}
	return string(out), nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// avLoop periodically updates the virus database and scans on schedule.
func (s *Service) avLoop(ctx context.Context) {
	_, _ = docker(ctx, "rm", "-f", avBox) // restarted before the last scan finished
	if s.Tasks != nil {
		s.Tasks.Track(source, nil, func(string, int64) error { return errors.New("YesNAS restarted during the scan") })
	}
	s.mu.Lock()
	if l := s.st.Virus.Last; l != nil && l.End == 0 {
		l.End, l.Stopped, l.Error = time.Now().UnixMilli(), true, "YesNAS restarted during the scan"
	}
	s.mu.Unlock()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.mu.Lock()
		v := s.st.Virus
		s.mu.Unlock()
		if !v.On || s.avBusy() {
			continue
		}
		if n := nextScan(v, time.Now()); !n.IsZero() && time.Now().After(n) {
			s.startScan(ctx)
		} else if time.Since(time.UnixMilli(v.Updated)) > updateEvery {
			go func() { _ = s.avTask(ctx, "", s.update) }()
		}
	}
}

func (s *Service) avBusy() bool {
	s.av.mu.Lock()
	defer s.av.mu.Unlock()
	return s.av.phase != ""
}

// avTask runs one thing exclusively; when phase is empty, work sets it itself.
// busyText is the answer while a phase is running
var busyText = map[string]string{"download": "Downloading ClamAV…", "update": "Updating virus definitions…", "scan": "Scanning…"}

func (s *Service) avTask(ctx context.Context, phase string, work func(context.Context) error) error {
	s.av.mu.Lock()
	if s.av.phase != "" {
		s.av.mu.Unlock()
		return errors.New(busyText[s.av.phase])
	}
	ctx, cancel := context.WithCancel(ctx)
	s.av.phase, s.av.cancel, s.av.files, s.av.found = cmpOr(phase, "update"), cancel, 0, 0
	s.av.mu.Unlock()
	defer func() {
		cancel()
		s.av.mu.Lock()
		s.av.phase, s.av.cancel = "", nil
		s.av.mu.Unlock()
	}()
	return work(ctx)
}

var dbVersion = regexp.MustCompile(`daily\.c[lv]d .*version: (\d+)`)

// update downloads or updates the virus database; if there is no image, it downloads the image first.
func (s *Service) update(ctx context.Context) error {
	if _, err := docker(ctx, "image", "inspect", avImage); err != nil {
		s.av.set("download")
		if _, err := docker(ctx, "pull", "-q", avImage); err != nil {
			return fmt.Errorf("Couldn't download ClamAV: %w", err)
		}
	}
	s.av.set("update")
	out, err := docker(ctx, "run", "--rm", "--pull", "never", "--name", avBox, "--label", helperLabel, "-v", avDB+":/var/lib/clamav", "--entrypoint", "freshclam", avImage, "--stdout", "--foreground")
	m := dbVersion.FindStringSubmatch(out)
	s.mu.Lock()
	if m != nil {
		s.st.Virus.Version = m[1]
	}
	if err == nil {
		s.st.Virus.Updated = time.Now().UnixMilli()
	}
	s.mu.Unlock()
	s.save(context.WithoutCancel(ctx))
	if err != nil {
		return fmt.Errorf("Couldn't update virus definitions: %w", err)
	}
	return nil
}

// targets is the places to scan: location in the container → actual location. It scans the whole storage pool, not just shared folders,
// since files placed there through file manager or other means must be scanned too. VM folders are excluded from scanning.
func (s *Service) targets() map[string]string {
	out := map[string]string{}
	list := s.Places
	if list == nil {
		list = s.Shared
	}
	if list == nil {
		return out
	}
	s.mu.Lock()
	only := slices.Clone(s.st.Virus.Paths)
	s.mu.Unlock()
	places := list()
	if len(only) > 0 { // the user chose a scope: scan only those that still exist
		places = places[:0:0]
		for _, p := range only {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				places = append(places, files.Place{Name: filepath.Base(p), Path: p})
			}
		}
	}
	i := 0
	for _, p := range places {
		if p.Path == "" || shares.Machine(p.Name) || slices.Contains(slices.Collect(mapsValues(out)), p.Path) {
			continue
		}
		out["/scan/"+strconv.Itoa(i)] = p.Path
		i++
	}
	return out
}

func mapsValues(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for _, v := range m {
			if !yield(v) {
				return
			}
		}
	}
}

func (s *Service) startScan(ctx context.Context) {
	go func() {
		if err := s.avTask(ctx, "scan", s.scan); err != nil && !slices.Contains(slices.Collect(maps.Values(busyText)), err.Error()) {
			slog.Warn("virus scan", "err", err)
		}
	}()
}

var foundLine = regexp.MustCompile(`^(.+): (.+) FOUND$`)

func (s *Service) scan(ctx context.Context) error {
	end, step := func(error) {}, func(float64, string) {}
	if s.Tasks != nil {
		step, end = s.Tasks.BeginKeyProgress(source, "virus", "Virus scan", "Counting files…")
	}
	s.mu.Lock()
	stale := time.Since(time.UnixMilli(s.st.Virus.Updated)) > updateEvery
	s.mu.Unlock()
	if stale {
		if err := s.update(ctx); err != nil {
			slog.Warn("virus update before scan", "err", err) // continue scanning with the old virus database
		}
		s.av.set("scan")
	}
	run := &Scan{Start: time.Now().UnixMilli()}
	s.mu.Lock()
	s.st.Virus.Last = run
	allowed := slices.Clone(s.st.Virus.Allowed)
	s.mu.Unlock()
	where := s.targets()
	args := []string{"run", "--rm", "--pull", "never", "--name", avBox, "--label", helperLabel, "--cpus", "2", "--memory", "3g", "--network", "none", "-v", avDB + ":/var/lib/clamav:ro"}
	for in, host := range where {
		args = append(args, "-v", host+":"+in+":ro")
	}
	args = append(args, "--entrypoint", "clamscan", avImage, "-r", "--stdout", "--no-summary", "--exclude-dir=/\\.snapshots$", "--exclude-dir=^/scan/[0-9]+/vm-[^/]+$", "--exclude-dir=/"+regexp.QuoteMeta(quarantine)+"$", "--exclude-dir=/"+regexp.QuoteMeta(i18n.DiskQuarantine)+"$")
	toBox := func(p string) string {
		for in, host := range where {
			if p == host || strings.HasPrefix(p, host+"/") {
				return in + p[len(host):]
			}
		}
		return ""
	}
	for _, p := range allowed {
		if b := toBox(p); b != "" {
			args = append(args, "--exclude=^"+regexp.QuoteMeta(b)+"$")
		}
	}
	for in := range where {
		args = append(args, in)
	}
	total := countFiles(where)
	var shown time.Time
	report := func(n int) { // report at most once every half second
		if time.Since(shown) < 500*time.Millisecond {
			return
		}
		shown = time.Now()
		if total > 0 {
			step(min(99, float64(n)*100/float64(total)), fmt.Sprintf("Scanned %s of %s files", i18n.Thousands(n), i18n.Thousands(total)))
		} else {
			step(-1, fmt.Sprintf("Scanned %s files", i18n.Thousands(n)))
		}
	}
	var hits []Infected
	err := func() error {
		if len(where) == 0 {
			return errors.New("No pools or folders to scan")
		}
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Cancel = func() error { return exec.Command("docker", "stop", "-t", "3", avBox).Run() }
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		var tail strings.Builder
		cmd.Stderr = &tail
		if err := cmd.Start(); err != nil {
			return err
		}
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			l := sc.Text()
			if strings.HasSuffix(l, ": OK") || strings.HasSuffix(l, " FOUND") {
				s.av.mu.Lock()
				s.av.files++
				n := s.av.files
				s.av.mu.Unlock()
				report(n)
			}
			m := foundLine.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			for in, host := range where {
				if strings.HasPrefix(m[1], in+"/") {
					hits = append(hits, Infected{Path: host + m[1][len(in):], Sig: m[2]})
				}
			}
		}
		err = cmd.Wait()
		// clamscan exits with code 1 when it finds a virus; that is not an error
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			err = nil
		}
		if err != nil && ctx.Err() == nil {
			return fmt.Errorf("%s", cmpOr(lastLine(tail.String()), err.Error()))
		}
		return nil
	}()
	stopped := ctx.Err() != nil
	ctx = context.WithoutCancel(ctx)
	held := s.hold(ctx, hits)
	s.av.mu.Lock()
	files := s.av.files
	s.av.mu.Unlock()
	s.mu.Lock()
	run.End, run.Files, run.Found, run.Stopped = time.Now().UnixMilli(), files, len(held), stopped
	if err != nil {
		run.Error = err.Error()
	}
	s.st.Virus.Found = append(s.st.Virus.Found, held...)
	s.st.Virus.Found = s.st.Virus.Found[max(0, len(s.st.Virus.Found)-maxFound):]
	s.mu.Unlock()
	s.save(ctx)
	switch {
	case len(held) > 0:
		names := make([]string, 0, 3)
		for _, h := range held[:min(3, len(held))] {
			names = append(names, filepath.Base(h.Path))
		}
		s.rec.Record(events.Error, source, fmt.Sprintf("Moved infected files to quarantine (%d): %s", len(held), strings.Join(names, ", ")))
	case err != nil:
		s.rec.Record(events.Warn, source, "Virus scan didn't finish: "+err.Error())
	case stopped:
		s.rec.Record(events.Info, source, fmt.Sprintf("Virus scan stopped after %d files", files))
	default:
		s.rec.Record(events.OK, source, fmt.Sprintf("Virus scan finished: %d files, no viruses found", files))
	}
	if stopped && err == nil {
		err = errors.New("Stopped")
	}
	end(err)
	return err
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// holdRoot is where quarantine lives: on the same storage pool as the file, so moving needs no copy and the owner and permissions stay the same.
func (s *Service) holdRoot(p string) string {
	if s.Root != nil {
		if r := s.Root(p); r != "" {
			return r
		}
	}
	for _, x := range s.targets() {
		if p == x || strings.HasPrefix(p, x+"/") {
			return filepath.Dir(x)
		}
	}
	return ""
}

// hold moves a virus file into quarantine, accessible only by root. A container does the move because the file may belong to another user.
func (s *Service) hold(ctx context.Context, hits []Infected) []Infected {
	now := time.Now()
	for i := range hits {
		h := &hits[i]
		h.ID = strconv.FormatInt(now.UnixMilli(), 36) + strconv.Itoa(i)
		h.At = now.UnixMilli()
		root := s.holdRoot(h.Path)
		if root == "" {
			continue
		}
		dir := filepath.Join(root, quarantine, h.ID)
		rel := func(p string) string { return "/r" + strings.TrimPrefix(p, root) }
		script := `set -e; mkdir -p "$(dirname "$2")"; chmod 700 "$(dirname "$(dirname "$2")")"; mv -n "$1" "$2"; [ ! -e "$1" ]`
		if _, err := docker(ctx, "run", "--rm", "--pull", "never", "--network", "none", "-v", root+":/r", "--entrypoint", "sh", avImage, "-c", script, "sh", rel(h.Path), rel(filepath.Join(dir, filepath.Base(h.Path)))); err != nil {
			slog.Warn("quarantine", "path", h.Path, "err", err)
			continue
		}
		h.Held = filepath.Join(dir, filepath.Base(h.Path))
	}
	return hits
}

// release puts a quarantined file back in its original place and does not scan it again.
func (s *Service) release(ctx context.Context, id string) error {
	s.mu.Lock()
	i := slices.IndexFunc(s.st.Virus.Found, func(x Infected) bool { return x.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return errors.New("File not found")
	}
	h := s.st.Virus.Found[i]
	s.mu.Unlock()
	if h.Held == "" || h.Restored {
		return errors.New("This file isn't in quarantine")
	}
	if _, err := docker(ctx, "image", "inspect", avImage); err != nil {
		return errors.New("Turn on virus scan and let ClamAV finish downloading, then put the file back")
	}
	root := s.holdRoot(h.Path)
	if root == "" || !strings.HasPrefix(h.Held, root+"/") {
		return errors.New("Quarantine folder not found")
	}
	rel := func(p string) string { return "/r" + strings.TrimPrefix(p, root) }
	script := `set -e; [ ! -e "$2" ] || { echo "A file with the same name is already at the original location"; exit 1; }; mkdir -p "$(dirname "$2")"; mv -n "$1" "$2"; rmdir "$(dirname "$1")" 2>/dev/null || true` // i18n:skip (the output sentence is registered in the dictionary)
	if _, err := docker(ctx, "run", "--rm", "--pull", "never", "--network", "none", "-v", root+":/r", "--entrypoint", "sh", avImage, "-c", script, "sh", rel(h.Held), rel(h.Path)); err != nil {
		return err
	}
	s.mu.Lock()
	for j := range s.st.Virus.Found {
		if s.st.Virus.Found[j].ID == id {
			s.st.Virus.Found[j].Restored = true
		}
	}
	if !slices.Contains(s.st.Virus.Allowed, h.Path) {
		s.st.Virus.Allowed = append(s.st.Virus.Allowed, h.Path)
	}
	s.mu.Unlock()
	s.save(ctx)
	s.rec.Record(events.Warn, source, fmt.Sprintf("Put %s back from quarantine. It won't be scanned again", filepath.Base(h.Path)))
	return nil
}

// setVirus switches virus scanning on or off. Turning it on downloads ClamAV and the virus database; turning it off deletes them and keeps the quarantined files.
func (s *Service) setVirus(ctx context.Context, on bool, every string) error {
	if !slices.Contains([]string{"week", "day", "manual"}, every) {
		every = "week"
	}
	s.mu.Lock()
	was, wasEvery := s.st.Virus.On, s.st.Virus.Every
	s.st.Virus.On, s.st.Virus.Every = on, every
	s.mu.Unlock()
	s.save(ctx)
	switch {
	case on && was && every != wasEvery:
		s.rec.Record(events.Info, source, map[string]string{"week": "Virus scan now runs every week", "day": "Virus scan now runs every day", "manual": "Virus scan now runs only when started by hand"}[every])
	case on && !was:
		s.rec.Record(events.Info, source, "Turned on virus scan. Downloading ClamAV and virus definitions")
		go func() {
			bg := context.WithoutCancel(ctx)
			if err := s.avTask(bg, "download", s.update); err != nil {
				s.rec.Record(events.Error, source, err.Error())
				return
			}
			s.rec.Record(events.OK, source, "Virus definitions downloaded")
		}()
	case !on && was:
		s.av.mu.Lock()
		if s.av.cancel != nil {
			s.av.cancel()
		}
		s.av.mu.Unlock()
		go func() {
			bg := context.WithoutCancel(ctx)
			for range 30 { // wait for the running work to stop
				if !s.avBusy() {
					break
				}
				time.Sleep(time.Second)
			}
			_, _ = docker(bg, "volume", "rm", "-f", avDB)
			_, _ = docker(bg, "image", "rm", avImage)
			s.mu.Lock()
			s.st.Virus.Updated, s.st.Virus.Version = 0, ""
			s.mu.Unlock()
			s.save(bg)
		}()
		s.rec.Record(events.Warn, source, "Turned off virus scan and deleted ClamAV and virus definitions")
	}
	return nil
}

// countFiles first counts the files to scan, to calculate progress; skipped directories are the same as in scanning.
func countFiles(where map[string]string) int {
	n := 0
	for _, root := range where {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if p != root && (name == ".snapshots" || name == quarantine || name == i18n.DiskQuarantine || filepath.Dir(p) == root && strings.HasPrefix(name, "vm-")) {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() {
				n++
			}
			return nil
		})
	}
	return n
}

// setScanPaths sets the scan scope; only directories in storage are accepted, empty means all.
func (s *Service) setScanPaths(ctx context.Context, paths []string) error {
	var roots []string
	if s.Places != nil {
		for _, p := range s.Places() {
			roots = append(roots, p.Path)
		}
	}
	clean := []string{}
	for _, p := range paths {
		p = filepath.Clean(p)
		inside := slices.ContainsFunc(roots, func(r string) bool { return p == r || strings.HasPrefix(p, r+"/") })
		if !inside {
			return fmt.Errorf("%s isn't in a storage pool", p)
		}
		if !slices.Contains(clean, p) {
			clean = append(clean, p)
		}
	}
	s.mu.Lock()
	s.st.Virus.Paths = clean
	s.mu.Unlock()
	s.save(ctx)
	if len(clean) == 0 {
		s.rec.Record(events.Info, source, "Virus scan now covers all storage pools")
	} else {
		s.rec.Record(events.Info, source, "Virus scan now covers: "+strings.Join(clean, ", "))
	}
	return nil
}
