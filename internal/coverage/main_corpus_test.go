package coverage

import (
	"os"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

// The corpus Markdown fixtures are local-only; without them these tests are skipped.
func TestMain(m *testing.M) { os.Exit(corpus.RunOrSkip(m)) }
