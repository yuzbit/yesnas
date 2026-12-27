package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"yesnas/internal/events"
)

type fake struct {
	saved map[int64]Task
	log   []string
}

func (f *fake) Save(_ context.Context, t Task) error { f.saved[t.ID] = t; return nil }
func (f *fake) Delete(_ context.Context, ids []int64) error {
	for _, id := range ids {
		delete(f.saved, id)
	}
	return nil
}
func (f *fake) Publish(string, any)                  {}
func (f *fake) Record(_ events.Level, _, msg string) { f.log = append(f.log, msg) }
func (f *fake) Clear(_ context.Context, state State) error {
	for id, t := range f.saved {
		if t.State == state {
			delete(f.saved, id)
		}
	}
	return nil
}
func (f *fake) Prune(context.Context, int) error { return nil }
func (f *fake) Ended(_ context.Context, state State, n int) (list []Task, done, failed int, _ error) {
	for _, t := range f.saved {
		switch t.State {
		case Done:
			done++
		case Fail:
			failed++
		}
		if t.State == state {
			list = append(list, t)
		}
	}
	slices.SortFunc(list, func(a, b Task) int { return int(b.ID - a.ID) })
	return list[:min(n, len(list))], done, failed, nil
}
func (f *fake) List(context.Context, int) (out []Task, _ error) {
	for _, t := range f.saved {
		out = append(out, t)
	}
	return out, nil
}

func start(t *testing.T, f *fake) *Service {
	s, err := New(t.Context(), f, f, f)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTrackSurvivesRestart(t *testing.T) {
	f := &fake{saved: map[int64]Task{}}
	sync := []Progress{{Key: "a", Name: "Sync A", Pct: 10}}
	never := func(string, int64) error { t.Fatal("settled while running"); return nil }
	start(t, f).Track("Storage", sync, never)
	s := start(t, f)
	s.Track("Storage", sync, never)
	if len(s.list) != 1 || s.list[0].State != Run || s.list[0].Pct != 10 {
		t.Fatalf("after restart: %+v", s.list)
	}
	s.Track("Storage", nil, func(string, int64) error { return ErrPending })
	if s.list[0].State != Run {
		t.Fatal("pending task was closed")
	}
	s.Track("Containers", nil, never)
	s.Track("Storage", nil, func(string, int64) error { return nil })
	if s.list[0].State != Done || s.list[0].End == 0 || len(f.log) != 1 {
		t.Fatalf("finished: %+v, log %v", s.list, f.log)
	}
	// doing it again is a new task; if the object is gone, no record is kept
	s.Track("Storage", sync, never)
	s.Track("Storage", nil, func(string, int64) error { return ErrGone })
	if len(s.list) != 1 || len(f.saved) != 1 {
		t.Fatalf("gone task was kept: %+v", s.list)
	}
}

func TestBegin(t *testing.T) {
	f := &fake{saved: map[int64]Task{}}
	s := start(t, f)
	ok, bad := s.Begin("Storage", "Format A", ""), s.Begin("Storage", "Delete B", "")
	s.Begin("Storage", "Create C", "")
	ok(nil)
	bad(errors.New("in use"))
	if s.list[2].State != Done || s.list[1].State != Fail || s.list[1].Error != "in use" {
		t.Fatalf("%+v", s.list)
	}
	// an operation whose result was not awaited is recorded as failed after a restart
	for _, x := range start(t, f).list {
		if x.State == Run {
			t.Fatalf("left running: %+v", x)
		}
	}
	s.remove(func(x Task) bool { return x.State == Done })
	if len(s.list) != 2 {
		t.Fatalf("%+v", s.list)
	}
}

func TestGate(t *testing.T) {
	f := &fake{saved: map[int64]Task{}}
	s := start(t, f)
	step, g, end := s.BeginGate("Downloads", "a", "")
	id := s.list[0].ID
	pause := func(id int64, on bool) error { return s.set(id, change{Off: &on}) }
	if !g.Wait(t.Context()) || pause(id, true) != nil || !g.Paused() || !s.list[0].Paused {
		t.Fatalf("%+v", s.list[0])
	}
	if step(50); s.list[0].Left != -1 {
		t.Error("remaining time while paused")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if g.Wait(ctx) {
		t.Error("wait ignored cancel")
	}
	went := make(chan bool)
	go func() { went <- g.Wait(context.Background()) }()
	if pause(id, false) != nil || !<-went || s.list[0].Paused {
		t.Error("did not continue")
	}
	if g.Allow(false); pause(id, true) == nil {
		t.Error("paused what cannot be paused")
	}
	end(nil)
	if pause(id, true) == nil || s.list[0].Can {
		t.Error("paused a finished task")
	}
	s.Begin("Storage", "b", "")
	if pause(s.list[0].ID, true) == nil {
		t.Error("paused a task without a gate")
	}
}

func TestHold(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 12, 8, h, 30, 0, 0, time.UTC) }
	for _, c := range []struct {
		off        bool
		when, zone string
		h          int
		idle       bool
		want       string
	}{
		{false, "", "", 12, false, ""},
		{true, Idle, "", 12, true, "Paused"},
		{false, Night, "", 22, true, "Waiting for night"},
		{false, Night, "", 23, false, ""},
		{false, Night, "", 6, false, ""},
		{false, Night, "", 7, false, "Waiting for night"},
		{false, Night, "America/New_York", 5, false, ""},
		{false, Night, "America/New_York", 3, false, "Waiting for night"},
		{false, Idle, "", 12, false, "Waiting until idle"},
		{false, Idle, "", 12, true, ""},
	} {
		if got := Hold(c.off, c.when, c.zone, at(c.h), c.idle); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestLoad(t *testing.T) {
	var l load
	feed := func(n int, busy bool) bool {
		for range n {
			l.add(busy)
		}
		return l.idle
	}
	if feed(11, false) || !feed(1, false) || !feed(1, true) || !feed(1, false) || feed(2, true) || feed(11, false) || !feed(1, false) {
		t.Error(l)
	}
}

// A task waiting for idle: stopped while busy, resumes by itself when idle; one the user paused does not resume by itself.
func TestGateWhen(t *testing.T) {
	s := start(t, &fake{saved: map[int64]Task{}})
	_, g, _ := s.BeginGate("Downloads", "a", "")
	id, idle, off, on := s.list[0].ID, Idle, true, false
	turn := func(idle bool) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.load.idle = idle
		s.review()
		return s.list[0].Paused
	}
	if s.set(id, change{When: &idle}) != nil || !g.Paused() || s.list[0].Off || s.list[0].Wait != "Waiting until idle" {
		t.Fatalf("%+v", s.list[0])
	}
	if turn(true) || g.Paused() || !turn(false) || turn(true) {
		t.Error("did not follow the load")
	}
	if s.set(id, change{Off: &off}) != nil || !turn(true) || s.list[0].Wait != "Paused" {
		t.Error("continued by itself")
	}
	if s.set(id, change{Off: &on}) != nil || g.Paused() {
		t.Error("did not continue")
	}
	bad := "x"
	if s.set(id, change{When: &bad}) == nil {
		t.Error("accepted an unknown option")
	}
	g.Sends()
	if !s.sending() {
		t.Error("not sending")
	}
}

func TestStartAt(t *testing.T) {
	at := time.Date(2026, 12, 9, 3, 30, 0, 0, time.UTC)
	when, zone := "at:"+strconv.FormatInt(at.UnixMilli(), 10), "America/New_York"
	if got := Hold(false, when, zone, at.Add(-time.Minute), false); got != "Waiting until 22:30" {
		t.Error(got)
	}
	if got := Hold(false, when, zone, at, false); got != "" {
		t.Error(got)
	}
	if !ValidWhen(when) || ValidWhen("at:") || ValidWhen("at:x") || ValidWhen("5") {
		t.Error("valid")
	}
}

func TestRunning(t *testing.T) {
	s := start(t, &fake{saved: map[int64]Task{}})
	if s.Running() {
		t.Error("no task yet")
	}
	end := s.Begin("Files", "Copy", "")
	if !s.Running() {
		t.Error("a task is working")
	}
	end(nil)
	s.Track("Downloads", []Progress{{Key: "a", Paused: true}}, func(string, int64) error { return nil })
	if s.Running() {
		t.Error("finished and paused tasks don\x27t count")
	}
}

// Records pushed out of the live list can still be read, deleted and cleared.
func TestOlder(t *testing.T) {
	f := &fake{saved: map[int64]Task{}}
	s := start(t, f)
	end := s.Begin("Files", "First", "")
	first := s.list[0].ID
	end(nil)
	for i := range keep + 10 {
		s.Begin("Files", fmt.Sprint(i), "")(nil)
	}
	s.Begin("Files", "bad", "")(errors.New("no"))
	if len(s.list) != keep || len(f.saved) != keep+12 {
		t.Fatalf("live %d, saved %d", len(s.list), len(f.saved))
	}
	mux := http.NewServeMux()
	s.Routes(mux)
	call := func(method, path string) (out struct {
		List       []Task
		Done, Fail int
	}) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/tasks"+path, nil))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(method, path, w.Code, w.Body)
		}
		return out
	}
	if p := call("GET", "?state=done&limit=1000"); len(p.List) != keep+11 || p.Done != keep+11 || p.Fail != 1 || p.List[keep+10].ID != first {
		t.Fatalf("got %d of %d, %d failed", len(p.List), p.Done, p.Fail)
	}
	call("DELETE", fmt.Sprintf("/%d", first))
	if p := call("GET", "?state=done&limit=60"); len(p.List) != 60 || p.Done != keep+10 {
		t.Fatalf("after deleting one: %d of %d", len(p.List), p.Done)
	}
	call("DELETE", "?state=done")
	if p := call("GET", "?state=fail"); p.Done != 0 || len(p.List) != 1 || len(s.list) != 1 {
		t.Fatalf("after clearing: %+v", p)
	}
}
