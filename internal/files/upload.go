package files

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/settings"
	"yesnas/internal/steady"
	"yesnas/internal/tasks"
)

const (
	upKey    = "uploads"
	upSource = "Upload"
	upBase   = "/api/v1/uploads"
	keepPart = 7 * 24 * time.Hour // how long to keep unfinished uploads
	quiet    = 5 * time.Second    // with no data for this long, it counts as paused
	many     = 500                // when there are more files than this, progress is saved only once in a while
)

// piece is a file to upload; for one in a folder, the name carries the path, such as photos/2024/a.jpg. The unfinished content is in a hidden file in the target folder, and its size is the position to resume from next time.
type piece struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Done     bool   `json:"done"`
	// the browser gave up on it, such as a file it couldn't read: the batch doesn't wait for it, and choosing it again resumes it
	Skip bool `json:"skip,omitempty"`
	// a file with the same name is replaced instead of a number being added
	Replace bool `json:"replace,omitempty"`
	// the file keeps its own date (Modified) instead of getting the time it arrived, as a backup should
	Dated bool `json:"dated,omitempty"`

	got  atomic.Int64
	lock sync.Mutex // only one request writes at a time
	kick atomic.Pointer[patient]
}

// batch is a group of files uploaded together, matching one background task.
type batch struct {
	ID    string   `json:"id"`
	Dir   string   `json:"dir"`
	Files []*piece `json:"files"`
	At    int64    `json:"at"` // the last time data was received, in milliseconds
	// what the uploaded folder is called in Dir: if one with the same name exists, a number is added so it does not mix with the original
	Roots map[string]string `json:"roots,omitempty"`
	By    string            `json:"by,omitempty"` // who uploaded it

	gone  bool
	now   int // the file data last came in for
	err   string
	last  int64 // bytes at the last count
	speed float64
}

// owned says the batch belongs to who: only the person who started an upload can send to it; batches that don't say who count as the administrators'.
func (b *batch) owned(who string, admin bool) bool {
	return b.By == who || b.By == "" && admin
}

func (b *batch) part(i int) string {
	return filepath.Join(b.Dir, ".yesnas-upload-"+b.ID+"-"+strconv.Itoa(i))
}

// folder returns the folder that name is in and the name without the path.
func (b *batch) folder(name string) (string, string) {
	top, rest, inside := strings.Cut(name, "/")
	if !inside {
		return b.Dir, name
	}
	to := filepath.Join(b.Dir, b.Roots[top], rest)
	return filepath.Dir(to), filepath.Base(to)
}

// root reserves a non-conflicting place for an uploaded folder; with merge, an existing folder of that name is used.
func (b *batch) root(top string, merge bool) error {
	if b.Roots[top] != "" {
		return nil
	}
	if st, err := os.Lstat(filepath.Join(b.Dir, top)); merge && err == nil && st.IsDir() {
		if b.Roots == nil {
			b.Roots = map[string]string{}
		}
		b.Roots[top] = top
		return nil
	}
	for {
		to := vacant(filepath.Join(b.Dir, top))
		err := os.Mkdir(to, 0o775)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return plain(err)
		}
		if b.Roots == nil {
			b.Roots = map[string]string{}
		}
		b.Roots[top] = filepath.Base(to)
		return nil
	}
}

func checkPath(name string) error {
	for _, x := range strings.Split(name, "/") {
		if _, err := checkName(x); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (b *batch) left() int {
	n := 0
	for _, p := range b.Files {
		if !p.Done && !p.Skip {
			n++
		}
	}
	return n
}

type uploads struct {
	store *settings.Store
	rec   Recorder
	jobs  Jobs
	done  func(ctx context.Context, path string)

	mu    sync.Mutex // protects the fields below, and everything in each batch except got, lock and kick
	list  []*batch
	ended map[string]bool // just finished, waiting for the task list to confirm
	dirty bool
	saved time.Time
	told  []tasks.Progress // what was reported last time; nil means nothing has been reported yet
}

func newUploads(p *settings.Store, j Jobs, done func(context.Context, string)) *uploads {
	return &uploads{store: p, jobs: j, done: done, ended: map[string]bool{}}
}

func (u *uploads) load(ctx context.Context) error {
	if err := u.store.Load(ctx, upKey, &u.list); err != nil {
		return err
	}
	for _, b := range u.list {
		for i, p := range b.Files {
			// it stopped before progress was saved: the folder is newly created, and a file in it that already has the same size is done
			if dir, name := b.folder(p.Name); !p.Done && dir != b.Dir && !exists(b.part(i)) {
				st, err := os.Lstat(filepath.Join(dir, name))
				p.Done = err == nil && st.Mode().IsRegular() && st.Size() == p.Size
			}
			p.got.Store(b.size(i))
		}
	}
	return nil
}

// size is the number of bytes already received for file i.
func (b *batch) size(i int) int64 {
	if b.Files[i].Done {
		return b.Files[i].Size
	}
	if st, err := os.Lstat(b.part(i)); err == nil && st.Mode().IsRegular() {
		return st.Size()
	}
	return 0
}

// save must hold mu first.
func (u *uploads) save() {
	u.dirty, u.saved = false, time.Now()
	if u.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := u.store.Save(ctx, upKey, u.list); err != nil {
		slog.Error("save uploads", "err", err)
		u.dirty = true
	}
}

/* —— task list —— */

func (u *uploads) run(ctx context.Context) {
	u.report(time.Second)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
			u.report(time.Second)
		}
	}
}

func (u *uploads) report(every time.Duration) {
	u.mu.Lock()
	now := time.Now()
	var old []*batch
	before, files := len(u.list), 0
	u.list = slices.DeleteFunc(u.list, func(b *batch) bool {
		switch {
		case b.left() == 0:
			u.ended[b.ID] = true
		case now.Sub(time.UnixMilli(b.At)) > keepPart:
			b.gone = true
			old = append(old, b)
		default:
			return false
		}
		u.dirty = true
		return true
	})
	running := []tasks.Progress{}
	for _, b := range u.list {
		running = append(running, b.progress(now, every))
		files += len(b.Files)
	}
	if u.dirty && (files <= many || len(u.list) != before || now.Sub(u.saved) > 10*time.Second) {
		u.save()
	}
	ended := u.ended
	u.ended = map[string]bool{}
	still := u.told != nil && slices.Equal(u.told, running) // all are paused; no need to keep notifying the web page
	u.told = running
	u.mu.Unlock()
	if still {
		return
	}
	for _, b := range old {
		b.clear()
	}
	u.jobs.Track(upSource, running, func(key string, _ int64) error {
		if ended[key] {
			return nil
		}
		return tasks.ErrGone
	})
}

func (b *batch) progress(now time.Time, every time.Duration) tasks.Progress {
	var got, total int64
	top, _, folder := strings.Cut(b.Files[0].Name, "/")
	together, pick := folder, false
	for _, p := range b.Files {
		if p.Skip {
			continue
		}
		got += p.got.Load()
		total += p.Size
		together = together && strings.HasPrefix(p.Name, top+"/")
		pick = pick || !p.Done && strings.Contains(p.Name, "/")
	}
	if got != b.last {
		b.At = now.UnixMilli()
	}
	rate := float64(max(0, got-b.last)) / every.Seconds()
	if b.last = got; b.speed == 0 {
		b.speed = rate
	}
	b.speed = b.speed*0.8 + rate*0.2
	name := fmt.Sprintf("Upload %s", b.Files[0].Name)
	if n := len(b.Files); together {
		name = fmt.Sprintf("Upload %s (%d files)", top, n)
	} else if n > 1 {
		name = fmt.Sprintf("Upload %d files", n)
	}
	out := tasks.Progress{Key: b.ID, Ref: b.ID, By: b.By, Folder: pick, Name: name, Detail: fmt.Sprintf("Save to %s", b.Dir), Left: -1, Error: b.err}
	if len(b.Files) > 1 {
		out.File, out.Nth, out.Of = b.sending()
	}
	if total > 0 {
		out.Pct = float64(got) / float64(total) * 100
	}
	if out.Paused = now.Sub(time.UnixMilli(b.At)) > quiet; out.Paused {
		// nobody paused it: the page that sends the files has stopped, such as a tab put to sleep or a lost connection
		out.Wait, b.speed = "Waiting for the browser to send data", 0
	} else if b.speed > 1 {
		out.Speed = uint64(b.speed)
		if left := float64(total-got) / b.speed; left < 7*86400 { // the value computed at the start or when about to drop is unreliable
			out.Left = int64(left)
		}
	}
	return out
}

// sending is the file being sent now, which one it is and out of how many. Between two files it is the next one.
func (b *batch) sending() (name string, nth, of int) {
	waits := func(p *piece) bool { return !p.Done && !p.Skip }
	i := b.now
	if i >= len(b.Files) || !waits(b.Files[i]) {
		i = slices.IndexFunc(b.Files, waits)
	}
	if i < 0 {
		return "", 0, 0
	}
	done := 0
	for _, p := range b.Files {
		if p.Done {
			done++
		}
		if !p.Skip {
			of++
		}
	}
	return b.Files[i].Name, done + 1, of
}

// clear deletes the unfinished content and empty folders; files already uploaded are left alone.
func (b *batch) clear() {
	for i, p := range b.Files {
		p.stop()
		p.lock.Lock()
		if !p.Done {
			_ = os.Remove(b.part(i))
		}
		p.lock.Unlock()
	}
	for _, x := range b.Roots {
		var dirs []string
		_ = filepath.WalkDir(filepath.Join(b.Dir, x), func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				dirs = append(dirs, p)
			}
			return nil
		})
		for _, p := range slices.Backward(dirs) {
			_ = syscall.Rmdir(p) // cannot delete it if it is not empty
		}
	}
}

/* —— API —— */

type slot struct {
	Index  int   `json:"index"` // -1 means it does not belong to this batch
	Offset int64 `json:"offset"`
	Done   bool  `json:"done"`
}

type wanted struct {
	Batch string   `json:"batch"` // resume this batch; empty means decide automatically
	Dir   string   `json:"dir"`
	Files []*piece `json:"files"`
	Dirs  []string `json:"dirs"` // empty folders; no file can carry them along
	// files and folders, by their top name, that replace the same name: a file is overwritten, a folder is merged into
	Replace []string `json:"replace"`
	// the files keep their own dates, see piece.Dated
	Dates bool `json:"dates"`
	by    string
	admin bool
}

func (u *uploads) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+upBase, func(w http.ResponseWriter, r *http.Request) {
		var in wanted
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&in) != nil || len(in.Files)+len(in.Dirs) == 0 || slices.Contains(in.Files, nil) {
			httpx.Fail(w, http.StatusBadRequest, "Invalid request")
			return
		}
		in.by, in.admin = auth.Name(r.Context()), auth.IsAdmin(r.Context())
		// a batch being resumed must be the caller's, and its folder is checked again: permissions may have changed since
		dir := filepath.Clean(in.Dir)
		if in.Batch != "" {
			u.mu.Lock()
			i := slices.IndexFunc(u.list, func(b *batch) bool { return b.ID == in.Batch && b.owned(in.by, in.admin) })
			if i >= 0 {
				dir = u.list[i].Dir
			}
			u.mu.Unlock()
			if i < 0 {
				httpx.Fail(w, http.StatusConflict, errFinished.Error())
				return
			}
		}
		if err := auth.CheckPath(r.Context(), dir, true); err != nil {
			httpx.Fail(w, http.StatusForbidden, err.Error())
			return
		}
		id, slots, err := u.open(in)
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		httpx.JSON(w, map[string]any{"id": id, "files": slots})
	})
	mux.HandleFunc("GET "+upBase+"/{id}/{n}", func(w http.ResponseWriter, r *http.Request) {
		if b, i := u.find(r); b == nil {
			httpx.Fail(w, http.StatusNotFound, "Upload canceled")
		} else if r.URL.Query().Has("peek") {
			// only looking, while a piece may still be arriving: Safari sometimes never hands the page the answer to a piece the server already has
			u.mu.Lock()
			done := b.Files[i].Done
			u.mu.Unlock()
			httpx.JSON(w, slot{Index: i, Offset: b.size(i), Done: done})
		} else {
			b.Files[i].stop() // the old connection may have dropped without being noticed yet
			b.Files[i].lock.Lock()
			defer b.Files[i].lock.Unlock()
			httpx.JSON(w, slot{Index: i, Offset: b.size(i), Done: b.Files[i].Done})
		}
	})
	mux.HandleFunc("PUT "+upBase+"/{id}/{n}", u.put)
	// the browser gave up on this file and won't send it: say why, and stop waiting for it
	mux.HandleFunc("POST "+upBase+"/{id}/{n}/skip", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Why string }
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
		b, i := u.find(r)
		if b == nil {
			httpx.Fail(w, http.StatusNotFound, "Upload canceled")
			return
		}
		p := b.Files[i]
		p.stop()
		p.lock.Lock()
		defer p.lock.Unlock()
		u.mu.Lock()
		skip := !p.Done && !p.Skip
		if skip {
			p.Skip, u.dirty = true, true
		}
		u.mu.Unlock()
		if skip && u.rec != nil {
			why := []rune(strings.TrimSpace(in.Why))
			u.rec.Record(events.Warn, upSource, fmt.Sprintf("Couldn't upload %s: %s", p.Name, string(why[:min(len(why), 200)])))
		}
		httpx.JSON(w, struct{}{})
	})
	// the uploader cancels their own; admins can cancel anyone's from the task list
	mux.HandleFunc("DELETE "+upBase+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		who, admin := auth.Name(r.Context()), auth.IsAdmin(r.Context())
		u.mu.Lock()
		i := slices.IndexFunc(u.list, func(b *batch) bool { return b.ID == r.PathValue("id") && (admin || b.owned(who, false)) })
		var b *batch
		if i >= 0 {
			b = u.list[i]
			b.gone = true
			u.list = slices.Delete(u.list, i, i+1)
			u.save()
		}
		u.mu.Unlock()
		if b != nil {
			b.clear()
			if u.rec != nil {
				u.rec.Record(events.Info, upSource, "Canceled an upload to "+b.Dir)
			}
		}
		httpx.JSON(w, struct{}{})
	})
}

// open starts a batch upload. If the selected files include some unfinished from last time, it resumes that batch, and files already uploaded need not be sent again.
func (u *uploads) open(in wanted) (string, []slot, error) {
	for _, p := range in.Files {
		if err := checkPath(p.Name); err != nil {
			return "", nil, err
		}
		if p.Size < 0 {
			return "", nil, errors.New("Invalid request")
		}
		p.Done, p.Dated = false, in.Dates
	}
	for _, d := range in.Dirs {
		if err := checkPath(d); err != nil {
			return "", nil, err
		}
	}
	// do not hold the lock waiting when a storage is stuck, or uploads to other places stop too
	at := in.Dir
	u.mu.Lock()
	for _, x := range u.list {
		if in.Batch != "" && x.ID == in.Batch && x.owned(in.by, in.admin) {
			at = x.Dir
		}
	}
	u.mu.Unlock()
	if err := steady.Answers(at); err != nil {
		return "", nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	var b *batch
	if in.Batch != "" {
		i := slices.IndexFunc(u.list, func(b *batch) bool { return b.ID == in.Batch && b.owned(in.by, in.admin) })
		if i < 0 {
			return "", nil, errFinished
		}
		b = u.list[i]
	} else {
		dir, err := absolute(in.Dir)
		if err != nil {
			return "", nil, err
		}
		if !writable(dir) {
			return "", nil, fmt.Errorf("You don't have permission to write to %s", dir)
		}
		want := map[same]bool{}
		for _, p := range in.Files {
			want[p.same()] = true
		}
		for _, x := range u.list {
			if x.Dir == dir && x.By == in.by && slices.ContainsFunc(x.Files, func(p *piece) bool { return !p.Done && want[p.same()] }) {
				b = x
				break
			}
		}
		if b == nil {
			b = &batch{ID: strings.ToLower(rand.Text()[:12]), Dir: dir, By: in.by}
		}
	}

	have := map[same][]int{}
	for i, p := range b.Files {
		have[p.same()] = append(have[p.same()], i)
	}
	slots, used, fresh, need := []slot{}, 0, []*piece{}, int64(0)
	for _, p := range in.Files {
		l := have[p.same()]
		if len(l) == 0 && in.Batch != "" {
			slots = append(slots, slot{Index: -1})
			continue
		}
		if len(l) == 0 {
			i := len(b.Files) + len(fresh)
			fresh = append(fresh, p)
			need += p.Size
			slots = append(slots, slot{Index: i})
			continue
		}
		i := l[0]
		have[p.same()] = l[1:]
		used++
		x := slot{Index: i, Offset: b.size(i), Done: b.Files[i].Done}
		need += p.Size - x.Offset
		slots = append(slots, x)
	}
	if used+len(fresh) == 0 && len(in.Files) > 0 {
		return "", nil, errors.New("This isn't the file from the unfinished upload, or the file has changed")
	}
	if uint64(max(0, need)) > free(b.Dir) {
		return "", nil, errors.New("Not enough space")
	}
	if in.Batch == "" {
		for _, p := range fresh {
			top, _, inside := strings.Cut(p.Name, "/")
			p.Replace = slices.Contains(in.Replace, top)
			if inside {
				if err := b.root(top, p.Replace); err != nil {
					return "", nil, err
				}
			}
		}
		for _, d := range in.Dirs {
			top, _, _ := strings.Cut(d, "/")
			if err := b.root(top, slices.Contains(in.Replace, top)); err != nil {
				return "", nil, err
			}
			dir, _ := b.folder(d + "/x")
			if err := os.MkdirAll(dir, 0o775); err != nil {
				return "", nil, plain(err)
			}
		}
	}
	if len(b.Files)+len(fresh) == 0 { // only empty folders, already created
		return "", slots, nil
	}
	if len(b.Files) == 0 {
		u.list = append(u.list, b)
	}
	b.Files = append(b.Files, fresh...)
	b.At, b.err = time.Now().UnixMilli(), ""
	u.save()
	return b.ID, slots, nil
}

// same recognizes the same file: name, size and modification time are all identical.
type same struct {
	name           string
	size, modified int64
}

func (p *piece) same() same { return same{p.Name, p.Size, p.Modified} }

var errFinished = errors.New("This upload has already finished or been canceled")

func (u *uploads) find(r *http.Request) (*batch, int) {
	return u.lookup(r.PathValue("id"), r.PathValue("n"), auth.Name(r.Context()), auth.IsAdmin(r.Context()))
}

// lookup finds file n of batch id; someone else's batch is as good as gone.
func (u *uploads) lookup(id, file, who string, admin bool) (*batch, int) {
	n, err := strconv.Atoi(file)
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, b := range u.list {
		if b.ID == id && b.owned(who, admin) && err == nil && n >= 0 && n < len(b.Files) {
			return b, n
		}
	}
	return nil, 0
}

// put writes from offset onward, up to end when given (a piece of the file) or to the end of the file. Data already received is kept even if the connection drops.
// The web page decides what to do by status code: 412 wrong position and 408 connection interrupted can both be retried; anything else is a real failure.
func (u *uploads) put(w http.ResponseWriter, r *http.Request) {
	b, i := u.find(r)
	if b == nil {
		httpx.Fail(w, http.StatusNotFound, "Upload canceled")
		return
	}
	p := b.Files[i]
	body := &patient{from: r.Body, rc: http.NewResponseController(w), got: &p.got}
	p.stop()
	p.lock.Lock()
	defer p.lock.Unlock()
	p.kick.Store(body)
	defer p.kick.Store(nil)

	u.mu.Lock()
	gone, done := b.gone, p.Done
	b.At = time.Now().UnixMilli()
	if !gone && !done {
		b.now = i
		p.Skip = false // chosen again
	}
	u.mu.Unlock()
	if gone {
		httpx.Fail(w, http.StatusNotFound, "Upload canceled")
		return
	}
	if done {
		received(w, body)
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset != b.size(i) {
		httpx.Fail(w, http.StatusPreconditionFailed, "Invalid position")
		return
	}
	stop := p.Size
	if e := r.URL.Query().Get("end"); e != "" {
		end, err := strconv.ParseInt(e, 10, 64)
		if err != nil || end <= offset || end > p.Size {
			httpx.Fail(w, http.StatusBadRequest, "Invalid position")
			return
		}
		stop = end
	}
	p.got.Store(offset)
	full, err := write(b.part(i), offset, stop, body)
	if err == nil && full && stop < p.Size { // one piece arrived; the page sends the next
		p.got.Store(stop)
		received(w, body)
		return
	}
	if err == nil && full {
		var to string
		dir, name := b.folder(p.Name)
		if dir != b.Dir {
			err = plain(os.MkdirAll(dir, 0o775))
		}
		if err == nil {
			if at := time.UnixMilli(p.Modified); p.Dated && p.Modified > 0 {
				_ = os.Chtimes(b.part(i), at, at) // not worth failing for on a drive that keeps no dates
			}
			to, err = place(b.part(i), dir, name, p.Replace)
		}
		if err == nil {
			u.mu.Lock()
			p.Done, u.dirty = true, true
			b.err = ""
			u.mu.Unlock()
			p.got.Store(p.Size)
			if dir == b.Dir { // files in a folder are not recorded one by one as recently used
				u.done(r.Context(), to)
			}
			received(w, body)
			return
		}
	}
	p.got.Store(b.size(i))
	if err == nil || body.broken {
		httpx.Fail(w, http.StatusRequestTimeout, "Connection lost")
		return
	}
	u.mu.Lock()
	b.err = fmt.Sprintf("%s: %s", p.Name, err.Error())
	u.mu.Unlock()
	httpx.Fail(w, http.StatusConflict, err.Error())
}

// received answers a piece that arrived. The request is read to its end first and the answer has no body:
// Safari sometimes never hands the page an answer that came before the end of the request was read, or one with a body.
func received(w http.ResponseWriter, body *patient) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 1<<20))
	_ = body.rc.SetReadDeadline(time.Time{})
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// write writes from offset up to size and returns whether it finished.
func write(path string, offset, size int64, body io.Reader) (bool, error) {
	f, err := steady.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0o664)
	if err != nil {
		return false, plain(err)
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return false, plain(err)
	}
	n, err := io.Copy(f, io.LimitReader(body, size-offset))
	if err != nil {
		return false, plain(err)
	}
	if offset+n < size {
		return false, nil
	}
	_ = f.Chmod(0o664)
	return true, plain(f.Close())
}

// patient pushes the deadline back before each read: large files can upload for a long time, and a dropped connection is given up after a minute.
type patient struct {
	from    io.Reader
	rc      *http.ResponseController
	got     *atomic.Int64
	stopped atomic.Bool
	broken  bool
}

func (p *patient) Read(b []byte) (int, error) {
	_ = p.rc.SetReadDeadline(time.Now().Add(time.Minute))
	if p.stopped.Load() {
		p.broken = true
		return 0, io.ErrUnexpectedEOF
	}
	n, err := p.from.Read(b)
	p.got.Add(int64(n))
	if err != nil && err != io.EOF {
		p.broken = true
	}
	return n, err
}

// stop makes the old request writing this file end immediately, so a new one can continue writing.
func (p *piece) stop() {
	if old := p.kick.Load(); old != nil {
		old.stopped.Store(true)
		_ = old.rc.SetReadDeadline(time.Now())
	}
}
