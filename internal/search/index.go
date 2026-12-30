// Package search is the global search: it records file names across storages, text in documents, text in images, and image content. It only reads files and never changes them.
package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lib/pq"

	"yesnas/internal/events"
	"yesnas/internal/files"
	"yesnas/internal/settings"
	"yesnas/internal/shares"
	"yesnas/internal/tasks"
)

const (
	nearby  = 10 * time.Minute // how often local storage is checked
	faraway = 6 * time.Hour    // network storage
	maxBody = 200_000          // maximum bytes of text recorded per file
	maxDoc  = 64 << 20
	minPic  = 10 << 10 // anything smaller is mostly an icon

	toRead  = 1
	toLook  = 2
	toMatch = 3 // the text in it was read before; only the vector is missing, after the model changed
)

// Files is provided by the file manager.
type Files interface {
	Everywhere() []files.Place
	Content(path string) (string, error)
	Picture(ctx context.Context, path string) ([]byte, error)
}

// Docker is only used to find models downloaded earlier by the recognition container and move them to the local recognition service.
type Docker interface {
	Folder() string
}

// Tasks is the background task list.
type Tasks interface {
	Track(source string, running []tasks.Progress, settle func(key string, start int64) error)
	Idle() bool
}

type Service struct {
	pace float64 // items recognized a minute, under mu

	// Rec is the event log; settings changes are written to it
	Rec interface {
		Record(level events.Level, source, msg string)
	}
	Switched func() // called after the recognition settings were changed
	// FaceWork is how far the Photos app got looking for faces; ok is false when it can't say
	FaceWork func(ctx context.Context) (done, left int, pace float64, ok bool)
	db       *sql.DB
	store    *settings.Store
	files    Files
	docker   Docker
	tasks    Tasks
	self     func(path string) bool // what is mounted is actually this NAS itself
	wake     chan struct{}
	kick     chan struct{}        // settings changed; update background tasks now
	exe      string               // folder this program is in
	seen     map[string]time.Time // when network storage was last fully checked
	fetched  time.Time            // when a model download last started

	sortMu sync.Mutex
	papers map[string]sortedAs // by path

	mu     sync.Mutex
	inst   setupState // install progress of the recognition service
	ai     prefs
	vecs   []vector
	stale  bool
	asked  map[string][]float32 // vectors of searched words
	short  int                  // free memory (MB) recognition is waiting for; 0 when not waiting for memory
	silent time.Time            // since when nothing has been listening on the recognition service's port; zero when it is
	okAt   time.Time            // when the recognition service last answered
	list   []model              // what it answered then, shown while it is too busy to answer
	kicked time.Time            // when it was last restarted for not answering
	timed  time.Time            // when the graphics card and CPU were last timed against each other
}

func New(ctx context.Context, db *sql.DB, store *settings.Store, f Files, d Docker, t Tasks, self func(string) bool) (*Service, error) {
	s := &Service{db: db, store: store, files: f, docker: d, tasks: t, self: self, wake: make(chan struct{}, 1), kick: make(chan struct{}, 1), seen: map[string]time.Time{}, stale: true, asked: map[string][]float32{}}
	if p, err := os.Executable(); err == nil {
		s.exe = filepath.Dir(p)
	}
	return s, store.Load(ctx, key, &s.ai)
}

// Changed is called after files change, without waiting for the next round.
func (s *Service) Changed() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) Run(ctx context.Context) error {
	s.updateCode(ctx)
	s.movePort(ctx)
	go s.looking(ctx)
	go s.report(ctx)
	wait := 30 * time.Second // wait for storage info to be read first
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake: // a batch of changes is looked at once
			if !pause(ctx, 4*time.Second) {
				return nil
			}
			select {
			case <-s.wake:
			default:
			}
		case <-time.After(wait):
		}
		wait = nearby
		for _, far := range []bool{false, true} { // network storage is slow, so it goes last
			s.scan(ctx, far)
			if !far {
				s.date(ctx)
			}
			s.read(ctx)
		}
	}
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

var (
	textExt  = regexp.MustCompile(`(?i)\.(txt|md|markdown|csv|srt|docx|xlsx|pptx|pdf)$`)
	imageExt = regexp.MustCompile(`(?i)\.(jpe?g|png|webp|heic|heif|avif|bmp|tiff?)$`)
	videoExt = regexp.MustCompile(`(?i)\.(mp4|mov|mkv|avi|webm|m4v|wmv|flv)$`)
	pdfExt   = regexp.MustCompile(`(?i)\.pdf$`)
)

// work is what else to look at in a file besides its name.
func work(name string, size int64) int {
	switch {
	case strings.HasPrefix(name, "~$"): // temporary file while Word has the document open
	case textExt.MatchString(name) && size <= maxDoc:
		return toRead
	case imageExt.MatchString(name) && size >= minPic, videoExt.MatchString(name):
		return toLook
	}
	return 0
}

// skip is the folders not to look at: hidden ones, program dependencies and thumbnails, and backup versions.
func skip(path string) bool {
	name := filepath.Base(path)
	switch name {
	case "lost+found", "node_modules", "__pycache__", "@eaDir", "#recycle", "$RECYCLE.BIN", "System Volume Information", "thumbs", "thumbnails":
		return true
	case "pkg":
		return filepath.Base(filepath.Dir(path)) == "go"
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	for _, mark := range []string{".yesnas-backup", "state.json.gz"} { // the latter is in cloud-drive backups
		if _, err := os.Lstat(filepath.Join(path, mark)); err == nil {
			return true
		}
	}
	return false
}

func cloud(kind string) bool { return kind == "drive" || kind == "onedrive" || kind == "dropbox" }

// remote is storage that must ask the remote side every time.
func remote(p files.Place) bool { return !slices.Contains([]string{"pool", "system", "home"}, p.Kind) }

// slow ones record only file names: reading content means downloading the whole file.
func slow(p files.Place) bool {
	return cloud(p.Kind) || slices.Contains([]string{"webdav", "s3", "ftp", "sftp"}, p.Kind)
}

func (s *Service) places() []files.Place {
	return slices.DeleteFunc(s.files.Everywhere(), func(p files.Place) bool { return p.Kind == "snap" })
}

func (s *Service) scan(ctx context.Context, far bool) {
	all := s.places()
	for _, p := range all {
		if remote(p) != far || far && (time.Since(s.seen[p.Path]) < faraway || s.self(p.Path)) {
			continue
		}
		others := []string{s.exe}
		for _, o := range all {
			if o.Path != p.Path {
				others = append(others, o.Path)
			}
		}
		if err := s.walk(ctx, p.Path, slow(p), others); err != nil && ctx.Err() == nil {
			slog.Warn("search scan", "path", p.Path, "err", err)
		}
		if ctx.Err() != nil {
			return
		}
		s.seen[p.Path] = time.Now()
	}
}

type row struct{ size, mtime int64 }

// own is this program's own files: only names are recorded; icons and documents are kept out of the images and text found.
func (s *Service) own(path string) bool {
	return s.exe != "" && strings.HasPrefix(path, filepath.Dir(s.exe)+"/")
}

func (s *Service) walk(ctx context.Context, root string, names bool, others []string) error {
	old := map[string]row{}
	rows, err := s.db.QueryContext(ctx, `SELECT path, size, mtime FROM search WHERE starts_with(path, $1)`, root+"/")
	if err != nil {
		return err
	}
	for rows.Next() {
		var p string
		var r row
		if err := rows.Scan(&p, &r.size, &r.mtime); err != nil {
			rows.Close()
			return err
		}
		old[p] = r
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	var add batch
	var broken []string // folders that could not be read; records inside are kept
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == root {
				return err
			}
			if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, fs.ErrNotExist) {
				broken = append(broken, p)
			}
			return nil
		}
		if p == root {
			return nil
		}
		if d.IsDir() && (slices.Contains(others, p) || skip(p)) {
			return fs.SkipDir
		}
		if strings.HasPrefix(d.Name(), ".") || slices.Contains(shares.Decoys, d.Name()) || !d.IsDir() && !d.Type().IsRegular() || !utf8.ValidString(p) {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return nil // just deleted
		}
		now := row{st.Size(), st.ModTime().UnixMilli()}
		if d.IsDir() {
			now = row{} // files inside changed; no update needed
		}
		was, ok := old[p]
		delete(old, p)
		if ok && was == now {
			return nil
		}
		todo := 0
		if !d.IsDir() && !names && !s.own(p) {
			todo = work(d.Name(), st.Size())
		}
		add.put(p, strings.ToLower(d.Name()), d.IsDir(), now, todo)
		if len(add.path) >= 1000 {
			return add.save(ctx, s.db)
		}
		return nil
	})
	if err := errors.Join(err, add.save(ctx, s.db)); err != nil {
		return err
	}
	var gone []string
	for p := range old {
		if !slices.ContainsFunc(broken, func(b string) bool { return p == b || strings.HasPrefix(p, b+"/") }) {
			gone = append(gone, p)
		}
	}
	for part := range slices.Chunk(gone, 1000) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM search WHERE path = ANY($1)`, pq.Array(part)); err != nil {
			return err
		}
	}
	if len(gone) > 0 {
		s.dirty()
	}
	return nil
}

type batch struct {
	path, name        []string
	dir               []bool
	size, mtime, todo []int64
}

func (b *batch) put(path, name string, dir bool, r row, todo int) {
	b.path, b.name, b.dir = append(b.path, path), append(b.name, name), append(b.dir, dir)
	b.size, b.mtime, b.todo = append(b.size, r.size), append(b.mtime, r.mtime), append(b.todo, int64(todo))
}

func (b *batch) save(ctx context.Context, db *sql.DB) error {
	if len(b.path) == 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, `INSERT INTO search (path, name, dir, size, mtime, todo)
		SELECT * FROM unnest($1::text[], $2::text[], $3::bool[], $4::bigint[], $5::bigint[], $6::smallint[])
		ON CONFLICT (path) DO UPDATE SET dir = excluded.dir, size = excluded.size, mtime = excluded.mtime, todo = excluded.todo, added = NULL, taken = NULL, body = '', norm = '', vec = NULL`,
		pq.Array(b.path), pq.Array(b.name), pq.Array(b.dir), pq.Array(b.size), pq.Array(b.mtime), pq.Array(b.todo))
	*b = batch{}
	return err
}

// next takes one thing to do, newest first; only storages that are currently connected.
func (s *Service) next(ctx context.Context, todo int, tried map[string]bool) (string, int64, error) {
	roots, skip := []string{}, []string{} // must not be nil: comparing with NULL finds nothing
	for _, p := range s.places() {
		roots = append(roots, p.Path+"/")
	}
	for p := range tried {
		skip = append(skip, p)
	}
	var path string
	var mtime int64
	err := s.db.QueryRowContext(ctx, `SELECT path, mtime FROM search WHERE todo = $1 AND path <> ALL($2)
		AND EXISTS (SELECT FROM unnest($3::text[]) r WHERE starts_with(path, r)) ORDER BY mtime DESC LIMIT 1`, todo, pq.Array(skip), pq.Array(roots)).Scan(&path, &mtime)
	return path, mtime, err
}

// nextLook takes the next image or video to recognize; match says its text was read before.
func (s *Service) nextLook(ctx context.Context, tried map[string]bool) (path string, mtime int64, match bool, err error) {
	path, mtime, err = s.next(ctx, toLook, tried)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, err
	}
	p, m, e := s.next(ctx, toMatch, tried)
	if e == nil && (err != nil || m > mtime) {
		return p, m, true, nil
	}
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return "", 0, false, e
	}
	return path, mtime, false, err
}

// matched records only the vector and keeps the text.
func (s *Service) matched(ctx context.Context, path string, mtime int64, vec []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE search SET todo = 0, vec = $3 WHERE path = $1 AND mtime = $2`, path, mtime, vec)
	if vec != nil {
		s.dirty()
	}
	return err
}

// forget drops the vectors, since those of different models can't be compared; the text doesn't depend on the model and is kept.
func (s *Service) forget(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE search SET todo = $1, vec = NULL WHERE vec IS NOT NULL`, toMatch)
	return err
}

// done records the result; if the file changed in the meantime it is not recorded and is looked at again next time.
func (s *Service) done(ctx context.Context, path string, mtime int64, todo int, body string, vec []byte) error {
	body, norm := tidy(body)
	_, err := s.db.ExecContext(ctx, `UPDATE search SET todo = $3, body = $4, norm = $5, vec = $6 WHERE path = $1 AND mtime = $2`, path, mtime, todo, body, norm, vec)
	if vec != nil {
		s.dirty()
	}
	return err
}

func (s *Service) read(ctx context.Context) {
	for {
		path, mtime, err := s.next(ctx, toRead, nil)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
				slog.Warn("search read", "err", err)
			}
			return
		}
		todo, text := 0, ""
		if pdfExt.MatchString(path) {
			var doc pdfDoc
			if doc, err = readPDF(ctx, path, ""); err == nil {
				text = doc.Text
				if doc.Scans > 0 {
					todo = toLook
				}
			}
		} else {
			text, err = s.files.Content(path)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Info("search read", "path", path, "err", err)
		}
		if err := s.done(ctx, path, mtime, todo, text, nil); err != nil {
			slog.Warn("search read", "err", err)
			return
		}
	}
}

// tidy collapses whitespace into a single space and produces the form used for comparison.
func tidy(s string) (body, norm string) {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	body = strings.Join(strings.Fields(s), " ")
	if len(body) > maxBody {
		body = strings.ToValidUTF8(body[:maxBody], "")
	}
	return body, flat(body)
}

func flat(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// readPDF reads in another process so a corrupt file cannot take down this program. When dir is given, pages without text are rendered as images and put there.
func readPDF(ctx context.Context, path, dir string) (doc pdfDoc, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	exe := fmt.Sprintf("/proc/%d/exe", os.Getpid()) // the original file has been replaced after an update
	cmd := exec.CommandContext(ctx, "nice", "-n10", exe, "pdf", path, dir)
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=600MiB")
	out, err := cmd.Output()
	if err != nil {
		return doc, err
	}
	return doc, json.Unmarshal(out, &doc)
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+base, s.find)
	mux.HandleFunc("GET "+base+"/ask", s.answer)
	mux.HandleFunc("GET "+base+"/sorted", s.sorted)
	mux.HandleFunc("POST "+base+"/sorted", s.sortAs)
	mux.HandleFunc("POST "+base+"/read", s.readText)
	mux.HandleFunc("GET "+base+"/look", s.similar)
	mux.HandleFunc("GET "+base+"/kinds", s.kinds)
	mux.HandleFunc("GET "+base+"/list", s.listed)
	mux.HandleFunc("GET "+base+"/ai", s.status)
	mux.HandleFunc("POST "+base+"/ai", s.setup)
	mux.HandleFunc("POST "+base+"/ai/models/{id}", s.fetchModel)
	mux.HandleFunc("DELETE "+base+"/ai/models/{id}", s.dropModel)
	// installing a system driver is a system matter, not a files one
	mux.HandleFunc("POST /api/v1/system/gpu", s.installDriver)
}
