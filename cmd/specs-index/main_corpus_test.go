package main

import (
	"os"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/readers/pdftext"
)

// Removes the temporary corpus copy when the tests end.
func TestMain(m *testing.M) {
	pdftext.HandleChild()
	os.Exit(corpus.Main(m))
}
