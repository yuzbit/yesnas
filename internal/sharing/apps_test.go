package sharing

import (
	"testing"

	"yesnas/internal/auth"
)

// whoever could use the web page keeps Photos and Downloads, nobody else gets them, and a second run changes nothing
func TestGiveApps(t *testing.T) {
	files := map[string]int{"files": auth.Full}
	d := doc{Groups: []Group{
		{ID: "family", Members: []int64{2, 3}, Perm: auth.Perm{Apps: files}},
		{ID: "tv", Members: []int64{4}},
	}}
	users := []auth.User{
		{ID: 1, Role: auth.Admin},
		{ID: 2, Role: auth.Member}, // from the group
		{ID: 3, Role: auth.Member, Perm: auth.Own{Apps: map[string]int{"files": 0}}}, // the group has it, they don't
		{ID: 4, Role: auth.Member},                              // shared folders only
		{ID: 5, Role: auth.Member, Perm: auth.Own{Apps: files}}, // by themselves
	}
	want := map[int64]bool{2: true, 3: false, 4: false, 5: true}
	for range 2 {
		var changed []auth.User
		d, changed = d.giveApps(users)
		for _, c := range changed {
			users[c.ID-1] = c
		}
		for id, ok := range want {
			p := users[id-1].Perm.Over(d.groupPerm(id))
			for _, f := range auth.AppFeatures {
				if (p.Apps[f] == auth.Full) != ok {
					t.Error("user", id, f, p.Apps)
				}
			}
			if p.Web() != ok {
				t.Error("user", id, "web", p.Web())
			}
		}
	}
	if _, set := users[1].Perm.Apps["photos"]; set {
		t.Error("someone who follows their group should go on doing so")
	}
	if _, changed := d.giveApps(users); len(changed) > 0 {
		t.Error("changed again", changed)
	}
}
