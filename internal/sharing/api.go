package sharing

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/shares"
	"yesnas/internal/storage"
)

type shareView struct {
	Share
	Path  string `json:"path"` // empty if the storage pool is not mounted
	Size  uint64 `json:"size"`
	Known bool   `json:"known"` // the size has been counted
	Gone  bool   `json:"gone"`  // the folder is gone
}

type userView struct {
	auth.User
	Ready bool `json:"ready"` // has a share password
	// system account name, used to log in with SSH; SSH cannot be used when it differs from the user name
	Account string `json:"account,omitempty"`
	Avatar  string `json:"avatar,omitempty"`
	SSHAt   int64  `json:"sshAt,omitempty"` // latest SSH login, milliseconds
	SSHFrom string `json:"sshFrom,omitempty"`
}

type view struct {
	Me      string        `json:"me"`
	Users   []userView    `json:"users"`
	Groups  []Group       `json:"groups"`
	Shares  []shareView   `json:"shares"`
	Manual  []shares.Old  `json:"manual"` // written by the user in smb.conf
	Volumes []Volume      `json:"volumes"`
	Service shares.Status `json:"service"`
	Setup   string        `json:"setup"`

	Options shares.Options `json:"options"`
	Update  string         `json:"update"` // update command when the component is too old to change settings
	Addr    string         `json:"addr"`   // LAN address, empty when there is no network
	Host    string         `json:"host"`
	Mdns    string         `json:"mdns"` // the .local name actually used on the LAN; with a same-named device it becomes name-2.local
}

func (s *Service) view(r *http.Request) (view, error) {
	ctx := r.Context()
	users, err := s.login.Users(ctx)
	if err != nil {
		return view{}, err
	}
	d := s.snapshot()
	v := view{Me: s.login.Me(r), Users: []userView{}, Groups: d.Groups, Shares: []shareView{}, Volumes: s.volumes(), Manual: []shares.Old{}, Options: d.Options, Addr: storage.LanAddr()}
	for i := range v.Volumes {
		if v.Volumes[i].Pool == shares.System {
			v.Volumes[i].Name = i18n.R(r, v.Volumes[i].Name)
		} else {
			v.Volumes[i].Name = storage.PoolName(i18n.Lang(r), v.Volumes[i].Name)
		}
	}
	v.Host, _ = os.Hostname()
	v.Mdns = mdns.get()
	if !storage.HelperReady(ctx) {
		v.Setup = storage.SetupCommand()
	} else if v.Service, err = helper(ctx, "status", shares.Request{}); err != nil {
		return v, err
	} else if !v.Service.Tunable {
		v.Update = storage.SetupCommand()
	}
	ssh := sshLogins(ctx, slices.Collect(maps.Values(v.Service.Accounts)))
	names := make([]string, len(users))
	for i, u := range users {
		names[i] = u.Name
	}
	avatars := s.login.AvatarLinks(ctx, names)
	for _, u := range users {
		acct := v.Service.Accounts[u.ID]
		v.Users = append(v.Users, userView{u, slices.Contains(v.Service.Ready, u.ID), acct, avatars[u.Name], ssh[acct].At, ssh[acct].From})
	}
	for _, x := range d.Shares {
		y := shareView{Share: x, Path: s.path(x)}
		s.state.RLock()
		y.Size, y.Known = s.sizes[x.ID]
		s.state.RUnlock()
		if y.Path != "" {
			_, err := os.Stat(y.Path)
			y.Gone = errors.Is(err, os.ErrNotExist)
		}
		v.Shares = append(v.Shares, y)
	}
	if b, err := os.ReadFile("/etc/samba/smb.conf"); err == nil {
		v.Manual = append(v.Manual, shares.Manual(string(b))...)
	}
	return v, nil
}

// change is a modifying operation: it returns the text written to the log.
type change func(ctx context.Context, r *http.Request) (string, error)

func (s *Service) handle(mux *http.ServeMux, pattern string, do change) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.remember(r)
		ctx := context.WithoutCancel(r.Context())
		before := s.summaries(ctx) // users whose permissions changed get an email
		msg, err := do(ctx, r)
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.notifyChanged(before, s.summaries(ctx), i18n.Lang(r))
		if msg != "" {
			s.rec.Record(events.Info, source, msg)
		}
		select {
		case s.wake <- struct{}{}:
		default:
		}
		s.reply(w, r)
	})
}

func (s *Service) reply(w http.ResponseWriter, r *http.Request) {
	v, err := s.view(r)
	if err != nil {
		httpx.Fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	httpx.Big(w, r, v)
}

// avatar serves an uploaded avatar image; the link carries a version, so it can be cached for long.
func (s *Service) avatar(w http.ResponseWriter, r *http.Request) {
	typ, img, ok := s.login.AvatarImage(r.Context(), r.PathValue("name"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = w.Write(img)
}

func read[T any](r *http.Request) (v T, err error) {
	if json.NewDecoder(r.Body).Decode(&v) != nil {
		err = errors.New("Invalid request")
	}
	return v, err
}

func userID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

type userForm struct {
	Name     string   `json:"name"`
	Role     string   `json:"role"`
	On       bool     `json:"on"`
	Groups   []string `json:"groups"`
	Password string   `json:"password"`
	Email    string   `json:"email"`
	FullName string   `json:"fullName"`
	// keep the original when not passed, e.g. when only enabling or disabling
	Perm *auth.Own `json:"perm"`
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/sharing", s.reply)
	mux.HandleFunc("GET /api/v1/sharing/avatar/{name}", s.avatar)
	mux.HandleFunc("GET /api/v1/shares/usage", s.usage)
	mux.HandleFunc("GET /api/v1/dirs", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.dirs(r.URL.Query().Get("path"), r.URL.Query().Get("ext"), r.URL.Query().Get("all") == "1")
		if err == nil && r.URL.Query().Get("path") != "" {
			err = auth.CheckPath(r.Context(), filepath.Clean(r.URL.Query().Get("path")), false)
		}
		if err != nil {
			httpx.Fail(w, http.StatusNotFound, "Couldn't open this folder")
			return
		}
		httpx.JSON(w, list)
	})
	mux.HandleFunc("POST /api/v1/dirs", func(w http.ResponseWriter, r *http.Request) {
		in, err := read[struct{ Path string }](r)
		if err == nil {
			err = auth.CheckPath(r.Context(), filepath.Dir(filepath.Clean(in.Path)), true)
		}
		if err == nil {
			err = s.mkdir(r.Context(), in.Path)
		}
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.rec.Record(events.Info, source, "Created folder "+filepath.Clean(in.Path))
		httpx.JSON(w, map[string]string{"path": filepath.Clean(in.Path)})
	})

	s.handle(mux, "POST /api/v1/shares", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[struct {
			Share
			Path string `json:"path"`
		}](r)
		if err != nil {
			return "", err
		}
		msg := "Edited shared folder %s"
		if in.ID == "" {
			msg = "Created shared folder %s"
		}
		return fmt.Sprintf(msg, in.Name), s.saveShare(ctx, in.Share, in.Path)
	})
	s.handle(mux, "DELETE /api/v1/shares/{id}", func(ctx context.Context, r *http.Request) (string, error) {
		d, name := s.snapshot(), ""
		d.Shares = slices.DeleteFunc(d.Shares, func(x Share) bool {
			if x.ID == r.PathValue("id") {
				name = x.Name
			}
			return x.ID == r.PathValue("id")
		})
		return fmt.Sprintf("Stopped sharing %s", name), s.apply(ctx, d)
	})
	s.handle(mux, "POST /api/v1/services/{name}", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[struct{ On bool }](r)
		if err != nil {
			return "", err
		}
		name, msg := r.PathValue("name"), "Turned off %s"
		if in.On {
			msg = "Turned on %s"
		}
		_, err = helper(ctx, "service", shares.Request{Service: name, On: in.On})
		return fmt.Sprintf(msg, name), err
	})

	s.handle(mux, "PUT /api/v1/services", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[shares.Options](r)
		if err != nil {
			return "", err
		}
		if st, err := helper(ctx, "status", shares.Request{}); err != nil {
			return "", err
		} else if !st.Tunable {
			return "", fmt.Errorf("The system helper needs an update: %s", storage.SetupCommand())
		}
		d := s.snapshot()
		in.Audit = d.Options.Audit // managed by ransomware protection
		d.Options = in
		return "Changed file service settings", s.apply(ctx, d)
	})

	s.handle(mux, "POST /api/v1/groups", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[struct {
			Group
			Perms map[string]string `json:"perms"`
		}](r)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Saved group %s", in.Name), s.saveGroup(ctx, in.Group, in.Perms)
	})
	s.handle(mux, "DELETE /api/v1/groups/{id}", func(ctx context.Context, r *http.Request) (string, error) {
		d := s.snapshot()
		name := r.PathValue("id")
		for _, g := range d.Groups {
			if g.ID == name {
				name = g.Name
			}
		}
		d.Groups = slices.DeleteFunc(d.Groups, func(g Group) bool { return g.ID == r.PathValue("id") })
		return "Deleted group " + name, s.apply(ctx, d)
	})

	s.handle(mux, "POST /api/v1/users", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[userForm](r)
		if err != nil {
			return "", err
		}
		if err := shares.NameFree(strings.TrimSpace(in.Name), 0); err != nil {
			return "", err
		}
		if err := checkEmail(in.Email); err != nil {
			return "", err
		}
		// first confirm the component works, so it does not fail halfway through creating
		if _, err := helper(ctx, "status", shares.Request{}); err != nil {
			return "", err
		}
		id, err := s.login.CreateUser(ctx, strings.TrimSpace(in.Name), fullName(in.FullName), in.Role, cmp.Or(in.Perm, &auth.Own{}).Clean(), in.Password, strings.TrimSpace(in.Email))
		if err != nil {
			return "", err
		}
		d := s.snapshot()
		d.setGroups(id, in.Groups)
		if err = s.apply(ctx, d); err == nil {
			_, err = helper(ctx, "password", shares.Request{User: id, Password: in.Password})
		}
		if err != nil {
			_ = s.login.DeleteUser(ctx, id)
			_ = s.apply(ctx, s.snapshot())
			return "", err
		}
		return fmt.Sprintf("Added user %s", in.Name), nil
	})
	s.handle(mux, "PUT /api/v1/users/{id}", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[userForm](r)
		if err != nil {
			return "", err
		}
		if _, err := helper(ctx, "status", shares.Request{}); err != nil {
			return "", err
		}
		users, err := s.login.Users(ctx)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(users, func(u auth.User) bool { return u.ID == userID(r) })
		if i < 0 {
			return "", errors.New("User not found. Refresh the page.")
		}
		// check only when the name changed; the original name keeps working as before
		if name := strings.TrimSpace(in.Name); !strings.EqualFold(name, users[i].Name) {
			if err := shares.NameFree(name, userID(r)); err != nil {
				return "", err
			}
		}
		if err := checkEmail(in.Email); err != nil {
			return "", err
		}
		perm := in.Perm
		if perm == nil {
			perm = &users[i].Perm
		}
		if err := s.login.UpdateUser(ctx, auth.User{ID: userID(r), Name: strings.TrimSpace(in.Name), Role: in.Role, On: in.On, Perm: perm.Clean(), Email: strings.TrimSpace(in.Email), FullName: fullName(in.FullName)}); err != nil {
			return "", err
		}
		d := s.snapshot()
		if in.Groups != nil {
			d.setGroups(userID(r), in.Groups)
		}
		return fmt.Sprintf("Edited user %s", in.Name), s.apply(ctx, d)
	})
	// send the new account's activation details to their email; the password is used only in this request and not saved
	mux.HandleFunc("POST /api/v1/users/{id}/welcome", func(w http.ResponseWriter, r *http.Request) {
		in, err := read[struct {
			Password string `json:"password"`
			URL      string `json:"url"`
		}](r)
		if err == nil && s.Mail == nil {
			err = errors.New("Email isn't set up yet")
		}
		var u auth.User
		if err == nil {
			users, e := s.login.Users(r.Context())
			i := slices.IndexFunc(users, func(x auth.User) bool { return x.ID == userID(r) })
			switch {
			case e != nil:
				err = e
			case i < 0:
				err = errors.New("User not found. Refresh the page.")
			case users[i].Email == "":
				err = errors.New("This user doesn't have an email address")
			default:
				u = users[i]
			}
		}
		if err == nil {
			users, _ := s.login.Users(r.Context())
			subject, html, text := s.accountMail(s.langFor(r.Context(), u, i18n.Lang(r)), users, u, mailNew, in.Password, in.URL)
			err = s.Mail(r.Context(), u.Email, subject, html, text, map[string][]byte{"logo": logo})
		}
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.rec.Record(events.Info, source, fmt.Sprintf("Sent account details to %s's email", u.Name))
		// the web page treats an empty reply as a failure, so return an object
		httpx.JSON(w, map[string]bool{"ok": true})
	})
	s.handle(mux, "POST /api/v1/users/{id}/password", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[userForm](r)
		if err == nil {
			err = auth.CheckPassword(in.Password)
		}
		if err == nil {
			err = s.apply(ctx, s.snapshot()) // there may be no system account yet
		}
		if err == nil { // change the share password first: if it fails the web password stays unchanged too, so both stay the same
			_, err = helper(ctx, "password", shares.Request{User: userID(r), Password: in.Password})
		}
		if err != nil {
			return "", err
		}
		if err := s.login.SetPassword(r, userID(r), in.Password); err != nil {
			return "", err
		}
		go s.sendAccount(userID(r), mailReset, in.Password, i18n.Lang(r))
		return fmt.Sprintf("Reset %s's password", in.Name), nil
	})
	s.handle(mux, "POST /api/v1/users/{id}/two-off", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[userForm](r)
		if err != nil {
			return "", err
		}
		if in.Name == s.login.Me(r) {
			return "", errors.New("To turn off your own, go to Access & security")
		}
		return fmt.Sprintf("Turned off two-factor authentication for %s", in.Name), s.login.DropTwo(ctx, userID(r))
	})
	s.handle(mux, "POST /api/v1/users/{id}/passkeys-off", func(ctx context.Context, r *http.Request) (string, error) {
		in, err := read[userForm](r)
		if err != nil {
			return "", err
		}
		_, err = s.login.DropPasskeys(ctx, userID(r))
		return fmt.Sprintf("Removed passkeys for %s", in.Name), err
	})
	s.handle(mux, "DELETE /api/v1/users/{id}", func(ctx context.Context, r *http.Request) (string, error) {
		if _, err := helper(ctx, "status", shares.Request{}); err != nil {
			return "", err
		}
		users, err := s.login.Users(ctx)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(users, func(u auth.User) bool { return u.ID == userID(r) })
		if i < 0 {
			return "", nil
		}
		if users[i].Name == s.login.Me(r) {
			return "", errors.New("You can't delete yourself")
		}
		if err := s.login.DeleteUser(ctx, users[i].ID); err != nil {
			return "", err
		}
		return fmt.Sprintf("Deleted user %s", users[i].Name), s.apply(ctx, s.snapshot())
	})
}

func (s *Service) mkdir(ctx context.Context, path string) error {
	v, dir, err := s.browse(path)
	if err != nil {
		return err
	}
	if v.Kind != "" {
		root, err := os.OpenRoot(v.Path)
		if err != nil {
			return err
		}
		defer root.Close()
		if err := root.Mkdir(dir, 0o775); err != nil {
			return errors.New("The server doesn't allow creating folders here")
		}
		return nil
	}
	_, err = helper(ctx, "mkdir", shares.Request{Pool: v.Pool, Dir: dir})
	return err
}

// mdnsName is the name Avahi actually uses; it renames itself on a clash with a same-named device. The output is s "yesnas-2.local"
// mdns is the .local name Avahi actually uses, asked at most once a minute
var mdns = cached[string]{every: time.Minute, load: func() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "busctl", "call", "org.freedesktop.Avahi", "/", "org.freedesktop.Avahi.Server", "GetHostNameFqdn").Output()
	return strings.Trim(strings.TrimPrefix(strings.TrimSpace(string(out)), "s "), `"`)
}}

// cached holds a value that is slow to get, renewed after every; callers at the same time share one load.
type cached[T any] struct {
	every time.Duration
	load  func() T
	mu    sync.Mutex
	at    time.Time
	v     T
}

func (c *cached[T]) get() T {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) > c.every {
		c.v, c.at = c.load(), time.Now()
	}
	return c.v
}

// fullName trims leading and trailing whitespace, at most 32 characters
func fullName(v string) string {
	r := []rune(strings.TrimSpace(v))
	return string(r[:min(len(r), 32)])
}

func checkEmail(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	if a, err := mail.ParseAddress(v); err != nil || a.Address != v {
		return errors.New("Invalid email address")
	}
	return nil
}
