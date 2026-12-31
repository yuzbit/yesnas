package search

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"yesnas/internal/auth"
	"yesnas/internal/httpx"
)

// Documents are sorted by rules and on this machine, from their names and the beginning of their text. Nothing is moved: it is
// only a way to look at them, and what a person says about a file always counts more than the rules.

// Paper is one document or picture of a document.
type Paper struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Group    string `json:"group"`           // empty: none of them
	Kind     string `json:"kind,omitempty"`  // what it is, such as visa
	Class    string `json:"class,omitempty"` // of a visa, such as F-2
	Sure     bool   `json:"sure"`            // otherwise the person is asked
	Begin    string `json:"begin,omitempty"` // 2006-01-02; when it began or was issued
	End      string `json:"end,omitempty"`   // when it runs out; for something bought, its warranty
	Who      string `json:"who,omitempty"`   // whose it is
	Store    string `json:"store,omitempty"`
	Item     string `json:"item,omitempty"`  // what was bought
	Total    string `json:"total,omitempty"` // as written; of a lease, the rent of a month
}

// sort is a kind of document.
type sort struct {
	id, group string
	ends      bool // these are valid for some time
	en        string
	name      *regexp.Regexp
}

// more specific ones first
var sorts = func() []sort {
	list := []sort{
		{id: "declaration", group: "id", en: `affidavit|statutory declaration|declaration of|sworn statement`},
		{id: "visa", group: "id", ends: true, en: `visa`},
		{id: "passport", group: "id", ends: true, en: `passport`},
		{id: "license", group: "id", ends: true, en: `driver'?s? licen[cs]e|driving licen[cs]e`},
		{id: "permit", group: "id", ends: true, en: `employment authorization|permanent resident|green card|residence permit`},
		{id: "status", group: "id", ends: true, en: `certificate of eligibility|i-?20|ds-?2019|i-?94`},
		{id: "idcard", group: "id", ends: true, en: `id card|identity card|identification card|social security card`},
		{id: "certificate", group: "id", en: `birth certificate|certificate of birth|marriage certificate`},
		{id: "autocover", group: "cover", ends: true, en: `(?:auto|car|vehicle|automobile) (?:insurance|policy)|(?:auto|car) id card`},
		{id: "healthcover", group: "cover", ends: true, en: `(?:health|medical|dental|vision) (?:insurance|plan|coverage)`},
		{id: "homecover", group: "cover", ends: true, en: `(?:renter'?s?|home ?owner'?s?|home|property) (?:insurance|policy)`},
		{id: "insurance", group: "cover", ends: true, en: `insurance|insurance policy`},
		{id: "lease", group: "home", ends: true, en: `lease|rental agreement|tenancy agreement`},
		{id: "utility", group: "home", en: `(?:electric(?:ity)?|water|gas|utility|internet) (?:bill|statement)`},
		{id: "property", group: "home", en: `mortgage|property deed|property tax|hoa dues`},
		{id: "warranty", group: "money", ends: true, en: `warranty`},
		{id: "receipt", group: "money", en: `receipt|order confirmation`},
		{id: "invoice", group: "money", en: `invoice`},
		{id: "tax", group: "bank", en: `w-?2|1099(?:-[a-z]+)?|1040|tax return|wage and tax statement`},
		{id: "statement", group: "bank", en: `(?:bank|account|credit card|brokerage) statement`},
		{id: "checkup", group: "health", en: `physical exam(?:ination)?|lab(?:oratory)? (?:results?|report)|medical (?:report|records?)|test results`},
		{id: "vaccine", group: "health", en: `vaccin(?:e|es|ation|ations)|immunizations?`},
		{id: "prescription", group: "health", en: `prescription`},
		{id: "resume", group: "work", en: `resume|résumé|curriculum vitae|cv`},
		{id: "payslip", group: "work", en: `pay ?stub|pay ?slip|earnings statement`},
		{id: "job", group: "work", en: `offer letter|offer of employment|employment (?:agreement|contract|verification)`},
		{id: "school", group: "work", en: `transcript|diploma|syllabus|certificate of completion|homework|thesis`},
		{id: "project", group: "work", en: `meeting (?:minutes|notes)|project (?:plan|proposal|report)`},
		{id: "contract", group: "deal", ends: true, en: `contracts?|agreements?|memorandum of understanding|terms of service|statement of work|nda`},
	}
	for i := range list {
		list[i].name = either(zhSorts[list[i].id], `\b(?:`+list[i].en+`)\b`)
	}
	return list
}()

// signs are words found in documents of a group besides the name of the document.
var signs = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for id, en := range map[string]string{
		"id":     `surname|given names?|nationality|date of birth|dob|place of birth|issuing|document (?:no|number)|sex|expiration date|date of expiry|date of issue`,
		"home":   `landlord|tenant|premises|security deposit|monthly rent|service address|meter|kwh|borrower`,
		"cover":  `policy (?:number|no|period)|premium|coverage|insured|deductible|policyholder|member id|claims?`,
		"money":  `subtotal|sub total|total|qty|quantity|amount due|sales tax|order (?:number|no)|bill to|visa ending|card ending`,
		"bank":   `account number|(?:beginning|ending|opening|closing) balance|withheld|taxable|employer identification|irs|routing number|statement period`,
		"health": `patient|physician|doctor|diagnosis|dose|dosage|hospital|clinic|specimen|reference range|refills?`,
		"deal":   `party [ab]|parties|hereinafter|whereas|governing law|in witness whereof|effective date|confidential|breach|obligations`,
		"work":   `experience|education|skills|employer|employee|gross pay|net pay|gpa|credits|semester|university|agenda|milestones?`,
	} {
		out[id] = either(zhSigns[id], `\b(?:`+en+`)\b`)
	}
	return out
}()

const (
	opening = 4000   // documents say what they are near the beginning, in bytes
	enough  = 20_000 // of the text, for the dates
	fair    = 2.5    // may be one: the person is asked
	good    = 3.5
	longest = 5000 // of the text on a card or in a passport, in bytes
)

// these are contracts too, but belong with what they are about
var about = map[string]bool{"lease": true, "property": true, "job": true, "autocover": true, "healthcover": true, "homecover": true, "insurance": true}

var cards = map[string]bool{"visa": true, "passport": true, "license": true, "permit": true, "idcard": true}

var visaClass = regexp.MustCompile(`\b(?:class|type)\b.{0,16}?\b([abefhjklmopqrtu])[- ]?(\d[ab]?)\b`)

// sortOut says what a document is. Pictures have to be clear about it, as most are just photos.
func sortOut(path, body string, picture bool) Paper {
	clean := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "_", " ") }
	name := clean(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	dir := clean(filepath.Base(filepath.Dir(path)))
	text := lower(body)
	head := text[:min(len(text), opening)]
	extra := map[string]float64{}
	for id, in := range signs {
		seen := map[string]bool{}
		for _, m := range in.FindAllString(head, 40) {
			seen[m] = true
		}
		extra[id] = min(float64(len(seen)), 3)
	}
	var best sort
	var most, next float64
	first := 0 // where the best one is in the text
	for _, k := range sorts {
		n, from := 0.0, len(head)
		if k.name.MatchString(name) {
			n += 3
		}
		if k.name.MatchString(dir) {
			n += 1.5
		}
		if at := k.name.FindStringIndex(head); at != nil {
			if n, from = n+1.5, at[0]; from < 300 {
				n++
			}
		}
		if n == 0 {
			continue
		}
		// a long text without it in the name only talks about the card or booklet
		if n += extra[k.group]; cards[k.id] && len(text) > longest && !k.name.MatchString(name) {
			n -= 3
		}
		if k.id == "contract" {
			named := k.name.MatchString(name)
			if !named && extra[k.group] == 0 || about[best.id] && most >= fair && (!named || best.name.MatchString(name)) {
				continue
			}
		}
		switch {
		case n > most, n == most && k.group == "money" && best.group == k.group && from < first: // an invoice that mentions a warranty
			if best.group != k.group {
				next = most
			}
			best, most, first = k, n, from
		case k.group != best.group && n > next:
			next = n
		}
	}
	out := Paper{Path: path, Name: filepath.Base(path)}
	if most < fair || picture && (most < good || extra[best.group] == 0) {
		return out
	}
	out.Group, out.Kind, out.Sure = best.group, best.id, most >= good && most-next >= 1
	if best.id == "visa" {
		if m := visaClass.FindStringSubmatch(head); m != nil {
			out.Class = strings.ToUpper(m[1] + "-" + m[2])
		}
	}
	if best.ends {
		// a day that can be read in two ways is left out: a wrong one is worse than none
		if d, ok := told(text, false); ok && !d.vague {
			out.Begin = d.at.Format(time.DateOnly)
		}
		if d, ok := told(text, true); ok && !d.vague && d.at.Format(time.DateOnly) > out.Begin {
			out.End = d.at.Format(time.DateOnly)
		}
	}
	out.facts(body)
	return out
}

// sortedAs is remembered as long as the file and what was read from it stay the same.
type sortedAs struct {
	size, mtime int64
	read        int
	is          Paper
}

const mostPapers = 5000

const paperName = `\.(txt|md|markdown|csv|docx|xlsx|pptx|pdf)$`

var paperExt = regexp.MustCompile(`(?i)` + paperName)

var officeExt = regexp.MustCompile(`(?i)\.(docx|xlsx|pptx|pdf)$`)

// sorted lists the documents this person can see with the group each belongs to, newest first.
func (s *Service) sorted(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	out := struct {
		List   []Paper  `json:"list"`
		Left   int      `json:"left"`   // documents not read yet
		Groups []string `json:"groups"` // what documents can be sorted into
	}{List: []Paper{}, Groups: slices.Sorted(maps.Keys(signs))}
	fail := func(err error) {
		if r.Context().Err() == nil {
			slog.Warn("search sorted", "err", err)
		}
		httpx.Fail(w, http.StatusInternalServerError, "Couldn't load files")
	}
	roots, home, far := s.roots()
	mine, others, who := "", "", auth.Name(ctx)
	if auth.PersonalDir != nil && auth.PersonalBase != nil {
		mine, others = auth.PersonalDir(who)+"/", auth.PersonalBase(who)+"/"
	}
	within := []string{"/"}
	if folders, all := auth.Folders(ctx); !all {
		within = []string{}
		for _, f := range folders {
			within = append(within, strings.TrimSuffix(f.Path, "/")+"/")
		}
	}
	// Program files, and other people's personal folders for admins too, are left out
	rows, err := s.db.QueryContext(ctx, `SELECT path, size, mtime, octet_length(body), todo FROM search
		WHERE NOT dir AND (name ~ $1 OR octet_length(body) > 40 AND name ~* $2)
		AND EXISTS (SELECT FROM unnest($3::text[]) r WHERE starts_with(path, r)) AND EXISTS (SELECT FROM unnest($4::text[]) r WHERE starts_with(path, r))
		AND ($5 = '' OR starts_with(path, $5) OR NOT starts_with(path, $6)) AND ($7 = '' OR NOT starts_with(path, $7))
		ORDER BY starts_with(path, $5) DESC, mtime DESC LIMIT 20000`,
		paperName, strings.TrimPrefix(imageExt.String(), "(?i)"), pq.Array(roots), pq.Array(within), mine, others, home)
	if err != nil {
		fail(err)
		return
	}
	defer rows.Close()
	var list []sortedAs
	var fresh []string
	may := map[string]bool{}
	s.sortMu.Lock()
	for rows.Next() {
		var f sortedAs
		var path string
		var todo int
		if err = rows.Scan(&path, &f.size, &f.mtime, &f.read, &todo); err != nil {
			break
		}
		dir := filepath.Dir(path)
		if _, ok := may[dir]; !ok {
			may[dir] = auth.CheckPath(ctx, dir, false) == nil
		}
		if !may[dir] {
			continue
		}
		if todo == toRead {
			out.Left++
		}
		f.is.Path = path
		if had, ok := s.papers[path]; ok && had.size == f.size && had.mtime == f.mtime && had.read == f.read {
			f.is = had.is
		} else {
			fresh = append(fresh, path)
		}
		list = append(list, f)
	}
	s.sortMu.Unlock()
	if err := cmp.Or(err, rows.Err()); err != nil {
		fail(err)
		return
	}
	rows.Close()
	now := map[string]Paper{}
	for part := range slices.Chunk(fresh, 200) {
		if err := s.sortSome(ctx, part, now); err != nil {
			fail(err)
			return
		}
	}
	said, err := s.saidBy(ctx, who)
	if err != nil {
		fail(err)
		return
	}
	s.sortMu.Lock()
	if s.papers == nil || len(s.papers) > 100_000 {
		s.papers = map[string]sortedAs{}
	}
	for i := range list {
		f := &list[i]
		if is, ok := now[f.is.Path]; ok {
			f.is = is
			s.papers[is.Path] = *f
		}
	}
	s.sortMu.Unlock()
	for _, f := range list {
		p := f.is
		if p.Name == "" { // changed just now
			continue
		}
		p.Size, p.Modified = f.size, f.mtime
		if g, ok := said.of(p); ok {
			p = g.on(p)
		}
		// what isn't sorted is only worth showing when it is someone's document rather than a part of a program
		if p.Group == "" && (imageExt.MatchString(p.Name) || !strings.HasPrefix(p.Path, mine) && !officeExt.MatchString(p.Name)) {
			continue
		}
		// just deleted or moved; network storage would have to ask the other side
		if !slices.ContainsFunc(far, func(x string) bool { return strings.HasPrefix(p.Path, x) }) {
			if _, err := os.Lstat(p.Path); errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		if out.List = append(out.List, p); len(out.List) == mostPapers {
			break
		}
	}
	slices.SortStableFunc(out.List, func(a, b Paper) int { return cmp.Compare(b.Modified, a.Modified) })
	httpx.JSON(w, out)
}

func (s *Service) sortSome(ctx context.Context, paths []string, into map[string]Paper) error {
	rows, err := s.db.QueryContext(ctx, `SELECT path, left(body, $2) FROM search WHERE path = ANY($1)`, pq.Array(paths), enough)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, body string
		if err := rows.Scan(&path, &body); err != nil {
			return err
		}
		into[path] = sortOut(path, body, imageExt.MatchString(path))
	}
	return rows.Err()
}

// brief says what the documents among the files found are, for the line under their names.
func (s *Service) brief(ctx context.Context, lists ...[]*Hit) {
	var paths []string
	for _, list := range lists {
		for _, h := range list {
			if !h.Dir && (imageExt.MatchString(h.Name) || paperExt.MatchString(h.Name)) {
				paths = append(paths, h.Path)
			}
		}
	}
	if len(paths) == 0 {
		return
	}
	is := map[string]Paper{}
	said, err := s.saidBy(ctx, auth.Name(ctx))
	if err == nil {
		err = s.sortSome(ctx, paths, is)
	}
	if err != nil { // they are still found without it
		if ctx.Err() == nil {
			slog.Warn("search brief", "err", err)
		}
		return
	}
	for _, list := range lists {
		for _, h := range list {
			p, ok := is[h.Path]
			if !ok {
				continue
			}
			p.Size, p.Modified = h.Size, h.Modified
			if g, ok := said.of(p); ok {
				p = g.on(p)
			}
			if p.Sure && p.Kind != "" {
				h.Paper = &p
			}
		}
	}
}

type choice struct {
	path, group      string
	kind, begin, end string // confirmed when it was scanned; empty otherwise
	size, mtime      int64
}

// on is the document the way the person sees it.
func (c choice) on(p Paper) Paper {
	p.Sure = true
	if c.group != p.Group {
		p = Paper{Path: p.Path, Name: p.Name, Size: p.Size, Modified: p.Modified, Group: c.group, Sure: true}
	}
	if c.kind == "" && c.begin == "" && c.end == "" {
		return p
	}
	if c.kind != p.Kind {
		p.Class = ""
	}
	p.Kind, p.Begin, p.End = c.kind, c.begin, c.end
	return p
}

// choices is what a person said about files. A file moved or renamed since is known by its size and time.
type choices struct {
	at map[string]choice
	as map[[2]int64]choice
}

func (c choices) of(p Paper) (choice, bool) {
	if g, ok := c.at[p.Path]; ok {
		return g, true
	}
	g, ok := c.as[[2]int64{p.Size, p.Modified}]
	return g, ok
}

func (s *Service) saidBy(ctx context.Context, who string) (choices, error) {
	out := choices{map[string]choice{}, map[[2]int64]choice{}}
	rows, err := s.db.QueryContext(ctx, `SELECT path, size, mtime, topic, kind, began, ends FROM search_sorted WHERE who = $1`, who)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c choice
		if err := rows.Scan(&c.path, &c.size, &c.mtime, &c.group, &c.kind, &c.begin, &c.end); err != nil {
			return out, err
		}
		out.at[c.path], out.as[[2]int64{c.size, c.mtime}] = c, c
	}
	return out, rows.Err()
}

// readText says what a document is before it is a file here, such as one just scanned. Nothing is kept.
func (s *Service) readText(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	httpx.JSON(w, sortOut("/", strings.ToValidUTF8(in.Text[:min(len(in.Text), enough)], ""), false))
}

// sortAs records which group files belong to, for this person only. An empty group means none of them.
// With a scan comes what the person confirmed about it.
func (s *Service) sortAs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paths []string `json:"paths"`
		Group string   `json:"group"`
		Kind  string   `json:"kind"`
		Begin string   `json:"begin"`
		End   string   `json:"end"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || len(in.Paths) == 0 || len(in.Paths) > 1000 {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if _, ok := signs[in.Group]; !ok && in.Group != "" {
		httpx.Fail(w, http.StatusBadRequest, "Unknown category")
		return
	}
	if in.Kind != "" && !slices.ContainsFunc(sorts, func(k sort) bool { return k.id == in.Kind && k.group == in.Group }) || !isDay(in.Begin) || !isDay(in.End) {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	for _, p := range in.Paths {
		if err := auth.CheckPath(r.Context(), p, false); err != nil {
			httpx.Fail(w, http.StatusForbidden, err.Error())
			return
		}
	}
	// a file sent a moment ago isn't in the index yet
	var fresh struct {
		path        []string
		size, mtime []int64
	}
	if len(in.Paths) == 1 {
		if st, err := os.Lstat(in.Paths[0]); err == nil && st.Mode().IsRegular() {
			fresh.path, fresh.size, fresh.mtime = in.Paths, []int64{st.Size()}, []int64{st.ModTime().UnixMilli()}
		}
	}
	// what was said about the same file under an earlier name no longer counts
	_, err := s.db.ExecContext(r.Context(), `WITH old AS (DELETE FROM search_sorted o USING search f
			WHERE o.who = $1 AND f.path = ANY($2) AND NOT f.dir AND o.size = f.size AND o.mtime = f.mtime AND o.path <> ALL($2))
		INSERT INTO search_sorted (who, path, size, mtime, topic, kind, began, ends)
		SELECT $1, path, size, mtime, $3, $4, $5, $6 FROM (SELECT path, size, mtime FROM search WHERE path = ANY($2) AND NOT dir
			UNION ALL SELECT n.* FROM unnest($7::text[], $8::bigint[], $9::bigint[]) n(path, size, mtime) WHERE NOT EXISTS (SELECT FROM search f WHERE f.path = n.path)) f
		ON CONFLICT (who, path) DO UPDATE SET size = excluded.size, mtime = excluded.mtime, topic = excluded.topic, kind = excluded.kind, began = excluded.began, ends = excluded.ends`,
		auth.Name(r.Context()), pq.Array(in.Paths), in.Group, in.Kind, in.Begin, in.End, pq.Array(fresh.path), pq.Array(fresh.size), pq.Array(fresh.mtime))
	if err != nil {
		slog.Warn("search sorted", "err", err)
		httpx.Fail(w, http.StatusInternalServerError, "Couldn't save")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// isDay accepts a day like 2006-01-02, or none.
func isDay(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return s == "" || err == nil
}
