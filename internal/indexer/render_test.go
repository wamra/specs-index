package indexer

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/textdoc"
)

// hugeDocx has more text than a document may have.
func hugeDocx() []byte {
	para := doctest.Para(strings.Repeat("word ", 4000))
	return doctest.Docx(doctest.Parts{Document: strings.Repeat(para, 600)})
}

// A file a reader gave up on at a limit costs its time once: automatic runs
// keep the failure, a manual run tries again.
func TestReaderLimitsAreNotPaidTwice(t *testing.T) {
	root := t.TempDir()
	// a Word file of more text than a document may have
	put(t, root, "Big BRD.docx", string(hugeDocx()))
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pats := Patterns{Include: []string{"**/*BRD*.docx"}}
	run := func(o Options) Report {
		t.Helper()
		r, err := RunOptions(context.Background(), st, root, reqparse.Settings{}, pats, o)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := run(Options{})
	if first.Failed != 1 || !strings.Contains(first.Failures[0].Reason, textdoc.ErrTooBig.Error()) {
		t.Fatalf("%+v", first)
	}
	mark := func() {
		if _, err := st.DB().Exec(`UPDATE read_limits SET reason = 'file exceeds the size limit: remembered'`); err != nil {
			t.Fatal(err)
		}
	}
	mark()
	if r := run(Options{}); r.Failed != 1 || !strings.Contains(r.Failures[0].Reason, "remembered") {
		t.Fatalf("automatic run read it again: %+v", r)
	}
	mark()
	if r := run(Options{Retry: true}); r.Failed != 1 || strings.Contains(r.Failures[0].Reason, "remembered") {
		t.Fatalf("manual run did not try again: %+v", r)
	}
}
