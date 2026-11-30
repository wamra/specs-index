package corpus

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDocFixturesAreWritten(t *testing.T) {
	for name, body := range docFiles {
		b, err := os.ReadFile(filepath.Join(Dir(), filepath.FromSlash(name)))
		if err != nil || string(b) != body {
			t.Errorf("%s not written as in docFiles: %v", name, err)
		}
	}
	if len(docFiles) != 3 {
		t.Errorf("want 3 Markdown fixtures, have %d", len(docFiles))
	}
}
