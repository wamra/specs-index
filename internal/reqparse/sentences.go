package reqparse

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// sent is a byte range of the text a segmenter was given, End exclusive,
// trimmed of white space.
type sent struct{ Start, End int }

// abbreviations never end a sentence when followed by a dot. Single letters
// (initials) and dotted forms (e.g, i.e, U.S) are handled apart.
var abbreviations = map[string]bool{
	"vs": true, "approx": true, "fig": true, "figs": true, "sec": true, "dr": true, "mr": true, "mrs": true,
	"ms": true, "inc": true, "ltd": true, "cf": true, "al": true, "ref": true, "refs": true, "est": true,
	"vol": true, "eq": true, "st": true, "jr": true, "sr": true, "prof": true, "dept": true, "incl": true,
	"excl": true, "resp": true, "ca": true, "viz": true, "pp": true, "max": true, "min": true, "corp": true,
	"co": true, "no": true, "nos": true, "tel": true, "ext": true, "avg": true, "misc": true, "para": true,
}

// segment splits text into sentences. A sentence ends at ".", "!" or "?"
// (with any closing quote or bracket) followed by white space and a capital
// letter, digit, quote or bracket, unless the dot ends an abbreviation, an
// initial or a number's "No.". A line break alone never ends a sentence, so
// wrapped lines and list items spanning lines stay whole; lettered lines and
// lines that each state a requirement are divided (splitLettered,
// splitNormative).
func segment(text string) []sent {
	var out []sent
	start := 0
	emit := func(end int) {
		s, e := trimBounds(text, start, end)
		if e > s {
			for _, l := range splitLettered(text, sent{s, e}) {
				out = append(out, splitNormative(text, l)...)
			}
		}
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '.' && c != '!' && c != '?' {
			continue
		}
		j := i + 1
		for j < len(text) && strings.IndexByte(`)"'`+"]", text[j]) >= 0 {
			j++
		}
		if j < len(text) && !isSpaceByte(text[j]) {
			continue // "3.2", "e.g.x", "file.txt"
		}
		k := j
		for k < len(text) && isSpaceByte(text[k]) {
			k++
		}
		if k < len(text) {
			r, _ := utf8.DecodeRuneInString(text[k:])
			if unicode.IsLower(r) {
				continue
			}
			if c == '.' && endsAbbreviation(text, i, k) {
				continue
			}
		}
		emit(j)
		start = j
		i = j - 1
	}
	emit(len(text))
	return out
}

func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// trimBounds narrows [from, to) of s past white space at both ends: ASCII
// white space and the non-breaking space.
func trimBounds(s string, from, to int) (int, int) {
	for from < to {
		if isSpaceByte(s[from]) {
			from++
		} else if strings.HasPrefix(s[from:to], "\u00a0") {
			from += 2
		} else {
			break
		}
	}
	for to > from {
		if isSpaceByte(s[to-1]) {
			to--
		} else if strings.HasSuffix(s[from:to], "\u00a0") {
			to -= 2
		} else {
			break
		}
	}
	return from, to
}

// letteredLine matches the start of a line of a lettered sub-item: "(a) ",
// "b) ", "(iv) ".
var letteredLine = regexp.MustCompile(`^[ \t]*\(?(?:[a-z]|[ivx]{1,4})\)[ \t\x{a0}]+`)

// splitLettered cuts a sentence at every line that starts a lettered
// sub-item, so "(a) ...\n(b) ..." gives one piece per item.
func splitLettered(text string, s sent) []sent {
	var out []sent
	start := s.Start
	for i := s.Start; i < s.End; i++ {
		if text[i] != '\n' || i+1 >= s.End || !letteredLine.MatchString(text[i+1:s.End]) {
			continue
		}
		f, t := trimBounds(text, start, i)
		if t > f {
			out = append(out, sent{f, t})
		}
		start = i + 1
	}
	f, t := trimBounds(text, start, s.End)
	if t > f {
		out = append(out, sent{f, t})
	}
	return out
}

// endsAbbreviation reports whether the dot at text[dot] ends an abbreviation,
// an initial, or "No." before a number (next is the next word's offset).
func endsAbbreviation(text string, dot, next int) bool {
	i := dot
	for i > 0 && (isAlnum(text[i-1]) || text[i-1] == '.') {
		i--
	}
	word := text[i:dot]
	if word == "" {
		return false
	}
	if strings.Contains(word, ".") {
		return true // e.g, i.e, U.S
	}
	low := strings.ToLower(word)
	if len(word) == 1 && unicode.IsLetter(rune(word[0])) {
		return true // an initial: "J. Lee"
	}
	if low == "no" || low == "nos" {
		return next < len(text) && text[next] >= '0' && text[next] <= '9'
	}
	return abbreviations[low] && low != "no" && low != "nos"
}

var (
	modalRe  = regexp.MustCompile(`(?i)\b(shall|must|should|will|may)(\s+not)?\b`)
	storyRe  = regexp.MustCompile(`(?is)^as\s+(?:an?|the|one)\s+.{2,120}?[, ]\s*i\s+(?:want|need|would\s+like|am\s+able|can)\b`)
	givenRe  = regexp.MustCompile(`(?is)^given\b.+\bthen\b`)
	whenThen = regexp.MustCompile(`(?is)^when\b.+\bthen\b`)
	earsRe   = regexp.MustCompile(`(?i)^(while|when|where|if)\b`)
	earsMore = regexp.MustCompile(`(?i),\s*(?:while|when|where|if)\b`)
	labelRe  = regexp.MustCompile(`^[A-Za-z][A-Za-z ]{0,24}:\s+`)
	// subjects that make a weak modal ("will", "may", "should") prose about
	// people or the document, not a statement about the system
	weakSubjectRe = regexp.MustCompile(`(?i)\b(we|i|our|ours|us|team|teams|lead|leads|manager|managers|sponsor|sponsors|reader|readers|committee|board|everyone|nobody|someone|document|draft|project|section|chapter|appendix|` +
		`vendor|vendors|supplier|suppliers|contractor|contractors|studio|auditor|auditors|consultant|consultants|stakeholder|stakeholders|phase|phases|milestone|workshop|meeting|sprint|budget)\b`)
	// perfect forms are history ("must have been ...", "will have been ...")
	perfectRe     = regexp.MustCompile(`(?i)^\s+(?:have|has)\s+(?:been|had|being)\b`)
	weakPerfectRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+have\s+\w+ed\b`)
	// verbs that make a weak modal a statement about people or a plan
	narrativeVerbRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+(?:attend|discuss|decide|consider|notice|circulate|visit|travel|hire|be\s+(?:asked|told|invited|consulted))\b`)
	planTimeRe      = regexp.MustCompile(`(?i)\b(?:tomorrow|yesterday|again|soon|by\s+(?:then|now)|(?:next|last)\s+(?:week|weekend|month|quarter|year|sprint|release|time)|this\s+(?:week|month|quarter|year)|` +
		`(?:in|by|on|during|until|from|since|after)\s+(?:early\s+|late\s+|mid\s*)?(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?|monday|tuesday|wednesday|thursday|friday|saturday|sunday)\b|` +
		`(?:in|by|since)\s+(?:19|20)\d\d\b)`)
	hedgeRe        = regexp.MustCompile(`(?i)\b(?:(?:take|takes|run|runs)\s+longer|slip|slips|than\s+(?:planned|expected|anticipated)|if\s+(?:the\s+)?budget)\b`)
	titledPersonRe = regexp.MustCompile(`^(?:Dr|Mr|Mrs|Ms|Prof|Nurse|Captain|Director|Chair)\.?\s+[A-Z]\w+\s+(?:will|may|should)\b`)
	planSectionRe  = regexp.MustCompile(`^(?:minutes(?:\s+of\s+.*)?|actions?|action\s+items?|attendees|schedule|plan|project\s+plan|background|history|timeline|agenda|next\s+steps|decisions?|notes|meeting\s+notes)$`)
	subordinators  = regexp.MustCompile(`(?i)^(unless|if|when|while|where|because|so|that|which|until|after|before|once|whenever|provided|although|though|as)\b`)
	splitSepRe     = regexp.MustCompile(`(?i),\s*(?:and|or)\s+|;\s*(?:and|or)?\s*|,\s+|\s+(?:and|or)\s+`)
)

// Rule names reported as the detection rule.
const (
	RuleKeywordStrong = "keyword:strong" // shall, must
	RuleKeywordWeak   = "keyword:weak"   // should, will, may
	RuleEARS          = "ears"
	RuleStory         = "user-story"
	RuleGWT           = "given-when-then"
	RuleTableRow      = "table-row"
)

// match is how a sentence qualifies as a requirement.
type match struct {
	Rule   string
	Modal  string // lower-case, "shall not" when negated; "" for story and given/when/then
	Caps   bool   // the modal was written in capitals (RFC 8174)
	Strong bool
	modals []modalHit
}

type modalHit struct {
	start, end int
	text       string
	strong     bool
}

// labelEnd returns the offset after a short "Label: " that starts the
// sentence (such as "Acceptance: "), or 0.
func labelEnd(s string) int {
	loc := labelRe.FindStringIndex(s)
	if loc == nil {
		return 0
	}
	if modalRe.MatchString(s[:loc[1]]) || strings.TrimSpace(s[loc[1]:]) == "" {
		return 0
	}
	return loc[1]
}

// validModals returns the normative keywords of s that count: not inside
// quotes, not a month, and for the weak ones with a system-like subject.
func validModals(s string) []modalHit {
	var out []modalHit
	for _, m := range modalRe.FindAllStringSubmatchIndex(s, -1) {
		word := s[m[2]:m[3]]
		full := s[m[0]:m[1]]
		low := strings.ToLower(word)
		if m[0] > 0 && (s[m[0]-1] == '\'' || s[m[0]-1] == '"' || s[m[0]-1] == '`') &&
			m[1] < len(s) && (s[m[1]] == '\'' || s[m[1]] == '"' || s[m[1]] == '`') {
			continue
		}
		if word == "May" {
			if rest := strings.TrimLeft(s[m[1]:], " "); rest != "" && isDigit(rest[0]) {
				continue // the month
			}
		}
		strong := low == "shall" || low == "must"
		after := s[m[1]:]
		if perfectRe.MatchString(after) {
			continue // "must have been installed in 2009": history, not an obligation
		}
		if !strong {
			if weakPerfectRe.MatchString(after) || narrativeVerbRe.MatchString(after) ||
				planTimeRe.MatchString(s) || hedgeRe.MatchString(s) || titledPersonRe.MatchString(s) {
				continue
			}
		}
		if !strong {
			before := s[:m[0]]
			if i := strings.LastIndexAny(before, ",;:"); i >= 0 {
				before = before[i+1:]
			}
			words := strings.Fields(before)
			if len(words) > 8 {
				words = words[len(words)-8:]
			}
			if weakSubjectRe.MatchString(strings.Join(words, " ")) {
				continue
			}
		}
		text := strings.ToLower(strings.Join(strings.Fields(full), " "))
		out = append(out, modalHit{start: m[0], end: m[1], text: text, strong: strong})
	}
	return out
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// classify decides whether a sentence is a requirement and by which rule. s
// is the sentence without a leading label.
func classify(s string) (match, bool) {
	t := strings.TrimSpace(s)
	if t == "" || strings.HasSuffix(t, "?") {
		return match{}, false
	}
	if storyRe.MatchString(t) {
		return match{Rule: RuleStory}, true
	}
	if givenRe.MatchString(t) {
		return match{Rule: RuleGWT}, true
	}
	ms := validModals(t)
	var strong *modalHit
	for i := range ms {
		if ms[i].strong {
			strong = &ms[i]
			break
		}
	}
	if whenThen.MatchString(t) && strong == nil {
		return match{Rule: RuleGWT}, true
	}
	if len(ms) == 0 {
		return match{}, false
	}
	first := ms[0]
	m := match{Modal: first.text, Caps: isCaps(t[first.start:first.end]), Strong: first.strong, modals: ms}
	if strong != nil && earsRe.MatchString(t) {
		m.Rule = RuleEARS
		m.Modal, m.Strong = strong.text, true
		m.Caps = isCaps(t[strong.start:strong.end])
		return m, true
	}
	if m.Strong {
		m.Rule = RuleKeywordStrong
	} else {
		m.Rule = RuleKeywordWeak
	}
	return m, true
}

func isCaps(s string) bool { return strings.ToUpper(s) == s && hasLetter(s) }

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// clauses splits a matched sentence into clause spans (offsets in s) when it
// holds several normative clauses joined by "and", "or", a comma or a
// semicolon, each with its own normative keyword. A keyword inside one
// predicate ("shall list orders and refunds") does not split.
func clauses(s string, m match) []sent {
	whole := []sent{{0, len(s)}}
	if m.Rule != RuleKeywordStrong && m.Rule != RuleKeywordWeak && m.Rule != RuleEARS {
		return whole
	}
	if len(m.modals) < 2 {
		return whole
	}
	seps := splitSepRe.FindAllStringIndex(s, -1)
	cuts := []int{0}
	var gaps [][2]int
	for i := 1; i < len(m.modals); i++ {
		prev, cur := m.modals[i-1], m.modals[i]
		pick := -1
		for k := len(seps) - 1; k >= 0; k-- {
			if seps[k][0] >= prev.end && seps[k][1] <= cur.start {
				pick = k
				break
			}
		}
		if pick < 0 {
			continue
		}
		if subordinators.MatchString(strings.TrimSpace(s[seps[pick][1]:cur.start])) {
			continue
		}
		gaps = append(gaps, [2]int{seps[pick][0], seps[pick][1]})
		cuts = append(cuts, seps[pick][1])
	}
	if len(gaps) == 0 {
		return whole
	}
	var out []sent
	for i, from := range cuts {
		to := len(s)
		if i < len(gaps) {
			to = gaps[i][0]
		}
		for from < to && isSpaceByte(s[from]) {
			from++
		}
		for to > from && isSpaceByte(s[to-1]) {
			to--
		}
		if to > from {
			out = append(out, sent{from, to})
		}
	}
	return out
}
