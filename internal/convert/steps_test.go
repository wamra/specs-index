package convert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/config"
)

// fakeArg makes the test binary act as the converter program, so the
// subprocess contract is tested without a shell and on every system.
const fakeArg = "fake-converter"

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == fakeArg {
		os.Exit(fakeConverter(os.Args[2], os.Args[3:]))
	}
	os.Exit(m.Run())
}

// givenTempRoot points every temporary-folder variable at an empty folder of
// the test and returns it.
func givenTempRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, root)
	}
	// the test binary is the converter: built with the race detector it would
	// otherwise wait a second at exit, which is not the converter's time
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return root
}

// thenNothingLeft checks that the converter removed its temporary folder.
func thenNothingLeft(t *testing.T, root string) {
	t.Helper()
	left, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("the temporary folder still holds %d entries, first %q", len(left), left[0].Name())
	}
}

// Output channels of the converter.
const (
	chanStdout  = "stdout"
	chanFile    = "file"
	chanDocling = "docling"
)

// givenConfig builds the config of a converter that runs the test binary in
// the given mode and gives its Markdown over the given channel.
func givenConfig(t *testing.T, channel, mode string, timeoutS int) config.Config {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	v := config.Convert{TimeoutS: timeoutS}
	switch channel {
	case chanStdout:
		v.Provider = config.ConvertCommand
		v.Command = []string{exe, fakeArg, mode, config.InputPlaceholder, "two words; $(never run)"}
	case chanFile:
		v.Provider = config.ConvertCommand
		v.Command = []string{exe, fakeArg, mode, config.InputPlaceholder, "--to=" + config.OutputPlaceholder}
	case chanDocling:
		v.Provider = config.ConvertDocling
		v.Command = []string{exe, fakeArg, mode}
	default:
		t.Fatalf("channel %q", channel)
	}
	return config.Config{Convert: v}
}

// givenConverter is New that fails the test when no converter comes back.
func givenConverter(t *testing.T, cfg config.Config) *Converter {
	t.Helper()
	c, note := New(cfg)
	if c == nil {
		t.Fatalf("no converter: %s", note)
	}
	return c
}

// exeName is the name the command provider gives the converter: the base
// name of the program without its extension.
func exeName(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b := filepath.Base(exe)
	return strings.TrimSuffix(b, filepath.Ext(b))
}
