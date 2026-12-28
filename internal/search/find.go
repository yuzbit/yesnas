package search

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lib/pq"

	"yesnas/internal/auth"
	"yesnas/internal/httpx"
)

const (
	base = "/api/v1/search"
	most = 30
)

type Hit struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Text     string `json:"text,omitempty"` // the matched text with its context
	Paper    *Paper `json:"paper,omitempty"`
}

var escape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// find searches by name and by the text in files. Every word must match.
func (s *Service) find(w http.ResponseWriter, r *http.Request) {
	words := strings.Fields(strings.ToLower(r.URL.Query().Get("q")))
	out := map[string][]Hit{"names": {}, "texts": {}}
	if len(words) == 0 || len(words) > 8 {
		httpx.JSON(w, out)
		return
	}
	like, whole := patterns(words)
	wild := slices.ContainsFunc(words, hasWild)
	roots, home, far := s.roots()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	// at least one word in the name, the rest may be in parent folders; exact matches first; the home directory mostly holds program files, so it goes last
	names, err := s.query(ctx, `SELECT path, dir, size, mtime, '' FROM search
		WHERE name LIKE ANY($1) AND lower(path) LIKE ALL($6) AND EXISTS (SELECT FROM unnest($2::text[]) r WHERE starts_with(path, r))
		ORDER BY starts_with(path, $3), CASE WHEN name = $4 OR starts_with(name, $4 || '.') THEN 0 WHEN starts_with(name, $4) THEN 1 ELSE 2 END, dir DESC, mtime DESC LIMIT $5`,
		pq.Array(like), pq.Array(roots), home, strings.Join(words, " "), most*2, pq.Array(whole))
	if err == nil {
		out["names"] = exist(names, far)
		if want := hear(r.URL.Query().Get("q"), time.Now()); want != nil {
			var more []Hit
			more, err = s.wished(ctx, want, roots, home)
			// the remaining words may just be phrasing and not in the file name: search again by type and time only
			if err == nil && len(more) == 0 && len(want.rest) > 0 && (want.ext != "" || !want.from.IsZero()) {
				loose := *want
				loose.rest = nil
				more, err = s.wished(ctx, &loose, roots, home)
			}
			for _, h := range exist(more, far) {
				if len(out["names"]) < most && !slices.ContainsFunc(out["names"], func(o Hit) bool { return o.Path == h.Path }) {
					out["names"] = append(out["names"], h)
				}
			}
		}
	}
	if err == nil {
		texts := []Hit{}
		if !wild {
			texts, err = s.query(ctx, `SELECT path, dir, size, mtime, body FROM search
			WHERE norm <> '' AND norm LIKE ALL($1) AND EXISTS (SELECT FROM unnest($2::text[]) r WHERE starts_with(path, r))
			ORDER BY starts_with(path, $3), mtime DESC LIMIT $4`, pq.Array(like), pq.Array(roots), home, most*2)
			texts = exist(texts, far)
		}
		for i := range texts {
			texts[i].Text = excerpt(texts[i].Text, words)
		}
		out["texts"] = texts
		for k, list := range out {
			out[k] = slices.DeleteFunc(list, func(h Hit) bool { return auth.CheckPath(r.Context(), h.Path, false) != nil })
		}
		s.brief(ctx, each(out["names"]), each(out["texts"]))
	}
	if err != nil {
		if r.Context().Err() == nil {
			slog.Warn("search", "err", err)
		}
		httpx.Fail(w, http.StatusInternalServerError, "Search failed")
		return
	}
	httpx.JSON(w, out)
}

func each(list []Hit) (out []*Hit) {
	for i := range list {
		out = append(out, &list[i])
	}
	return
}

// wished finds the kind of file described in a sentence. For images and any type, the home directory mostly holds program files, so it goes last.
func (s *Service) wished(ctx context.Context, w *wish, roots []string, home string) ([]Hit, error) {
	_, like := patterns(w.rest)
	order := "mtime DESC"
	if w.big {
		order = "size DESC"
	}
	if w.look || w.ext == "" {
		order = "starts_with(path, $7), " + order
	}
	least := w.min
	if w.look {
		least = max(least, minPic)
	}
	return s.query(ctx, `SELECT path, dir, size, mtime, '' FROM search
		WHERE NOT dir AND ($1 = '' OR name ~ $1) AND mtime >= $2::bigint AND ($3::bigint = 0 OR mtime < $3) AND size >= $4::bigint AND lower(path) LIKE ALL($5::text[])
		AND EXISTS (SELECT FROM unnest($6::text[]) r WHERE starts_with(path, r)) AND $7::text IS NOT NULL ORDER BY `+order+` LIMIT $8`,
		w.ext, milli(w.from), milli(w.to), least, pq.Array(append([]string{}, like...)), pq.Array(roots), home, most*2)
}

func hasWild(x string) bool { return strings.ContainsAny(x, "*?") }

// patterns are how each word is matched against names and whole paths. A word with * or ? must match the name from start to end, e.g. *.img.
func patterns(words []string) (name, path []string) {
	for _, x := range words {
		p := escape.Replace(x)
		if hasWild(x) {
			p = strings.NewReplacer("*", "%", "?", "_").Replace(p)
			name, path = append(name, p), append(path, "%/"+p)
		} else {
			name, path = append(name, "%"+p+"%"), append(path, "%"+p+"%")
		}
	}
	return
}

func (s *Service) roots() (roots []string, home string, far []string) {
	for _, p := range s.places() {
		roots = append(roots, p.Path+"/")
		if p.Kind == "home" {
			home = p.Path + "/"
		}
		if remote(p) {
			far = append(far, p.Path+"/")
		}
	}
	return
}

func (s *Service) query(ctx context.Context, q string, args ...any) ([]Hit, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hit{}
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.Path, &h.Dir, &h.Size, &h.Modified, &h.Text); err != nil {
			return nil, err
		}
		h.Name = h.Path[strings.LastIndexByte(h.Path, '/')+1:]
		out = append(out, h)
	}
	return out, rows.Err()
}

// exist drops files just deleted or renamed; network storage would have to ask the remote side, so it is not checked.
func exist(list []Hit, far []string) []Hit {
	list = slices.DeleteFunc(list, func(h Hit) bool {
		if slices.ContainsFunc(far, func(p string) bool { return strings.HasPrefix(h.Path, p) }) {
			return false
		}
		_, err := os.Lstat(h.Path)
		return errors.Is(err, os.ErrNotExist)
	})
	return list[:min(len(list), most)]
}

// excerpt takes a short span around the first word; the original text may contain extra spaces.
func excerpt(body string, words []string) string {
	text := []rune(body)
	var norm []rune
	var at []int
	for i, r := range text {
		if !unicode.IsSpace(r) {
			norm, at = append(norm, unicode.ToLower(r)), append(at, i)
		}
	}
	word := []rune(words[0])
	from := strings.Index(string(norm), words[0])
	if from < 0 {
		return string(text[:min(len(text), 60)])
	}
	i := len([]rune(string(norm)[:from]))
	start, end := max(0, at[i]-8), min(len(text), at[i+len(word)-1]+60)
	out := strings.TrimSpace(string(text[start:end]))
	if start > 0 {
		out = "…" + out
	}
	return out
}

/* -- search by picture -- */

type vector struct {
	path  string
	scale float32
	v     []int8
}

// pack stores a vector as a scale factor plus one byte per dimension.
func pack(v []float32) []byte {
	if len(v) == 0 {
		return nil
	}
	var top float32
	for _, x := range v {
		top = max(top, x, -x)
	}
	if top == 0 {
		return nil
	}
	b := binary.LittleEndian.AppendUint32(nil, math.Float32bits(top/127))
	for _, x := range v {
		b = append(b, byte(int8(math.Round(float64(x/top*127)))))
	}
	return b
}

func unpack(path string, b []byte) vector {
	x := vector{path: path, scale: math.Float32frombits(binary.LittleEndian.Uint32(b)), v: make([]int8, len(b)-4)}
	for i, c := range b[4:] {
		x.v[i] = int8(c)
	}
	return x
}

func (x vector) dot(q []float32) (sum float32) {
	if len(q) != len(x.v) {
		return -1
	}
	for i, v := range x.v {
		sum += float32(v) * q[i]
	}
	return sum * x.scale
}

func (s *Service) dirty() {
	s.mu.Lock()
	s.stale = true
	s.mu.Unlock()
}

func (s *Service) vectors(ctx context.Context) ([]vector, error) {
	s.mu.Lock()
	list, stale := s.vecs, s.stale
	s.stale = false
	s.mu.Unlock()
	if !stale {
		return list, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT path, vec FROM search WHERE length(vec) > 4`)
	if err != nil {
		s.dirty()
		return nil, err
	}
	defer rows.Close()
	list = nil
	for rows.Next() {
		var p string
		var b []byte
		if err := rows.Scan(&p, &b); err != nil {
			s.dirty()
			return nil, err
		}
		list = append(list, unpack(p, b))
	}
	if err := rows.Err(); err != nil {
		s.dirty()
		return nil, err
	}
	s.mu.Lock()
	s.vecs = list
	s.mu.Unlock()
	return list, nil
}

// similar finds images and videos by picture. The model is unloaded when idle and takes a few seconds to reload; then it returns waiting and the web page asks again shortly.
func (s *Service) similar(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	out := struct {
		Items   []Hit `json:"items"`
		Waiting bool  `json:"waiting"`
	}{Items: []Hit{}}
	list, err := s.vectors(r.Context())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "Search failed")
		return
	}
	if q == "" || hasWild(q) || len(q) > 200 || len(list) == 0 || s.prefs().Model == "" {
		httpx.JSON(w, out)
		return
	}
	want := hear(q, time.Now())
	if want != nil && !want.look {
		httpx.JSON(w, out)
		return
	}
	if want != nil && len(want.rest) > 0 {
		q = strings.Join(want.rest, " ") // time and type are not picture content; compared below
	}
	v, err := s.word(r.Context(), q)
	if errors.Is(err, errWait) {
		out.Waiting = true
	} else if err != nil && r.Context().Err() == nil && !errors.Is(err, errAway) {
		slog.Warn("search look", "err", err)
	}
	if err != nil || want != nil && len(want.rest) == 0 {
		httpx.JSON(w, out)
		return
	}
	roots, _, far := s.roots()
	// members search only in folders they can browse, so results are not filled with images they cannot see
	folders, all := auth.Folders(r.Context())
	list = slices.DeleteFunc(slices.Clone(list), func(x vector) bool {
		if !all && !slices.ContainsFunc(folders, func(f auth.Folder) bool {
			return x.path == f.Path || strings.HasPrefix(x.path, strings.TrimSuffix(f.Path, "/")+"/")
		}) {
			return true
		}
		return !slices.ContainsFunc(roots, func(p string) bool { return strings.HasPrefix(x.path, p) })
	})
	best := closest(list, v, floor(s.prefs().Model))
	paths := make([]string, len(best))
	for i, x := range best {
		paths[i] = x.path
	}
	hits, err := s.query(r.Context(), `SELECT path, dir, size, mtime, '' FROM search JOIN unnest($1::text[]) WITH ORDINALITY u(p, n) ON path = p ORDER BY n`, pq.Array(paths))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "Search failed")
		return
	}
	// show only one of several copies of the same image
	seen := map[string]bool{}
	out.Items = slices.DeleteFunc(exist(hits, far), func(h Hit) bool {
		k := fmt.Sprint(h.Size, h.Name)
		defer func() { seen[k] = true }()
		return seen[k] || want != nil && !want.holds(h) || auth.CheckPath(r.Context(), h.Path, false) != nil
	})
	httpx.JSON(w, out)
}

func (s *Service) word(ctx context.Context, q string) ([]float32, error) {
	s.mu.Lock()
	v := s.asked[q]
	m := s.ai.Model
	s.mu.Unlock()
	if v != nil {
		return v, nil
	}
	a, err := s.predict(ctx, nil, map[string]any{"clip.text": map[string]any{"model": m, "texts": []string{q}}})
	if err != nil {
		return nil, err
	}
	if len(a.Text.Embedding) == 0 {
		return nil, fmt.Errorf("no embedding")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.asked) > 200 {
		clear(s.asked)
	}
	if m == s.ai.Model {
		s.asked[q] = a.Text.Embedding
	}
	return a.Text.Embedding, nil
}

const (
	lead   = 0.068 // the best match must exceed the average by this much, otherwise there is no match: things not present (snow mountain, rice) are at most 0.066 higher, present ones are all above 0.08
	spread = 0.05  // only those about as similar as the best match
	sigmas = 2.5   // and also clearly more similar than typical images
)

// floor is the minimum score the best match must reach; it differs per model. L was measured on a real photo library, H on another photo library, Clipstral on a third, B not measured yet.
func floor(model string) float64 {
	if model == "clipstral-1b" || strings.HasSuffix(model, "h-14") {
		return 0.20
	}
	return 0.255
}

func closest(list []vector, q []float32, floor float64) []vector {
	if len(list) == 0 {
		return nil
	}
	type scored struct {
		vector
		n float64
	}
	all := make([]scored, len(list))
	var sum, sq float64
	for i, x := range list {
		n := float64(x.dot(q))
		all[i] = scored{x, n}
		sum, sq = sum+n, sq+n*n
	}
	mean := sum / float64(len(all))
	dev := math.Sqrt(max(0, sq/float64(len(all))-mean*mean))
	slices.SortFunc(all, func(a, b scored) int {
		if a.n > b.n {
			return -1
		} else if a.n < b.n {
			return 1
		}
		return strings.Compare(a.path, b.path)
	})
	line := max(all[0].n-spread, mean+sigmas*dev)
	if len(all) < 30 { // with too few the average is meaningless
		line, mean = all[0].n-spread, 0
	}
	if all[0].n < max(floor, mean+lead) {
		return nil
	}
	var out []vector
	for _, x := range all[:min(len(all), most*2)] {
		if x.n >= line {
			out = append(out, x.vector)
		}
	}
	return out
}
