package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"yesnas/internal/events"
)

const (
	Admin  = "admin"
	Member = "member" // can only access shared folders; cannot log into the web page
)

type User struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	On       bool   `json:"on"`
	LastAt   int64  `json:"lastAt"` // last web login, in milliseconds; 0 means never
	LastFrom string `json:"lastFrom"`
	Two      bool   `json:"two"`  // two-step verification is on
	Keys     int    `json:"keys"` // how many passkeys
	Perm     Own    `json:"perm"` // own permission settings; unset items follow the groups
	Email    string `json:"email"`
	FullName string `json:"fullName"`        // full name; may be written in Chinese
	Fixed    bool   `json:"fixed,omitempty"` // the username cannot be changed
}

var (
	// same as a system account: SSH and shared folders log in with this name, and system accounts cannot use Chinese and similar characters
	namePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,23}$`)
	nameRule    = "User names must be 2–24 characters, start with a letter, and use only letters, numbers, _ and -. Try another name"

	errLastAdmin = errors.New("At least one enabled admin is required")
	errNoUser    = errors.New("User not found. Refresh the page.")
)

func (s *Service) Users(ctx context.Context) ([]User, error) {
	list, err := s.store.list(ctx)
	for i := range list {
		list[i].Fixed = s.Locked != nil && s.Locked(list[i].Name)
	}
	return list, err
}

func CheckPassword(p string) error {
	if utf8.RuneCountInString(p) < minLength || len(p) > maxLength {
		return errors.New("Password must be at least 8 characters")
	}
	return nil
}

func (s *Service) CreateUser(ctx context.Context, name, fullName, role string, perm Own, password, email string) (int64, error) {
	if err := CheckPassword(password); err != nil {
		return 0, err
	}
	s.hashing.Lock()
	defer s.hashing.Unlock()
	if err := s.checkUser(ctx, User{Name: name, Role: role, On: true}); err != nil {
		return 0, err
	}
	salt := newSalt()
	return s.store.create(ctx, name, fullName, role, perm, salt, derive(password, salt), email)
}

// UpdateUser changes the name, role, permissions and whether enabled; after disabling, the user is logged out immediately, and permission changes take effect on the next request.
func (s *Service) UpdateUser(ctx context.Context, u User) error {
	s.hashing.Lock()
	defer s.hashing.Unlock()
	if err := s.checkUser(ctx, u); err != nil {
		return err
	}
	old := ""
	if all, err := s.store.list(ctx); err == nil {
		if i := slices.IndexFunc(all, func(x User) bool { return x.ID == u.ID }); i >= 0 {
			old = all[i].Name
		}
	}
	if err := s.store.update(ctx, u); err != nil {
		return err
	}
	// the avatar and interface settings are stored by name and follow a rename
	if old != "" && old != u.Name {
		if err := s.prefs.Rename(ctx, avatarKey(old), avatarKey(u.Name)); err != nil {
			slog.Warn("move avatar", "from", old, "to", u.Name, "err", err)
		}
		s.dropLinks()
		if err := s.prefs.Rename(ctx, uiKey(old), uiKey(u.Name)); err != nil {
			slog.Warn("move ui prefs", "from", old, "to", u.Name, "err", err)
		}
	}
	if !u.On {
		return s.signOut(ctx, u.ID, nil)
	}
	s.forget()
	return nil
}

// Forget makes the login cache reread permissions; call it after a group's permissions change.
func (s *Service) Forget() { s.forget() }

func (s *Service) DeleteUser(ctx context.Context, id int64) error {
	s.hashing.Lock()
	defer s.hashing.Unlock()
	if err := s.keepsAdmin(ctx, User{ID: id}); err != nil {
		return err
	}
	name := ""
	if all, err := s.store.list(ctx); err == nil {
		if i := slices.IndexFunc(all, func(x User) bool { return x.ID == id }); i >= 0 {
			name = all[i].Name
		}
	}
	if err := s.store.remove(ctx, id); err != nil {
		return err
	}
	// so that later users of this name don't inherit the old avatar
	if name != "" {
		_ = s.prefs.Delete(ctx, avatarKey(name))
		_ = s.prefs.Delete(ctx, uiKey(name))
		s.dropLinks()
	}
	s.forget()
	return nil
}

// SetPassword changes the password and logs this user out elsewhere; r is the current request, whose own login is kept.
// Unless people change their own while signed in, the passkeys go too: whoever knew the old password may have added one.
func (s *Service) SetPassword(r *http.Request, id int64, password string) error {
	if err := CheckPassword(password); err != nil {
		return err
	}
	if got, err := s.session(r); err != nil || got.id != id {
		if n, err := s.DropPasskeys(r.Context(), id); err != nil {
			return err
		} else if n > 0 {
			s.rec.Record(events.Info, "Accounts", fmt.Sprintf("Removed %d passkeys after the password was reset", n))
		}
	}
	s.hashing.Lock()
	defer s.hashing.Unlock()
	salt := newSalt()
	if err := s.store.setPassword(r.Context(), id, salt, derive(password, salt)); err != nil {
		return err
	}
	return s.signOut(r.Context(), id, r)
}

// Me returns the current logged-in username.
func (s *Service) Me(r *http.Request) string {
	name, _ := s.who(r)
	return name
}

func (s *Service) checkUser(ctx context.Context, u User) error {
	if u.Role != Admin && u.Role != Member {
		return errors.New("Invalid role")
	}
	all, err := s.store.list(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(x User) bool { return x.ID == u.ID })
	if u.ID != 0 && i < 0 {
		return errNoUser
	}
	if i >= 0 && all[i].Name != u.Name && s.Locked != nil && s.Locked(all[i].Name) {
		return errors.New("The administrator's username can't be changed")
	}
	// the first admin's name was never restricted; if it isn't being renamed, don't check
	if (i < 0 || all[i].Name != u.Name) && !namePattern.MatchString(u.Name) {
		return errors.New(nameRule)
	}
	if used, err := s.store.nameUsed(ctx, u.Name, u.ID); err != nil || used {
		if err == nil {
			err = errors.New("That user name is already taken")
		}
		return err
	}
	if u.ID == 0 {
		return nil
	}
	return s.keepsAdmin(ctx, u)
}

// keepsAdmin checks whether any admin who can log in remains after changing to next.
func (s *Service) keepsAdmin(ctx context.Context, next User) error {
	all, err := s.store.list(ctx)
	if err != nil {
		return err
	}
	if next.Role == Admin && next.On || slices.ContainsFunc(all, func(u User) bool { return u.ID != next.ID && u.Role == Admin && u.On }) {
		return nil
	}
	return errLastAdmin
}

func (s *Service) signOut(ctx context.Context, id int64, keep *http.Request) error {
	err := s.store.closeAll(ctx, id, sessionToken(keep))
	s.forget()
	return err
}

// SignOut logs a user out everywhere, keeping keep, this request's own; does nothing if there is no such user.
func (s *Service) SignOut(ctx context.Context, name string, keep *http.Request) error {
	all, err := s.store.list(ctx)
	if err != nil {
		return err
	}
	for _, u := range all {
		if u.Name == name {
			return s.signOut(ctx, u.ID, keep)
		}
	}
	return nil
}

// forget clears the login cache so everything is asked from the database again.
func (s *Service) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.cache)
}

func newSalt() []byte {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return salt
}

/* —— storage —— */

// lastID is the highest number given to an account so far, deleted ones included
func (s *Store) lastID(ctx context.Context) (id int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(pg_sequence_last_value(pg_get_serial_sequence('users', 'id')::regclass), 0)`).Scan(&id)
	return id, err
}

func (s *Store) list(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, role, enabled, last_at, last_from, totp IS NOT NULL, (SELECT count(*) FROM passkeys p WHERE p.user_id = users.id), perms, email, full_name FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		var at sql.NullTime
		if err := rows.Scan(&u.ID, &u.Name, &u.Role, &u.On, &at, &u.LastFrom, &u.Two, &u.Keys, jsonOf(&u.Perm), &u.Email, &u.FullName); err != nil {
			return nil, err
		}
		if at.Valid {
			u.LastAt = at.Time.UnixMilli()
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) nameUsed(ctx context.Context, name string, except int64) (used bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE lower(name) = lower($1) AND id <> $2)`, name, except).Scan(&used)
	return used, err
}

func (s *Store) update(ctx context.Context, u User) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET name = $2, role = $3, enabled = $4, perms = $5, email = $6, full_name = $7 WHERE id = $1`, u.ID, u.Name, u.Role, u.On, jsonOf(&u.Perm), u.Email, u.FullName)
	return err
}

func (s *Store) fullName(ctx context.Context, id int64) (v string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT full_name FROM users WHERE id = $1`, id).Scan(&v)
	return v, err
}

func (s *Store) setProfile(ctx context.Context, id int64, fullName, email string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET full_name = $2, email = $3 WHERE id = $1`, id, fullName, email)
	return err
}

func (s *Store) remove(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, id)
	return err
}

func (s *Store) setPassword(ctx context.Context, id int64, salt, hash []byte) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET salt = $2, hash = $3 WHERE id = $1`, id, salt, hash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNoUser
	}
	return nil
}

func (s *Store) seen(ctx context.Context, id int64, from string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET last_at = $2, last_from = $3 WHERE id = $1`, id, time.Now(), from)
	return err
}

func (s *Store) closeAll(ctx context.Context, id int64, except []byte) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token <> $2`, id, except)
	return err
}
