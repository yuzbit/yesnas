package search

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// What a document says in short: whose it is, the store, the thing bought and the amount. Only what the text states plainly
// is given; a line left out is better than a wrong one.

const (
	latin  = `[A-Z][A-Za-z'’-]*`
	person = latin + `(?:,? ` + latin + `){0,4}`
	sum    = `((?:us)?[$€£¥￥]\s?\d[\d,]*(?:\.\d{1,2})?|\d[\d,]*\.\d{2}\b(?:\s*(?:usd|cny|rmb|eur|` + zhYuan + `))?|\d[\d,]*\s*` + zhYuan + `)`
)

var (
	// the two lines for machines at the bottom of passports and visas
	mrzName = regexp.MustCompile(`\b[PV][A-Z<][A-Z]{3}([A-Z]+(?:<[A-Z]+)*)<<([A-Z]+(?:<[A-Z]+)*)<`)
	mrzDays = regexp.MustCompile(`[A-Z0-9<]{9}\d[A-Z<]{3}\d{6}\d[MFX<](\d{6})(\d)`)

	family  = regexp.MustCompile(`(?i:\b(?:surname|last name|family name)(?: ?/ ?\pL+)*)[:\s]+(` + latin + `(?: ` + latin + `)?)`)
	given   = regexp.MustCompile(`(?i:\b(?:given names?|first names?)(?: ?\(s\))?(?: ?/ ?\pL+)*)[:\s]+(` + latin + `(?: ` + latin + `){0,2})`)
	cardTwo = regexp.MustCompile(`\b(?:1|LN) ?([A-Z][A-Z'-]+(?: [A-Z'-]+)?) (?:2|FN) ?([A-Z][A-Z'-]+(?: [A-Z'-]+){0,2})(?: \d|$| [A-Z]{2,3}\b)`)
	named   = regexp.MustCompile(`(?i:\b(?:patient name|patient|insured name|named insured|policyholder|full name|name of (?:holder|insured)))\s?[:：]\s*(` + person + `)`)
	zhNamed = regexp.MustCompile(zhWho)

	// words that follow a name on forms and aren't part of it
	label = regexp.MustCompile(`(?i)^(?:surname|given|first|last|middle|names?|nationality|sex|gender|date|dob|birth|place|passport|visa|type|class|entries|issue|issuing|issued|expir\w*|exp|iss|code|country|document|number|no|id|address|age|policy|patient|of|phone|authority|annotation|signature|donor|end|rest|hgt|wgt|eyes|hair|license|mrn|physician|doctor)$`)

	grand = either(zhGrand, `\b(?:grand total|order total|invoice total|total (?:amount|paid|charged|price)|amount paid)\b`)
	plain = either(zhPlain, `\btotal\b`)
	due   = either(zhDue, `\b(?:amount due|total due|balance due|please pay)\b`)
	rent  = either(zhRent, `\b(?:monthly rent|rent per month|base rent)\b`)
	// what stands between the word and its amount
	money   = regexp.MustCompile(`^(?:[^\d$€£¥￥]{0,24}?|.{0,90}?` + zhSmall + `[^\d]{0,8}?)` + sum)
	notThat = regexp.MustCompile(`^\s*(?:tax|sav|items?|disc|qty|before|excl|number|units)`)
	partial = regexp.MustCompile(`(?:sub|sub-|sub |tax |items? )$`)

	bought  = either(zhBought, `\b(?:order(?:ed)? (?:date|on|placed)|purchase date|date of purchase|purchased on|invoice date|date of issue|transaction date|sale date|date)\b`)
	shortY  = regexp.MustCompile(`\b(\d{1,2}/\d{1,2}/)(\d{2})\b([^/\d]|$)`)
	lasting = either(zhLasting, `\b(?:warranty(?: period)?\s?:?\s?(?:of )?(\d{1,2}|one|two|three|five)[ -](year|month)s?|(\d{1,2}|one|two|three|five)[ -](year|month)s? (?:limited |manufacturer'?s? |standard ){0,2}warranty)\b`)
	offered = either(zhOffered, `\b(?:extend\w*|optional|available|add|plan|upgrade|protection)\b`)

	seller = regexp.MustCompile(zhSeller)
	firm   = regexp.MustCompile(`^(?:[A-Z][\w&'’.-]* ){1,4}(?:Inc|LLC|Ltd|Corp|Store|Market|Supermarket|Pharmacy|Restaurant|Cafe)\b`)
	brand  = regexp.MustCompile(`(?i)\b(?:sony|apple|samsung|lg|panasonic|canon|nikon|fujifilm|dell|hp|lenovo|asus|acer|microsoft|google|bose|jbl|dyson|philips|epson|brother|logitech|garmin|dji|gopro|nintendo|synology|xiaomi|huawei|anker|tcl|hisense|whirlpool|bosch|ge|kitchenaid|makita|dewalt)\b`)
	wares  = regexp.MustCompile(zhWares)
	halt   = regexp.MustCompile(`(?i)^(?:qty|quantity|price|unit|sku|item|model|serial|s/n|total|subtotal|warranty|tax|each|ea|x\d+|color|order|date|store|inc|llc|support|invoice|receipt|card|pay|care|and|or|is|are|the|to|from|for|\d[\d,.]*|[$€£¥].*)$`)
)

// stores as they are written on receipts, and how to show them
var stores = func() (out []struct {
	in   *regexp.Regexp
	name string
}) {
	for _, name := range append(strings.Split("Best Buy|Costco|Walmart|Target|Amazon|Apple Store|Home Depot|Lowe's|IKEA|Trader Joe's|Whole Foods|Walgreens|CVS|Micro Center|B&H|Newegg|eBay|Kroger|Safeway|Publix|H Mart|99 Ranch|Macy's|Nordstrom|Staples|Office Depot|Starbucks|McDonald's|Uniqlo|Sam's Club|GameStop|Wayfair", "|"), strings.Split(zhStores, "|")...) {
		p := strings.ReplaceAll(regexp.QuoteMeta(name), "'", "['’]?")
		p = strings.ReplaceAll(p, " ", `\s?`)
		if name[0] < 0x80 {
			p = `(?i)\b` + p + `\b`
		}
		out = append(out, struct {
			in   *regexp.Regexp
			name string
		}{regexp.MustCompile(p), name})
	}
	return
}()

// facts fills in what the text says about a document of a known kind.
func (p *Paper) facts(body string) {
	switch p.Group {
	case "id":
		p.Who = holder(body)
		if day := machineDay(body); day != "" && (p.Kind == "passport" || p.Kind == "visa") {
			p.End = day
		}
	case "health", "cover":
		p.Who = holder(body)
	case "home":
		text := lower(body)
		if p.Kind == "lease" {
			p.Total = after(rent, text, body)
		} else if p.Kind == "utility" {
			if p.Total = after(due, text, body); p.Total == "" {
				p.Total = altogether(text, body)
			}
		}
	case "money":
		text := lower(body)
		p.Item, p.Store = item(body), store(body)
		if p.Kind != "warranty" {
			p.Total = altogether(text, body)
			p.Begin = boughtOn(text)
		} else if p.Begin == "" {
			p.Begin = boughtOn(text)
		}
		if p.End == "" {
			p.End = coveredTo(text, p.Begin)
		}
	}
}

// holder is the person a document belongs to.
func holder(body string) string {
	if m := mrzName.FindStringSubmatch(body); m != nil {
		return title(strings.ReplaceAll(m[2]+" "+m[1], "<", " "))
	}
	if m := zhNamed.FindStringSubmatch(body); m != nil && !zhNoName.MatchString(m[1]) {
		return m[1]
	}
	if a, b := family.FindStringSubmatch(body), given.FindStringSubmatch(body); a != nil && b != nil {
		if a, b := onlyName(a[1]), onlyName(b[1]); a != "" && b != "" {
			return title(b + " " + a)
		}
	}
	if m := cardTwo.FindStringSubmatch(body); m != nil {
		if a, b := onlyName(m[1]), onlyName(m[2]); a != "" && b != "" {
			return title(b + " " + a)
		}
	}
	if m := named.FindStringSubmatch(body); m != nil {
		if s := onlyName(m[1]); strings.Contains(s, " ") {
			return title(s)
		}
	}
	return ""
}

// onlyName stops at the first word that is the next label of the form.
func onlyName(s string) string {
	var out []string
	for _, w := range strings.Fields(s) {
		if label.MatchString(strings.Trim(w, ",")) {
			break
		}
		out = append(out, w)
	}
	return strings.Trim(strings.Join(out, " "), ",")
}

// title writes JOHN DOE as John Doe; names already in small letters stay.
func title(s string) string {
	if strings.ToUpper(s) != s {
		return s
	}
	out, first := []rune(strings.ToLower(s)), true
	for i, r := range out {
		if first {
			out[i] = unicode.ToUpper(r)
		}
		first = r == ' ' || r == '-' || r == '\''
	}
	return string(out)
}

// machineDay is the last day in the lines for machines. Its check digit has to be right, so a misread one is not used.
func machineDay(body string) string {
	for _, m := range mrzDays.FindAllStringSubmatch(body, 5) {
		n := 0
		for i, w := range []int{7, 3, 1, 7, 3, 1} {
			n += int(m[1][i]-'0') * w
		}
		if d, err := time.Parse("20060102", "20"+m[1]); err == nil && n%10 == int(m[2][0]-'0') {
			return d.Format(time.DateOnly)
		}
	}
	return ""
}

// after is the first amount that follows the word.
func after(word *regexp.Regexp, text, body string) string {
	for _, m := range word.FindAllStringIndex(text, 20) {
		if a := money.FindStringSubmatchIndex(text[m[1]:]); a != nil && worth(text[m[1]+a[2]:m[1]+a[3]]) > 0 {
			return priced(body[m[1]+a[2]:m[1]+a[3]], body)
		}
	}
	return ""
}

// altogether is the whole amount: what is called so clearly, else the largest one called a total, else what is due.
func altogether(text, body string) string {
	if s := after(grand, text, body); s != "" {
		return s
	}
	best, most := "", 0.0
	for _, m := range plain.FindAllStringIndex(text, 20) {
		if partial.MatchString(text[:m[0]]) || notThat.MatchString(text[m[1]:]) {
			continue
		}
		if a := money.FindStringSubmatchIndex(text[m[1]:]); a != nil {
			s := body[m[1]+a[2] : m[1]+a[3]]
			if n := worth(s); n > most {
				best, most = s, n
			}
		}
	}
	if best != "" {
		return priced(best, body)
	}
	return after(due, text, body)
}

func worth(s string) float64 {
	n, _ := strconv.ParseFloat(strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r == '.' {
			return r
		}
		return -1
	}, s), 64)
	return n
}

// priced gives an amount written without a currency the only one used in the text.
func priced(s, body string) string {
	s = strings.NewReplacer("￥", "¥", " ", "").Replace(s)
	if s[0] < '0' || s[0] > '9' || strings.ContainsAny(s, zhYuan+"UuCcRrEe") {
		return s
	}
	var used []string
	for _, c := range []string{"$", "€", "£", "¥"} {
		if strings.Contains(strings.ReplaceAll(body, "￥", "¥"), c) {
			used = append(used, c)
		}
	}
	if len(used) == 1 {
		return used[0] + s
	}
	return s
}

// boughtOn is the day something was bought: the one named so, or the only one there is.
func boughtOn(text string) string {
	text = shortY.ReplaceAllString(text, "${1}20${2}${3}")
	all := slices.DeleteFunc(stamps(text), func(d stamp) bool { return d.vague })
	for _, m := range bought.FindAllStringIndex(text, 20) {
		for _, d := range all {
			if d.from >= m[1] && d.from-m[1] < 30 {
				if between := text[m[1]:d.from]; !cueEnd.MatchString(between) && !cueEnd.MatchString(text[max(0, m[0]-12):m[0]]) {
					return d.at.Format(time.DateOnly)
				}
			}
		}
	}
	for _, d := range all {
		if !d.at.Equal(all[0].at) {
			return ""
		}
	}
	if len(all) == 0 {
		return ""
	}
	return all[0].at.Format(time.DateOnly)
}

// coveredTo is the last day of a warranty said to last some years from the day of buying.
func coveredTo(text, from string) string {
	at, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return ""
	}
	for _, m := range lasting.FindAllStringSubmatchIndex(text, 5) {
		if offered.MatchString(text[max(0, m[0]-30):m[0]]) || offered.MatchString(text[m[1]:min(len(text), m[1]+20)]) {
			continue
		}
		var got []string
		for i := 2; i < len(m); i += 2 {
			if m[i] >= 0 {
				got = append(got, text[m[i]:m[i+1]])
			}
		}
		n, err := strconv.Atoi(got[0])
		if err != nil {
			n = map[string]int{"one": 1, "two": 2, "three": 3, "five": 5}[got[0]] + zhNumbers[got[0]]
		}
		if n < 1 || n > 36 {
			continue
		}
		if strings.HasPrefix(got[1], "year") || got[1] == zhYear {
			n *= 12
		}
		return at.AddDate(0, n, 0).Format(time.DateOnly)
	}
	return ""
}

func store(body string) string {
	if m := seller.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	head := body[:min(len(body), opening)]
	name, at := "", len(head)
	for _, s := range stores {
		if m := s.in.FindStringIndex(head); m != nil && m[0] < at {
			name, at = s.name, m[0]
		}
	}
	if name != "" {
		return name
	}
	return firm.FindString(head)
}

// item is the thing bought, when it has a known brand or a form says so.
func item(body string) string {
	if m := wares.FindStringSubmatch(body); m != nil {
		for _, s := range m[1:] {
			if s != "" {
				return s
			}
		}
	}
	for _, m := range brand.FindAllStringIndex(body, 5) {
		words := []string{body[m[0]:m[1]]}
		for _, w := range strings.Fields(body[m[1]:min(len(body), m[1]+80)]) {
			if halt.MatchString(strings.Trim(w, ",.:;")) || len(words) == 5 {
				break
			}
			words = append(words, strings.Trim(w, ",;"))
			if strings.HasSuffix(w, ",") || strings.HasSuffix(w, ";") {
				break
			}
		}
		if len(words) > 1 {
			return strings.ToValidUTF8(strings.Join(words, " "), "")
		}
	}
	return ""
}
