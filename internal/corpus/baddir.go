package corpus

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadBadDir reads a bad-document corpus from a directory:
//
//	DIR/truth.json                              same schema as testdata/baddocs/truth.json
//	DIR/<doc name>                              the document, read as raw bytes
//	DIR/edits/<edit name>/<doc name>            the edited document of that scenario
//
// A doc name is the "name" of its entry in truth.json, a slash-separated path
// relative to DIR. Documents are read as bytes and kept as they are (CRLF, a
// byte order mark and non-ASCII text included). Every document of an entry's
// "edits" must have its edited file; a missing file is an error that names it.
// Every span of the truth must cut its own text out of the document, so a
// truth file that does not match its documents is refused, not scored.
func LoadBadDir(dir string) ([]BadDoc, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "truth.json"))
	if err != nil {
		return nil, err
	}
	var t BadTruth
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "truth.json"), err)
	}
	var out []BadDoc
	for _, dt := range t.Docs {
		if dt.Name == "" {
			return nil, fmt.Errorf("%s: a document has no name", filepath.Join(dir, "truth.json"))
		}
		text, err := readUnder(dir, dt.Name)
		if err != nil {
			return nil, err
		}
		if err := checkSpans(dt, text); err != nil {
			return nil, fmt.Errorf("%s: %w", dt.Name, err)
		}
		for i := range dt.Edits {
			e := &dt.Edits[i]
			if e.Name == "" || strings.ContainsAny(e.Name, `/\`) || e.Name == "." || e.Name == ".." {
				return nil, fmt.Errorf("%s: edit scenario name %q is not a plain name", dt.Name, e.Name)
			}
			docName := dt.Name
			if e.Rename != "" {
				docName = e.Rename
			}
			p := filepath.Join("edits", e.Name, filepath.FromSlash(docName))
			et, err := readUnder(dir, p)
			if err != nil {
				return nil, err
			}
			e.text = et
			if e.After.Name == "" {
				e.After.Name = docName
			}
			if err := checkSpans(e.After, et); err != nil {
				return nil, fmt.Errorf("%s (edit %s): %w", dt.Name, e.Name, err)
			}
		}
		out = append(out, BadDoc{Name: dt.Name, Text: text, Truth: dt})
	}
	return out, nil
}

// readUnder reads rel (slash- or OS-separated) under dir, refusing a path that
// leaves dir.
func readUnder(dir, rel string) (string, error) {
	rel = filepath.FromSlash(rel)
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		strings.Contains(rel, string(filepath.Separator)+".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the corpus directory", rel)
	}
	p := filepath.Join(dir, rel)
	b, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("corpus file %s: %w", p, err)
	}
	return string(b), nil
}

// checkSpans verifies that every span of dt cuts its stated text out of text.
func checkSpans(dt DocTruth, text string) error {
	chk := func(what string, s Span) error {
		if s.Start < 0 || s.End < s.Start || s.End > len(text) {
			return fmt.Errorf("%s: bytes %d-%d are outside the document (%d bytes)", what, s.Start, s.End, len(text))
		}
		if got := text[s.Start:s.End]; got != s.Text {
			return fmt.Errorf("%s: bytes %d-%d hold %q, truth says %q", what, s.Start, s.End, got, s.Text)
		}
		return nil
	}
	for _, r := range dt.Requirements {
		if err := chk("requirement "+r.Ref, r.Span); err != nil {
			return err
		}
		if r.IDSpan != nil {
			if err := chk("id of "+r.Ref, *r.IDSpan); err != nil {
				return err
			}
		}
	}
	for _, l := range dt.Links {
		if err := chk("link "+l.Src+"->"+l.Dst, l.Span); err != nil {
			return err
		}
	}
	for i, d := range dt.NotIDs {
		if err := chk(fmt.Sprintf("decoy %d", i+1), d.Span); err != nil {
			return err
		}
	}
	return nil
}
