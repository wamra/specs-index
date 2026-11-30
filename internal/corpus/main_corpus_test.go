package corpus

import (
	"os"
	"testing"
)

// Removes the temporary corpus copy when the tests end.
func TestMain(m *testing.M) { os.Exit(Main(m)) }
