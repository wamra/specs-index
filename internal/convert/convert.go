// Package convert runs the optional external converter of the config file's
// "convert" section: a program on this machine that turns a document into
// Markdown. The document and what the program gives back are untrusted: the
// program gets an argument list (no shell), a copy of the file in a temporary
// folder that is removed afterwards, a time limit and a limit on its output.
package convert

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/textdoc"
)

const (
	// maxOutput bounds the Markdown of one document.
	maxOutput = textdoc.MaxText
	maxStderr = 8 << 10
	// formatVersion is part of the fingerprint: raise it when the output is
	// treated differently.
	formatVersion = 1
	// outDirPlaceholder is the output folder of docling.
	outDirPlaceholder = "{outdir}"
)

// Converter is the configured program. It implements indexer.Converter.
type Converter struct {
	name    string // "docling" or the program's base name
	program string
	args    []string // with placeholders
	env     []string // added to the environment
	exts    []string
	always  bool
	timeout time.Duration
	print   string
}

// New returns the converter of cfg, nil when none is in use. The note says
// why a converter that was asked for is not there.
func New(cfg config.Config) (*Converter, string) {
	v := cfg.Convert
	program, ok := cfg.ConverterProgram()
	if !ok {
		if v.Provider == config.ConvertDocling || v.Provider == config.ConvertCommand {
			name := "docling"
			if len(v.Command) > 0 {
				name = v.Command[0]
			}
			return nil, fmt.Sprintf("the converter %q of the config file was not found", name)
		}
		return nil, ""
	}
	c := &Converter{program: program, exts: v.Extensions, always: v.When == config.WhenAlways, timeout: time.Duration(v.TimeoutS) * time.Second}
	if len(c.exts) == 0 {
		c.exts = config.DefaultConvertExtensions
	}
	if c.timeout == 0 {
		c.timeout = config.DefaultConvertTimeoutS * time.Second
	}
	if v.Provider == config.ConvertCommand {
		c.name = strings.TrimSuffix(filepath.Base(program), filepath.Ext(program))
		c.args = v.Command[1:]
	} else {
		c.name = "docling"
		if len(v.Command) > 1 {
			c.args = append(c.args, v.Command[1:]...)
		}
		// The options are those of the docling command reference:
		// https://docling-project.github.io/docling/reference/cli/
		c.args = append(c.args, "--to", "md", "--image-export-mode", "placeholder",
			"--no-enable-remote-services", "--no-allow-external-plugins", "--output", outDirPlaceholder)
		if v.ArtifactsPath != "" {
			c.args = append(c.args, "--artifacts-path", v.ArtifactsPath)
		}
		c.args = append(c.args, config.InputPlaceholder)
		if !v.AllowModelDownloads {
			c.env = []string{"HF_HUB_OFFLINE=1", "HF_HUB_DISABLE_TELEMETRY=1"}
		}
	}
	var size, mtime int64
	if fi, err := os.Stat(program); err == nil {
		size, mtime = fi.Size(), fi.ModTime().UnixNano()
	}
	b, _ := json.Marshal([]any{formatVersion, program, size, mtime, c.args, c.env, c.exts, c.always})
	sum := sha256.Sum256(b)
	c.print = c.name + ":" + hex.EncodeToString(sum[:8])
	return c, ""
}

// Describe names the converter for the status command.
func (c *Converter) Describe() string {
	when := "for files the built-in readers cannot read"
	if c.always {
		when = "for every file"
	}
	return fmt.Sprintf("%s (%s), %s of %s", c.name, c.program, when, strings.Join(c.exts, " "))
}

// Wants reports whether the converter reads files of this name.
func (c *Converter) Wants(name string) bool {
	return slices.Contains(c.exts, strings.ToLower(path.Ext(name)))
}

// Always reports that every file the converter wants goes to it.
func (c *Converter) Always() bool { return c.always }

// Fingerprint identifies the program and its settings.
func (c *Converter) Fingerprint() string { return c.print }

// capped keeps up to max bytes and calls stop when more arrive.
type capped struct {
	b    bytes.Buffer
	max  int
	over bool
	stop func()
}

func (c *capped) Write(p []byte) (int, error) {
	if c.b.Len()+len(p) > c.max {
		c.over = true
		c.stop()
		return 0, errors.New("output limit reached")
	}
	return c.b.Write(p)
}

// tail keeps the last bytes written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > maxStderr {
		t.b = t.b[len(t.b)-maxStderr:]
	}
	return len(p), nil
}

// last is the last non-empty line, cut short.
func (t *tail) last() string {
	lines := strings.Split(strings.TrimSpace(strings.ToValidUTF8(string(t.b), "")), "\n")
	s := textdoc.Line(lines[len(lines)-1])
	if r := []rune(s); len(r) > 200 {
		s = string(r[len(r)-200:])
	}
	return s
}

func tooMuch() error {
	return fmt.Errorf("%w: the converter wrote more than %d MB", textdoc.ErrTooBig, maxOutput>>20)
}

// Convert reads one document's content. An error of ctx is returned as it is.
func (c *Converter) Convert(ctx context.Context, name string, data []byte) (*textdoc.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ext := strings.ToLower(path.Ext(name))
	if !c.Wants(name) {
		return nil, fmt.Errorf("the converter does not read %q files", ext)
	}
	dir, err := os.MkdirTemp("", "specs-index-convert-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// The program sees a name of our own: a document's name can look like an
	// option.
	input := filepath.Join(dir, "input"+ext)
	if err := os.WriteFile(input, data, 0o600); err != nil {
		return nil, err
	}
	outDir := filepath.Join(dir, "out")
	if err := os.Mkdir(outDir, 0o700); err != nil {
		return nil, err
	}
	outFile := filepath.Join(outDir, "output.md")
	output := "" // the file to read, "" for standard output
	args := make([]string, len(c.args))
	for i, a := range c.args {
		if a == outDirPlaceholder { // docling names its file after the input
			args[i], output = outDir, filepath.Join(outDir, "input.md")
			continue
		}
		if strings.Contains(a, config.OutputPlaceholder) {
			output = outFile
		}
		args[i] = strings.NewReplacer(config.InputPlaceholder, input, config.OutputPlaceholder, outFile).Replace(a)
	}
	tctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rctx, stop := context.WithCancel(tctx) // cancelled when the output is too large
	defer stop()
	cmd := exec.CommandContext(rctx, c.program, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), c.env...)
	stdout := &capped{max: maxOutput, stop: stop}
	if output != "" {
		cmd.Stdout = io.Discard
	} else {
		cmd.Stdout = stdout
	}
	var stderr tail
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	ownGroup(cmd)
	// files that grow past the limit stop the program too
	done := make(chan struct{})
	watched := make(chan bool)
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				watched <- false
				return
			case <-t.C:
				if size(outDir) > 4*maxOutput {
					stop()
					<-done
					watched <- true
					return
				}
			}
		}
	}()
	err = cmd.Run()
	close(done)
	tooBig := <-watched
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case stdout.over || tooBig:
		return nil, tooMuch()
	case errors.Is(tctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%s took longer than %s (convert.timeout_s)", c.name, c.timeout)
	case err != nil:
		if m := stderr.last(); m != "" {
			return nil, fmt.Errorf("%s failed: %v: %s", c.name, err, m)
		}
		return nil, fmt.Errorf("%s failed: %v", c.name, err)
	}
	md := stdout.b.Bytes()
	if output != "" {
		if md, err = readOutput(output); err != nil {
			return nil, fmt.Errorf("%s: %w", c.name, err)
		}
	}
	return document(c.name, md)
}

// size is the size of the regular files under dir.
func size(dir string) (n int64) {
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

func readOutput(file string) ([]byte, error) {
	fi, err := os.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("it wrote no Markdown file")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxOutput+1))
	if err == nil && len(b) > maxOutput {
		err = tooMuch()
	}
	return b, err
}

// document cleans the converter's Markdown: valid UTF-8, plain line ends and
// no control characters.
func document(name string, md []byte) (*textdoc.Document, error) {
	text := strings.ReplaceAll(strings.TrimPrefix(string(md), "\ufeff"), "\r\n", "\n")
	text = textdoc.Normalise(strings.ReplaceAll(text, "\r", "\n"))
	if len(text) > maxOutput {
		return nil, tooMuch()
	}
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("%w: %s gave no text", textdoc.ErrNoText, name)
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return &textdoc.Document{Text: []byte(text), Notes: []string{"read by the converter " + name + ", which gives no page positions"}}, nil
}
