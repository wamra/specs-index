package ledger

import (
	"crypto/sha256"
	"strconv"
	"strings"
)

const (
	generatedPrefix = "GEN-"
	crockford       = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	// MintLength is the default number of base-32 characters after GEN-.
	MintLength = 10
)

// MintID is the deterministic first ID of a requirement without a usable
// author ID: GEN- and length (at least MintLength, at most 32) Crockford
// base-32 characters of the SHA-256 of the document path, the section path
// and the normalised text, plus the occurrence number when the same text
// repeats in a section (0 for the first). For length MintLength and plain
// text this is the key the 2a indexer minted (reqparse.GeneratedKey): same
// inputs, same key. It differs only for text that Normalise changes beyond
// lower-casing and whitespace (emphasis marks, smart quotes, NBSP).
// The first character is always a letter, so the key is never PREFIX-NUMBER.
// No clock and no randomness take part.
func MintID(docPath string, sectionPath []string, normalised string, occurrence, length int) string {
	if length < MintLength {
		length = MintLength
	}
	if length > 32 {
		length = 32
	}
	in := docPath + "\x00" + strings.Join(sectionPath, "\x1f") + "\x00" + normalised
	if occurrence > 0 {
		in += "\x00#" + strconv.Itoa(occurrence)
	}
	sum := sha256.Sum256([]byte(in))
	out := make([]byte, length)
	for i := range out {
		out[i] = crockford[int(sum[i])%32]
	}
	if out[0] >= '0' && out[0] <= '9' {
		out[0] = "ABCDEFGHJK"[out[0]-'0']
	}
	return generatedPrefix + string(out)
}
