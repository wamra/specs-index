package reqeval

import (
	"github.com/wamra/specs-index/internal/blocks"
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
// Markdown block tree) with the default settings. Links are those of the v1.0.1
// parser, which the indexer still uses: links are phase 2b. A requirement's Key
// is its author ID when it has one, else a hash of its section path and
// normalised text.
func RulesDetailed(name string, text []byte) (DocResult, RuleTrace) {
	tree := markdown.ReadTree(name, text)
	r := reqparse.Analyze(tree, text, reqparse.Options{})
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
	res.Links = Baseline(name, text).Links
	_ = blocks.Version
	return res, tr
}

// Rules is RulesDetailed without the trace.
func Rules(name string, text []byte) DocResult {
	res, _ := RulesDetailed(name, text)
	return res
}
