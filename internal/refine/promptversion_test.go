package refine

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// promptTexts are all the texts the model is instructed with: the instruction
// for one question and for several, and the answer schema, of each role.
func promptTexts() []string {
	return []string{System, BatchSystem, string(Schema),
		VerifySystem, VerifyBatchSystem, string(VerifySchema),
		GapSystem, GapBatchSystem, string(GapSchema)}
}

func digestOfPrompts() string {
	h := sha256.New()
	for _, s := range promptTexts() {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func TestPromptVersionFollowsThePromptTexts(t *testing.T) {
	if got := PromptVersion + ":" + digestOfPrompts(); got != promptDigest {
		t.Errorf("an instruction or a schema sent to the model changed, or PromptVersion did not move with it (now %q, recorded %q): bump PromptVersion so cached answers of the old wording are not reused, then set promptDigest to the new value", got, promptDigest)
	}
}
