package files

import (
	"testing"
	"time"
)

// The task list names the file being sent, and moves on to the next when it is done.
func TestSending(t *testing.T) {
	b := &batch{Files: []*piece{{Name: "p/a", Size: 1, Done: true}, {Name: "p/bad", Size: 1, Skip: true}, {Name: "p/b", Size: 1}, {Name: "p/c", Size: 1}}, now: 3}
	see := func(name string, nth int) {
		t.Helper()
		if p := b.progress(time.Now(), time.Second); p.File != name || p.Nth != nth || name != "" && p.Of != 3 {
			t.Fatal(p.File, p.Nth, p.Of)
		}
	}
	see("p/c", 2)
	b.Files[3].Done = true
	see("p/b", 3)
	b.Files[2].Done = true
	see("", 0)
	b.Files = b.Files[2:3]
	see("", 0) // a single file is already in the task's name
}
