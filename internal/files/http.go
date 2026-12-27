package files

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/steady"
	"yesnas/internal/storage"
	"yesnas/internal/sys"
)

func itoa(n int) string { return strconv.Itoa(n) }

const base = "/api/v1/files"

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		dir, err := absolute(r.URL.Query().Get("path"))
		if err != nil {
			httpx.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.check(r.Context(), dir, false); err != nil {
			httpx.Fail(w, http.StatusForbidden, err.Error())
			return
		}
		done, err := bigTurn(r.Context(), dir)
		if err != nil {
			return // the page went away while waiting
		}
		defer done()
		space := make(chan uint64, 1) // a cloud drive's free space also has to be asked of the other side; ask at the same time
		go func() { space <- free(dir) }()
		list, err := s.list(r.Context(), dir, r.URL.Query().Get("hidden") == "1")
		if err != nil {
			httpx.Fail(w, http.StatusNotFound, err.Error())
			return
		}
		list = s.seen(r.Context(), list) // the level of a storage pool that holds personal folders; others' are not visible
		httpx.Big(w, r, map[string]any{"path": dir, "entries": list, "write": writable(dir) && auth.CheckPath(r.Context(), dir, true) == nil, "free": <-space})
	})
	// home page: the storages, and a few lists across folders
	mux.HandleFunc("GET "+base+"/home", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		s.mu.Lock()
		starred, recent := []string{}, []string{}
		for _, x := range s.doc.Stars {
			if mine(ctx, x.User) {
				starred = append(starred, x.Path)
			}
		}
		for _, u := range s.doc.Recent {
			if mine(ctx, u.User) {
				recent = append(recent, u.Path)
			}
		}
		s.mu.Unlock()
		shared := []string{}
		for _, p := range s.shares.Shared() {
			shared = append(shared, p.Path)
		}
		places := s.places()
		for i := range places {
			// names like home directory, system drive and snapshots are chosen by the program and translated by language; those of storage pools and network storage are chosen by the user
			// the system drive comes from sharing without a kind; its root is / (Root isn't sent to the page)
			if k := places[i].Kind; k == "home" || k == "system" || k == "snap" || places[i].Root == "/" {
				places[i].Name = i18n.R(r, places[i].Name)
			} else { // a pool the system named, such as the one made at install, reads the same as in Storage
				places[i].Name = storage.PoolName(i18n.Lang(r), places[i].Name)
			}
		}
		own := ""
		if !auth.SharesOnly(ctx) { // they have no personal folder
			own = s.ensureMine(ctx, i18n.Lang(r))
		}
		if folders, all := auth.Folders(ctx); !all {
			// a whole drive uses the drive's name (Storage pool 1), while folders inside use their own names
			known := places
			name := func(path string) string {
				for _, p := range known {
					if p.Path == path {
						return p.Name
					}
				}
				return filepath.Base(path)
			}
			places = []Place{}
			here := soon(folders, func(f auth.Folder) (Place, error) {
				st, err := os.Stat(f.Path)
				if err == nil && !st.IsDir() {
					err = fs.ErrNotExist
				}
				if err != nil {
					return Place{}, err
				}
				return Place{Name: name(f.Path), Path: f.Path, Free: free(f.Path), Kind: "folder"}, nil
			})
			for _, f := range here {
				// your own personal folder is in "My files" and shared ones are in "Shared folders"; no repeat here
				if f.Path == own || slices.Contains(shared, f.Path) || slices.ContainsFunc(places, func(p Place) bool { return p.Path == f.Path }) {
					continue
				}
				places = append(places, f)
			}
		}
		httpx.Big(w, r, map[string]any{"mine": own, "size": total(own), "places": places, "shared": s.seen(ctx, s.pick(ctx, shared)), "starred": s.seen(ctx, s.pick(ctx, starred)), "recent": s.seen(ctx, s.pick(ctx, recent)), "trash": s.seen(ctx, s.trash(ctx))})
	})
	mux.HandleFunc("POST "+base+"/{action}", func(w http.ResponseWriter, r *http.Request) {
		s.change(w, r)
		s.Changed()
	})
	s.up.routes(mux)
	s.personalRoutes(mux)
	mux.HandleFunc("GET "+base+"/raw", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		paths := q["path"]
		for i := range paths {
			p, err := absolute(paths[i])
			if err != nil {
				httpx.Fail(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := s.check(r.Context(), p, false); err != nil {
				httpx.Fail(w, http.StatusForbidden, err.Error())
				return
			}
			paths[i] = p
		}
		if len(paths) == 0 {
			httpx.Fail(w, http.StatusBadRequest, "No files selected")
			return
		}
		if len(paths) == 1 && r.Header.Get("Range") == "" {
			s.touch(r.Context(), paths[0])
		}
		send(w, r, paths, !q.Has("view"), s.skipper(r.Context()))
	})
	mux.HandleFunc("GET "+base+"/thumb", s.thumb)
	mux.HandleFunc("GET "+base+"/length", s.length)
	mux.HandleFunc("GET "+base+"/play", s.play)
	mux.HandleFunc("GET "+base+"/stream", s.stream)
	mux.HandleFunc("GET "+base+"/subtitle", s.subtitle)
	mux.HandleFunc("GET "+base+"/text", func(w http.ResponseWriter, r *http.Request) {
		s.read(func(p string) (any, error) {
			t, err := readText(p)
			// text opened by someone who can only view cannot be edited
			t.Write = t.Write && s.check(r.Context(), p, true) == nil
			return t, err
		})(w, r)
	})
	mux.HandleFunc("GET "+base+"/office", s.read(func(p string) (any, error) {
		blocks, more, err := readOffice(p)
		return map[string]any{"blocks": blocks, "more": more}, err
	}))
	// total size of all files in the folder; stop when the web page leaves or cancels
	mux.HandleFunc("GET "+base+"/size", func(w http.ResponseWriter, r *http.Request) {
		p, err := absolute(r.URL.Query().Get("path"))
		if err != nil {
			httpx.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.check(r.Context(), p, false); err != nil {
			httpx.Fail(w, http.StatusForbidden, err.Error())
			return
		}
		size, files, err := dirSize(r.Context(), p, s.skipper(r.Context()))
		if err != nil {
			httpx.Fail(w, http.StatusConflict, i18n.R(r, "Couldn't finish calculating the size. Try again"))
			return
		}
		httpx.JSON(w, map[string]any{"size": size, "files": files})
	})
	// share link, no login needed; checked again each time as the person who made it
	mux.HandleFunc("GET /s/{token}", func(w http.ResponseWriter, r *http.Request) {
		l, ok := s.linked(r.PathValue("token"))
		var skip func(string) bool
		var err error
		if ok {
			skip, err = s.holder(r.Context(), l)
		}
		if !ok || err != nil || !intact(l) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, i18n.R(r, "This link has expired"))
			return
		}
		send(w, r, []string{l.Path}, true, skip)
	})
}

// read is the endpoint for reading a file's content.
func (s *Service) read(get func(path string) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := absolute(r.URL.Query().Get("path"))
		if err != nil {
			httpx.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.check(r.Context(), p, false); err != nil {
			httpx.Fail(w, http.StatusForbidden, err.Error())
			return
		}
		out, err := get(p)
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.touch(r.Context(), p)
		w.Header().Set("Cache-Control", "no-store")
		httpx.Big(w, r, out)
	}
}

func (s *Service) change(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Path  string
		URL   string
		To    string
		Note  string
		Name  string
		Paths []string
		IDs   []string
		On    bool
		// save text
		Text, Code string
		Modified   int64
		Token      string // the share link to stop
		Password   string // of an archive
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&b)
	action := r.PathValue("action")
	if b.Path != "" && err == nil {
		b.Path, err = absolute(b.Path)
	} else if err == nil && slices.Contains([]string{"mkdir", "blank", "rename", "link", "copy", "move", "save", "mail", "extract"}, action) {
		err = errors.New("Missing path")
	}
	for i := range b.Paths {
		if err == nil {
			b.Paths[i], err = absolute(b.Paths[i])
		}
	}
	if err == nil {
		err = s.allowed(r.Context(), action, b.Path, b.Paths, b.IDs)
	}
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	out := map[string]any{}
	switch ctx := r.Context(); action {
	case "mkdir":
		if out["path"], err = s.mkdir(b.Path, b.Name); err == nil {
			s.rec.Record(events.Info, source, "Created folder "+filepath.Join(b.Path, b.Name))
		}
	case "blank":
		if out["path"], err = s.blank(ctx, b.Path, b.Name); err == nil {
			s.rec.Record(events.Info, source, "Created file "+filepath.Join(b.Path, b.Name))
		}
	case "copy", "move":
		out["later"], err = s.paste(ctx, b.Paths, b.Path, action == "move")
		var left *leftOut
		if errors.As(err, &left) { // the rest arrived: not a failure, but the page says what didn't
			out["left"], err = left.names, nil
		}
		if err == nil {
			verb := "Copied %d items to %s"
			if action == "move" {
				verb = "Moved %d items to %s"
			}
			s.rec.Record(events.Info, source, fmt.Sprintf(verb, len(b.Paths), b.Path))
		}
	case "extract":
		out["later"], out["path"], err = s.extract(b.Path, b.Password)
		if errors.Is(err, errLocked) || errors.Is(err, errWrongKey) { // let the web page ask for it
			out["locked"], out["wrong"], err = true, errors.Is(err, errWrongKey), nil
		}
	case "save":
		out["modified"], err = saveText(b.Path, b.Text, b.Code, b.Modified)
		if errors.Is(err, errChanged) { // let the web page ask whether to overwrite
			out["changed"], err = true, nil
		} else if err == nil {
			s.rec.Record(events.Info, source, "Edited "+b.Path)
		}
		if st, e := os.Stat(b.Path); e == nil {
			out["size"] = st.Size()
		}
	case "rename":
		if out["path"], err = s.rename(ctx, b.Path, b.Name); err == nil {
			s.rec.Record(events.Info, source, fmt.Sprintf("Renamed %s to %s", b.Path, b.Name))
		}
	case "trash":
		got := make(chan []string, 1)
		out["later"], err = s.slowly(fmt.Sprintf("Move %d items to Trash", len(b.Paths)), func() error {
			ids, err := s.remove(ctx, b.Paths)
			if len(ids) > 0 {
				s.rec.Record(events.Info, source, fmt.Sprintf("Moved %d items to Trash", len(ids)))
			}
			got <- ids
			return err
		})
		if out["later"] == false {
			out["ids"] = <-got
		}
	case "restore":
		out["later"], err = s.slowly(fmt.Sprintf("Restore %d items from Trash", len(b.IDs)), func() error {
			n, err := s.restore(ctx, b.IDs)
			if n > 0 {
				s.rec.Record(events.Info, source, fmt.Sprintf("Restored %d items from Trash", n))
			}
			return err
		})
	case "purge":
		out["later"], err = s.slowly(fmt.Sprintf("Permanently delete %d items", len(b.IDs)), func() error {
			n, err := s.purge(ctx, b.IDs)
			if n > 0 {
				s.rec.Record(events.Warn, source, fmt.Sprintf("Permanently deleted %d items", n))
			}
			return err
		})
	case "star":
		s.star(ctx, b.Paths, b.On)
	case "mail":
		if err = s.Mail(ctx, b.Path, b.To, b.Note); err == nil {
			s.rec.Record(events.Info, source, fmt.Sprintf("Emailed %s", filepath.Base(b.Path)))
		}
	case "link":
		out["token"], err = s.share(ctx, b.Path)
	case "unlink":
		out["stopped"], err = s.unshare(ctx, b.Token, b.Path)
	default:
		httpx.Fail(w, http.StatusNotFound, "Unknown action")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	httpx.JSON(w, out)
}

// send sends a file; a folder or several files are packed into a ZIP, leaving out folders skip says yes to.
func send(w http.ResponseWriter, r *http.Request, paths []string, download bool, skip func(string) bool) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-cache")
	st, err := os.Stat(paths[0])
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, plain(err).Error())
		return
	}
	if len(paths) > 1 || st.IsDir() {
		name := filepath.Base(paths[0])
		if len(paths) > 1 {
			name = i18n.R(r, "Files") + "-" + sys.Now().Format("0102-1504")
		}
		h.Set("Content-Type", "application/zip")
		h.Set("Content-Disposition", disposition(name+".zip"))
		if r.Method == http.MethodHead {
			return
		}
		if err := pack(w, paths, skip); err != nil && r.Context().Err() == nil {
			slog.Warn("zip", "err", err)
			panic(http.ErrAbortHandler) // let the browser know the download is incomplete
		}
		return
	}
	if !st.Mode().IsRegular() { // opening a pipe or device would hang
		httpx.Fail(w, http.StatusConflict, "This type of file can't be downloaded")
		return
	}
	f, err := steady.Open(paths[0])
	if err != nil {
		httpx.Fail(w, http.StatusForbidden, plain(err).Error())
		return
	}
	defer f.Close()
	kind := mime.TypeByExtension(strings.ToLower(filepath.Ext(st.Name())))
	if kind == "" {
		kind = "application/octet-stream"
	}
	// user files may contain scripts and must not be opened under this site's identity: only images, audio/video and PDF can be viewed directly
	top, _, _ := strings.Cut(kind, "/")
	safe := (top == "image" || top == "video" || top == "audio") && !strings.Contains(kind, "svg") || strings.HasPrefix(kind, "application/pdf")
	if download || !safe {
		h.Set("Content-Disposition", disposition(filepath.Base(paths[0])))
	}
	if strings.HasPrefix(kind, "application/pdf") {
		h.Set("X-Frame-Options", "SAMEORIGIN") // shown in the file preview
	}
	if !safe {
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	h.Set("Content-Type", kind)
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func disposition(name string) string {
	return "attachment; filename*=UTF-8''" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

// pack sends while reading. Photos and videos are already compressed, so they are stored without compression; links are not followed.
// Folders skip says yes to are left out, such as others' personal folders.
func pack(w io.Writer, paths []string, skip func(string) bool) error {
	z := zip.NewWriter(w)
	seen := map[string]bool{}
	for _, top := range paths {
		name := filepath.Base(top)
		for i := 2; seen[name]; i++ {
			name = filepath.Base(top) + " " + itoa(i)
		}
		seen[name] = true
		if real, err := filepath.EvalSymlinks(top); err == nil {
			top = real
		}
		err := filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir // folder without permission
				}
				return nil
			}
			if d.Name() == trashName || d.IsDir() && p != top && skip != nil && skip(p) {
				return fs.SkipDir
			}
			info, err := d.Info()
			if err != nil || !d.IsDir() && !info.Mode().IsRegular() {
				return nil
			}
			head, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(top, p)
			head.Name = filepath.ToSlash(filepath.Join(name, rel))
			if d.IsDir() {
				head.Name += "/"
				_, err = z.CreateHeader(head)
				return err
			}
			f, err := steady.Open(p)
			if err != nil {
				return nil
			}
			defer f.Close()
			to, err := z.CreateHeader(head)
			if err == nil {
				_, err = io.Copy(to, f)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return z.Close()
}

// seen removes what the current user has no permission to see, including others' personal folders inside snapshots.
func (s *Service) seen(ctx context.Context, list []Entry) []Entry {
	skip := s.skipper(ctx)
	return slices.DeleteFunc(list, func(e Entry) bool { return auth.CheckPath(ctx, e.Path, false) != nil || skip != nil && skip(e.Path) })
}

// allowed checks whether the current user may do this operation on these paths: favorites, share links and sending email only need view access, copying needs view access to the source and write access to the target, and everything else needs write access.
func (s *Service) allowed(ctx context.Context, action, path string, paths, ids []string) error {
	read := action == "star" || action == "link" || action == "unlink" || action == "mail"
	for _, p := range paths {
		if err := s.check(ctx, p, !read && action != "copy"); err != nil {
			return err
		}
	}
	if path != "" {
		if err := s.check(ctx, path, !read); err != nil {
			return err
		}
		if action == "extract" { // a link must not get past the rules
			for _, p := range []string{path, filepath.Dir(path)} {
				if real, err := filepath.EvalSymlinks(p); err != nil {
					return plain(err)
				} else if err := s.check(ctx, real, p != path); err != nil {
					return err
				}
			}
			if err := s.check(ctx, filepath.Dir(path), true); err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	trash := slices.Clone(s.doc.Trash)
	s.mu.Unlock()
	for _, id := range ids {
		if i := slices.IndexFunc(trash, func(t trashed) bool { return t.ID == id }); i >= 0 {
			// members can only restore or delete what they deleted themselves
			if !auth.IsAdmin(ctx) && trash[i].By != auth.Name(ctx) {
				return errors.New("You didn't delete this item, so you don't have permission")
			}
			if err := s.check(ctx, trash[i].From, true); err != nil {
				return err
			}
		}
	}
	return nil
}
