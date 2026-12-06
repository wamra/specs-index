// Package reqparse reads requirements out of a block tree: it infers which ID
// schemes a document uses, detects requirement statements by rule, maps table
// columns and field lines to attributes and records where every piece of text
// came from. It reads blocks and source bytes only; it knows no file format and
// does no I/O. Every span it reports is an exact slice of the source.
package reqparse

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Shapes of an ID token.
const (
	ShapePrefix  = "prefix"  // REQ-001, NFR_3, REQ.4, R1, SRD002
	ShapeDotted  = "dotted"  // SRS-3.2.1, REQ-3.2.1-a, MA-2.1
	ShapeOFT     = "oft"     // req~login~2, req~login#2 (OpenFastTrace)
	ShapeSection = "section" // 3.2.1, used as an ID only where requirements are labelled so
	ShapeCustom  = "custom"  // matched by a registered regular expression
	ShapeWord    = "word"    // "Story 7", "Requirement 12": a label word and a number
)

// Token is a parsed ID token.
type Token struct {
	Text   string
	Prefix string // REQ for REQ-001; the artifact type for an OFT ID; "" for a section number
	Shape  string
	// Lower is set for a lower-case ID (fr-3). Its prefix is upper-cased, the
	// text stays as written.
	Lower bool
}

// digitPrefixRe is the classic v1.0.1 shape with a digit at the end of the
// prefix (S3-12, H2-10, P2-7), which stdRe leaves out.
var digitPrefixRe = regexp.MustCompile(`^([A-Z][A-Z0-9]*[0-9])-([0-9]+)$`)

var periodPrefix = regexp.MustCompile(`^(?:Q[1-4]|H[12]|FY[0-9]{2})$`)

// notAnID filters the digit-prefix tokens that are quarters, half years, fiscal
// years or a deny-listed name with a version digit (SHA3-256, MD5-1).
func notAnID(prefix, num string) bool {
	if periodPrefix.MatchString(prefix) {
		return true
	}
	return denyPrefixes[strings.TrimRight(prefix, "0123456789")]
}

var classicHeadingID = regexp.MustCompile(`^[A-Z][A-Z0-9]*-[0-9]+$`)

// segRe is one alphabetic segment of a prefix; a prefix may chain segments
// with "_", "." or "-" (SYS_REQ, NFR.SEC).
const segRe = `[A-Z]+(?:[A-Z0-9]*[A-Z])?`

var (
	// REQ-001, SYS_REQ_17, NFR.SEC.3, HLR-12.3, REQ-2024-015, REQ-3.2.1-a
	stdRe     = regexp.MustCompile(`^(` + segRe + `(?:[-_.]` + segRe + `)*)([-_.]?)([0-9]+)((?:\.[0-9]+)*)((?:-[0-9]+)*)(-[a-z]|[a-z])?$`)
	lowerRe   = regexp.MustCompile(`^([a-z]{2,}(?:_[a-z]+)*)[-_]([0-9]+)((?:\.[0-9]+)*)$`)
	wordRe    = regexp.MustCompile(`^(?i:(story|user story|requirement|req|use case|epic|feature))[ \t\x{a0}]+([0-9]+(?:\.[0-9]+)*)$`)
	oftRe     = regexp.MustCompile(`^([a-z][a-z0-9_]*)~([A-Za-z0-9_.\-]+)[~#]([0-9]+)$`)
	sectionRe = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)+$`)
	segSplit  = regexp.MustCompile(`[-_.]`)
)

// isDenied reports whether any segment of a prefix is a deny-listed name.
func isDenied(prefix string) bool {
	for _, seg := range segSplit.Split(prefix, -1) {
		if denyPrefixes[seg] {
			return true
		}
	}
	return false
}

// WordLabel normalises "story 7" to "Story 7": the label word capitalised
// and a single space.
func wordLabel(m []string) (text, prefix string) {
	w := strings.ToLower(m[1])
	words := strings.Fields(w)
	for i, x := range words {
		words[i] = strings.ToUpper(x[:1]) + x[1:]
	}
	return strings.Join(words, " ") + " " + m[2], strings.ToUpper(strings.Join(words, "_"))
}

// ParseToken parses s as a whole ID token of one of the built-in shapes.
func ParseToken(s string) (Token, bool) {
	if m := oftRe.FindStringSubmatch(s); m != nil {
		return Token{Text: s, Prefix: m[1], Shape: ShapeOFT}, true
	}
	// a "-NNN" tail needs a separator before the first number: REQ-2024-015 is
	// an ID, Q3-2025 and S3-12 are read by the digit-prefix rule below
	if m := stdRe.FindStringSubmatch(s); m != nil && (m[2] != "" || m[5] == "") {
		shape := ShapePrefix
		if m[4] != "" || m[5] != "" || m[6] != "" {
			shape = ShapeDotted
		}
		return Token{Text: s, Prefix: m[1], Shape: shape}, true
	}
	if m := digitPrefixRe.FindStringSubmatch(s); m != nil && !notAnID(m[1], m[2]) {
		return Token{Text: s, Prefix: m[1], Shape: ShapePrefix}, true
	}
	if m := lowerRe.FindStringSubmatch(s); m != nil {
		shape := ShapePrefix
		if m[3] != "" {
			shape = ShapeDotted
		}
		return Token{Text: s, Prefix: strings.ToUpper(m[1]), Shape: shape, Lower: true}, true
	}
	if m := wordRe.FindStringSubmatch(s); m != nil {
		text, prefix := wordLabel(m)
		return Token{Text: text, Prefix: prefix, Shape: ShapeWord}, true
	}
	if sectionRe.MatchString(s) {
		return Token{Text: s, Shape: ShapeSection}, true
	}
	return Token{}, false
}

// denyPrefixes are prefixes of technical names that look like IDs (SHA-256,
// UTF-8, ISO-8601, RFC-2119, COVID-19, AES-128). They are never IDs and never
// mentions unless the project registers the prefix.
var denyPrefixes = map[string]bool{
	"ISO": true, "IEC": true, "IEEE": true, "RFC": true, "SHA": true, "MD": true, "UTF": true, "AES": true,
	"DES": true, "RSA": true, "TLS": true, "SSL": true, "TCP": true, "UDP": true, "IPV": true, "USB": true,
	"COVID": true, "PCI": true, "GDPR": true, "ANSI": true, "DIN": true, "ECMA": true, "CRC": true,
	"PKCS": true, "WCAG": true, "CVE": true, "CWE": true, "FIPS": true, "NIST": true, "HTTP": true,
	"HTTPS": true, "BS": true, "OWASP": true, "SOC": true, "HIPAA": true, "UL": true, "ASTM": true,
}

// Prefix is one entry of the project prefix registry.
type Prefix struct {
	Name string
	Type string         // entity type: requirement, design or acceptance
	Re   *regexp.Regexp // optional: tokens of an unusual shape, matched whole
}

// Settings is what a project configures. The zero value is the default: no
// registry beyond the built-in prefixes, inference on, built-in column names.
type Settings struct {
	Registry map[string]Prefix
	// Strict limits IDs (and mentions) to registered prefixes.
	Strict bool
	// Columns adds header names to the built-in column synonyms, by role
	// (id, title, statement, rationale, priority, status, owner, verification,
	// kind, release, source, traces, parent, depends). Names are compared
	// ignoring case and punctuation.
	Columns map[string][]string
	// Links adds entries to the link vocabulary (see LinkPhrase): a phrase read
	// as a field key, column header or cross-reference phrase. An entry
	// replaces the built-in entries of the same phrase.
	Links []LinkPhrase
	// VagueTerms and EscapeClauses add words and phrases to the built-in lists
	// of the vague and escape_clause quality flags.
	VagueTerms    []string
	EscapeClauses []string
	// Refine names the model pass whose cached answers apply (provider, model
	// and prompt version), "" for none. It is not a parsing rule: Analyze takes
	// the answers from Options.Refine.
	Refine string
}

// Validate checks the settings and returns a clear error for the first
// problem.
func (s Settings) Validate() error {
	for name := range s.Registry {
		if name == "" {
			return fmt.Errorf("prefix registry: empty prefix")
		}
	}
	roles := map[string]bool{}
	for _, r := range ColumnRoles {
		roles[r] = true
	}
	for role := range s.Columns {
		if !roles[role] {
			return fmt.Errorf("columns: unknown role %q (want one of %s)", role, strings.Join(ColumnRoles, ", "))
		}
	}
	return nil
}

func (s Settings) registered(prefix string) bool {
	_, ok := s.Registry[prefix]
	return ok
}

// matchRegistry reports the registered prefix whose regex matches the whole of
// text.
func (s Settings) matchRegistry(text string) (string, bool) {
	for _, name := range s.registryNames() {
		p := s.Registry[name]
		if p.Re == nil {
			continue
		}
		if loc := p.Re.FindStringIndex(text); loc != nil && loc[0] == 0 && loc[1] == len(text) {
			return name, true
		}
	}
	return "", false
}

func (s Settings) registryNames() []string {
	out := make([]string, 0, len(s.Registry))
	for n := range s.Registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// isIDByte reports whether b can be part of an ID token.
func isIDByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_' || b == '.' || b == '-' || b == '~' || b == '#'
}

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// scanToken reads an ID token at the start of s. It returns the token and its
// length in bytes. The token must end at a boundary: the end of s, white
// space, or punctuation other than a letter, digit, "_", "~" or "#", and a
// "-" or "." directly after it must not be followed by a letter or digit
// ("SHA-256-bit" is not an ID).
func (s Settings) scanToken(str string) (Token, int, bool) {
	for _, name := range s.registryNames() {
		p := s.Registry[name]
		if p.Re == nil {
			continue
		}
		if loc := p.Re.FindStringIndex(str); loc != nil && loc[0] == 0 && loc[1] > 0 && boundaryAt(str, loc[1]) {
			return Token{Text: str[:loc[1]], Prefix: name, Shape: ShapeCustom}, loc[1], true
		}
	}
	n := 0
	for n < len(str) && isIDByte(str[n]) {
		n++
	}
	for n > 0 && (str[n-1] == '.' || str[n-1] == '-' || str[n-1] == '_' || str[n-1] == '~' || str[n-1] == '#') {
		n--
	}
	if n == 0 {
		return Token{}, 0, false
	}
	t, ok := ParseToken(str[:n])
	if !ok || !boundaryAt(str, n) {
		return Token{}, 0, false
	}
	return t, n, true
}

func boundaryAt(s string, end int) bool {
	if end >= len(s) {
		return true
	}
	c := s[end]
	if c == '_' || c == '~' || c == '#' || isAlnum(c) {
		return false
	}
	if (c == '-' || c == '.') && end+1 < len(s) && isAlnum(s[end+1]) {
		return false
	}
	return true
}

// Scheme is an ID scheme a document uses: a prefix (or the artifact type of an
// OFT ID) and how it was accepted.
type Scheme struct {
	Prefix   string
	Shape    string
	Evidence string // registry, id-column, recurs, labelled, oft, id-field, fields, heading-statement
	Count    int    // defining occurrences in the document
}

// Evidence names.
const (
	EvRegistry    = "registry"
	EvColumn      = "id-column"
	EvRecurs      = "recurs"
	EvLabelled    = "labelled"
	EvOFT         = "oft"
	EvField       = "id-field"
	EvFields      = "fields"
	EvHeadStmt    = "heading-statement"
	EvHeadClassic = "classic-heading"
)

// candidate is an ID token found in a defining position.
type candidate struct {
	tok            Token
	start, end     int // byte span of the token
	pos            string
	block          int
	line           int
	column         bool // the token sits in a column named like an identifier
	field          bool // the token sits in an ID field line
	statement      bool // the text after the token is a requirement statement
	owns           bool // nothing follows the token: it labels the next block
	sep            bool // a separator (colon, dash, bracket) follows the token
	bracketed      bool
	boldHead       bool // a bold line numbered like a section (**4.3 Door fault**)
	fieldsBelow    bool // a heading with field lines (Status:, Priority:) directly under it
	statementBelow bool // a heading whose first text block holds a shall or must
	evidenceOnly   bool // the text after the token only points at files, lines or quoted sections
	reference      bool // a list item that points at an ID defined earlier; a mention, not a definition
	accepted       bool
	evidence       string
}

// Positions of a defining ID.
const (
	PosHeading   = "heading"
	PosParagraph = "paragraph"
	PosList      = "list"
	PosTable     = "table"
	PosBracket   = "bracket"
	PosField     = "field"
)

// accept decides which candidates are IDs of this document: an evidence rule
// per candidate, see the package documentation of the design. cands is
// modified in place.
func (s Settings) accept(cands []*candidate) []Scheme {
	count := map[string]int{}
	for _, c := range cands {
		if c.tok.Prefix != "" {
			count[c.tok.Prefix]++
		}
	}
	for _, c := range cands {
		pre := c.tok.Prefix
		switch {
		case IsGeneratedKey(c.tok.Text):
		case s.registered(pre) && c.tok.Shape != ShapeSection:
			c.accepted, c.evidence = true, EvRegistry
		case s.Strict:
		case c.tok.Shape == ShapeCustom:
		case c.column && !(isDenied(pre) && c.tok.Shape != ShapeSection):
			c.accepted, c.evidence = true, EvColumn
		case c.field:
			c.accepted, c.evidence = true, EvField
		case c.tok.Shape == ShapeSection:
			if c.pos != PosHeading && c.statement {
				c.accepted, c.evidence = true, EvLabelled
			}
		case denyPrefixes[pre]:
		case c.pos == PosHeading && c.fieldsBelow && (c.tok.Shape == ShapePrefix || c.tok.Shape == ShapeDotted):
			c.accepted, c.evidence = true, EvFields
		case c.pos == PosHeading && c.statementBelow && (c.tok.Shape == ShapePrefix || c.tok.Shape == ShapeDotted):
			c.accepted, c.evidence = true, EvHeadStmt
		case c.pos == PosHeading && classicHeadingID.MatchString(c.tok.Text):
			// v1.0.1 read every ATX heading that starts with PREFIX-NUMBER as an
			// entity, even a lone one; the deny list above is the only exception.
			c.accepted, c.evidence = true, EvHeadClassic
		case c.tok.Shape == ShapeOFT:
			c.accepted, c.evidence = true, EvOFT
		case count[pre] >= 2:
			c.accepted, c.evidence = true, EvRecurs
		case c.pos != PosHeading && c.pos != PosTable && c.statement:
			c.accepted, c.evidence = true, EvLabelled
		}
	}
	demoteReferences(cands)
	// a bold line numbered like a section counts when the document numbers its
	// requirements by section elsewhere and a statement follows the line
	anySection := false
	for _, c := range cands {
		if c.accepted && c.tok.Shape == ShapeSection {
			anySection = true
		}
	}
	for _, c := range cands {
		if anySection && !c.accepted && c.boldHead && c.statementBelow && c.tok.Shape == ShapeSection {
			c.accepted, c.evidence = true, EvLabelled
		}
	}
	type key struct{ p, shape string }
	seen := map[key]*Scheme{}
	var order []key
	for _, c := range cands {
		if !c.accepted {
			continue
		}
		k := key{c.tok.Prefix, c.tok.Shape}
		sc := seen[k]
		if sc == nil {
			sc = &Scheme{Prefix: c.tok.Prefix, Shape: c.tok.Shape, Evidence: c.evidence}
			seen[k] = sc
			order = append(order, k)
		}
		sc.Count++
		if c.evidence == EvRegistry {
			sc.Evidence = EvRegistry
		}
	}
	out := make([]Scheme, 0, len(order))
	for _, k := range order {
		out = append(out, *seen[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Prefix != out[j].Prefix {
			return out[i].Prefix < out[j].Prefix
		}
		return out[i].Shape < out[j].Shape
	})
	return out
}

// Mention is an inline reference to an ID in running text.
type Mention struct {
	Text       string
	Prefix     string
	Start, End int
	Line       int
}

// scanMentions finds every ID token of an accepted prefix in text (which
// starts at byte offset base of the source). Section numbers are not
// mentions. Tokens glued to a longer word are skipped.
func (s Settings) scanMentions(text string, base int, accept func(prefix string) bool, note func(prefix string, accepted bool), line func(off int) int) []Mention {
	var out []Mention
	i := 0
	for i < len(text) {
		if !isAlnum(text[i]) {
			i++
			continue
		}
		if i > 0 && isIDByte(text[i-1]) && text[i-1] != '.' {
			// inside a longer word or token: skip to its end
			for i < len(text) && isIDByte(text[i]) {
				i++
			}
			continue
		}
		t, n, ok := s.scanToken(text[i:])
		if ok && t.Shape != ShapeSection && t.Prefix != "" && (s.registered(t.Prefix) || !isDenied(t.Prefix)) {
			if note != nil {
				note(t.Prefix, accept(t.Prefix))
			}
		}
		if ok && t.Shape != ShapeSection && t.Prefix != "" && accept(t.Prefix) &&
			(s.registered(t.Prefix) || !isDenied(t.Prefix)) {
			out = append(out, Mention{Text: t.Text, Prefix: t.Prefix, Start: base + i, End: base + i + n, Line: line(base + i)})
			i += n
			continue
		}
		for i < len(text) && isIDByte(text[i]) {
			i++
		}
	}
	return out
}

// generatedPrefix starts every key the index mints for a requirement that has
// no (unique) author ID. Author IDs never take this form: acceptance refuses
// them, see IsGeneratedKey.
const generatedPrefix = "GEN-"

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// GeneratedKey is the provisional internal key of a requirement without an
// author ID: GEN- and ten Crockford base-32 characters of the SHA-256 of the
// document path, the section path and the whitespace-normalised text (and the
// occurrence number when the same text repeats in one section). The first
// character is always a letter, so the key cannot be read as PREFIX-NUMBER.
func GeneratedKey(docPath string, sectionPath []string, text string, occurrence int) string {
	in := docPath + "\x00" + strings.Join(sectionPath, "\x1f") + "\x00" + strings.Join(strings.Fields(strings.ToLower(text)), " ")
	if occurrence > 0 {
		in += fmt.Sprintf("\x00#%d", occurrence)
	}
	sum := sha256Sum(in)
	out := make([]byte, 10)
	for i := range out {
		out[i] = crockford[int(sum[i])%32]
	}
	if out[0] >= '0' && out[0] <= '9' {
		out[0] = "ABCDEFGHJK"[out[0]-'0']
	}
	return generatedPrefix + string(out)
}

// IsGeneratedKey reports whether key has the form of a minted key.
func IsGeneratedKey(key string) bool {
	if len(key) < len(generatedPrefix)+10 || len(key) > len(generatedPrefix)+32 || !strings.HasPrefix(key, generatedPrefix) {
		return false
	}
	for _, c := range key[len(generatedPrefix):] {
		if !strings.ContainsRune(crockford, c) {
			return false
		}
	}
	return key[len(generatedPrefix)] > '9'
}

// demoteReferences turns an accepted list or paragraph label into a reference
// when the same ID was defined earlier in the document by a stronger position
// (a table row or a heading) and the text after the label is only evidence: file
// paths, line ranges, quoted section names. The item is then a pointer to that
// definition and the ID in it is read as a mention.
func demoteReferences(cands []*candidate) {
	defined := map[string]int{} // ID text -> start of the first accepted table or heading definition
	for _, c := range cands {
		if !c.accepted || (c.pos != PosTable && c.pos != PosHeading) {
			continue
		}
		if at, ok := defined[c.tok.Text]; !ok || c.start < at {
			defined[c.tok.Text] = c.start
		}
	}
	for _, c := range cands {
		if !c.accepted || !c.evidenceOnly || (c.pos != PosList && c.pos != PosParagraph) {
			continue
		}
		if at, ok := defined[c.tok.Text]; ok && at < c.start {
			c.accepted, c.reference, c.evidence = false, true, ""
		}
	}
}

var (
	pointerPath = regexp.MustCompile(`^[A-Za-z0-9_.~@+-]*(?:[/\\][A-Za-z0-9_.~@+-]+)+/?$|^[A-Za-z0-9_+-][A-Za-z0-9_.+-]*\.[A-Za-z][A-Za-z0-9]{0,5}$`)
	pointerLine = regexp.MustCompile(`^(?:[Ll]ines?\s+)?[0-9]+(?:\s*[-\x{2013}]\s*[0-9]+)?$`)
	quotedName  = regexp.MustCompile("^[\"'\u201c\u2018][^\"'\u201d\u2019]{1,80}[\"'\u201d\u2019]$")
)

// isEvidenceText reports whether text, the part of a list item after its ID,
// is a list of pointers: ";"-separated groups of file paths (optionally with
// ":18" or ":1-3, 55-62" line ranges), "line 7" and quoted section names, with
// at least one path.
func isEvidenceText(text string) bool {
	text = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(text), ".;"))
	if text == "" {
		return false
	}
	paths := 0
	for _, group := range strings.Split(text, ";") {
		group = strings.TrimSpace(group)
		if group == "" {
			return false
		}
		// a parenthesised note after a pointer: "schema.sql:18 (symbols table)"
		for strings.Contains(group, "(") && strings.HasSuffix(group, ")") {
			group = strings.TrimSpace(group[:strings.LastIndex(group, "(")])
		}
		first := true
		for _, tok := range strings.FieldsFunc(group, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
			tok = strings.Trim(tok, "`*_.")
			if tok == "" {
				continue
			}
			if i := strings.LastIndexByte(tok, ':'); i > 0 && pointerLine.MatchString(tok[i+1:]) {
				tok = tok[:i]
			}
			switch {
			case pointerPath.MatchString(tok):
				paths++
			case pointerLine.MatchString(tok) && !first:
			case quotedName.MatchString(tok):
			case strings.EqualFold(tok, "line") || strings.EqualFold(tok, "lines"):
			default:
				if !quotedPart(group) {
					return false
				}
			}
			first = false
		}
	}
	return paths > 0
}

// quotedPart reports whether group holds quoted names, whose words may be
// anything.
func quotedPart(group string) bool {
	return strings.ContainsAny(group, "\"\u201c")
}
