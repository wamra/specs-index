package reqparse_test

import (
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/reqparse"
)

func analyse(name, text string, o reqparse.Options) reqparse.Result {
	return reqparse.Analyze(markdown.ReadTree(name, []byte(text)), []byte(text), o)
}

func TestParseToken(t *testing.T) {
	for _, c := range []struct {
		in, prefix, shape string
		ok                bool
	}{
		{"REQ-001", "REQ", reqparse.ShapePrefix, true},
		{"FR12", "FR", reqparse.ShapePrefix, true},
		{"SRS-4.2.1", "SRS", reqparse.ShapeDotted, true},
		{"REQ-001a", "REQ", reqparse.ShapeDotted, true},
		{"req~login~3", "req", reqparse.ShapeOFT, true},
		{"3.2.1", "", reqparse.ShapeSection, true},
		{"hello", "", "", false},
		{"REQ-", "", "", false},
		{"", "", "", false},
	} {
		tok, ok := reqparse.ParseToken(c.in)
		if ok != c.ok || (ok && (tok.Prefix != c.prefix || tok.Shape != c.shape)) {
			t.Errorf("ParseToken(%q) = %+v, %v; want %s/%s, %v", c.in, tok, ok, c.prefix, c.shape, c.ok)
		}
	}
}

func TestGeneratedKeyIsStableAndNeverAnID(t *testing.T) {
	a := reqparse.GeneratedKey("d.md", []string{"T", "S"}, "The system  shall   work.", 0)
	b := reqparse.GeneratedKey("d.md", []string{"T", "S"}, "the system shall work.", 0)
	if a != b {
		t.Errorf("whitespace and case changed the key: %s vs %s", a, b)
	}
	if a == reqparse.GeneratedKey("d.md", []string{"T", "S"}, "the system shall work.", 1) {
		t.Error("occurrence did not change the key")
	}
	if a == reqparse.GeneratedKey("e.md", []string{"T", "S"}, "the system shall work.", 0) {
		t.Error("document path did not change the key")
	}
	for i := 0; i < 500; i++ {
		k := reqparse.GeneratedKey("d.md", nil, strings.Repeat("x", i), i%3)
		if !reqparse.IsGeneratedKey(k) {
			t.Fatalf("%s is not recognised as generated", k)
		}
		if _, ok := reqparse.ParseToken(k); ok && !strings.HasPrefix(k, "GEN-") {
			t.Fatalf("%s reads as an ID token", k)
		}
	}
	for _, k := range []string{"GEN-1234567890", "GEN-ABC", "REQ-001", "gen-ABCDEFGHJK", "GEN-ABCDEFGHJI"} {
		if reqparse.IsGeneratedKey(k) {
			t.Errorf("IsGeneratedKey(%q) = true", k)
		}
	}
}

func TestNormalise(t *testing.T) {
	for _, c := range []struct{ name, raw, want string }{
		{"status", "Approved", "approved"},
		{"status", "In Review", "in_review"},
		{"status", "banana", ""},
		{"priority", "P0", "critical"},
		{"priority", "High", "high"},
		{"priority", "won't", "wont"},
		{"verification", "Test", "test"},
		{"owner", "Ann", ""},
	} {
		if got := reqparse.Normalise(c.name, c.raw); got != c.want {
			t.Errorf("Normalise(%s, %q) = %q; want %q", c.name, c.raw, got, c.want)
		}
	}
}

// Every statement span cuts exactly its own text out of the source, inside
// its extent, for the whole corpus and its edits; spans do not partially overlap.
func TestSpansSliceTheSourceOnTheCorpus(t *testing.T) {
	check := func(name, text string) {
		res := analyse(name, text, reqparse.Options{})
		prev := -1
		for _, q := range res.Reqs {
			s := q.Span
			if s.Start < 0 || s.End > len(text) || s.Start >= s.End {
				t.Errorf("%s: span %+v outside the document", name, s)
				continue
			}
			if q.Extent.Start > s.Start || q.Extent.End < s.End {
				t.Errorf("%s: span %+v not inside extent %+v", name, s, q.Extent)
			}
			if strings.TrimSpace(text[s.Start:s.End]) != text[s.Start:s.End] {
				t.Errorf("%s: span %q has edge whitespace", name, text[s.Start:s.End])
			}
			if q.DetectedBy != "declared" && q.DetectedBy != "rule" {
				t.Errorf("%s: detected_by %q", name, q.DetectedBy)
			}
			if q.Rule == "" {
				t.Errorf("%s: no rule for %q", name, text[s.Start:s.End])
			}
			if q.DetectedBy == "declared" && q.AuthorID == "" {
				t.Errorf("%s: declared requirement without an ID", name)
			}
			if q.DetectedBy == "rule" && q.AuthorID != "" {
				t.Errorf("%s: rule-detected requirement with ID %s", name, q.AuthorID)
			}
			if s.StartLine > s.EndLine || s.StartLine < 1 {
				t.Errorf("%s: lines %d-%d", name, s.StartLine, s.EndLine)
			}
			if q.IDStart < q.IDEnd && text[q.IDStart:q.IDEnd] != q.AuthorID {
				t.Errorf("%s: ID span holds %q, ID is %q", name, text[q.IDStart:q.IDEnd], q.AuthorID)
			}
			if s.Start < prev {
				t.Errorf("%s: requirements out of document order", name)
			}
			prev = s.Start
		}
		for _, id := range res.IDs {
			if text[id.Start:id.End] != id.Text {
				t.Errorf("%s: ID span holds %q, ID is %q", name, text[id.Start:id.End], id.Text)
			}
		}
	}
	for _, d := range corpus.BadDocs() {
		check(d.Name, d.Text)
		for _, e := range d.Truth.Edits {
			check(d.Name+"#"+e.Name, e.Text())
		}
	}
}

func TestAnalyseIsDeterministic(t *testing.T) {
	for _, d := range corpus.BadDocs() {
		a := analyse(d.Name, d.Text, reqparse.Options{})
		b := analyse(d.Name, d.Text, reqparse.Options{})
		if len(a.Reqs) != len(b.Reqs) || len(a.IDs) != len(b.IDs) {
			t.Fatalf("%s: runs differ", d.Name)
		}
		for i := range a.Reqs {
			if a.Reqs[i].Span != b.Reqs[i].Span || a.Reqs[i].AuthorID != b.Reqs[i].AuthorID || a.Reqs[i].Rule != b.Reqs[i].Rule {
				t.Fatalf("%s: requirement %d differs", d.Name, i)
			}
		}
	}
}

func TestNoRequirementsInProse(t *testing.T) {
	for _, d := range corpus.BadDocs() {
		if !strings.Contains(d.Name, "15_") {
			continue
		}
		if res := analyse(d.Name, d.Text, reqparse.Options{}); len(res.Reqs) != 0 {
			t.Errorf("%s: %d requirements in prose with no obligations", d.Name, len(res.Reqs))
		}
	}
}

func TestRecurringPrefixIsAnIDAndSingletonProseIsNot(t *testing.T) {
	res := analyse("a.md", "# Doc\n\n## ZZ-001 First\n\nThe system shall do a.\n\n## ZZ-002 Second\n\nThe system shall do b.\n", reqparse.Options{})
	if len(res.IDs) != 2 || res.IDs[0].Text != "ZZ-001" {
		t.Fatalf("IDs = %+v", res.IDs)
	}
	res = analyse("b.md", "# Doc\n\n## SHA-256 hashing\n\nThe system shall hash files with SHA-256 and UTF-8.\n", reqparse.Options{})
	for _, id := range res.IDs {
		t.Errorf("accepted %q as an ID", id.Text)
	}
}

func TestSingletonHeadingIDWithAStatementBelowIsAnID(t *testing.T) {
	res := analyse("a.md", "# Doc\n\n## REQ-001 Receipt\n\nThe system shall print a receipt.\n", reqparse.Options{})
	if len(res.IDs) != 1 || res.IDs[0].Text != "REQ-001" {
		t.Fatalf("IDs = %+v", res.IDs)
	}
	if len(res.Schemes) != 1 || res.Schemes[0].Evidence != reqparse.EvHeadStmt {
		t.Errorf("schemes = %+v", res.Schemes)
	}
	// the deny list still wins over the classic heading shape
	for _, doc := range []string{
		"# Doc\n\n## SHA-256 hashing\n\nThe system shall hash files.\n",
		"# Doc\n\n## ISO-27001 controls\n",
		"# Doc\n\n## ZZ_001 Receipt\n\nBackground only.\n",
	} {
		for _, id := range analyse("b.md", doc, reqparse.Options{}).IDs {
			t.Errorf("%q: accepted %s", doc, id.Text)
		}
	}
}

// v1.0.1 read every ATX heading that starts with PREFIX-NUMBER as an entity, a
// lone one included; only the built-in non-ID prefixes are left out unless the
// project registers them.
func TestClassicHeadingIDIsAnEntityWithoutEvidence(t *testing.T) {
	for _, doc := range []string{
		"# Doc\n\n## ZZ-001 Title\n",
		"# Doc\n\n## ZZ-001 Title\n\nBackground only.\n",
		"# Doc\n\n## REQ-001 Receipt\n\nThe system should print a receipt.\n",
	} {
		res := analyse("a.md", doc, reqparse.Options{})
		if len(res.IDs) != 1 || len(res.Schemes) != 1 {
			t.Fatalf("%q: IDs %+v schemes %+v", doc, res.IDs, res.Schemes)
		}
	}
	res := analyse("a.md", "# Doc\n\n## ZZ-001 Title\n", reqparse.Options{})
	if res.Schemes[0].Evidence != reqparse.EvHeadClassic {
		t.Errorf("evidence = %s", res.Schemes[0].Evidence)
	}
	// the exception: a built-in non-ID prefix, unless the project registers it
	deny := "# Doc\n\n## SHA-256 hashing\n\n## UTF-8 text\n"
	if r := analyse("a.md", deny, reqparse.Options{}); len(r.IDs) != 0 {
		t.Errorf("deny-listed headings taken as IDs: %+v", r.IDs)
	}
	reg := reqparse.Options{Settings: reqparse.Settings{Registry: map[string]reqparse.Prefix{"SHA": {Name: "SHA"}}}}
	if r := analyse("a.md", deny, reg); len(r.IDs) != 1 || r.IDs[0].Text != "SHA-256" {
		t.Errorf("registered SHA: IDs %+v", r.IDs)
	}
	// strict mode keeps its meaning: only registered prefixes
	if r := analyse("a.md", "# Doc\n\n## ZZ-001 Title\n", reqparse.Options{Settings: reqparse.Settings{Strict: true}}); len(r.IDs) != 0 {
		t.Errorf("strict accepted %+v", r.IDs)
	}
}

func TestRegistryAcceptsASingletonAndStrictRefusesOthers(t *testing.T) {
	text := "# Doc\n\n## QQ-001 Only one\n\nThe system shall do a.\n\n## ZZ-001 Other\n\nThe system shall do b.\n"
	res := analyse("a.md", text, reqparse.Options{Settings: reqparse.Settings{Registry: map[string]reqparse.Prefix{"QQ": {}}, Strict: true}})
	var ids []string
	for _, id := range res.IDs {
		ids = append(ids, id.Text)
	}
	if len(ids) != 1 || ids[0] != "QQ-001" {
		t.Errorf("strict IDs = %v; want [QQ-001]", ids)
	}
	if len(res.Reqs) != 2 {
		t.Errorf("both statements should still be requirements by rule or ID, got %d", len(res.Reqs))
	}
}

func TestWeakModalsOfPeopleAreNotRequirements(t *testing.T) {
	res := analyse("a.md", "# Notes\n\nWe will meet on Friday. The team should review this document.\n\nThe system should log every login.\n", reqparse.Options{})
	if len(res.Reqs) != 1 {
		t.Fatalf("reqs = %d", len(res.Reqs))
	}
	if res.Reqs[0].Modal != "should" || res.Reqs[0].Rule != "keyword:weak" {
		t.Errorf("req = %+v", res.Reqs[0])
	}
}

func TestSettingsValidate(t *testing.T) {
	if err := (reqparse.Settings{Columns: map[string][]string{"nope": {"x"}}}).Validate(); err == nil {
		t.Error("unknown role accepted")
	}
	if err := (reqparse.Settings{Registry: map[string]reqparse.Prefix{"": {}}}).Validate(); err == nil {
		t.Error("empty prefix accepted")
	}
	if err := (reqparse.Settings{}).Validate(); err != nil {
		t.Error(err)
	}
}

// The analyser never panics and keeps its spans inside the document, whatever
// the bytes (CRLF, BOM, truncated UTF-8, stray pipes and markers).
func FuzzAnalyse(f *testing.F) {
	for _, d := range corpus.BadDocs() {
		f.Add(d.Text)
	}
	f.Add("\xef\xbb\xbf| ID | Req |\r\n|--|--|\r\n| A-1 | The x shall \xff\r\n")
	f.Add("REQ-001\n=======\n\n1.2 The system shall")
	f.Fuzz(func(t *testing.T, text string) {
		res := analyse("f.md", text, reqparse.Options{})
		for _, q := range res.Reqs {
			if q.Span.Start < 0 || q.Span.End > len(text) || q.Span.Start > q.Span.End {
				t.Fatalf("span %+v outside %d bytes", q.Span, len(text))
			}
		}
		for _, id := range res.IDs {
			if id.Start < 0 || id.End > len(text) || text[id.Start:id.End] != id.Text {
				t.Fatalf("ID %+v does not match the source", id)
			}
		}
	})
}

// v1.0.1 took S3-12 or H2-10 (a digit at the end of the prefix) as IDs; quarter
// and version-like names stay out.
func TestDigitEndingPrefixesAreIDsButQuartersAreNot(t *testing.T) {
	for _, id := range []string{"S3-12", "H3-10", "P2-7", "R1B2-4"} {
		if tok, ok := reqparse.ParseToken(id); !ok || tok.Prefix == "" || tok.Text != id {
			t.Errorf("ParseToken(%q) = %+v %v", id, tok, ok)
		}
	}
	for _, s := range []string{"Q3-2025", "Q1-25", "H1-2024", "FY25-3", "SHA3-256", "MD5-1", "B2B"} {
		if tok, ok := reqparse.ParseToken(s); ok && tok.Shape != reqparse.ShapeSection {
			t.Errorf("ParseToken(%q) = %+v; want no ID", s, tok)
		}
	}
	res := analyse("a.md", "# Doc\n\n## S3-12 Title\n\n## Q3-2025 Quarter plan\n", reqparse.Options{})
	if len(res.IDs) != 1 || res.IDs[0].Text != "S3-12" {
		t.Errorf("IDs = %+v", res.IDs)
	}
}

// The title of a setext heading with an ID stops at the end of its line.
func TestSetextHeadingIDTitleHasNoUnderline(t *testing.T) {
	res := analyse("a.md", "# Doc\n\nBRD-030 Setext ID\n-----------------\n\nThe system shall do it.\n", reqparse.Options{})
	if len(res.Reqs) != 1 || res.Reqs[0].Title != "Setext ID" {
		t.Fatalf("reqs = %+v", res.Reqs)
	}
}
