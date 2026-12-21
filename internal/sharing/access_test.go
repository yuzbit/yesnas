package sharing

import (
	"testing"

	"yesnas/internal/auth"
	"yesnas/internal/shares"
)

// A VM with its own shared folder adds a share after the ones in the doc; noting access must not read past the doc.
func TestNoteAccessWithVMFolders(t *testing.T) {
	s := &Service{}
	d := doc{Shares: []Share{{Name: "a", Pool: shares.Root, Dir: "srv/a"}}}
	spec := shares.Spec{
		Users:  []shares.User{{ID: 1, Name: "dj"}, {ID: 9, Name: "vm-guest"}},
		Shares: []shares.Share{{Name: "a", Write: []int64{1}}, {Name: "vm", Write: []int64{9}}},
	}
	s.noteAccess(d, spec)
	got := s.access.Load().(map[string][]auth.Folder)
	if len(got) != 1 || len(got["dj"]) != 1 || got["dj"][0].Path != "/srv/a" {
		t.Fatalf("got %v", got)
	}
}
