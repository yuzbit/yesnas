package search

import (
	"cmp"
	"context"
	"log/slog"
	"math"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lib/pq"

	"yesnas/internal/auth"
	"yesnas/internal/httpx"
)

// Questions such as "when did I rent my home" are answered from the text in the files, by rules and on this machine: what the
// question is about finds the files, and a date or amount is given only when the file says what it is.

// Source is a file that has something about the question. The text around it is in three parts, with what matters in the middle.
type Source struct {
	Hit
	Before string `json:"before,omitempty"`
	Mark   string `json:"mark,omitempty"`
	After  string `json:"after,omitempty"`

	score float64
	body  string
}

// Answer comes from the first of the sources.
type Answer struct {
	Kind string `json:"kind"`           // date or money
	Text string `json:"text"`           // as written in the file
	Date string `json:"date,omitempty"` // 2006-01-02; empty when it can be read in two ways, such as 03/04/2025
	End  bool   `json:"end,omitempty"`  // something ends then
}

// topic is something people ask about under one name and files write in several ways.
type topic struct {
	ask, words string // regular expressions, matched in lower case
	say, in    *regexp.Regexp
	like       []string // for finding files, written without spaces
}

var topics = func() []topic {
	list := []topic{
		{ask: `\bleases?\b|\brent(?:ed|al|ing)?\b|\bapartment\b`, words: `lease|rental agreement|tenant|landlord|tenancy`},
		{ask: `\bvisas?\b`, words: `visa`},
		{ask: `\bpassports?\b`, words: `passport`},
		{ask: `\bdriver'?s? licen[cs]e\b|\bdriving licen[cs]e\b`, words: `driver license|driver's license|driving licence|driver licence`},
		{ask: `\bid card\b|\bidentity card\b`, words: `identity card|id card|identification card`},
		{ask: `\binsurance\b|\bpolicy\b`, words: `insurance|policy period`},
		{ask: `\bcar\b|\bauto\b|\bvehicle\b`, words: `auto|vehicle|automobile|car`},
		{ask: `\bdeposit\b`, words: `security deposit|deposit`},
		{ask: `\bwarranty\b`, words: `warranty`},
		{ask: `\belectric(?:ity)?(?: bill)?\b`, words: `electric|electricity`},
		{ask: `\btax(?:es)?\b`, words: `tax`},
		{ask: `\bcheck-?up\b`, words: `physical examination|check-up|checkup`},
		{ask: `\bcontracts?\b|\bagreements?\b`, words: `contract|agreement|lease`},
	}
	for i := range list {
		t := &list[i]
		t.say = either(zhTopics[i][0], t.ask)
		t.in = either(zhTopics[i][1], `\b(?:`+t.words+`)s?\b`)
		for _, w := range strings.Split(t.words+"|"+zhTopics[i][1], "|") {
			t.like = append(t.like, flat(w))
		}
	}
	return list
}()

var (
	askEnd   = either(zhAskEnd, `\bexpir\w*|\bvalid until\b|\bdue\b|\brun out\b|\bend(?:s|ing)?\b|\brenew\w*`)
	askWhen  = either(zhAskWhen, `\bwhen\b|\bwhat (?:date|day|year|month)\b|\bdate\b|\bhow long\b`)
	askMoney = either(zhAskMoney, `\bhow much\b|\bamount\b|\bcost\b|\bprice\b`)
	askWords = either(zhAskWords, `\b(?:when|what|where|which|who|whose|how|much|many|long|did|do|does|is|are|was|were|will|the|an?|my|our|i|we|you|me|it|of|for|to|in|on|at|from|start(?:ed|s)?|begin|began|have|has|had|get|got|find|show|tell|please|about|date|day|year|month|and|or|that|this|there|first|move|live)\b|'s\b`)

	cueBegin = either(zhCueBegin, `\b(?:begin\w*|commenc\w*|iss|start\w*|effective|issue(?:d| date)?|date of issue|from)\b`)
	cueEnd   = either(zhCueEnd, `\b(?:expir\w*|exp|end(?:s|ing)?|until|valid (?:to|thru|through)|terminat\w*|due(?: date)?|through|to)\b`)

	cueBirth = either(zhCueBirth, `\b(?:birth|born|dob)\b`)
	cueSpan  = either(zhCueSpan, `\b(?:term|period)\b`) // before two dates: the first and the last day

	months  = `(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`
	dates   = regexp.MustCompile(zhDate + `|\b(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})\b|\b` + months + `\.?\s*(\d{1,2})(?:st|nd|rd|th)?,?\s*(\d{4})\b|\b(\d{1,2})(?:st|nd|rd|th)?[\s-]*` + months + `\.?,?[\s-]*(\d{4})\b|\b(\d{1,2})/(\d{1,2})/(\d{4})\b`)
	amounts = regexp.MustCompile(`(?:us)?[$€£¥]\s?\d[\d,]*(?:\.\d{1,2})?|` + zhMoney + `|\b\d[\d,]*(?:\.\d{1,2})?\s*(?:usd|dollars|eur|cny|rmb)\b`)
	token   = regexp.MustCompile(`[a-z0-9]+(?:[-.][a-z0-9]+)*|\p{Han}+`)
)

// question is what is understood from one.
type question struct {
	topics []topic
	words  []word
	end    bool // when something ends
	when   bool
	money  bool
}

type word struct {
	in   *regexp.Regexp
	like []string
}

func read(q string) question {
	s := strings.ToLower(strings.TrimSpace(q))
	out := question{end: askEnd.MatchString(s), when: askWhen.MatchString(s), money: askMoney.MatchString(s)}
	for _, t := range topics {
		if t.say.MatchString(s) {
			out.topics = append(out.topics, t)
		}
	}
	for _, t := range out.topics {
		s = t.say.ReplaceAllString(s, " ")
	}
	for _, x := range []*regexp.Regexp{askEnd, askWhen, askMoney, askWords} {
		s = x.ReplaceAllString(s, " ")
	}
	for _, x := range token.FindAllString(s, 8) {
		if utf8.RuneCountInString(x) < 2 {
			continue
		}
		if x[0] >= utf8.RuneSelf {
			out.words = append(out.words, word{regexp.MustCompile(regexp.QuoteMeta(x)), []string{x}})
			continue
		}
		// F-2, F2 and F 2 are the same
		w := word{like: []string{x}}
		if bare := strings.ReplaceAll(x, "-", ""); bare != x || len(x) == 2 {
			w.like = []string{bare, x[:1] + "-" + bare[1:], x}
			w.in = regexp.MustCompile(`\b` + strings.Join(strings.Split(regexp.QuoteMeta(bare), ""), `[- ]?`) + `\b`)
		} else {
			w.in = regexp.MustCompile(`\b` + regexp.QuoteMeta(x) + `\b`)
		}
		out.words = append(out.words, w)
	}
	return out
}

func (q question) like() (out []string) {
	add := func(list []string) {
		for _, x := range list {
			out = append(out, "%"+escape.Replace(x)+"%")
		}
	}
	for _, t := range q.topics {
		add(t.like)
	}
	for _, w := range q.words {
		add(w.like)
	}
	return
}

// score is how much a file is about the question, 0 when it isn't. Every topic has to be there; a missing word only counts less.
func (q question) score(path, body string) float64 {
	name := strings.ToLower(filepath.Base(path))
	dir := strings.ToLower(filepath.Dir(path))
	text := lower(body)
	one := func(in *regexp.Regexp) (n float64) {
		if in.MatchString(name) {
			n += 2
		} else if in.MatchString(dir) {
			n++
		}
		if c := len(in.FindAllStringIndex(text, 6)); c > 0 {
			n += 1 + float64(c)/4
		}
		return
	}
	var sum float64
	hits := 0
	for _, t := range q.topics {
		n := one(t.in)
		if n == 0 {
			return 0
		}
		sum += n
	}
	for _, w := range q.words {
		if n := one(w.in); n > 0 {
			hits, sum = hits+1, sum+1.5*n
		}
	}
	if len(q.topics) == 0 && hits*2 <= len(q.words) && hits < len(q.words) {
		return 0
	}
	return sum
}

// lower keeps every byte where it was, so places found in it are places in the text itself
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if l := unicode.ToLower(r); utf8.RuneLen(l) == utf8.RuneLen(r) {
			return l
		}
		return r
	}, s)
}

type stamp struct {
	from, to int
	at       time.Time
	vague    bool // day and month could be the other way round
}

func stamps(text string) (out []stamp) {
	// Chinese passports write the month twice, as a number and by name; every byte stays where it was
	text = zhMonthToo.ReplaceAllStringFunc(text, func(s string) string { return s[:2] + strings.Repeat(" ", len(s)-5) + s[len(s)-3:] })
	for _, m := range dates.FindAllStringSubmatchIndex(text, 2000) {
		get := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		num := func(i int) int { n, _ := strconv.Atoi(get(i)); return n }
		var y, mo, d int
		vague := false
		switch {
		case get(1) != "":
			y, mo, d = num(1), num(2), num(3)
		case get(4) != "":
			y, mo, d = num(4), num(5), num(6)
		case get(7) != "":
			y, mo, d = num(9), month(get(7)), num(8)
		case get(10) != "":
			y, mo, d = num(12), month(get(11)), num(10)
		default:
			y, mo, d = num(15), num(13), num(14)
			if mo > 12 {
				mo, d = d, mo
			} else {
				vague = d <= 12 && d != mo
			}
		}
		at := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
		if y < 1950 || y > 2100 || at.Day() != d || int(at.Month()) != mo {
			continue
		}
		out = append(out, stamp{m[0], m[1], at, vague})
	}
	settle(text, out)
	return
}

var (
	dayFirst   = regexp.MustCompile(`\b(?:1[3-9]|2\d|3[01])/\d{1,2}/\d{4}\b`)
	monthFirst = regexp.MustCompile(`\b\d{1,2}/(?:1[3-9]|2\d|3[01])/\d{4}\b`)
)

// settle decides what 02/08/2026 means where the rest of the text shows it: another date that can be read in one way only, or dollars.
func settle(text string, list []stamp) {
	if !slices.ContainsFunc(list, func(d stamp) bool { return d.vague }) {
		return
	}
	d, m := dayFirst.MatchString(text), monthFirst.MatchString(text)
	if !d && !m {
		m = strings.Contains(text, "$")
	}
	if d == m {
		return
	}
	for i := range list {
		if x := &list[i]; x.vague {
			if x.vague = false; d {
				x.at = time.Date(x.at.Year(), time.Month(x.at.Day()), int(x.at.Month()), 0, 0, 0, 0, time.UTC)
			}
		}
	}
}

func month(s string) int {
	return strings.Index("janfebmaraprmayjunjulaugsepoctnovdec", s[:3])/3 + 1
}

const (
	reach = 60 // how far a date may be from the word that says what it is, in bytes
	table = 25 // dates this close together belong to one row of a table
)

// told finds the date the text calls the beginning or the end. In a table the headings come first and then the dates, so of dates in a row it is the first or the last in time.
func told(text string, end bool) (stamp, bool) {
	cue := cueBegin
	if end {
		cue = cueEnd
	}
	// a date of birth is neither
	var all []stamp
	last := 0
	for _, d := range stamps(text) {
		if !cueBirth.MatchString(text[max(last, d.from-24):d.from]) {
			all = append(all, d)
		}
		last = d.to
	}
	var best stamp
	near := math.MaxInt
	for i := 0; i < len(all); {
		j := i + 1
		for j < len(all) && all[j].from-all[j-1].to < table {
			// "from 1 May 2024 to 30 April 2025": each date has its own word, so they are no row
			if between := text[all[j-1].to:all[j].from]; cueEnd.MatchString(between) || cueBegin.MatchString(between) {
				break
			}
			j++
		}
		start := max(0, all[i].from-reach)
		if i > 0 {
			start = max(start, all[i-1].to)
		}
		if found := cue.FindAllStringIndex(text[start:all[i].from], -1); len(found) > 0 {
			gap := all[i].from - start - found[len(found)-1][1]
			// the other word being closer means the date is that one's, unless both stand over a row of dates
			other := cueEnd
			if end {
				other = cueBegin
			}
			if j-i == 1 {
				if o := other.FindAllStringIndex(text[start:all[i].from], -1); len(o) > 0 && all[i].from-start-o[len(o)-1][1] < gap {
					i = j
					continue
				}
			}
			if gap < near {
				pick := slices.MinFunc(all[i:j], func(a, b stamp) int { return a.at.Compare(b.at) })
				if end {
					pick = slices.MaxFunc(all[i:j], func(a, b stamp) int { return a.at.Compare(b.at) })
				}
				best, near = pick, gap
			}
		} else if (j-i > 1 || !end && j < len(all) && all[j].from-all[i].to < table) && near == math.MaxInt && cueSpan.MatchString(text[start:all[i].from]) {
			if best = all[i]; end {
				best = all[j-1]
			}
			near = reach
		}
		i = j
	}
	return best, near < math.MaxInt
}

// cost finds the amount written closest after what was asked about.
func (q question) cost(text string) (from, to int, ok bool) {
	near := 2 * reach
	for _, t := range q.topics {
		for _, m := range t.in.FindAllStringIndex(text, 50) {
			after := text[m[1]:min(len(text), m[1]+2*reach)]
			if a := amounts.FindStringIndex(after); a != nil && a[0] < near {
				from, to, near, ok = m[1]+a[0], m[1]+a[1], a[0], true
			}
		}
	}
	return
}

// show puts the text around a place into the source.
func (s *Source) show(from, to int) {
	a, b := from, to
	for n := 0; a > 0 && n < 60; n++ {
		_, w := utf8.DecodeLastRuneInString(s.body[:a])
		a -= w
	}
	for n := 0; b < len(s.body) && n < 80; n++ {
		_, w := utf8.DecodeRuneInString(s.body[b:])
		b += w
	}
	s.Before, s.Mark, s.After = s.body[a:from], s.body[from:to], s.body[to:b]
	if a > 0 {
		if i := strings.IndexByte(s.Before, ' '); i >= 0 && i < 20 {
			s.Before = s.Before[i+1:]
		}
		s.Before = "…" + s.Before
	}
	if b < len(s.body) {
		if i := strings.LastIndexByte(s.After, ' '); i > len(s.After)-20 && i > 0 {
			s.After = s.After[:i]
		}
		s.After += "…"
	}
}

// reply looks through the files found for the question, best first.
func (q question) reply(list []Source) ([]Source, *Answer) {
	slices.SortStableFunc(list, func(a, b Source) int { return cmp.Compare(b.score, a.score) })
	// a word in passing doesn't make a file an answer when another is all about it
	if len(list) > 0 {
		list = slices.DeleteFunc(list, func(s Source) bool { return s.score < list[0].score*0.4 })
	}
	list = list[:min(len(list), 8)]
	var answer *Answer
	first := -1
	var last time.Time
	for i := range list {
		s := &list[i]
		text := lower(s.body)
		var from, to int
		ok := false
		close := s.score >= list[0].score*0.5
		switch {
		case q.end || q.when:
			var d stamp
			if d, ok = told(text, q.end); ok {
				from, to = d.from, d.to
				// of several contracts or visas the latest one counts for when it ends
				if close && (first < 0 || q.end && d.at.After(last)) {
					first, last = i, d.at
					answer = &Answer{Kind: "date", Text: s.body[from:to], End: q.end}
					if !d.vague {
						answer.Date = d.at.Format(time.DateOnly)
					}
				}
			}
		case q.money:
			if from, to, ok = q.cost(text); ok && close && first < 0 {
				first, answer = i, &Answer{Kind: "money", Text: s.body[from:to]}
			}
		}
		if !ok {
			for _, in := range q.parts() {
				if m := in.FindStringIndex(text); m != nil {
					from, to, ok = m[0], m[1], true
					break
				}
			}
		}
		if ok {
			s.show(from, to)
		}
	}
	if first > 0 {
		x := list[first]
		list = slices.Insert(slices.Delete(list, first, first+1), 0, x)
	}
	return list, answer
}

func (q question) parts() (out []*regexp.Regexp) {
	for _, w := range q.words {
		out = append(out, w.in)
	}
	for _, t := range q.topics {
		out = append(out, t.in)
	}
	return
}

func (s *Service) answer(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Answer *Answer  `json:"answer"`
		List   []Source `json:"list"`
	}{List: []Source{}}
	text := r.URL.Query().Get("q")
	q := read(text)
	like := q.like()
	if len(like) == 0 || len(text) > 400 {
		httpx.JSON(w, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	roots, home, far := s.roots()
	mine, others := "", ""
	if auth.PersonalDir != nil && auth.PersonalBase != nil {
		name := auth.Name(r.Context())
		mine, others = auth.PersonalDir(name)+"/", auth.PersonalBase(name)+"/"
	}
	within := []string{"/"}
	if folders, all := auth.Folders(r.Context()); !all {
		within = []string{}
		for _, f := range folders {
			within = append(within, strings.TrimSuffix(f.Path, "/")+"/")
		}
	}
	// "my visa" is never someone else's, so other people's personal folders are left out for admins too
	hits, err := s.query(ctx, `SELECT path, dir, size, mtime, body FROM search
		WHERE NOT dir AND (norm LIKE ANY($1) OR replace(name, ' ', '') LIKE ANY($1))
		AND EXISTS (SELECT FROM unnest($2::text[]) r WHERE starts_with(path, r)) AND EXISTS (SELECT FROM unnest($3::text[]) r WHERE starts_with(path, r))
		AND ($4 = '' OR starts_with(path, $4) OR NOT starts_with(path, $5))
		ORDER BY starts_with(path, $6), (SELECT count(*) FROM unnest($1) t WHERE norm LIKE t OR replace(name, ' ', '') LIKE t) DESC, mtime DESC LIMIT 60`,
		pq.Array(like), pq.Array(roots), pq.Array(within), mine, others, home)
	if err != nil {
		if r.Context().Err() == nil {
			slog.Warn("search ask", "err", err)
		}
		httpx.Fail(w, http.StatusInternalServerError, "Search failed")
		return
	}
	hits = slices.DeleteFunc(hits, func(h Hit) bool { return auth.CheckPath(r.Context(), h.Path, false) != nil })
	var list []Source
	for _, h := range hits {
		n := q.score(strings.TrimPrefix(h.Path, mine), h.Text)
		if mine != "" && strings.HasPrefix(h.Path, mine) {
			n *= 1.5
		} else if home != "" && strings.HasPrefix(h.Path, home) {
			n /= 2 // mostly program files
		}
		if n > 0 {
			body := h.Text
			h.Text = ""
			list = append(list, Source{Hit: h, score: n, body: body})
		}
	}
	// the best ones that are still there
	slices.SortStableFunc(list, func(a, b Source) int { return cmp.Compare(b.score, a.score) })
	list = list[:min(len(list), 20)]
	there := make([]Hit, len(list))
	for i, x := range list {
		there[i] = x.Hit
	}
	there = exist(there, far)
	list = slices.DeleteFunc(list, func(x Source) bool {
		return !slices.ContainsFunc(there, func(h Hit) bool { return h.Path == x.Path })
	})
	if out.List, out.Answer = q.reply(list); out.List == nil {
		out.List = []Source{}
	}
	var shown []*Hit
	for i := range out.List {
		shown = append(shown, &out.List[i].Hit)
	}
	s.brief(ctx, shown)
	httpx.JSON(w, out)
}
