package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// maxStoredText bounds the normalised text kept per entry for fuzzy matching.
const maxStoredText = 4000

// Normalise makes the text a requirement is compared by: case-folded,
// whitespace collapsed, non-breaking spaces, smart quotes and dashes mapped
// to ASCII, Markdown emphasis marks and backticks removed. Two texts that
// differ only cosmetically normalise to the same string.
func Normalise(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\u00a0', '\u202f', '\u2007', '\u2009', '\u200b', '\ufeff', '\t', '\r':
			b.WriteByte(' ')
		case '‘', '’', '‚', '′':
			b.WriteByte('\'')
		case '“', '”', '„', '″':
			b.WriteByte('"')
		case '–', '—', '−':
			b.WriteByte('-')
		case '*', '`':
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	f := strings.Fields(b.String())
	// an underscore at a word edge is emphasis; inside a word it is part of it
	out := f[:0]
	for _, w := range f {
		if w = strings.Trim(w, "_"); w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// Hash is the identity hash of a normalised text.
func Hash(normalised string) string {
	sum := sha256.Sum256([]byte(normalised))
	return hex.EncodeToString(sum[:16])
}

func tokens(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		m[w] = true
	}
	return m
}

func trigrams(s string) map[string]bool {
	r := []rune(s)
	m := map[string]bool{}
	if len(r) < 3 {
		if len(r) > 0 {
			m[s] = true
		}
		return m
	}
	for i := 0; i+3 <= len(r); i++ {
		m[string(r[i:i+3])] = true
	}
	return m
}

func inter(a, b map[string]bool) int {
	if len(a) > len(b) {
		a, b = b, a
	}
	n := 0
	for k := range a {
		if b[k] {
			n++
		}
	}
	return n
}

// Similarity scores two normalised texts in [0,1], deterministically and
// without a model. Let fa be the share of a that b holds and fb the share of
// b that a holds, each averaged over word sets and character-trigram sets.
// The score is the larger of the symmetric overlap (fa+fb)/2 and a
// containment score max(fa,fb) * (0.4 + 0.6*min(fa,fb)), which lets one part
// of a split, or the whole of a merge, match, provided each side holds a
// fair share of the other.
func Similarity(a, b string) float64 {
	if a == b {
		return 1
	}
	ta, tb := tokens(a), tokens(b)
	ga, gb := trigrams(a), trigrams(b)
	iw, ig := inter(ta, tb), inter(ga, gb)
	div := func(n, d int) float64 {
		if d == 0 {
			return 0
		}
		return float64(n) / float64(d)
	}
	fa := (div(iw, len(ta)) + div(ig, len(ga))) / 2
	fb := (div(iw, len(tb)) + div(ig, len(gb))) / 2
	sym := (fa + fb) / 2
	hi, lo := fa, fb
	if lo > hi {
		hi, lo = lo, hi
	}
	if cont := hi * (0.4 + 0.6*lo); cont > sym {
		return cont
	}
	return sym
}

// share is the fraction of a's words that b holds.
func share(a, b string) float64 {
	ta := tokens(a)
	if len(ta) == 0 {
		return 0
	}
	return float64(inter(ta, tokens(b))) / float64(len(ta))
}
