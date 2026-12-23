package vm

import "testing"

func TestRunning(t *testing.T) {
	s := &Service{list: []VM{{ID: "a"}, {ID: "b"}}, live: map[string]*now{}}
	if s.Running() {
		t.Error("stopped VMs count as running")
	}
	for state, want := range map[string]bool{"stopped": false, "failed": false, "preparing": true, "starting": true, "running": true, "paused": true, "stopping": true} {
		s.live["b"] = &now{State: state}
		if s.Running() != want {
			t.Error(state, !want)
		}
	}
}
