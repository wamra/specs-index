package config

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Values of convert.provider (and none, which means off).
const (
	ConvertOff     = "off"
	ConvertAuto    = "auto" // docling, if it is installed on PATH
	ConvertDocling = "docling"
	ConvertCommand = "command" // any local program, see Convert.Command
)

// Values of convert.when.
const (
	WhenNeeded = "needed" // files the built-in readers cannot read, or only in part
	WhenAlways = "always" // every file of the extensions
)

// Placeholders of convert.command.
const (
	InputPlaceholder  = "{input}"
	OutputPlaceholder = "{output}"
)

// Defaults of the convert section.
const (
	DefaultConvertTimeoutS = 300
	maxConvertTimeoutS     = 3600
	doclingProgram         = "docling"
)

// DefaultConvertExtensions are the files a converter reads when the file names
// none: PDF, where scans and complex layouts need one.
var DefaultConvertExtensions = []string{".pdf"}

// Convert is the "convert" section: an optional converter, a program on this
// machine, that turns documents the built-in readers cannot read (scans) or
// read poorly (complex layouts) into Markdown. Provider is off, auto (the
// default: docling when it is on PATH, otherwise nothing), docling or command.
// The zero value is off; Load fills in auto.
type Convert struct {
	Provider string `json:"provider,omitempty"`
	// Command is the argument list of the program. No shell is involved. For
	// the command provider it must hold {input}, the file to read; with
	// {output} the program writes its Markdown to that file, without it to
	// standard output. For docling it is optional: the program and extra
	// arguments. The program is a bare name looked up on PATH or an absolute
	// path.
	Command    []string `json:"command,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
	When       string   `json:"when,omitempty"`
	TimeoutS   int      `json:"timeout_s,omitempty"` // seconds one file may take
	// ArtifactsPath is the folder of docling's pre-fetched models.
	ArtifactsPath string `json:"artifacts_path,omitempty"`
	// AllowModelDownloads lets docling fetch models from Hugging Face; without
	// it docling runs with HF_HUB_OFFLINE=1.
	AllowModelDownloads bool `json:"allow_model_downloads,omitempty"`
}

func (c *Config) validateConvert() error {
	v := &c.Convert
	v.Provider = strings.ToLower(strings.TrimSpace(v.Provider))
	switch v.Provider {
	case "", ConvertAuto:
		v.Provider = ConvertAuto
		if len(v.Command) > 0 {
			return fmt.Errorf("convert.command: set convert.provider to %s or %s with it", ConvertCommand, ConvertDocling)
		}
	case None, ConvertOff:
		v.Provider = ConvertOff
	case ConvertDocling:
	case ConvertCommand:
		if len(v.Command) < 2 {
			return errors.New("convert.command: want the program and its arguments")
		}
		if !slices.ContainsFunc(v.Command[1:], func(a string) bool { return strings.Contains(a, InputPlaceholder) }) {
			return fmt.Errorf("convert.command: one argument must hold %s", InputPlaceholder)
		}
	default:
		return fmt.Errorf("convert.provider %q: want %s, %s, %s or %s", v.Provider, ConvertOff, ConvertAuto, ConvertDocling, ConvertCommand)
	}
	if len(v.Command) > 0 {
		p := expandHome(v.Command[0])
		// a relative path would be read from the project folder
		if p == "" || !filepath.IsAbs(p) && strings.ContainsAny(p, `/\`) {
			return fmt.Errorf("convert.command %q: want a program name looked up on PATH or an absolute path", v.Command[0])
		}
	}
	v.ArtifactsPath = expandHome(v.ArtifactsPath)
	switch v.When {
	case "", WhenNeeded, WhenAlways:
	default:
		return fmt.Errorf("convert.when %q: want %s or %s", v.When, WhenNeeded, WhenAlways)
	}
	if v.TimeoutS < 0 || v.TimeoutS > maxConvertTimeoutS {
		return fmt.Errorf("convert.timeout_s %d: want 0 (the default) to %d", v.TimeoutS, maxConvertTimeoutS)
	}
	for i, e := range v.Extensions {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != ".pdf" && e != ".docx" {
			return fmt.Errorf("convert.extensions %q: want .pdf or .docx", v.Extensions[i])
		}
		v.Extensions[i] = e
	}
	return nil
}

// ConverterProgram finds the program the convert section names; ok is false
// when conversion is off or the program is not installed.
func (c Config) ConverterProgram() (string, bool) {
	name := doclingProgram
	switch c.Convert.Provider {
	case ConvertAuto:
	case ConvertDocling, ConvertCommand:
		if len(c.Convert.Command) > 0 {
			name = expandHome(c.Convert.Command[0])
		}
	default: // off, and the zero value
		return "", false
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return p, true
}
