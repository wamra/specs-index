package readers

import (
	"sort"
	"testing"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/model"
)

type fake struct{}

func (fake) Extensions() []string { return []string{".DOCX"} }
func (fake) Kind() string         { return "document" }
func (fake) Read(path string, src []byte) (*blocks.Tree, error) {
	return blocks.Build(path, len(src), 0, "", nil), nil
}
func (fake) Entities(string, []byte, map[string]string) (model.Doc, error) { return model.Doc{}, nil }

func TestDefaultReaders(t *testing.T) {
	got := Extensions()
	if !sort.StringsAreSorted(got) || len(got) != 4 || got[0] != ".docx" || got[1] != ".feature" || got[2] != ".md" || got[3] != ".pdf" {
		t.Errorf("Extensions = %v", got)
	}
	for name, want := range map[string]bool{"a.md": true, "a.MD": true, "dir/b.feature": true, "c.docx": true, "d.PDF": true, "e.doc": false, "noext": false} {
		if Supported(name) != want {
			t.Errorf("Supported(%q) = %v", name, !want)
		}
	}
	r, _ := For("x.feature")
	if r.Kind() != "feature" {
		t.Errorf("feature kind = %q", r.Kind())
	}
}

func TestRegisterAddsAFormatWithoutTouchingTheCaller(t *testing.T) {
	g := New()
	if g.Supported("a.docx") {
		t.Fatal("empty registry supports .docx")
	}
	g.Register(fake{})
	if !g.Supported("Spec.docx") {
		t.Error("registered extension not found (case-insensitively)")
	}
	if g.Supported("a.md") {
		t.Error("a registry only knows what was registered in it")
	}
}
