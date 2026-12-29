package auth

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strconv"
)

// appCalls are the endpoints an embedded app's server calls itself. It has no session; the handler checks the app's token.
// Matched on the escaped path, so it can't differ from what the router sees.
var appCalls = regexp.MustCompile(`^/api/v1/webapps/[a-z0-9-]+/(sources/check|home|members)$`)

func appCall(r *http.Request) bool {
	return r.Method == http.MethodPost && appCalls.MatchString(r.URL.EscapedPath())
}

// AppPerson is an account as an embedded app's server sees it; May says it may use the app now.
type AppPerson struct {
	ID    string `json:"id"` // the same as "sub" in single sign-on
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	May   bool   `json:"may"`
}

// AppPeople lists everyone for an embedded app. last is the highest number an account ever had, so a number up to it
// that isn't in the list belonged to someone who was deleted.
func (s *Service) AppPeople(ctx context.Context, app string) (list []AppPerson, last int64, err error) {
	// before the list: someone added in between must not look deleted
	if last, err = s.store.lastID(ctx); err != nil {
		return nil, 0, err
	}
	all, err := s.store.list(ctx)
	if err != nil {
		return nil, 0, err
	}
	list = make([]AppPerson, len(all))
	for i, u := range all {
		list[i] = AppPerson{strconv.FormatInt(u.ID, 10), u.Name, u.Role == Admin, u.On && MayApp(u.Role, s.Effective(u.ID, u.Role, u.Perm), app)}
	}
	return list, last, nil
}

// ActAs returns a context that sees the same files as the named user does after signing in; ok is false when there is no such
// user or the account is turned off. The caller must have made sure it may act for this user.
func (s *Service) ActAs(ctx context.Context, name string) (out context.Context, ok bool, err error) {
	if name == "" || len(name) > 200 {
		return ctx, false, nil
	}
	u, err := s.store.find(ctx, name)
	if err != nil || u.id == 0 || !u.on {
		return ctx, false, err
	}
	return filesOf(ctx, u.name, u.role, s.Effective(u.id, u.role, u.perm)), true, nil
}

// filesOf is scope, for an app that acts for this user. Someone who can't use Files has no folders here, except that Photos and
// Downloads still keep what is theirs in their own personal folder.
func filesOf(ctx context.Context, name, role string, perm Perm) context.Context {
	if role != Admin && perm.Apps["files"] < View {
		own := []Folder{} // never nil: without a list everything would be allowed
		if slices.ContainsFunc(AppFeatures, func(id string) bool { return perm.Apps[id] > None }) && PersonalDir != nil {
			if p := PersonalDir(name); p != "" {
				own = append(own, Folder{Path: p, Write: true})
			}
		}
		return context.WithValue(context.WithValue(ctx, nameKey{}, name), pathKey{}, own)
	}
	return scope(ctx, name, role, perm)
}
