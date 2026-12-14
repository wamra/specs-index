package convert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/textdoc"
)

// whenConvert runs one conversion of a PDF named x.pdf.
func whenConvert(ctx context.Context, c *Converter) (*textdoc.Document, error) {
	return c.Convert(ctx, "x.pdf", []byte("%PDF-1.4 scan"))
}

// thenError checks that err holds every part of want and no control character.
func thenError(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one with %q", want)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q lacks %q", err, w)
		}
	}
	if strings.ContainsAny(err.Error(), "\x1b\x00") {
		t.Errorf("error %q holds control characters", err)
	}
}

// The outcomes themselves (an error for no text, for a failure, for a limit,
// for the time limit; the context's own error) are those of the Convert doc
// comment and the package comment. The wording of the messages is stated in
// no document: the fragments asserted below pin the current texts.
//
// The product is 3 x 7 = 21 and the channel changes what each outcome looks
// like (where the Markdown is read, what "no output" means), so every
// combination runs.
var convertMatrix = matrixtest.Matrix{
	Name: "convert-channel-outcome",
	Dims: []matrixtest.Dim{
		{Name: "channel", Levels: []string{chanStdout, chanFile, chanDocling}},
		{Name: "outcome", Levels: []string{"markdown", "empty", "exit_failure", "no_output", "over_limit", "timeout", "cancelled"}},
	},
	Strategy: matrixtest.Full,
}

func TestConvertChannelOutcomeMatrix(t *testing.T) {
	matrixtest.Run(t, convertMatrix, func(t *testing.T, c matrixtest.Combo) {
		channel, outcome := c.Get("channel"), c.Get("outcome")
		mode := map[string]string{"markdown": "ok", "empty": "empty", "exit_failure": "fail", "no_output": "silent",
			"over_limit": "over", "timeout": "block", "cancelled": "block"}[outcome]
		root := givenTempRoot(t)
		// only the timeout level may run out of time: the others get a limit no
		// slow machine or instrumented build reaches
		timeoutS := 120
		if outcome == "timeout" {
			timeoutS = 1
		}
		conv := givenConverter(t, givenConfig(t, channel, mode, timeoutS))
		name := exeName(t)
		if channel == chanDocling {
			name = "docling"
		}
		ctx := context.Background()
		if outcome == "cancelled" {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 250*time.Millisecond)
			defer cancel()
		}
		doc, err := whenConvert(ctx, conv)
		switch outcome {
		case "markdown":
			if err != nil {
				t.Fatal(err)
			}
			if string(doc.Text) != cleanMarkdown {
				t.Errorf("text %q, want %q", doc.Text, cleanMarkdown)
			}
			if len(doc.Notes) != 1 || doc.Notes[0] != "read by the converter "+name+", which gives no page positions" {
				t.Errorf("notes %q", doc.Notes)
			}
		case "empty":
			if !errors.Is(err, textdoc.ErrNoText) {
				t.Errorf("error %v, want no readable text", err)
			}
			thenError(t, err, name+" gave no text")
		case "exit_failure":
			thenError(t, err, name+" failed", "exit status 3", "boom: cannot convert")
			if strings.Contains(err.Error(), "Traceback") {
				t.Errorf("only the last line of stderr belongs in %q", err)
			}
		case "no_output":
			if channel == chanStdout {
				// nothing on standard output is an empty document
				if !errors.Is(err, textdoc.ErrNoText) {
					t.Errorf("error %v, want no readable text", err)
				}
			} else {
				thenError(t, err, name+": it wrote no Markdown file")
			}
		case "over_limit":
			if !errors.Is(err, textdoc.ErrTooBig) {
				t.Errorf("error %v, want the size limit", err)
			}
			thenError(t, err, "more than 8 MB")
		case "timeout":
			thenError(t, err, name+" took longer than 1s (convert.timeout_s)")
		case "cancelled":
			if err != context.DeadlineExceeded {
				t.Errorf("error %v, want the context's own error", err)
			}
		}
		if doc != nil && err != nil {
			t.Errorf("document and error together")
		}
		thenNothingLeft(t, root)
	})
}

func TestConvertCancelledBeforeStart(t *testing.T) {
	root := givenTempRoot(t)
	conv := givenConverter(t, givenConfig(t, chanStdout, "ok", 5))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := whenConvert(ctx, conv); err != context.Canceled {
		t.Errorf("error %v, want context.Canceled", err)
	}
	thenNothingLeft(t, root)
}

func TestConvertRefusesOtherExtensions(t *testing.T) {
	root := givenTempRoot(t)
	conv := givenConverter(t, givenConfig(t, chanStdout, "ok", 5))
	_, err := conv.Convert(context.Background(), "notes.TXT", []byte("x"))
	thenError(t, err, `does not read ".txt" files`)
	thenNothingLeft(t, root)
}

// A file that grows past four times the limit stops the program, and the
// temporary folder goes.
func TestConvertStopsGrowingFiles(t *testing.T) {
	root := givenTempRoot(t)
	conv := givenConverter(t, givenConfig(t, chanFile, "grow", 30))
	_, err := whenConvert(context.Background(), conv)
	if !errors.Is(err, textdoc.ErrTooBig) {
		t.Errorf("error %v, want the size limit", err)
	}
	thenNothingLeft(t, root)
}

func TestConvertDoclingArgumentsAndEnvironment(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Setenv("HF_HUB_OFFLINE", "")
		t.Setenv("HF_HUB_DISABLE_TELEMETRY", "")
		cfg := givenConfig(t, chanDocling, "env", 5)
		cfg.Convert.ArtifactsPath = "/models"
		cfg.Convert.AllowModelDownloads = allow
		doc, err := whenConvert(context.Background(), givenConverter(t, cfg))
		if err != nil {
			t.Fatal(err)
		}
		got := string(doc.Text)
		off := "HF_HUB_OFFLINE=1\nHF_HUB_DISABLE_TELEMETRY=1\n"
		if allow {
			off = "HF_HUB_OFFLINE=\nHF_HUB_DISABLE_TELEMETRY=\n"
		}
		for _, w := range []string{off, "args --to md --image-export-mode placeholder --no-enable-remote-services --no-allow-external-plugins --output ", " --artifacts-path /models "} {
			if !strings.Contains(got, w) {
				t.Errorf("allow %v: %q lacks %q", allow, got, w)
			}
		}
		if !strings.HasSuffix(strings.TrimSpace(got), "input.pdf") {
			t.Errorf("the input must come last, under a name of our own: %q", got)
		}
	}
}

// A document named like an option is read under a name of the converter's
// own, so the name cannot reach the program's options.
func TestConvertInputNameIsOurOwn(t *testing.T) {
	conv := givenConverter(t, givenConfig(t, chanFile, "ok", 5))
	doc, err := conv.Convert(context.Background(), "--help.PDF", []byte("x"))
	if err != nil {
		t.Fatalf("a file named like an option: %v", err)
	}
	if string(doc.Text) != cleanMarkdown {
		t.Errorf("text %q", doc.Text)
	}
}

func TestNew(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir() // a PATH without docling
	missing := filepath.Join(t.TempDir(), "nope")
	// the note quotes the name as Go does, so a Windows path shows its backslashes doubled
	notFound := func(name string) string {
		return "the converter " + strconv.Quote(name) + " of the config file was not found"
	}
	for _, tc := range []struct {
		name     string
		v        config.Convert
		wantNil  bool
		wantNote string
	}{
		{"off", config.Convert{Provider: config.ConvertOff}, true, ""},
		{"none is off too", config.Convert{Provider: config.None}, true, ""},
		{"zero value is off", config.Convert{}, true, ""},
		{"auto without docling", config.Convert{Provider: config.ConvertAuto}, true, ""},
		{"docling not installed", config.Convert{Provider: config.ConvertDocling}, true, notFound("docling")},
		{"docling at a missing path", config.Convert{Provider: config.ConvertDocling, Command: []string{missing}}, true, notFound(missing)},
		{"command missing", config.Convert{Provider: config.ConvertCommand, Command: []string{missing, "{input}"}}, true, notFound(missing)},
		{"command found", config.Convert{Provider: config.ConvertCommand, Command: []string{exe, "{input}"}}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", empty)
			c, note := New(config.Config{Convert: tc.v})
			if (c == nil) != tc.wantNil || note != tc.wantNote {
				t.Errorf("converter %v, note %q; want nil %v, note %q", c, note, tc.wantNil, tc.wantNote)
			}
		})
	}
}

func TestNewDefaultsAndDescribe(t *testing.T) {
	bin := t.TempDir()
	prog := "docling"
	if os.PathSeparator == '\\' {
		prog += ".exe"
	}
	if err := os.WriteFile(filepath.Join(bin, prog), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	c := givenConverter(t, config.Config{Convert: config.Convert{Provider: config.ConvertAuto}})
	if c.timeout != config.DefaultConvertTimeoutS*time.Second {
		t.Errorf("timeout %s, want %ds", c.timeout, config.DefaultConvertTimeoutS)
	}
	if !c.Wants("A.PDF") || c.Wants("a.docx") || c.Wants("pdf") || c.Always() {
		t.Errorf("default extensions %v, always %v: want only .pdf, only when needed", c.exts, c.Always())
	}
	if !filepath.IsAbs(c.program) || filepath.Dir(c.program) != bin {
		t.Errorf("program %q, want an absolute path in %q", c.program, bin)
	}
	if got, want := c.Describe(), "docling ("+c.program+"), for files the built-in readers cannot read of .pdf"; got != want {
		t.Errorf("Describe %q, want %q", got, want)
	}
	if !strings.HasPrefix(c.Fingerprint(), "docling:") || len(c.Fingerprint()) != len("docling:")+16 {
		t.Errorf("fingerprint %q", c.Fingerprint())
	}

	always := givenConverter(t, config.Config{Convert: config.Convert{Provider: config.ConvertDocling, When: config.WhenAlways,
		Extensions: []string{".pdf", ".docx"}, TimeoutS: 7}})
	if !always.Always() || !always.Wants("b.DOCX") || always.timeout != 7*time.Second {
		t.Errorf("always %v, exts %v, timeout %s", always.Always(), always.exts, always.timeout)
	}
	if got, want := always.Describe(), "docling ("+always.program+"), for every file of .pdf .docx"; got != want {
		t.Errorf("Describe %q, want %q", got, want)
	}
}

func TestFingerprint(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	base := config.Convert{Provider: config.ConvertCommand, Command: []string{exe, "{input}"}}
	fp := func(mod func(*config.Convert)) string {
		v := base
		v.Command = append([]string(nil), base.Command...)
		if mod != nil {
			mod(&v)
		}
		return givenConverter(t, config.Config{Convert: v}).Fingerprint()
	}
	same := fp(nil)
	if again := fp(nil); again != same {
		t.Errorf("fingerprint not stable: %q then %q", same, again)
	}
	if want := exeName(t) + ":"; !strings.HasPrefix(same, want) {
		t.Errorf("fingerprint %q, want prefix %q", same, want)
	}
	for name, mod := range map[string]func(*config.Convert){
		"arguments":  func(v *config.Convert) { v.Command = append(v.Command, "--fast") },
		"extensions": func(v *config.Convert) { v.Extensions = []string{".docx"} },
		"when":       func(v *config.Convert) { v.When = config.WhenAlways },
	} {
		if got := fp(mod); got == same {
			t.Errorf("changing the %s left the fingerprint %q", name, got)
		}
	}
	// docling: the model download switch changes its environment
	d := func(allow bool) string {
		cfg := givenConfig(t, chanDocling, "ok", 5)
		cfg.Convert.AllowModelDownloads = allow
		return givenConverter(t, cfg).Fingerprint()
	}
	if d(false) == d(true) {
		t.Error("allowing model downloads left the fingerprint as it was")
	}
	// the program itself: a changed file is a different converter
	prog := filepath.Join(t.TempDir(), "conv")
	if os.PathSeparator == '\\' {
		prog += ".exe"
	}
	pfp := func() string {
		return givenConverter(t, config.Config{Convert: config.Convert{Provider: config.ConvertCommand, Command: []string{prog, "{input}"}}}).Fingerprint()
	}
	if err := os.WriteFile(prog, []byte("one"), 0o755); err != nil {
		t.Fatal(err)
	}
	first := pfp()
	if err := os.WriteFile(prog, []byte("version two"), 0o755); err != nil {
		t.Fatal(err)
	}
	if second := pfp(); second == first {
		t.Errorf("a replaced program kept the fingerprint %q", first)
	}
}

func TestDocumentCleanUp(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"byte order mark and CRLF", "\ufeffa\r\nb\r\n", "a\nb\n"},
		{"lone CR is a line end", "a\rb", "a\nb\n"},
		{"control characters", "a\x00b\x07c\x1b[0m\n", "abc[0m\n"},
		{"invalid UTF-8", "a\xffb\n", "ab\n"},
		{"trailing newline added", "text", "text\n"},
		{"trailing newline kept", "text\n", "text\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := document("conv", []byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			if string(d.Text) != tc.want {
				t.Errorf("text %q, want %q", d.Text, tc.want)
			}
		})
	}
	for _, in := range []string{"", " \r\n\t\n", "\x00\ufeff"} {
		if _, err := document("conv", []byte(in)); !errors.Is(err, textdoc.ErrNoText) {
			t.Errorf("%q: %v, want no readable text", in, err)
		}
	}
	if _, err := document("conv", []byte(strings.Repeat("y", maxOutput+1))); !errors.Is(err, textdoc.ErrTooBig) {
		t.Errorf("over the limit: %v, want the size limit", err)
	}
}

func TestTailLast(t *testing.T) {
	long := strings.Repeat("é", 300)
	for _, tc := range []struct{ name, in, want string }{
		{"last non-empty line", "one\ntwo\n\n", "two"},
		{"control characters dropped", "bad \x1b[31m\n", "bad [31m"},
		{"empty", "", ""},
		{"cut to 200 characters", "x\n" + long, strings.Repeat("é", 200)},
	} {
		var tl tail
		tl.Write([]byte(tc.in))
		if got := tl.last(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	var tl tail
	tl.Write([]byte(strings.Repeat("a", maxStderr) + "\nend"))
	if len(tl.b) != maxStderr || tl.last() != "end" {
		t.Errorf("tail holds %d bytes, last %q", len(tl.b), tl.last())
	}
}

func TestSizeAndReadOutput(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for f, n := range map[string]int{"a": 10, filepath.Join("sub", "b"): 5} {
		if err := os.WriteFile(filepath.Join(dir, f), make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := size(dir); got != 15 {
		t.Errorf("size %d, want 15", got)
	}
	if got := size(filepath.Join(dir, "absent")); got != 0 {
		t.Errorf("size of a missing folder %d", got)
	}
	for _, p := range []string{filepath.Join(dir, "sub"), filepath.Join(dir, "absent")} {
		if _, err := readOutput(p); err == nil || !strings.Contains(err.Error(), "wrote no Markdown file") {
			t.Errorf("%s is not a Markdown file: %v", p, err)
		}
	}
	b, err := readOutput(filepath.Join(dir, "a"))
	if err != nil || len(b) != 10 {
		t.Errorf("read %d bytes, %v", len(b), err)
	}
}

func TestCappedStopsAtTheLimit(t *testing.T) {
	stopped := 0
	c := &capped{max: 4, stop: func() { stopped++ }}
	if n, err := c.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("first write %d, %v", n, err)
	}
	if _, err := c.Write([]byte("de")); err == nil || !c.over || stopped != 1 {
		t.Errorf("second write: %v, over %v, stopped %d", err, c.over, stopped)
	}
	if c.b.String() != "abc" {
		t.Errorf("kept %q", c.b.String())
	}
}

// The limit is the most that is kept, not one less: output that fills it
// exactly is accepted, and the next byte is not.
func TestCappedAcceptsExactlyTheLimit(t *testing.T) {
	stopped := 0
	c := &capped{max: 4, stop: func() { stopped++ }}
	if n, err := c.Write([]byte("abcd")); n != 4 || err != nil || c.over || stopped != 0 {
		t.Fatalf("a write of exactly the limit: %d, %v, over %v, stopped %d", n, err, c.over, stopped)
	}
	if _, err := c.Write([]byte("e")); err == nil || !c.over || stopped != 1 {
		t.Errorf("one byte more: %v, over %v, stopped %d", err, c.over, stopped)
	}
}

// The converter's output file must be a file it wrote: a link in its place,
// which could point at any file of the machine, is not read.
func TestReadOutputRefusesALink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere.md")
	if err := os.WriteFile(target, []byte("# Not the converter's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "out.md")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this system does not let the test make a symbolic link: %v", err)
	}
	if b, err := readOutput(link); err == nil || !strings.Contains(err.Error(), "wrote no Markdown file") {
		t.Errorf("a link as output: %q, %v; want it refused", b, err)
	}
}
