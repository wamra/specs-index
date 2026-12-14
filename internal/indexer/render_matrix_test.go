package indexer

import (
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/textdoc"
)

var kindExt = map[string]string{"markdown": "md", "docx": "docx", "pdf": "pdf", "feature": "feature"}

// renderWant is what a combination must leave behind.
type renderWant struct {
	calls    int      // converter calls
	status   string   // documents.status
	reason   string   // fragment of the failure reason ("" when it is ok)
	rendered bool     // a derived text is stored
	converts bool     // ... and it came from the converter
	text     string   // fragment the derived text holds
	notes    []string // fragments of the stored notes (none: the notes are empty)
	keys     []string // entity keys of the document
	failures int      // Report.Failed
	warnings int      // Report.Warnings (a derived text with notes)
}

// renderOracle is written from the documentation of Converter and README: a
// text file never goes to the converter; a Word or PDF file goes to it when
// the converter is set to "always", or (set to "unreadable") when the built-in
// reader cannot read it or reads mostly pictures. A converter that fails
// leaves a built-in reading in place with a note, and fails the file when
// there is none.
//
// Pinned, not specified: with "always" the built-in reader is not consulted,
// so a failing converter fails the file even when the built-in reader could
// read it. No document says whether "always" should fall back; the rows
// converter=always,outcome=fails record what the code does today.
func renderOracle(kind, quality, mode, outcome string) renderWant {
	if kind == "markdown" || kind == "feature" {
		if quality == "corrupt" {
			return renderWant{status: statusFailed, reason: "binary or non-UTF-8 file", failures: 1}
		}
		w := renderWant{status: statusOK}
		if kind == "markdown" {
			w.keys = []string{nativeID}
		}
		return w
	}
	readable := quality != "corrupt"
	var native []string // notes of the built-in reading
	if quality == "pictures" {
		native = []string{"2-3"} // the pages without text
	}
	used := mode == "always" || (mode == "unreadable" && quality != "good")
	if !used {
		if readable {
			return renderWant{status: statusOK, rendered: true, text: nativeID, notes: native, keys: []string{nativeID}, warnings: min(len(native), 1)}
		}
		return renderWant{status: statusFailed, reason: textdoc.ErrCorrupt.Error(), failures: 1}
	}
	switch {
	case outcome == "ok":
		return renderWant{calls: 1, status: statusOK, rendered: true, converts: true, text: convertedID, keys: []string{convertedID}}
	case mode == "always":
		return renderWant{calls: 1, status: statusFailed, reason: "the converter failed: boom", failures: 1}
	case readable:
		return renderWant{calls: 1, status: statusOK, rendered: true, text: nativeID,
			notes: append(native, "the converter failed: boom"), keys: []string{nativeID}, warnings: 1}
	}
	return renderWant{calls: 1, status: statusFailed, reason: "the converter failed too: boom", failures: 1}
}

// Full: 31 combinations after the exclusions; the dimensions interact (the
// converter matters only for some kinds and qualities).
var renderMatrix = matrixtest.Matrix{
	Name: "indexer-render-converter",
	Dims: []matrixtest.Dim{
		{Name: "kind", Levels: []string{"markdown", "docx", "pdf", "feature"}},
		{Name: "quality", Levels: []string{"good", "corrupt", "pictures"}},
		{Name: "converter", Levels: []string{"none", "unreadable", "always"}},
		{Name: "outcome", Levels: []string{"ok", "fails"}},
	},
	Strategy: matrixtest.Full,
	Exclude: []matrixtest.Exclusion{
		{
			Reason: "only the PDF reader reports a file of mostly pictures as incomplete (textdoc.Document.Incomplete is set in internal/readers/pdftext alone)",
			Match:  func(c matrixtest.Combo) bool { return c.Is("quality", "pictures") && !c.Is("kind", "pdf") },
		},
		{
			Reason: "without a converter there is no converter outcome",
			Match:  func(c matrixtest.Combo) bool { return c.Is("converter", "none") && c.Is("outcome", "fails") },
		},
		{
			Reason: "the converter of these tests reads Word and PDF files only, so a Markdown or feature file is never handed to it: one row with it set to always shows that, and its outcome and the unreadable setting cannot differ",
			Match: func(c matrixtest.Combo) bool {
				return (c.Is("kind", "markdown") || c.Is("kind", "feature")) && (c.Is("converter", "unreadable") || c.Is("outcome", "fails"))
			},
		},
		{
			Reason: "a converter for unreadable files is not asked about a file the built-in reader reads well, so its outcome cannot matter",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("converter", "unreadable") && c.Is("quality", "good") && c.Is("outcome", "fails")
			},
		},
	},
}

func TestRenderMatrix(t *testing.T) {
	matrixtest.Run(t, renderMatrix, func(t *testing.T, c matrixtest.Combo) {
		kind, quality, mode, outcome := c.Get("kind"), c.Get("quality"), c.Get("converter"), c.Get("outcome")
		want := renderOracle(kind, quality, mode, outcome)
		rel := "docs/gate." + kindExt[kind]
		p := givenProject(t, map[string][]byte{rel: sampleFile(kind, quality)})
		p.givenConverter(mode, outcome)
		rep := p.whenIndexed()

		if got := 0; p.conv != nil {
			if got = p.conv.called(); got != want.calls {
				t.Errorf("converter calls = %d, want %d", got, want.calls)
			}
		} else if want.calls != 0 {
			t.Errorf("no converter, but %d calls expected", want.calls)
		}
		if rep.Failed != want.failures || len(rep.Failures) != want.failures {
			t.Errorf("failures = %+v, want %d", rep.Failures, want.failures)
		}
		if len(rep.Warnings) != want.warnings {
			t.Errorf("warnings = %+v, want %d", rep.Warnings, want.warnings)
		}
		d := p.thenDoc(rel)
		if !d.exists || d.status != want.status || !strings.Contains(d.reason, want.reason) {
			t.Errorf("document = %+v, want status %s reason %q", d, want.status, want.reason)
		}
		if want.failures > 0 && !strings.Contains(rep.Failures[0].Reason, want.reason) {
			t.Errorf("reported reason %q lacks %q", rep.Failures[0].Reason, want.reason)
		}
		if d.rendition != want.rendered || d.converted != want.converts {
			t.Errorf("rendition=%v converted=%v, want %v %v", d.rendition, d.converted, want.rendered, want.converts)
		}
		if want.rendered {
			if !strings.Contains(d.text, want.text) {
				t.Errorf("derived text %q lacks %q", d.text, want.text)
			}
			if file, ok := p.thenTextFile(rel); !ok || file != d.text {
				t.Errorf("derived text file = %q (exists %v), want the stored text", file, ok)
			}
			if (len(want.notes) == 0) != (d.notes == "") {
				t.Errorf("notes = %q, want %q", d.notes, want.notes)
			}
			for _, n := range want.notes {
				if !strings.Contains(d.notes, n) {
					t.Errorf("notes = %q lack %q", d.notes, n)
				}
			}
			if want.converts && d.locators != 1 {
				t.Errorf("locators = %d, want the converter's one", d.locators)
			}
			if want.warnings > 0 && rep.Warnings[0].Reason != strings.ReplaceAll(d.notes, "\n", "; ") {
				t.Errorf("warning %q does not carry the notes %q", rep.Warnings[0].Reason, d.notes)
			}
		} else if _, ok := p.thenTextFile(rel); ok {
			t.Error("a derived text file exists for a document without a derived text")
		}
		if want.status == statusOK && kind != "feature" {
			if keys := p.thenKeys(rel); strings.Join(keys, ",") != strings.Join(want.keys, ",") {
				t.Errorf("entities = %v, want %v", keys, want.keys)
			}
		}
		if kind == "feature" && want.status == statusOK && len(p.thenKeys(rel)) == 0 {
			t.Error("the scenario has no entity")
		}
		wantCache := 0
		if want.calls > 0 {
			wantCache = 1
		}
		if d.cached != wantCache {
			t.Errorf("convert cache rows = %d, want %d", d.cached, wantCache)
		}
	})
}
