// Package corpus gives tests access to the fixture corpus under
// testdata/corpus and its ground-truth file.
package corpus

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var (
	once sync.Once
	dir  string
)

// sourceDir is the tracked fixture tree, testdata/corpus (features and truth.json).
func sourceDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "corpus")
}

// Dir returns the absolute path of the fixture corpus as the tests use it: a
// temporary copy of testdata/corpus plus docs/*.md written from docFiles.
// The copy is removed by Main when the package's tests end.
func Dir() string {
	once.Do(func() {
		tmp, err := os.MkdirTemp("", "specs-corpus-")
		if err != nil {
			panic(err)
		}
		src := sourceDir()
		err = filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(src, p)
			if e.IsDir() {
				return os.MkdirAll(filepath.Join(tmp, rel), 0o755)
			}
			if strings.HasSuffix(rel, ".md") { // never tracked; ignore a stray local copy
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(tmp, rel), b, 0o644)
		})
		if err == nil {
			err = os.MkdirAll(filepath.Join(tmp, "docs"), 0o755)
		}
		for name, body := range docFiles {
			if err == nil {
				err = os.WriteFile(filepath.Join(tmp, filepath.FromSlash(name)), []byte(body), 0o644)
			}
		}
		if err != nil {
			panic(err)
		}
		dir, _ = filepath.EvalSymlinks(tmp)
	})
	return dir
}

// Main is for TestMain: it runs the package's tests and removes the corpus copy.
func Main(m interface{ Run() int }) int {
	// No test may write into the real user config directory (the config file,
	// repos.d): the tests and the binaries they start run under a temporary home.
	home, err := os.MkdirTemp("", "specs-index-home-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Unsetenv("SPECS_INDEX_CONFIG")
	code := m.Run()
	if dir != "" {
		os.RemoveAll(dir)
	}
	return code
}

// TruthEntity is one entity expected from the corpus. Paths are relative to
// the corpus root with forward slashes; lines are 1-based. StepLines lists the
// lines of a scenario's own steps (scenarios only).
type TruthEntity struct {
	Key       string `json:"key"`
	Type      string `json:"type"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Title     string `json:"title"`
	StepLines []int  `json:"step_lines,omitempty"`
}

// TruthEdge is one expected explicit edge.
type TruthEdge struct {
	Src  string `json:"src"`
	Dst  string `json:"dst"`
	Kind string `json:"kind"`
	// Origin is field, table, tag or mention (model.Edge.Origin values).
	Origin string `json:"origin"`
	// Path is the corpus-relative file in which the edge is written.
	Path string `json:"path"`
}

// TruthUncovered lists the deliberate gaps in the corpus.
type TruthUncovered struct {
	RequirementsWithoutDesign []string `json:"requirements_without_design"`
	DesignsWithoutScenario    []string `json:"designs_without_scenario"`
	Dangling                  []string `json:"dangling"`
	Duplicates                []string `json:"duplicates"`
}

// TruthQuery is a search expectation: every ExpectTop key is in the top
// results, no ExpectAbsent key is in the results.
type TruthQuery struct {
	Q            string   `json:"q"`
	ExpectTop    []string `json:"expect_top"`
	ExpectAbsent []string `json:"expect_absent"`
}

// Truth mirrors testdata/corpus/truth.json.
type Truth struct {
	Entities  []TruthEntity  `json:"entities"`
	Edges     []TruthEdge    `json:"edges"`
	Uncovered TruthUncovered `json:"uncovered"`
	Queries   []TruthQuery   `json:"queries"`
}

// LoadTruth reads and decodes truth.json.
func LoadTruth() (Truth, error) {
	var t Truth
	b, err := os.ReadFile(filepath.Join(Dir(), "truth.json"))
	if err != nil {
		return t, err
	}
	err = json.Unmarshal(b, &t)
	return t, err
}
