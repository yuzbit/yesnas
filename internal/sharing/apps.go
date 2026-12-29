package sharing

import (
	"context"
	"slices"

	"yesnas/internal/auth"
)

const givenKey = "apps_given"

// GiveApps runs once after the update that made Photos and Downloads permissions of their own. Until then everyone who could
// use the web page had them, and they keep them; accounts for shared folders only don't get them.
func (s *Service) GiveApps(ctx context.Context) error {
	var done bool
	if err := s.store.Load(ctx, givenKey, &done); err != nil || done {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	users, err := s.login.Users(ctx)
	if err != nil {
		return err
	}
	d, changed := s.snapshot().giveApps(users)
	for _, u := range changed {
		if err := s.login.UpdateUser(ctx, u); err != nil {
			return err
		}
	}
	// only features changed, which the system component doesn't know, so there is nothing to apply
	if len(d.Groups) > 0 {
		if err := s.store.Save(ctx, key, d); err != nil {
			return err
		}
	}
	s.state.Lock()
	s.doc = d
	s.state.Unlock()
	s.login.Forget()
	return s.store.Save(ctx, givenKey, true)
}

// giveApps adds the apps to the groups that can use the web page, and to or from the users for whom that isn't the same.
func (d doc) giveApps(users []auth.User) (doc, []auth.User) {
	web := func(p auth.Perm) bool {
		for f, v := range p.Clean().Apps {
			if v > auth.None && !slices.Contains(auth.AppFeatures, f) {
				return true
			}
		}
		return false
	}
	had := map[int64]bool{}
	for _, u := range users {
		had[u.ID] = web(u.Perm.Over(d.groupPerm(u.ID)))
	}
	for i := range d.Groups {
		if web(d.Groups[i].Perm) {
			p := d.Groups[i].Perm.Clean()
			for _, f := range auth.AppFeatures {
				p.Apps[f] = auth.Full
			}
			d.Groups[i].Perm = p
		}
	}
	var changed []auth.User
	for _, u := range users {
		if u.Role == auth.Admin {
			continue
		}
		now, own, differs := u.Perm.Over(d.groupPerm(u.ID)), u.Perm.Clean(), false
		for _, f := range auth.AppFeatures {
			if _, set := own.Apps[f]; set || now.Apps[f] > auth.None == had[u.ID] {
				continue
			}
			own.Apps[f], differs = auth.None, true
			if had[u.ID] {
				own.Apps[f] = auth.Full
			}
		}
		if differs {
			u.Perm = own
			changed = append(changed, u)
		}
	}
	return d, changed
}
