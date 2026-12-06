package reqeval

import (
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/ledger"
	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/reqparse"
)

// RuleTrace is what Rules found in one document beyond the scored result: the
// detection rule of each requirement, in the order of DocResult.Requirements.
type RuleTrace struct {
	Rules      []string
	DetectedBy []string
}

// RulesDetailed runs the rule-based detector (reqparse.Analyze over the
// Markdown block tree) with the default settings. Links are those of the link
// extractor (fields, columns, matrices, cross-reference phrases, mentions). A requirement's Key
// is its author ID when it has one, else a hash of its section path and
// normalised text.
func RulesDetailed(name string, text []byte) (DocResult, RuleTrace) {
	return detailed(name, text, reqparse.Options{})
}

func detailed(name string, text []byte, o reqparse.Options) (DocResult, RuleTrace) {
	tree := markdown.ReadTree(name, text)
	r := reqparse.Analyze(tree, text, o)
	var res DocResult
	var tr RuleTrace
	for _, q := range r.Reqs {
		key := q.AuthorID
		if key == "" {
			key = reqparse.GeneratedKey(name, tree.Sections[q.Section].Path, string(text[q.Span.Start:q.Span.End]), 0)
		}
		res.Requirements = append(res.Requirements, Req{Span: Span{q.Span.Start, q.Span.End}, Key: key})
		tr.Rules = append(tr.Rules, q.Rule)
		tr.DetectedBy = append(tr.DetectedBy, q.DetectedBy)
	}
	for _, id := range r.IDs {
		res.IDs = append(res.IDs, IDMention{Text: id.Text, Start: id.Start, End: id.End})
	}
	res.Links = linksOf(r)
	_ = blocks.Version
	return res, tr
}

// Rules is RulesDetailed without the trace.
func Rules(name string, text []byte) DocResult {
	res, _ := RulesDetailed(name, text)
	return res
}

// RulesFactory starts sessions of the rule-based detector with the identity
// ledger: a requirement's Key is the one the ledger gives it, so a session that
// reads a document and then its edited version shows whether identities
// survive the edit. The candidates are built as the indexer builds them: the
// author ID is unique when it is the first definition of that ID in the
// document, the text is the body of an ID heading or else the statement, and
// a document that vanishes (a renamed file) retires its identities first.
func RulesFactory() Factory {
	return func() Session {
		n := 0
		clock := func() time.Time {
			n++
			return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Minute)
		}
		return &ledgerSession{led: ledger.New(clock)}
	}
}

type ledgerSession struct {
	led  *ledger.Ledger
	last string
	// options of the parser; the zero value is the rules alone
	options reqparse.Options
	// prefetch, when set, runs before a document is read (the model pass asks
	// its questions there)
	prefetch func(name string, text []byte)
}

// Resolve maps a former key to the current one (the session is an Aliaser).
func (s *ledgerSession) Resolve(key string) (string, bool) { return s.led.Resolve(key) }

func (s *ledgerSession) Detect(name string, text []byte) DocResult {
	if s.prefetch != nil {
		s.prefetch(name, text)
	}
	res, _ := detailed(name, text, s.options)
	tree := markdown.ReadTree(name, text)
	r := reqparse.Analyze(tree, text, s.options)
	if s.last != "" && s.last != name {
		s.led.RetireDocument(s.last, "removed")
	}
	s.last = name
	seen := map[string]bool{}
	defs := map[string]int{}
	for _, q := range r.Reqs {
		if q.AuthorID != "" {
			defs[q.AuthorID]++
		}
	}
	occ := map[string]int{}
	cands := make([]ledger.Candidate, len(r.Reqs))
	for i, q := range r.Reqs {
		body := string(text[q.Span.Start:q.Span.End])
		if q.Body != "" {
			body = q.Body
		}
		c := ledger.Candidate{AuthorID: q.AuthorID, DocPath: name, SectionPath: tree.Sections[q.Section].Path, Text: body, Position: i}
		if q.AuthorID != "" && !seen[q.AuthorID] {
			c.UniqueAuthor = true
		}
		c.Contested = q.AuthorID != "" && defs[q.AuthorID] > 1
		seen[q.AuthorID] = true
		if !c.UniqueAuthor {
			ident := strings.Join(c.SectionPath, "\x1f") + "\x00" + ledger.Normalise(body)
			c.Occurrence = occ[ident]
			occ[ident]++
		}
		cands[i] = c
	}
	out := s.led.Apply(name, cands, ledger.Options{})
	for i, a := range out.Assignments {
		res.Requirements[i].Key = a.ID
	}
	return res
}

// linksOf turns the links of the rule-based parser into the harness's form: a
// requirement endpoint by a byte offset inside it, an ID endpoint by its text,
// and a section target by its number or title with the word "section" in
// front, as the truth writes it.
func linksOf(r reqparse.Result) []Link {
	var out []Link
	for _, l := range r.Links {
		subj := Endpoint{ID: l.ReqID, At: -1}
		if l.Req >= 0 {
			subj = Endpoint{At: r.Reqs[l.Req].Span.Start}
		}
		tgt := Endpoint{ID: l.Target, At: l.TargetStart}
		if l.Kind == reqparse.TargetSection {
			tgt.ID = "section " + l.Target
		}
		if l.Reverse {
			subj, tgt = tgt, subj
		}
		out = append(out, Link{Src: subj, Dst: tgt, Rel: l.Rel})
	}
	return out
}
