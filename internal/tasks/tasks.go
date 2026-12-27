// Package tasks collects background tasks: ones in progress, failed and finished.
//
// There are two kinds of task: one-off operations are registered by the initiator with Begin; ones the system performs itself, such as array sync,
// are reported periodically by an observer with Track and keep showing after the program restarts.
package tasks

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
)

const (
	topic = "tasks"
	keep  = 200  // most records sent live to every page
	most  = 2000 // most records kept in the database, for looking further back
)

type State string

const (
	Run  State = "run"
	Done State = "done"
	Fail State = "fail"
)

type Task struct {
	ID     int64   `json:"id"`
	Source string  `json:"source"`
	Name   string  `json:"name"`
	Detail string  `json:"detail"`
	State  State   `json:"state"`
	Error  string  `json:"error"`
	Start  int64   `json:"start"` // milliseconds
	End    int64   `json:"end"`   // 0 means not yet ended
	Pct    float64 `json:"pct"`   // -1 means no progress
	Left   int64   `json:"left"`  // seconds remaining, -1 means cannot be computed
	Speed  uint64  `json:"speed"` // bytes/second, 0 means none
	Paused bool    `json:"paused,omitempty"`
	Wait   string  `json:"wait,omitempty"`   // state shown while paused; empty means paused
	Ref    string  `json:"ref,omitempty"`    // the number the web page uses to act on this task
	Folder bool    `json:"folder,omitempty"` // upload: the unfinished part is in the folder, so the folder must be selected again
	Can    bool    `json:"can,omitempty"`    // can be paused
	Del    bool    `json:"del,omitempty"`    // can be deleted while running
	Off    bool    `json:"off,omitempty"`    // the user clicked pause; waiting for a time does not count
	When   string  `json:"when,omitempty"`
	By     string  `json:"by,omitempty"`   // who started it on the web page; empty when the background did it itself   // when to run: empty means any time, or night, idle
	File   string  `json:"file,omitempty"` // upload of several files: the one being sent now, with its path in the folder
	Nth    int     `json:"nth,omitempty"`  // which one it is, out of Of
	Of     int     `json:"of,omitempty"`
	key    string
	gate   *Gate
}

// Progress is a task in progress that was observed.
type Progress struct {
	Key, Name, Detail string
	Pct               float64
	Left              int64 // seconds; when 0, estimated from elapsed time
	Speed             uint64
	Paused, Folder    bool
	Ref, Error, Wait  string
	Off               bool   // the user clicked pause
	When              string // when to run
	By                string // who started it
	File              string // the file being sent now, number Nth out of Of
	Nth, Of           int
}

var (
	// ErrPending means the result is not out yet; judge again next time.
	ErrPending = errors.New("pending")
	// ErrGone means the object no longer exists and the record need not be kept.
	ErrGone = errors.New("gone")
)

type Publisher interface{ Publish(topic string, v any) }

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type Repo interface {
	Save(ctx context.Context, t Task) error
	Delete(ctx context.Context, ids []int64) error
	Clear(ctx context.Context, state State) error
	Prune(ctx context.Context, n int) error
	List(ctx context.Context, n int) ([]Task, error)
	Ended(ctx context.Context, state State, n int) (list []Task, done, failed int, err error)
}

type Service struct {
	repo Repo
	pub  Publisher
	rec  Recorder

	mu     sync.Mutex
	list   []Task          // the most recent ones, newest first; older ones are only in the database
	people map[string]bool // people who sent their own tasks last time; when tasks are cleared an empty one must also be sent
	load   load

	Own func() time.Duration // how much CPU time the recognition service used in total, not counting other programs being busy
}

// New reads the earlier records. One-off operations whose result was not awaited last time are recorded as failed; observable ones wait for Track to reconnect.
func New(ctx context.Context, repo Repo, p Publisher, r Recorder) (*Service, error) {
	list, err := repo.List(ctx, keep)
	if err != nil {
		return nil, err
	}
	s := &Service{repo: repo, pub: p, rec: r, list: list}
	for i := range s.list {
		t := &s.list[i]
		if t.State == Run && t.key == "" {
			t.State, t.Error, t.End = Fail, "YesNAS restarted midway, so it's unclear whether this finished", time.Now().UnixMilli()
			s.save(*t)
		}
	}
	s.publish()
	return s, nil
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/tasks/{id}", s.serveSet)
	mux.HandleFunc("GET /api/v1/tasks/wait", s.serveWait)
	// finished or failed records, further back than the live list; the page asks for more of them each time
	mux.HandleFunc("GET /api/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		n, _ := strconv.Atoi(q.Get("limit"))
		list, done, failed, err := s.repo.Ended(r.Context(), ended(q.Get("state")), min(max(n, 1), most))
		if err != nil {
			slog.Error("read tasks", "err", err)
			httpx.Fail(w, http.StatusInternalServerError, "Couldn't read the task records")
			return
		}
		httpx.Big(w, r, map[string]any{"list": List(list).Localize(i18n.Lang(r)), "done": done, "fail": failed})
	})
	// delete all finished or failed records
	mux.HandleFunc("DELETE /api/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		state := ended(r.URL.Query().Get("state"))
		if err := s.repo.Clear(r.Context(), state); err != nil {
			slog.Error("clear tasks", "err", err)
			httpx.Fail(w, http.StatusInternalServerError, "Couldn't delete the task records")
			return
		}
		s.remove(func(t Task) bool { return t.State == state })
		httpx.JSON(w, struct{}{})
	})
	mux.HandleFunc("DELETE /api/v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpx.Fail(w, http.StatusBadRequest, "Invalid task ID")
			return
		}
		// a running task that can be deleted ends first; its record goes when it has
		if running, err := s.kill(id); running {
			if err != nil {
				httpx.Fail(w, http.StatusConflict, err.Error())
				return
			}
			httpx.JSON(w, struct{}{})
			return
		}
		// one that's only in the database is always an ended one
		if !s.remove(func(t Task) bool { return t.ID == id && t.State != Run }) {
			if err := s.repo.Delete(r.Context(), []int64{id}); err != nil {
				slog.Error("delete task", "err", err)
				httpx.Fail(w, http.StatusInternalServerError, "Couldn't delete the task records")
				return
			}
		}
		httpx.JSON(w, struct{}{})
	})
}

// ended is the state named in an address: failed, or finished for anything else.
func ended(v string) State {
	if v == string(Fail) {
		return Fail
	}
	return Done
}

// Begin registers a one-off operation; call the returned function when it ends.
func (s *Service) Begin(source, name, detail string) (end func(error)) {
	_, end = s.begin(source, "", name, detail)
	return end
}

// BeginKey is the same as Begin; if the program restarts midway it is not recorded as failed, and Track's settle judges the result by key.
func (s *Service) BeginKey(source, key, name, detail string) (end func(error)) {
	_, end = s.begin(source, key, name, detail)
	return end
}

func (s *Service) begin(source, key, name, detail string) (id int64, end func(error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = s.add(Task{Source: source, key: key, Name: name, Detail: detail, Pct: -1, Left: -1})
	s.publish()
	return id, func(err error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if i := slices.IndexFunc(s.list, func(t Task) bool { return t.ID == id }); i >= 0 {
			gone := s.list[i].gate != nil && s.list[i].gate.gone
			s.finish(&s.list[i], err)
			if gone {
				s.drop(func(t Task) bool { return t.ID == id })
			}
			s.trim()
			s.publish()
		}
	}
}

// BeginProgress is the same as Begin, and can also report progress 0–100.
func (s *Service) BeginProgress(source, name, detail string) (step func(pct float64), end func(error)) {
	id, end := s.begin(source, "", name, detail)
	return func(pct float64) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if i := slices.IndexFunc(s.list, func(t Task) bool { return t.ID == id }); i >= 0 {
			s.list[i].Pct, s.list[i].Left = pct, estimate(s.list[i].Start, pct)
			s.publish()
		}
	}, end
}

// BeginKeyProgress is the same as BeginKey, and can also report progress and change the description, e.g. "Scanned 1,234 / 5,000 files".
func (s *Service) BeginKeyProgress(source, key, name, detail string) (step func(pct float64, detail string), end func(error)) {
	_, step, end = s.beginReport(source, key, name, detail)
	return step, end
}

// BeginReport is the same as BeginProgress, and can also change the description; id is the task's number.
func (s *Service) BeginReport(source, name, detail string) (id int64, step func(pct float64, detail string), end func(error)) {
	return s.beginReport(source, "", name, detail)
}

func (s *Service) beginReport(source, key, name, detail string) (id int64, step func(pct float64, detail string), end func(error)) {
	id, end = s.begin(source, key, name, detail)
	return id, func(pct float64, detail string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if i := slices.IndexFunc(s.list, func(t Task) bool { return t.ID == id }); i >= 0 {
			s.list[i].Pct, s.list[i].Left, s.list[i].Detail = pct, estimate(s.list[i].Start, pct), detail
			s.publish()
		}
	}, end
}

// Running says whether any task is working right now; paused ones don't count.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.list, func(t Task) bool { return t.State == Run && !t.Paused })
}

// Log adds a record for a task that has already ended; at is the time it happened, in milliseconds. Only the most recent "most" entries per key are kept, so scheduled tasks do not push out other records.
func (s *Service) Log(source, key, name, detail string, at int64, err error, most int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := Task{Source: source, key: key, Name: name, Detail: detail, Pct: -1, Left: -1, State: Done, ID: time.Now().UnixMicro(), Start: at, End: at}
	if len(s.list) > 0 {
		t.ID = max(t.ID, s.list[0].ID+1)
	}
	if err != nil {
		t.State, t.Error = Fail, err.Error()
	}
	s.list = slices.Insert(s.list, 0, t)
	s.save(t)
	n := 0
	s.drop(func(x Task) bool {
		if x.Source != source || x.key != key {
			return false
		}
		n++
		return n > most
	})
	s.trim()
	s.publish()
}

// Track updates the list with all tasks source is currently running. Ones not in it are judged by settle:
// nil means done, ErrPending and ErrGone are described at their definitions, other errors mean failure.
func (s *Service) Track(source string, running []Progress, settle func(key string, start int64) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	var gone []int64
	for i := range s.list {
		t := &s.list[i]
		if t.State != Run || t.key == "" || t.Source != source || slices.ContainsFunc(running, func(p Progress) bool { return p.Key == t.key }) {
			continue
		}
		err := settle(t.key, t.Start)
		if errors.Is(err, ErrPending) {
			continue
		}
		changed = true
		if errors.Is(err, ErrGone) {
			gone = append(gone, t.ID)
			continue
		}
		s.finish(t, err)
		if err != nil {
			s.rec.Record(events.Error, source, t.Name+" failed: "+err.Error())
		} else {
			s.rec.Record(events.OK, source, t.Name+": done")
		}
	}
	s.drop(func(t Task) bool { return slices.Contains(gone, t.ID) })

	for _, p := range running {
		i := slices.IndexFunc(s.list, func(t Task) bool { return t.State == Run && t.Source == source && t.key == p.Key })
		if i < 0 {
			s.add(Task{Source: source, key: p.Key, Name: p.Name, Detail: p.Detail, By: p.By})
			i = 0
		}
		t := &s.list[i]
		t.Name, t.Detail, t.Pct, t.Speed, t.Left = p.Name, p.Detail, p.Pct, p.Speed, p.Left
		t.Off, t.When = p.Off, p.When
		t.File, t.Nth, t.Of = p.File, p.Nth, p.Of
		t.Paused, t.Wait, t.Folder, t.Ref, t.Error = p.Paused, p.Wait, p.Folder, p.Ref, p.Error
		if t.Left == 0 {
			t.Left = estimate(t.Start, p.Pct)
		}
		changed = true
	}
	if changed {
		s.trim()
		s.publish()
	}
}

// estimate estimates the remaining seconds from elapsed time.
func estimate(start int64, pct float64) int64 {
	if pct < 1 {
		return -1
	}
	return int64(float64(time.Now().UnixMilli()-start) / 1000 * (100 - pct) / pct)
}

/* —— The following all need the lock first —— */

func (s *Service) add(t Task) int64 {
	now := time.Now()
	t.ID, t.Start, t.State = now.UnixMicro(), now.UnixMilli(), Run // microseconds, so the web page's number can hold it
	if t.By == "" {
		t.By = events.Actor()
	}
	if len(s.list) > 0 {
		t.ID = max(t.ID, s.list[0].ID+1)
	}
	s.list = slices.Insert(s.list, 0, t)
	s.save(t)
	return t.ID
}

func (s *Service) finish(t *Task, err error) {
	t.State, t.End, t.Left, t.Speed = Done, time.Now().UnixMilli(), -1, 0
	t.Error, t.Paused, t.Wait, t.Folder, t.Ref = "", false, "", false, ""
	t.Can, t.Del, t.Off, t.When, t.gate = false, false, false, "", nil
	t.File, t.Nth, t.Of = "", 0, 0
	if err != nil {
		t.State, t.Error = Fail, err.Error()
	}
	s.save(*t)
}

// trim keeps only the most recent records in the live list, and in the database those of a longer time.
func (s *Service) trim() {
	if len(s.list) <= keep {
		return
	}
	oldest, before := s.list[keep-1].ID, len(s.list)
	s.list = slices.DeleteFunc(s.list, func(t Task) bool { return t.ID < oldest && t.State != Run })
	if len(s.list) == before {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.repo.Prune(ctx, most); err != nil {
		slog.Error("prune tasks", "err", err)
	}
}

// drop removes the matching records with one database statement.
func (s *Service) drop(match func(Task) bool) {
	var ids []int64
	s.list = slices.DeleteFunc(s.list, func(t Task) bool {
		if match(t) {
			ids = append(ids, t.ID)
			return true
		}
		return false
	})
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.repo.Delete(ctx, ids); err != nil {
		slog.Error("delete tasks", "err", err)
	}
}

func (s *Service) save(t Task) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.repo.Save(ctx, t); err != nil {
		slog.Error("save task", "err", err)
	}
}

// publish sends all tasks, then one copy per person of the tasks they started (topic tasks@username; the web page still receives it as tasks)
func (s *Service) publish() {
	s.pub.Publish(topic, List(append([]Task{}, s.list...)))
	mine := map[string][]Task{}
	for name := range s.people {
		mine[name] = []Task{}
	}
	for _, t := range s.list {
		if t.By != "" {
			mine[t.By] = append(mine[t.By], t)
		}
	}
	s.people = map[string]bool{}
	for name, list := range mine {
		s.pub.Publish(topic+"@"+name, List(list))
		if len(list) > 0 {
			s.people[name] = true
		}
	}
}

// List is a list of tasks; when pushed, names, descriptions and errors are translated per connection language; the source is compared by the web page and is not translated.
type List []Task

func (l List) Localize(lang string) any {
	if lang != i18n.Zh {
		return l
	}
	out := make([]Task, len(l))
	for i, t := range l {
		t.Name, t.Detail, t.Error, t.Wait = i18n.T(lang, t.Name), i18n.T(lang, t.Detail), i18n.T(lang, t.Error), i18n.T(lang, t.Wait)
		out[i] = t
	}
	return out
}

// remove deletes the matching records of the live list; false when there are none.
func (s *Service) remove(match func(Task) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.list)
	s.drop(match)
	s.publish()
	return len(s.list) < before
}
