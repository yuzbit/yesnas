package containers

import "testing"

func TestInstalling(t *testing.T) {
	s := &Service{deploys: map[string]Deploy{"a": {Done: true}}}
	if s.installing() {
		t.Error("only finished installs")
	}
	s.deploys["b"] = Deploy{}
	if !s.installing() {
		t.Error("b is still running")
	}
}
