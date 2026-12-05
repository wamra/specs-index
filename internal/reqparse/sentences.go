package reqparse

import (
	"regexp"
	"slices"
	"sort"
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
			if unicode.IsLower(r) && !camelStart.MatchString(text[k:]) {
				continue
			}
			if c == '.' && endsAbbreviation(text, i, k) && !breaksAfterShort(text, i, k) {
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

// storyWant is what a story's speaker says after "I".
const storyWant = `(?:\s+(?:want|need|wish|would\s+(?:like|love)|am\s+able|can)|['’]d\s+(?:like|love))`

var (
	// camelStart is a name that starts a sentence in lower case: eBay, iOS.
	camelStart = regexp.MustCompile(`^[a-z][A-Z]`)
	// sentenceOpener starts a sentence beyond doubt; names rarely do
	sentenceOpener = regexp.MustCompile(`^(?:The|Each|Every|All|No|It|This|These|If|When|While|Where)\s`)
	// shortWords may end a sentence as well as shorten a word: a unit, a
	// company form or a letter naming a zone or a grade
	shortWords = map[string]bool{"sec": true, "min": true, "max": true, "avg": true, "ext": true, "co": true,
		"inc": true, "ltd": true, "corp": true, "dept": true, "al": true}
)

// breaksAfterShort reports whether a sentence ends at the dot of a single
// letter or of a short word that can end a sentence: what follows opens one.
func breaksAfterShort(text string, dot, next int) bool {
	i := dot
	for i > 0 && (isAlnum(text[i-1]) || text[i-1] == '.') {
		i--
	}
	word := text[i:dot]
	return (len(word) == 1 || shortWords[strings.ToLower(word)]) && sentenceOpener.MatchString(text[next:])
}

var (
	modalRe = regexp.MustCompile(`(?i)\b(shall|must|should|will|may)(\s+not)?\b`)
	storyRe = regexp.MustCompile(`(?is)^(?:in\s+order\s+to\s+.{3,200}?,\s*)?as\s+(?:an?|the|one)\s+.{2,120}?[, ]\s*i` + storyWant + `\b`)
	// inOrderRe is a story told from its goal: "In order to X, the Y needs Z"
	inOrderRe = regexp.MustCompile(`(?is)^in\s+order\s+to\s+.{3,200}?,\s*(?:the|a|an|each|every)\s+([^,.;]{2,60}?)\s+(?:needs?|requires?|wants?)\s`)
	givenRe   = regexp.MustCompile(`(?is)^given\b.+\bthen\b`)
	whenThen  = regexp.MustCompile(`(?is)^when\b.+\bthen\b`)
	earsRe    = regexp.MustCompile(`(?i)^(while|when|where|if)\b`)
	earsMore  = regexp.MustCompile(`(?i),\s*(?:while|when|where|if)\b`)
	labelRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z ]{0,24}:\s+`)
	// subjects that make a weak modal ("will", "may", "should") prose about
	// people or the document, not a statement about the system
	weakSubjectRe = regexp.MustCompile(`(?i)\b(we|i|our|ours|us|team|teams|lead|leads|manager|managers|sponsor|sponsors|reader|readers|committee|board|everyone|nobody|someone|document|draft|project|section|chapter|appendix|` +
		`vendor|vendors|supplier|suppliers|contractor|contractors|studio|auditor|auditors|consultant|consultants|stakeholder|stakeholders|phase|phases|milestone|workshop|meeting|sprint|budget)\b`)
	// perfect forms are history ("must have been ...", "will have been ...")
	perfectRe     = regexp.MustCompile(`(?i)^\s+(?:have|has)\s+(?:been|had|being)\b`)
	weakPerfectRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+have\s+\w+ed\b`)
	// verbs that make a weak modal a statement about people or a plan
	narrativeVerbRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+(?:attend|discuss|decide|consider|notice|circulate|visit|travel|hire|be\s+(?:asked|told|invited|consulted))\b`)
	// "may attend up to three": a limit on a right, not news about a meeting
	attendLimitRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+attend\s+(?:up\s+to|at\s+most|at\s+least|no\s+more\s+than|more\s+than|a\s+maximum|[0-9]|one\b|two\b|three\b|four\b|five\b)`)
	// being somewhere or not: news about a person when a name is the subject
	presenceRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+(?:be\s+able\s+to\s+)?(?:join\s+(?:late|later|us|remotely|online|by\s|from\s)|dial\s+in|drop\s+in|call\s+in|be\s+(?:late|away|absent|off)\b|miss\b|leave\s+early|arrive\s+late)`)
	// ... and about a person whoever is named
	leaveRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+(?:be\s+on\s+(?:annual\s+|sick\s+|parental\s+)?(?:leave|holiday|vacation)\b|(?:join|miss|skip)\s+(?:the|this|that|next|our)\s+(?:next\s+)?(?:meeting|call|workshop|briefing|stand-?up|rehearsal)\b)`)
	// a bare personal name: one or two capitalised words, no article, not a plural
	nameRe     = regexp.MustCompile(`^(?:[A-Z][a-z'-]+\s+)?[A-Z][a-z'-]*(?:[a-rt-z]|is|as)$`)
	articled   = regexp.MustCompile(`^(?:The|A|An|Each|Every|All|Any|No|Some|This|That|These|Those|It|They|Only)\b`)
	planTimeRe = regexp.MustCompile(`(?i)\b(?:tomorrow|yesterday|soon|by\s+(?:then|now)|(?:next|last)\s+(?:week|weekend|month|quarter|year|sprint|release|time)|this\s+(?:week|month|quarter|year)|` +
		`(?:in|by|on|during|until|from|since|after)\s+(?:early\s+|late\s+|mid\s*)?(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?|monday|tuesday|wednesday|thursday|friday|saturday|sunday)\b|` +
		`(?:in|by|since)\s+(?:19|20)\d\d\b)`)
	againRe  = regexp.MustCompile(`(?i)\bagain\b`)
	longerRe = regexp.MustCompile(`(?i)\b(?:take|takes|run|runs)\s+longer\b`)
	hedgeRe  = regexp.MustCompile(`(?i)\b(?:slip|slips|than\s+(?:planned|expected|anticipated)|if\s+(?:the\s+)?budget)\b`)
	// a condition that takes longer is not a hedge about a plan
	conditionRe    = regexp.MustCompile(`(?i)\b(?:if|when|whenever|where|unless)\b`)
	inMayRe        = regexp.MustCompile(`\b(?:[Ii]n|[Bb]y|[Dd]uring|[Uu]ntil|[Ss]ince)\s+May\b`)
	asSoonAsRe     = regexp.MustCompile(`(?i)\bas\s+soon\s+as\b`)
	titledPersonRe = regexp.MustCompile(`^(?:Dr|Mr|Mrs|Ms|Prof|Nurse|Captain|Director|Chair)\.?\s+[A-Z]\w+\s+(?:will|may|should)\b`)
	planSectionRe  = regexp.MustCompile(`^(?:minutes(?:\s+of\s+.*)?|actions?|action\s+items?|attendees|schedule|plan|project\s+plan|background|history|timeline|agenda|next\s+steps|decisions?|notes|meeting\s+notes)$`)
	subordinators  = regexp.MustCompile(`(?i)^(unless|if|when|while|where|because|so|that|which|until|after|before|once|whenever|provided|although|though|as)\b`)
	splitSepRe     = regexp.MustCompile(`(?i),\s*(?:and|or)\s+|;\s*(?:and|or)?\s*|,\s+|\s+(?:and|or)\s+`)
)

// Rule names reported as the detection rule.
const (
	RuleKeywordStrong  = "keyword:strong"  // shall, must
	RuleKeywordWeak    = "keyword:weak"    // should, will, may
	RuleKeywordPassive = "keyword:passive" // is to be done, are to be done
	RuleEARS           = "ears"
	RuleStory          = "user-story"
	RuleGWT            = "given-when-then"
	RuleTableRow       = "table-row"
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
	passive    bool // "is to be done"
}

// obliges reports whether the keyword states an obligation outright.
func (h modalHit) obliges() bool { return h.strong || h.passive }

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
	hits, _, _ := readModals(s)
	return hits
}

// setAside reports whether the rules read keywords in s and took none of them
// as an obligation because each is reported speech, talk about the word,
// history or a timetable ("must have been ...", "must have finished by
// June"), what a person does or where one will be, or a plan or date. A
// keyword set aside for another reason (a subject that names people) leaves
// the question open.
func setAside(s string) bool {
	hits, aside, other := readModals(s)
	return len(hits) == 0 && aside > 0 && other == 0
}

// readModals returns the keywords of s that count, and how many do not: aside
// for one of the reasons of setAside, other for any other reason. The month
// May is no keyword.
func readModals(s string) (out []modalHit, aside, other int) {
	from, to := reportedWords(s)
	reported := func(off int) bool { return from >= 0 && off > from && off < to }
	for _, m := range modalRe.FindAllStringSubmatchIndex(s, -1) {
		word := s[m[2]:m[3]]
		full := s[m[0]:m[1]]
		low := strings.ToLower(word)
		isAside := mentioned(s, m[0], m[1]) || reported(m[0])
		if isAside && word != "May" {
			aside++
			continue
		}
		if word == "May" {
			if rest := strings.TrimLeft(s[m[1]:], " "); rest != "" && isDigit(rest[0]) {
				continue // the month
			}
			if loc := inMayRe.FindAllStringIndex(s[:m[1]], -1); loc != nil && loc[len(loc)-1][1] == m[1] {
				continue // "held in May"
			}
		}
		if isAside {
			aside++
			continue
		}
		strong := low == "shall" || low == "must"
		after := s[m[1]:]
		if perfectRe.MatchString(after) || scheduled(s, after) {
			aside++
			continue // "must have been installed in 2009", "must have finished by June": history or a timetable
		}
		if !strong {
			if weakPerfectRe.MatchString(after) || narrative(s[:m[0]], after) || planned(s, m[1], low) {
				aside++
				continue
			}
			subject := subjectBefore(s, m[0])
			if low == "may" && permissionRe.MatchString(s) {
				// "may view but may not edit" grants and withholds a right,
				// whoever holds it
				if firstPersonRe.MatchString(subject) {
					other++
					continue
				}
			} else if aboutPeople(subject) {
				other++
				continue
			}
		}
		text := strings.ToLower(strings.Join(strings.Fields(full), " "))
		out = append(out, modalHit{start: m[0], end: m[1], text: text, strong: strong})
	}
	passive, passiveAside, passiveOther := passiveHits(s)
	aside, other = aside+passiveAside, other+passiveOther
	for _, h := range passive {
		if reported(h.start) {
			aside++
		} else {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out, aside, other
}

// planned reports whether a weak keyword ending at end speaks of a plan, a
// date or a named person.
func planned(s string, end int, word string) bool {
	if planTimeRe.MatchString(asSoonAsRe.ReplaceAllString(s, "once")) || inMayRe.MatchString(s) || hedgeRe.MatchString(s) || titledPersonRe.MatchString(s) {
		return true
	}
	if word != "should" && againRe.MatchString(s) {
		return true // "will not be migrated again"; "should try again" is behaviour
	}
	if loc := longerRe.FindStringIndex(s); loc != nil {
		return loc[0] < end || !conditionRe.MatchString(s[end:loc[0]])
	}
	return false
}

// narrative reports whether a weak keyword, preceded by before and followed
// by after, says what a person does or where a person will be.
func narrative(before, after string) bool {
	if narrativeVerbRe.MatchString(after) && !attendLimitRe.MatchString(after) || leaveRe.MatchString(after) {
		return true
	}
	if !presenceRe.MatchString(after) {
		return false
	}
	subject := strings.TrimSpace(subjectBefore(before, len(before)))
	return nameRe.MatchString(subject) && !articled.MatchString(subject)
}

var (
	// a past reporting verb with a "that" clause, perhaps after whom it was
	// told, or a bare clause after "said" and its like
	reportRe = regexp.MustCompile(`(?i)\b(?:(?:reminded|noted|said|mentioned|explained|argued|observed|commented|recalled|reiterated|pointed\s+out|warned|stressed|emphasi[sz]ed|insisted|announced|reported|stated|confirmed|added|complained)` +
		`(?:\s+(?:to\s+)?(?:everyone|everybody|us|them|all|him|her|(?:the|all)\s+[a-z]+)){0,2}\s+that\b|(?:said|argued|mentioned|explained)\s+(?:the|a|an|all|each|every|we|they|it|this|these)\b)`)
	passiveAuxRe = regexp.MustCompile(`(?i)\b(?:is|are|be|being)\s+$`)
)

// reportedWords returns the stretch of s that is what somebody said, when the
// sentence is that report: "Ana reminded everyone that ...". It runs from the
// reporting verb to the next semicolon; from is -1 when s reports nothing.
func reportedWords(s string) (from, to int) {
	loc := reportRe.FindStringIndex(s)
	if loc == nil {
		return -1, -1
	}
	subject := subjectBefore(s, loc[0])
	if strings.TrimSpace(subject) == "" || modalRe.MatchString(s[:loc[0]]) || passiveAuxRe.MatchString(s[:loc[0]]) ||
		describingRe.MatchString(subject) || subordinators.MatchString(strings.TrimSpace(s)) && !strings.HasPrefix(strings.ToLower(s), "as ") ||
		conditionRe.MatchString(subject) {
		return -1, -1 // "Once the guard has confirmed that ..., the gate shall open"
	}
	to = len(s)
	if i := strings.IndexByte(s[loc[1]:], ';'); i >= 0 {
		to = loc[1] + i
	}
	return loc[0], to
}

var (
	namesWordRe  = regexp.MustCompile(`(?i)\b(?:the|a)\s+(?:word|keyword|key\s+word|verb|modal(?:\s+verb)?)\s+["'\x60*_\x{201c}\x{2018}]*$`)
	usedAsVerbRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+be\b`)
	weUseRe      = regexp.MustCompile(`(?i)\b(?:we|this\s+[a-z]+)\s+(?:also\s+)?(?:use|uses|write|writes|say|says)\s+$`)
	definesRe    = regexp.MustCompile(`(?i)^["'\x60*_\x{201d}\x{2019}]*\s+(?:denotes|indicates|signifies|signals|means|marks|expresses|is\s+used|is\s+reserved|is\s+kept)\b`)
	quoteOpen    = []string{`"`, "'", "`", "\u201c", "\u2018"}
	quoteClose   = []string{`"`, "'", "`", "\u201d", "\u2019"}
)

// mentioned reports whether the keyword at s[from:to] is talked about, not
// used: quoted, called a word, defined, or what "we use".
func mentioned(s string, from, to int) bool {
	opened := slices.ContainsFunc(quoteOpen, func(q string) bool { return strings.HasSuffix(s[:from], q) })
	if opened && slices.ContainsFunc(quoteClose, func(q string) bool { return strings.HasPrefix(s[to:], q) }) {
		return true
	}
	named := namesWordRe.MatchString(s[:from]) && !usedAsVerbRe.MatchString(s[to:]) // "the word must be spelled out"
	return named || weUseRe.MatchString(s[:from]) || definesRe.MatchString(s[to:])
}

var (
	perfectDoneRe = regexp.MustCompile(`(?i)^(?:\s+not)?\s+have\s+(?:[a-z]+ly\s+)?(?:[a-z]+ed|left|gone|done|made|built|sent|paid|met|sold|bought|begun|written|taken|given|run|set)\b`)
	deadlineRe    = regexp.MustCompile(`\b(?i:by|before|until|in)\s+(?i:the\s+(?:end|start|beginning|middle)\s+of\s+)?(?i:early\s+|late\s+|mid-?)?` +
		`(?:(?i:january|february|march|april|june|july|august|september|october|november|december|monday|tuesday|wednesday|thursday|friday|saturday|sunday|spring|summer|autumn|winter|christmas|easter|next\s+(?:week|month|quarter|year))|May)\b`)
	recursRe = regexp.MustCompile(`(?i)\b(?:each|every|daily|nightly|weekly|monthly|yearly|annually)\b`)
)

// scheduled reports whether a keyword followed by after puts a finished action
// on a calendar: "must have finished the fit-out by May". A precondition ("must
// have passed the course before ...") and a recurring deadline are not.
func scheduled(s, after string) bool {
	return perfectDoneRe.MatchString(after) && deadlineRe.MatchString(s) && !recursRe.MatchString(s)
}

// subjectBefore returns the words a keyword at off follows: up to eight of its
// clause.
func subjectBefore(s string, off int) string {
	before := s[:off]
	if i := strings.LastIndexAny(before, ",;:"); i >= 0 {
		before = before[i+1:]
	}
	words := strings.Fields(before)
	if len(words) > 8 {
		words = words[len(words)-8:]
	}
	return strings.Join(words, " ")
}

// artefactNouns follow a word about people or plans that only says which
// thing is meant: "the project register", "the vendor portal".
var artefactNouns = regexp.MustCompile(`(?i)^[ -](?:register|system|service|portal|store|application|app|record|records|page|screen|module|database|dashboard|view|list|log|tool|interface|engine|api|form|panel|room)\b`)

// aboutPeople reports whether a subject names people, a document or a plan.
func aboutPeople(subject string) bool {
	for _, loc := range weakSubjectRe.FindAllStringIndex(subject, -1) {
		if !artefactNouns.MatchString(subject[loc[1]:]) {
			return true
		}
	}
	return false
}

var (
	permissionRe  = regexp.MustCompile(`(?is)\bmay\s+only\b|\bmay\b.+\bmay\s+not\b`)
	firstPersonRe = regexp.MustCompile(`(?i)\b(?:we|i|our|ours|us)\b`)

	// "is to be recorded": the passive obligation of many standards
	passiveRe = regexp.MustCompile(`(?i)\b(?:is|are)(?:\s+not)?\s+to\s+be\s+(?:(?:[a-z]+ly|always|never|also|first)\s+){0,2}([a-z]+)\b`)
	// a clause that describes rather than obliges
	describingRe = regexp.MustCompile(`(?i)\b(?:that|which|who|whose|what)\b`)
	// subjects that make "is to be" a statement of intent
	intentRe  = regexp.MustCompile(`(?i)\b(?:aim|aims|goal|goals|objective|objectives|hope|intention|ambition|idea)\s*$`)
	keyWordRe = regexp.MustCompile(`(?i)\bkey\s*words?\b`)
)

// participles that do not end in -ed.
var participles = wordSet("kept held sent shown given written made built run set read done taken chosen put drawn found paid sold told " +
	"withdrawn frozen hidden known laid left lit met shut split spread worn bound fed bought brought caught sought taught dealt lent " +
	"spent swept understood hung struck torn broken driven shaken forgotten overwritten rewritten undertaken overseen upheld withheld " +
	"reset cut led")

// openParticiples leave the matter open or express an expectation: nothing
// is obliged ("is to be determined" is flagged tbd where it belongs to a
// requirement).
var openParticiples = wordSet("determined confirmed decided defined resolved agreed expected hoped welcomed regretted praised desired wished seen")

func wordSet(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// passiveHits returns the passive obligations of s. They are filtered like
// weak keywords: about people, plans or dates they say what will happen.
// aside and other count the filtered ones, as readModals does.
func passiveHits(s string) (out []modalHit, aside, other int) {
	for _, m := range passiveRe.FindAllStringSubmatchIndex(s, -1) {
		p := strings.ToLower(s[m[2]:m[3]])
		if openParticiples[p] || !(participles[p] || len(p) > 3 && strings.HasSuffix(p, "ed")) {
			continue
		}
		subject := subjectBefore(s, m[0])
		if p == "interpreted" && keyWordRe.MatchString(s) || planned(s, m[1], "is") {
			aside++
			continue
		}
		if describingRe.MatchString(subject) || intentRe.MatchString(subject) || aboutPeople(subject) {
			other++
			continue
		}
		verb := "is"
		if s[m[0]] == 'a' || s[m[0]] == 'A' {
			verb = "are"
		}
		if strings.EqualFold(strings.Fields(s[m[0]:m[1]])[1], "not") {
			verb += " not"
		}
		out = append(out, modalHit{start: m[0], end: m[1], text: verb + " to be", passive: true})
	}
	return out, aside, other
}

var (
	// "If the tank is full, then the pump stops": EARS without a keyword
	ifThenRe = regexp.MustCompile(`(?is)^if\s+(.{3,200}?),\s*then\s+(.+)$`)
	// the consequence has a thing for its subject
	thingRe = regexp.MustCompile(`(?i)^(?:the|a|an|each|every|all|no|its|both)\s+`)
	// a conditional about people, the past or a possibility is not a behaviour
	notBehaviourRe = regexp.MustCompile(`(?i)\b(?:we|you|i|our|your|us|would|could|might|can|was|were|had)\b`)
	presentVerbRe  = regexp.MustCompile(`(?i)^(?:is|are|does|do|[a-z]*[a-rt-z]s)$`)
)

// ifThenBehaviour reports whether a sentence states what a thing does under a
// condition.
func ifThenBehaviour(t string) bool {
	m := ifThenRe.FindStringSubmatch(t)
	if m == nil || notBehaviourRe.MatchString(t) || strings.EqualFold(strings.TrimSpace(m[1]), "so") {
		return false
	}
	loc := thingRe.FindStringIndex(m[2])
	if loc == nil {
		return false
	}
	words := strings.Fields(m[2][loc[1]:])
	if len(words) > 5 {
		words = words[:5]
	}
	if aboutPeople(strings.Join(words, " ")) {
		return false
	}
	for _, w := range words[min(1, len(words)):] {
		if presentVerbRe.MatchString(strings.Trim(w, ".,;:")) {
			return true
		}
	}
	return false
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
	if m := inOrderRe.FindStringSubmatch(t); m != nil && !aboutPeople(m[1]) {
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
		if ifThenBehaviour(t) {
			return match{Rule: RuleEARS}, true
		}
		return match{}, false
	}
	first := ms[0]
	m := match{Modal: first.text, Caps: isCaps(t[first.start:first.end]), Strong: first.strong, modals: ms}
	obliging := strong
	for i := range ms {
		if obliging == nil && ms[i].passive {
			obliging = &ms[i]
		}
	}
	if obliging != nil && earsRe.MatchString(t) {
		m.Rule = RuleEARS
		m.Modal, m.Strong = obliging.text, obliging.strong
		m.Caps = isCaps(t[obliging.start:obliging.end])
		return m, true
	}
	switch {
	case m.Strong:
		m.Rule = RuleKeywordStrong
	case first.passive:
		m.Rule = RuleKeywordPassive
	default:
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
	if m.Rule != RuleKeywordStrong && m.Rule != RuleKeywordWeak && m.Rule != RuleKeywordPassive && m.Rule != RuleEARS {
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
