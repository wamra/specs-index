package pdftext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/wamra/specs-index/internal/textdoc"
)

// A PDF is parsed in a process of its own: a hostile or broken file can make a
// parser loop for ever, exhaust the stack or the memory, none of which can be
// recovered from inside the process (and the MCP server lives long). The
// binary runs itself with childArg, the file on stdin and the result as JSON
// on stdout, under a time limit and a memory limit.

const childArg = "__pdftext"

const (
	maxMemory = 1 << 30  // bytes of heap the child may hold
	maxStack  = 64 << 20 // bytes of one goroutine's stack
	maxReply  = 64 << 20
	// exit codes of the child
	exitMemory = 3
)

// Timeout bounds the parsing of one file. A variable so tests can shorten it.
var Timeout = 60 * time.Second

var childReady atomic.Bool

// HandleChild must be called first in main (and in a TestMain that wants
// isolation): when the process is a parsing child it does the work and exits,
// and otherwise it records that this binary can start one. Without the call
// Read parses in its own process.
func HandleChild() {
	if len(os.Args) == 3 && os.Args[1] == childArg {
		os.Exit(runChild(os.Args[2], os.Stdin, os.Stdout))
	}
	childReady.Store(true)
}

type reply struct {
	Text       string            `json:"text,omitempty"`
	Locators   []textdoc.Locator `json:"locators,omitempty"`
	Notes      []string          `json:"notes,omitempty"`
	Incomplete bool              `json:"incomplete,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Error      string            `json:"error,omitempty"`
}

var kinds = map[string]error{
	"corrupt": textdoc.ErrCorrupt, "encrypted": textdoc.ErrEncrypted, "no_text": textdoc.ErrNoText, "too_big": textdoc.ErrTooBig,
}

type childError struct {
	kind error
	msg  string
}

func (e *childError) Error() string { return e.msg }
func (e *childError) Unwrap() error { return e.kind }

func runChild(name string, in io.Reader, out io.Writer) int {
	debug.SetMemoryLimit(maxMemory * 3 / 4)
	debug.SetMaxStack(maxStack)
	go func() {
		var m runtime.MemStats
		for {
			time.Sleep(100 * time.Millisecond)
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > maxMemory {
				os.Exit(exitMemory)
			}
		}
	}()
	// the parent kills the child at its time limit; should the parent die
	// first, the child must not run on
	time.AfterFunc(Timeout+30*time.Second, func() { os.Exit(4) })
	var r reply
	data, err := io.ReadAll(in)
	var doc *textdoc.Document
	if err == nil {
		doc, err = Extract(name, data)
	}
	if err != nil {
		r.Error = err.Error()
		for k, e := range kinds {
			if errors.Is(err, e) {
				r.Kind = k
			}
		}
	} else {
		r = reply{Text: string(doc.Text), Locators: doc.Locators, Notes: doc.Notes, Incomplete: doc.Incomplete}
	}
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	return 0
}

type capped struct {
	b    bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if c.b.Len()+len(p) > c.max {
		c.over = true
		return 0, errors.New("output limit reached")
	}
	return c.b.Write(p)
}

// Read reads the PDF in data, in a child process when HandleChild was called.
// An error of ctx is returned as it is: it says nothing about the file.
func Read(ctx context.Context, name string, data []byte) (*textdoc.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !childReady.Load() {
		return Extract(name, data)
	}
	exe, err := os.Executable()
	if err != nil {
		return Extract(name, data)
	}
	tctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, exe, childArg, fileTitle(name))
	cmd.Stdin = bytes.NewReader(data)
	out := &capped{max: maxReply}
	cmd.Stdout = out
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	if err != nil {
		var exit *exec.ExitError
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case tctx.Err() != nil:
			return nil, fmt.Errorf("%w: parsing the PDF took longer than %s", textdoc.ErrTooBig, Timeout)
		case out.over:
			return nil, fmt.Errorf("%w: the text of the PDF is too large", textdoc.ErrTooBig)
		case errors.As(err, &exit) && exit.ExitCode() == exitMemory:
			return nil, fmt.Errorf("%w: parsing the PDF needs more than %d MB", textdoc.ErrTooBig, maxMemory>>20)
		case errors.As(err, &exit):
			return nil, fmt.Errorf("%w: the PDF parser stopped on it", textdoc.ErrCorrupt)
		default:
			return nil, fmt.Errorf("start the PDF parser: %w", err)
		}
	}
	var r reply
	if err := json.Unmarshal(out.b.Bytes(), &r); err != nil {
		return nil, fmt.Errorf("%w: the PDF parser gave no result", textdoc.ErrCorrupt)
	}
	if r.Error != "" {
		return nil, &childError{kinds[r.Kind], r.Error}
	}
	if r.Text == "" || len(r.Text) > textdoc.MaxText {
		return nil, textdoc.ErrNoText
	}
	return &textdoc.Document{Text: []byte(r.Text), Locators: r.Locators, Notes: r.Notes, Incomplete: r.Incomplete}, nil
}
