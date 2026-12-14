package convert

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Markdown the fake gives: a byte order mark, Windows and old Mac line ends,
// a control character, a ligature, and no newline at the end.
const rawMarkdown = "\ufeff# Title\r\n\r\nThe system shall keep \x00scans of \ufb01les.\rlast line"

// The Markdown the converter must hand on.
const cleanMarkdown = "# Title\n\nThe system shall keep scans of files.\nlast line\n"

// fakeConverter is the converter program. The mode says what it does; the
// arguments are the ones the converter builds: either the docling ones (with
// "--output <dir>") or {input} followed by an optional "--to=<file>".
func fakeConverter(mode string, args []string) int {
	var output string
	for i, a := range args {
		switch {
		case a == "--output" && i+1 < len(args):
			output = filepath.Join(args[i+1], "input.md")
		case strings.HasPrefix(a, "--to="):
			output = strings.TrimPrefix(a, "--to=")
		}
	}
	emit := func(md string) int {
		if output == "" {
			fmt.Print(md)
			return 0
		}
		if err := os.WriteFile(output, []byte(md), 0o600); err != nil {
			return 9
		}
		return 0
	}
	switch mode {
	case "ok":
		return emit(rawMarkdown)
	case "empty":
		return emit("  \r\n \n")
	case "fail":
		fmt.Fprintln(os.Stderr, "Traceback (most recent call last)\nboom: cannot convert \x1b[31m")
		return 3
	case "silent":
		return 0
	case "over":
		return emit(strings.Repeat("x", 8<<20+1))
	case "grow":
		// more than four times the limit in files, then stay alive until stopped
		f, err := os.Create(filepath.Join(filepath.Dir(output), "big.bin"))
		if err != nil {
			return 9
		}
		chunk := make([]byte, 1<<20)
		for i := 0; i < 33; i++ {
			if _, err := f.Write(chunk); err != nil {
				return 9
			}
		}
		f.Close()
		time.Sleep(time.Minute)
	case "block":
		time.Sleep(time.Minute)
	case "env":
		return emit(fmt.Sprintf("HF_HUB_OFFLINE=%s\nHF_HUB_DISABLE_TELEMETRY=%s\nargs %s\n",
			os.Getenv("HF_HUB_OFFLINE"), os.Getenv("HF_HUB_DISABLE_TELEMETRY"), strings.Join(args, " ")))
	}
	return 8
}
