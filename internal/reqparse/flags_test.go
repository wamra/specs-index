package reqparse

import (
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/markdown"
)

// flagsOf analyzes text and returns, per requirement, "name=evidence" of each
// flag, checking that every evidence span cuts the source.
func flagsOf(t *testing.T, text string, s Settings) [][]string {
	t.Helper()
	res := Analyze(markdown.ReadTree("doc.md", []byte(text)), []byte(text), Options{Settings: s})
	var out [][]string
	for _, r := range res.Reqs {
		var fs []string
		for _, f := range r.Flags {
			if f.Span.Start < 0 || f.Span.End > len(text) || f.Span.Start >= f.Span.End {
				t.Fatalf("flag %s span %d..%d outside the text", f.Name, f.Span.Start, f.Span.End)
			}
			fs = append(fs, f.Name+"="+text[f.Span.Start:f.Span.End])
		}
		out = append(out, fs)
	}
	return out
}

func names(fs []string) []string {
	var out []string
	for _, f := range fs {
		n, _, _ := strings.Cut(f, "=")
		out = append(out, n)
	}
	return out
}

func TestDocumentFlags(t *testing.T) {
	cases := []struct {
		name, text string
		want       []string // flag=evidence of the first requirement
	}{
		{"vague", "PU-1: The pump shall start quickly.\n\nPU-2: x shall y.\n", []string{"vague=quickly"}},
		{"escape hides its own vague word", "PU-1: The pump shall flush as appropriate.\n\nPU-2: x shall y.\n", []string{"escape_clause=as appropriate"}},
		{"words inside other words", "PU-1: The breakfast menu shall list the easel.\n\nPU-2: x shall y.\n", nil},
		{"quoted word", "PU-1: The button shall read \"fast\" in the menu.\n\nPU-2: x shall y.\n", nil},
		{"tbd", "PU-1: The flow limit shall be TBD litres.\n\nPU-2: x shall y.\n", []string{"tbd=TBD"}},
		{"to be confirmed", "PU-1: The colour shall be to be confirmed later.\n\nPU-2: x shall y.\n", []string{"tbd=to be confirmed"}},
		{"tbr", "PU-1: The flow shall stay under 3 l (TBR).\n\nPU-2: x shall y.\n", []string{"tbr=TBR"}},
		{"missing modal", "PU-1: Flow readings once a minute.\n\nPU-2: x shall y.\n", []string{"missing_modal=Flow readings once a minute."}},
		{"two obligations", "PU-1: The pump shall stop and the panel shall beep.\n\nPU-2: x shall y.\n", []string{"compound=The pump shall stop and the panel shall beep."}},
		{"relative clause", "PU-1: The pump shall accept any code that the nurse must type.\n\nPU-2: x shall y.\n", nil},
		{"one verb list", "PU-1: The pump shall list alarms and warnings.\n\nPU-2: x shall y.\n", nil},
		{"withdrawn id", "PU-1 was withdrawn last spring.\n\nPU-1: The pump shall hum.\n\nPU-2: x shall y.\n", []string{"reused_id=PU-1 was withdrawn last spring."}},
		{"story rationale", "As a nurse, I want a log, so that I can answer quickly.\n", nil},
	}
	for _, c := range cases {
		got := flagsOf(t, c.text, Settings{})
		if len(got) == 0 {
			t.Errorf("%s: no requirement", c.name)
			continue
		}
		if !slices.Equal(got[0], c.want) {
			t.Errorf("%s: flags = %q, want %q", c.name, got[0], c.want)
		}
	}
}

func TestSplitSentenceFlagsEveryPart(t *testing.T) {
	text := "# D\n\nThe pump shall log each dose and shall print a label.\n"
	got := flagsOf(t, text, Settings{})
	if len(got) != 2 {
		t.Fatalf("requirements = %d", len(got))
	}
	for _, g := range got {
		if !slices.Equal(g, []string{"compound=The pump shall log each dose and shall print a label."}) {
			t.Errorf("flags = %q", g)
		}
	}
}

func TestProjectWordsAddToTheBuiltInLists(t *testing.T) {
	text := "PU-1: The pump shall be snappy, subject to mood.\n\nPU-2: x shall y.\n"
	if got := flagsOf(t, text, Settings{}); len(got[0]) != 0 {
		t.Fatalf("built-in lists matched %q", got[0])
	}
	got := flagsOf(t, text, Settings{VagueTerms: []string{"Snappy"}, EscapeClauses: []string{"subject  to mood"}})
	if !slices.Equal(names(got[0]), []string{"escape_clause", "vague"}) {
		t.Errorf("flags = %q", got[0])
	}
}
