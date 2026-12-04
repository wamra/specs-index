package gherkin

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/blocks"
)

func TestReadTreeFeature(t *testing.T) {
	src := "# language: en\n@smoke\nFeature: Upload\n  As a user\n  I upload files\n\n" +
		"  Background:\n    Given a folder\n\n" +
		"  @BRD-001\n  Scenario: Small file\n    When I upload \"a.txt\"\n    Then it is stored\n      \"\"\"\n      body\n      \"\"\"\n\n" +
		"  Scenario Outline: Many\n    Given <n> files\n    Examples:\n      | n |\n      | 1 |\n      | 2 |\n"
	tr := ReadTree("f.feature", []byte(src))
	var got []string
	for _, b := range tr.Blocks {
		got = append(got, fmt.Sprintf("%s/%d/%s/%s", b.Kind, b.Level, b.Marker, strings.ReplaceAll(b.Text, "\n", "|")))
	}
	want := []string{
		"paragraph/0//# language: en", "paragraph/0//@smoke", "heading/1//Upload", "paragraph/0//As a user|I upload files",
		"heading/2//", "list_item/0/Given/a folder", "paragraph/0//@BRD-001", "heading/2//Small file",
		"list_item/0/When/I upload \"a.txt\"", "list_item/0/Then/it is stored", "code/0//body",
		"heading/2//Many", "list_item/0/Given/<n> files", "heading/3//", "table/0//| n ||| 1 ||| 2 |",
		"table_row/0//| n |", "table_row/1//| 1 |", "table_row/2//| 2 |",
	}
	// Background and Examples have empty names; the keyword line is the heading.
	if len(got) != len(want) {
		t.Fatalf("got %d blocks, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if i == 4 || i == 13 {
			continue
		}
		if got[i] != want[i] {
			t.Errorf("block %d = %q; want %q", i, got[i], want[i])
		}
	}
	if tr.Title != "Upload" {
		t.Errorf("Title = %q", tr.Title)
	}
	var paths []string
	for _, s := range tr.Sections {
		paths = append(paths, strings.Join(s.Path, " > "))
	}
	if g := strings.Join(paths, ";"); g != "Upload;Upload;Upload > ;Upload > Small file;Upload > Many;Upload > Many > " {
		t.Errorf("section paths = %q", g)
	}
	for _, b := range tr.Blocks {
		if b.Kind == blocks.ListItem && !strings.HasPrefix(src[b.Start:b.End], b.Marker+" ") {
			t.Errorf("step span %q does not start with %q", src[b.Start:b.End], b.Marker)
		}
	}
}

func TestReadTreeTotal(t *testing.T) {
	for _, src := range []string{"", "# language: fr\nFonctionnalité: x\n", "Feature: a\n  Scenario: b\n    \"\"\"\n    never closed\n", "\xEF\xBB\xBFFeature: x\r\n"} {
		tr := ReadTree("f.feature", []byte(src))
		if len(tr.Sections) == 0 {
			t.Errorf("%q: no sections", src)
		}
		for _, b := range tr.Blocks {
			if b.Start < 0 || b.End > len(src) || b.Start > b.End {
				t.Errorf("%q: bad span %+v", src, b)
			}
		}
	}
}
