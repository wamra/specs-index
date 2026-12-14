package indexer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/readers"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/textdoc"
	"github.com/wamra/specs-index/internal/workspace"
)

const gateDocx = "docs/gate.docx"

func docxProject(t *testing.T, mode, outcome string) *project {
	t.Helper()
	p := givenProject(t, map[string][]byte{gateDocx: sampleFile("docx", "good")})
	p.givenConverter(mode, outcome)
	return p
}

// Results are cached under the fingerprint of the converter: the same
// fingerprint answers from the cache, another one runs the converter again
// and replaces the derived text.
func TestChangedConverterFingerprintConvertsAgain(t *testing.T) {
	p := docxProject(t, "always", "ok")
	if rep := p.whenIndexed(); rep.Parsed != 1 {
		t.Fatalf("%+v", rep)
	}
	if rep := p.whenIndexed(); rep.Parsed != 0 || rep.Unchanged != 1 || p.conv.called() != 1 {
		t.Fatalf("unchanged run: %+v, %d calls", rep, p.conv.called())
	}
	p.conv.fp, p.conv.text = "stub-2", "# Converted again\n\nBRD-003: The gate shall open again.\n"
	rep := p.whenIndexed()
	if rep.Parsed != 1 || p.conv.called() != 2 {
		t.Fatalf("after the change: %+v, %d calls", rep, p.conv.called())
	}
	p.thenKeysAre(gateDocx, "BRD-003")
	if d := p.thenDoc(gateDocx); d.text != p.conv.text || !d.converted {
		t.Errorf("derived text %q converted=%v", d.text, d.converted)
	}
	if file, ok := p.thenTextFile(gateDocx); !ok || file != p.conv.text {
		t.Errorf("derived text file = %q %v", file, ok)
	}
	// no converter at all changes nothing: what it read stays
	p.givenConverter("none", "")
	if rep := p.whenIndexed(); rep.Parsed != 0 {
		t.Errorf("without a converter: %+v", rep)
	}
	p.thenKeysAre(gateDocx, "BRD-003")
}

// A deferred run leaves the conversion to the background worker; ConvertPending
// fills the cache and the next run indexes from it without the converter.
func TestDeferredConversionIsDoneByConvertPending(t *testing.T) {
	p := docxProject(t, "always", "ok")
	p.opt.Defer = true
	rep := p.whenIndexed()
	if len(rep.Pending) != 1 || rep.Pending[0] != gateDocx || rep.Failed != 0 || p.conv.called() != 0 {
		t.Fatalf("deferred run: %+v, %d calls", rep, p.conv.called())
	}
	if d := p.thenDoc(gateDocx); d.status != statusPending || d.reason != "waiting for the converter" || d.rendition || d.cached != 0 {
		t.Fatalf("pending document: %+v", d)
	}
	p.thenKeysAre(gateDocx)

	done, failed, err := ConvertPending(context.Background(), p.st, p.root, p.conv)
	if err != nil || done != 1 || failed != 0 || p.conv.called() != 1 {
		t.Fatalf("ConvertPending = %d %d %v, %d calls", done, failed, err, p.conv.called())
	}
	p.opt.Defer = false
	rep = p.whenIndexed()
	if rep.Parsed != 1 || len(rep.Pending) != 0 || p.conv.called() != 1 {
		t.Fatalf("run after the worker: %+v, %d calls", rep, p.conv.called())
	}
	if d := p.thenDoc(gateDocx); d.status != statusOK || !d.converted || d.text != convText {
		t.Errorf("document after the worker: %+v", d)
	}
	p.thenKeysAre(gateDocx, convertedID)
	// nothing waits any more
	if done, failed, err := ConvertPending(context.Background(), p.st, p.root, p.conv); done+failed != 0 || err != nil {
		t.Errorf("second ConvertPending = %d %d %v", done, failed, err)
	}
}

// A built-in reading that is incomplete stays indexed while the converter
// waits, and is told apart from a failure.
func TestDeferredConversionKeepsTheBuiltInReading(t *testing.T) {
	p := givenProject(t, map[string][]byte{"docs/scan.pdf": sampleFile("pdf", "pictures")})
	p.givenConverter("unreadable", "ok")
	p.opt.Defer = true
	rep := p.whenIndexed()
	if len(rep.Pending) != 1 || rep.Failed != 0 || p.conv.called() != 0 {
		t.Fatalf("%+v, %d calls", rep, p.conv.called())
	}
	d := p.thenDoc("docs/scan.pdf")
	if d.status != statusPending || !d.rendition || !strings.Contains(d.notes, "waiting for the converter") || d.converted {
		t.Errorf("document: %+v", d)
	}
	p.thenKeysAre("docs/scan.pdf", nativeID)
}

func TestConvertPendingSkipsAndFails(t *testing.T) {
	p := givenProject(t, map[string][]byte{
		"docs/a.docx":   sampleFile("docx", "good"),
		"docs/b.docx":   sampleFile("docx", "good"),
		"docs/c.docx":   sampleFile("docx", "good"),
		"docs/note.pdf": sampleFile("pdf", "good"),
	})
	p.givenConverter("always", "ok")
	p.opt.Defer = true
	if rep := p.whenIndexed(); len(rep.Pending) != 4 {
		t.Fatalf("%+v", rep)
	}
	p.delete("docs/b.docx") // gone: left for the next run to remove
	// the converter no longer wants PDFs, and fails for the rest
	p.conv.exts = []string{".docx"}
	p.conv.err = errors.New("boom")
	done, failed, err := ConvertPending(context.Background(), p.st, p.root, p.conv)
	if err != nil || done != 0 || failed != 2 {
		t.Fatalf("ConvertPending = %d %d %v, want 0 failed 2", done, failed, err)
	}
	if got := strings.Join(p.conv.calls, ","); got != "a.docx,c.docx" {
		t.Errorf("converted %q", got)
	}
	// the failure is cached: the next run reports it without asking again
	p.opt.Defer = false
	rep := p.whenIndexed()
	if rep.Removed != 1 || p.conv.called() != 2 {
		t.Fatalf("%+v, %d calls", rep, p.conv.called())
	}
	if d := p.thenDoc("docs/a.docx"); d.status != statusFailed || !strings.Contains(d.reason, "the converter failed: boom") {
		t.Errorf("a.docx: %+v", d)
	}
}

func TestConvertPendingStopsWithContext(t *testing.T) {
	p := docxProject(t, "always", "ok")
	p.opt.Defer = true
	p.whenIndexed()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := ConvertPending(ctx, p.st, p.root, p.conv); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if p.conv.called() != 0 {
		t.Errorf("the converter ran %d times after the cancel", p.conv.called())
	}
}

// cancelConverter cancels the run while it converts.
type cancelConverter struct {
	*stubConverter
	cancel context.CancelFunc
}

func (c *cancelConverter) Convert(ctx context.Context, name string, data []byte) (*textdoc.Document, error) {
	c.cancel()
	return nil, ctx.Err()
}

func TestRunStopsWhenTheContextEndsInTheConverter(t *testing.T) {
	p := docxProject(t, "always", "ok")
	ctx, cancel := context.WithCancel(context.Background())
	cc := &cancelConverter{stubConverter: p.conv, cancel: cancel}
	p.opt.Converter = cc
	_, err := RunOptions(ctx, p.st, p.root, reqparse.Settings{}, allPatterns, p.opt)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if d := p.thenDoc(gateDocx); d.exists {
		t.Errorf("a cancelled conversion left a document row: %+v", d)
	}
	// the cancelled call is not cached as a failure
	if n := count(t, p.st, `SELECT count(*) FROM convert_cache`); n != 0 {
		t.Errorf("convert_cache has %d rows", n)
	}
}

// A converter failure is cached for that content; Retry asks again.
func TestFailedConversionIsCachedUntilRetry(t *testing.T) {
	p := docxProject(t, "always", "fails")
	for i := 0; i < 2; i++ {
		rep := p.whenIndexed()
		if rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, "the converter failed: boom") {
			t.Fatalf("run %d: %+v", i, rep)
		}
	}
	if p.conv.called() != 1 {
		t.Fatalf("the failure was not cached: %d calls", p.conv.called())
	}
	p.opt.Retry = true
	p.whenIndexed()
	if p.conv.called() != 2 {
		t.Fatalf("Retry did not ask again: %d calls", p.conv.called())
	}
	p.conv.err = nil
	rep := p.whenIndexed()
	if rep.Failed != 0 || p.conv.called() != 3 {
		t.Fatalf("%+v, %d calls", rep, p.conv.called())
	}
	p.thenKeysAre(gateDocx, convertedID)
	if d := p.thenDoc(gateDocx); d.cached != 1 || d.status != statusOK {
		t.Errorf("cache rows replaced, not added: %+v", d)
	}
}

// What the built-in reader gave up on for a reason the converter cannot
// change is not sent to it.
func TestBuiltInErrorsThatSkipTheConverter(t *testing.T) {
	cases := []struct {
		name, file string
		data       []byte
		want       string
	}{
		{"encrypted", "docs/x.pdf", doctest.PDF([][]doctest.Text{doctest.Lines("BRD-001: secret")}, doctest.PDFOptions{Encrypt: true}), textdoc.ErrEncrypted.Error()},
		{"too big", "docs/x.docx", hugeDocx(), textdoc.ErrTooBig.Error()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := givenProject(t, map[string][]byte{c.file: c.data})
			p.givenConverter("unreadable", "ok")
			rep := p.whenIndexed()
			if rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, c.want) || p.conv.called() != 0 {
				t.Errorf("%+v, %d calls, want %q and no call", rep, p.conv.called(), c.want)
			}
		})
	}
}

// With no converter at all a file without text says how to get one.
func TestNoTextWithoutConverterNamesTheSetting(t *testing.T) {
	p := givenProject(t, map[string][]byte{gateDocx: doctest.Docx(doctest.Parts{})})
	rep := p.whenIndexed()
	if rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, textdoc.ErrNoText.Error()) ||
		!strings.Contains(rep.Failures[0].Reason, `no converter is in use (see "convert" in the config file)`) {
		t.Errorf("%+v", rep)
	}
	// a converter that does not want the file gives the same answer
	p.givenConverter("unreadable", "ok")
	p.conv.exts = []string{".pdf"}
	p.opt.Retry = true
	if rep := p.whenIndexed(); rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, "no converter is in use") || p.conv.called() != 0 {
		t.Errorf("%+v", rep)
	}
}

// A file that cannot be read now takes nothing away: what was read before
// stays indexed and the failure says so.
func TestUnreadableEditKeepsTheLastGoodReading(t *testing.T) {
	p := docxProject(t, "none", "")
	p.whenIndexed()
	p.put(gateDocx, []byte("now broken"))
	rep := p.whenIndexed()
	if rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, "the last version that could be read stays indexed") {
		t.Fatalf("%+v", rep)
	}
	d := p.thenDoc(gateDocx)
	if d.status != statusFailed || !strings.Contains(d.text, nativeID) {
		t.Errorf("document: %+v", d)
	}
	p.thenKeysAre(gateDocx, nativeID)
	// removing the file does drop it
	p.delete(gateDocx)
	if rep := p.whenIndexed(); rep.Removed != 1 {
		t.Errorf("%+v", rep)
	}
	p.thenKeysAre("")
	if _, ok := p.thenTextFile(gateDocx); ok {
		t.Error("derived text file left after the removal")
	}
}

// A first-time file that cannot be read leaves a failed row and no text.
func TestNeverReadableFileLeavesOnlyAFailedRow(t *testing.T) {
	p := givenProject(t, map[string][]byte{"docs/bad.docx": []byte("junk")})
	rep := p.whenIndexed()
	if rep.Failed != 1 {
		t.Fatalf("%+v", rep)
	}
	if d := p.thenDoc("docs/bad.docx"); d.status != statusFailed || d.rendition {
		t.Errorf("%+v", d)
	}
}

func TestRenderedFileOverTheSizeLimitFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a sparse file of this size is not cheap on Windows")
	}
	p := givenProject(t, map[string][]byte{gateDocx: nil})
	if err := os.Truncate(filepath.Join(p.root, "docs", "gate.docx"), readers.MaxRendered+1); err != nil {
		t.Skipf("cannot make a large sparse file: %v", err)
	}
	rep := p.whenIndexed()
	if rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, textdoc.ErrTooBig.Error()) || !strings.Contains(rep.Failures[0].Reason, "the file is over 100 MB") {
		t.Errorf("%+v", rep)
	}
}

// The derived text files follow the renditions table: new texts written, a
// stale or temporary file removed, a text that differs rewritten, other files
// left alone.
func TestSyncTextsMatchesTheRenditions(t *testing.T) {
	p := docxProject(t, "none", "")
	p.whenIndexed()
	dir := workspace.TextDir(p.st.Path())
	name := workspace.TextName(gateDocx)
	want, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || !strings.Contains(string(want), nativeID) {
		t.Fatalf("derived text file: %q %v", want, err)
	}
	for f, body := range map[string]string{"stale.txt": "old", "leftover.tmp": "x", "keep.md": "mine", name: "tampered"} {
		write(t, filepath.Join(dir, f), body)
	}
	if err := syncTexts(p.st.DB(), p.st.Path()); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, name))
	if string(got) != string(want) {
		t.Errorf("text not restored: %q", got)
	}
	for f, exists := range map[string]bool{"stale.txt": false, "leftover.tmp": false, "keep.md": true} {
		if _, err := os.Stat(filepath.Join(dir, f)); (err == nil) != exists {
			t.Errorf("%s exists = %v, want %v", f, err == nil, exists)
		}
	}
	// the same text again is left as it is
	before, _ := os.Stat(filepath.Join(dir, name))
	if err := syncTexts(p.st.DB(), p.st.Path()); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(filepath.Join(dir, name)); !after.ModTime().Equal(before.ModTime()) {
		t.Error("an up-to-date text was written again")
	}
	// no renditions: the folder goes when nothing else is in it
	if _, err := p.st.DB().Exec(`DELETE FROM renditions`); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "keep.md"))
	if err := syncTexts(p.st.DB(), p.st.Path()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the empty folder is still there: %v", err)
	}
	// and nothing is created when there is nothing to write
	if err := syncTexts(p.st.DB(), p.st.Path()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a folder was made for nothing: %v", err)
	}
}

func TestSyncTextsRefusesAFileInPlaceOfTheFolder(t *testing.T) {
	p := docxProject(t, "none", "")
	p.whenIndexed()
	dir := workspace.TextDir(p.st.Path())
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "i am a file")
	if err := syncTexts(p.st.DB(), p.st.Path()); !errors.Is(err, workspace.ErrStateSymlink) {
		t.Errorf("err = %v, want ErrStateSymlink", err)
	}
}
