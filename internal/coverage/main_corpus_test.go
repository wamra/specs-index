package coverage

import (
	"os"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

// Removes the temporary corpus copy when the tests end.
func TestMain(m *testing.M) { os.Exit(corpus.Main(m)) }
