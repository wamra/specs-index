package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/convert"
	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/store"
)

// fakeArg makes the test binary act as a converter, so the subprocess contract
// is tested without one and without a shell, on every system.
const fakeArg = "fake-converter"

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == fakeArg {
		os.Exit(fakeConverter(os.Args[2], os.Args[3:]))
	}
	os.Exit(m.Run())
}

// The behaviour of the fake is read from the file it is given: its first line
// after the PDF header is "%fake <mode>". Every call appends its arguments to
// the log file.
func fakeConverter(logFile string, args []string) int {
	docling := logFile == "docling"
	var input, output string
	if docling {
		logFile = ""
		for i, a := range args {
			if a == "--output" {
				output = filepath.Join(args[i+1], "input.md")
			}
		}
		input = args[len(args)-1]
	} else {
		input = args[0]
		if len(args) > 1 && strings.HasSuffix(args[1], ".md") {
			output = args[1]
		}
	}
	if logFile != "" {
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return 9
		}
		b, _ := json.Marshal(args)
		fmt.Fprintln(f, string(b))
		f.Close()
	}
	data, err := os.ReadFile(input)
	if err != nil {
		return 9
	}
	mode := "ok"
	if _, rest, ok := strings.Cut(string(data), "%fake "); ok {
		mode, _, _ = strings.Cut(rest, "\n")
		mode = strings.Fields(mode + " ok")[0]
	}
	md := "# Scanned BRD\r\n\r\n## BRD-100 Read from the picture\r\n\r\nThe system shall keep \x00scans.\r\n"
	switch mode {
	case "fail":
		fmt.Fprintln(os.Stderr, "Traceback\nboom: cannot convert \x1b[31m")
		return 3
	case "sleep":
		time.Sleep(time.Minute)
	case "silent":
		return 0
	case "empty":
		md = "  \n"
	case "flood":
		line := strings.Repeat("x", 1<<16) + "\n"
		for i := 0; i < 1<<10; i++ {
			if output == "" {
				if _, err := os.Stdout.WriteString(line); err != nil {
					return 1
				}
				continue
			}
			f, err := os.OpenFile(output, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				return 1
			}
			_, _ = f.WriteString(line)
			f.Close()
		}
		return 0
	case "env":
		md = "# Env\n\nHF_HUB_OFFLINE=" + os.Getenv("HF_HUB_OFFLINE") + "\n\nargs " + strings.Join(args[:len(args)-1], " ") + "\n"
	}
	if output == "" {
		fmt.Print(md)
		return 0
	}
	if err := os.WriteFile(output, []byte(md), 0o600); err != nil {
		return 9
	}
	return 0
}

func scan(mode string) []byte {
	pdf := doctest.PDF([][]doctest.Text{nil}, doctest.PDFOptions{Image: map[int]bool{1: true}})
	return append(pdf, []byte("%fake "+mode+"\n")...)
}

// commandConfig configures the fake as the command converter.
func commandConfig(t *testing.T, log string, withOutput bool, timeoutS int) config.Config {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := []string{exe, fakeArg, log, "{input}"}
	if withOutput {
		cmd = append(cmd, "{output}")
	}
	cmd = append(cmd, "two words; $(never run) `x`")
	b, _ := json.Marshal(map[string]any{
		"provider": map[string]string{"embed": "none"},
		"refine":   map[string]string{"provider": "off"},
		"index":    map[string]any{"include": []string{"**/*BRD*.pdf"}},
		"convert":  map[string]any{"provider": "command", "command": cmd, "timeout_s": timeoutS},
	})
	return loaded(t, string(b))
}

func calls(t *testing.T, log string) int {
	t.Helper()
	b, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func TestConverterContract(t *testing.T) {
	for _, withOutput := range []bool{true, false} {
		log := filepath.Join(t.TempDir(), "calls")
		cfg := commandConfig(t, log, withOutput, 5)
		c, note := convert.New(cfg)
		if c == nil {
			t.Fatal(note)
		}
		ctx := context.Background()
		doc, err := c.Convert(ctx, "--help BRD.pdf", scan("ok"))
		if err != nil {
			t.Fatalf("output %v: %v", withOutput, err)
		}
		if got := string(doc.Text); !strings.Contains(got, "## BRD-100 Read from the picture\n") || strings.ContainsAny(got, "\r\x00") {
			t.Errorf("text %q", got)
		}
		// the arguments arrive as written, the input under a name of our own,
		// and the temporary folder is gone
		b, _ := os.ReadFile(log)
		var args []string
		if err := json.Unmarshal([]byte(strings.SplitN(string(b), "\n", 2)[0]), &args); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(args[0]) != "input.pdf" || args[len(args)-1] != "two words; $(never run) `x`" {
			t.Errorf("arguments %q", args)
		}
		if _, err := os.Stat(filepath.Dir(args[0])); !os.IsNotExist(err) {
			t.Errorf("the temporary folder is still there: %v", err)
		}
		for mode, want := range map[string]string{"fail": "boom: cannot convert", "empty": "no readable text", "flood": "more than 8 MB"} {
			if mode == "empty" && !withOutput {
				want = "no readable text"
			}
			if _, err := c.Convert(ctx, "a.pdf", scan(mode)); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\x1b") {
				t.Errorf("output %v, %s: %v", withOutput, mode, err)
			}
		}
		want := "no readable text"
		if withOutput {
			want = "wrote no Markdown file"
		}
		if _, err := c.Convert(ctx, "a.pdf", scan("silent")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("output %v, silent: %v", withOutput, err)
		}
		if _, err := c.Convert(ctx, "a.exe", scan("ok")); err == nil {
			t.Error("a file type the converter does not read was converted")
		}
	}
}

func TestConverterTimeLimitAndCancel(t *testing.T) {
	cfg := commandConfig(t, filepath.Join(t.TempDir(), "calls"), true, 1)
	c, _ := convert.New(cfg)
	start := time.Now()
	if _, err := c.Convert(context.Background(), "a.pdf", scan("sleep")); err == nil || !strings.Contains(err.Error(), "took longer than 1s") {
		t.Errorf("time limit: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := c.Convert(ctx, "a.pdf", scan("sleep")); err != context.DeadlineExceeded {
		t.Errorf("cancel: %v", err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("stopping the program took %s", d)
	}
}

func TestDoclingArguments(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, allow := range []bool{false, true} {
		t.Setenv("HF_HUB_OFFLINE", "")
		b, _ := json.Marshal(map[string]any{"convert": map[string]any{"provider": "docling", "command": []string{exe, fakeArg, "docling"},
			"artifacts_path": "/models", "allow_model_downloads": allow}})
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		c, note := convert.New(loaded(t, string(b)))
		if c == nil {
			t.Fatal(note)
		}
		doc, err := c.Convert(context.Background(), "x.pdf", scan("env"))
		if err != nil {
			t.Fatal(err)
		}
		got := string(doc.Text)
		offline := "HF_HUB_OFFLINE=1"
		if allow {
			offline = "HF_HUB_OFFLINE=\n"
		}
		if !strings.Contains(got, offline) || !strings.Contains(got, "--to md --image-export-mode placeholder --no-enable-remote-services --no-allow-external-plugins --output ") ||
			!strings.Contains(got, "--artifacts-path /models") {
			t.Errorf("allow %v: %q", allow, got)
		}
	}
}

// A scan is converted by the worker step after an automatic run left it
// pending, the result is cached, and a later failure takes nothing away.
func TestScansThroughTheConverter(t *testing.T) {
	ctx := context.Background()
	log := filepath.Join(t.TempDir(), "calls")
	cfg := commandConfig(t, log, true, 5)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := cfg.IndexFor(root).Steps; len(got) == 0 || got[0] != config.StepConvert {
		t.Fatalf("steps %v: want convert first", got)
	}
	write(t, root, "Old BRD.pdf", scan("ok"))
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	auto := IndexOptions{NoEmbed: true, DeferConvert: true, KeepFailures: true}
	index := func(o IndexOptions) IndexResult {
		t.Helper()
		r, err := Index(ctx, st, root, cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := index(auto); len(r.Pending) != 1 || r.Failed != 0 || r.Entities != 0 || calls(t, log) != 0 {
		t.Fatalf("automatic run: %+v, %d calls", r, calls(t, log))
	}
	if s, err := Status(ctx, st, root, cfg); err != nil || s.PendingDocs != 1 || s.Converter == "" {
		t.Fatalf("status: %v %+v", err, s)
	}
	step := func(st2 *store.Store) StepResult {
		return RunSteps(ctx, st2, root, cfg, []string{config.StepConvert})[0]
	}
	if s := step(st); s.Outcome != StepOK || !strings.HasPrefix(s.Summary, "1 file(s) converted") {
		t.Fatalf("step: %+v", s)
	}
	show, err := Show(ctx, st, root, "BRD-100")
	if err != nil || !strings.Contains(show.Source, "keep scans") || show.TextFile == "" || show.Stale {
		t.Fatalf("show: %v %+v", err, show)
	}
	if n := calls(t, log); n != 1 {
		t.Fatalf("%d calls, want 1", n)
	}
	// nothing changed, and a rebuild of everything, use the cache
	if r := index(IndexOptions{NoEmbed: true}); r.Unchanged != 1 {
		t.Fatalf("second run: %+v", r)
	}
	if _, err := st.DB().Exec(`UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL`); err != nil {
		t.Fatal(err)
	}
	if r := index(auto); r.Parsed != 1 || len(r.Pending) != 0 || calls(t, log) != 1 {
		t.Fatalf("rebuild: %+v, %d calls", r, calls(t, log))
	}
	// the new content cannot be converted: the old rows stay; an automatic
	// run does not try again, a manual one does
	write(t, root, "Old BRD.pdf", scan("fail"))
	if r := index(auto); len(r.Pending) != 1 || r.Entities != 1 {
		t.Fatalf("changed: %+v", r)
	}
	if s := step(st); s.Outcome != StepOK || !strings.Contains(s.Summary, "1 failed") {
		t.Fatalf("step on a bad file: %+v", s)
	}
	n := calls(t, log)
	r := index(auto)
	if r.Failed != 1 || r.Entities != 1 || calls(t, log) != n || !strings.Contains(r.Failures[0].Reason, "boom") {
		t.Fatalf("automatic run after the failure: %+v, %d calls", r, calls(t, log)-n)
	}
	if r := index(IndexOptions{NoEmbed: true}); r.Failed != 1 || calls(t, log) != n+1 {
		t.Fatalf("manual run: %+v, %d calls", r, calls(t, log)-n)
	}
}
