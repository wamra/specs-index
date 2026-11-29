package corpus

import (
	"os"
	"testing"
)

// The corpus Markdown fixtures are local-only; without them these tests are skipped.
func TestMain(m *testing.M) { os.Exit(RunOrSkip(m)) }
