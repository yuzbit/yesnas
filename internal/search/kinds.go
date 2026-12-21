package search

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"yesnas/internal/auth"
	"yesnas/internal/files"
	"yesnas/internal/httpx"
)

// Amount is how many files of a kind there are and how much they take.
type Amount struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// kept is one recorded file; root is where the local storage it is on is mounted.
type kept struct {
	path, root, kind string
	size, mtime      int64
}

// local goes through the recorded files on local storage that the current user can see. kind empty means all kinds.
func (s *Service) local(ctx context.Context, kind string, each func(kept)) error {
	places := slices.DeleteFunc(s.places(), func(p files.Place) bool { return p.Kind == "home" })
	slices.SortFunc(places, func(a, b files.Place) int { return cmp.Compare(len(b.Path), len(a.Path)) })
	q, args := `SELECT path, size, mtime FROM search WHERE NOT dir`, []any{}
	if kind != "" {
		q, args = q+` AND name ~ $1`, []any{files.KindPattern(kind)}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	_, all := auth.Folders(ctx)
	seen := map[string]string{} // folder → the storage it is on; empty when it is not local or may not be seen
	for rows.Next() {
		var f kept
		if err := rows.Scan(&f.path, &f.size, &f.mtime); err != nil {
			return err
		}
		dir := filepath.Dir(f.path)
		root, ok := seen[dir]
		if !ok {
			i := slices.IndexFunc(places, func(p files.Place) bool {
				return strings.HasPrefix(dir+"/", strings.TrimSuffix(p.Path, "/")+"/")
			})
			if i >= 0 && !remote(places[i]) && (all || auth.CheckPath(ctx, dir, false) == nil) {
				root = places[i].Root
			}
			seen[dir] = root
		}
		if f.root, f.kind = root, files.Kind(filepath.Base(f.path), f.size); root != "" && (kind == "" || kind == f.kind) {
			each(f)
		}
	}
	return rows.Err()
}

// kinds is how much each kind of file takes on each local storage: mount path → kind → amount. Hidden files and backups are not among them.
func (s *Service) kinds(w http.ResponseWriter, r *http.Request) {
	out := map[string]map[string]*Amount{}
	err := s.local(r.Context(), "", func(f kept) {
		m := out[f.root]
		if m == nil {
			m = map[string]*Amount{}
			out[f.root] = m
		}
		if f.kind == "" {
			return
		}
		if m[f.kind] == nil {
			m[f.kind] = &Amount{}
		}
		m[f.kind].Files++
		m[f.kind].Bytes += f.size
	})
	if err != nil {
		failed(w, r, err)
		return
	}
	httpx.JSON(w, out)
}

// Found is one file in the list of a kind.
type Found struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

// Format is a file extension and how many files have it.
type Format struct {
	Ext   string `json:"ext"`
	Files int    `json:"files"`
}

const perPage = 20

// listed is one page of the files of a kind on local storage, with how many match and how much they take.
func (s *Service) listed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, roots, exts := q.Get("kind"), q["root"], q["ext"]
	if files.KindPattern(kind) == "" {
		httpx.Fail(w, http.StatusBadRequest, "Unknown file type")
		return
	}
	num := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }
	least, since, until := num("min"), num("since"), num("until")
	formats, match, total := map[string]int{}, []kept{}, int64(0)
	err := s.local(r.Context(), kind, func(f kept) {
		if len(roots) > 0 && !slices.Contains(roots, f.root) {
			return
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(f.path), "."))
		formats[ext]++
		if len(exts) > 0 && !slices.Contains(exts, ext) || f.size < least || f.mtime < since || until > 0 && f.mtime >= until {
			return
		}
		match, total = append(match, f), total+f.size
	})
	if err != nil {
		failed(w, r, err)
		return
	}
	turn := 1
	if q.Get("desc") != "" {
		turn = -1
	}
	slices.SortFunc(match, func(a, b kept) int {
		n := 0
		switch q.Get("sort") {
		case "name":
			n = cmp.Compare(strings.ToLower(filepath.Base(a.path)), strings.ToLower(filepath.Base(b.path)))
		case "date":
			n = cmp.Compare(a.mtime, b.mtime)
		default:
			n = cmp.Compare(a.size, b.size)
		}
		return cmp.Or(n*turn, cmp.Compare(a.path, b.path))
	})
	from := min(max(int(num("page")), 0)*perPage, len(match))
	items := []Found{}
	for _, f := range match[from:min(from+perPage, len(match))] {
		if _, err := os.Lstat(f.path); err == nil { // the rest was just deleted or moved
			items = append(items, Found{f.path, filepath.Base(f.path), f.size, f.mtime})
		}
	}
	types := []Format{}
	for e, n := range formats {
		types = append(types, Format{e, n})
	}
	slices.SortFunc(types, func(a, b Format) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(a.Ext, b.Ext))
	})
	httpx.JSON(w, map[string]any{"total": len(match), "bytes": total, "per": perPage, "formats": types, "items": items})
}

func failed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() == nil {
		slog.Warn("search kinds", "err", err)
	}
	httpx.Fail(w, http.StatusInternalServerError, "Couldn't load files")
}
