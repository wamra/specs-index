package api

import (
	"context"
	"time"

	"github.com/wamra/specs-index/internal/coverage"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/store"
)

// CoverageItem is an entity named in a coverage list.
type CoverageItem struct {
	Key        string `json:"key"`
	Type       string `json:"type"`
	Title      string `json:"title"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	AuthorID   string `json:"author_id"`
	DetectedBy string `json:"detected_by"`
}

// RuleDetectedGroup is the requirements found by rule only (no author ID),
// reported apart from the declared ones: how many there are and which have no
// implementing design.
type RuleDetectedGroup struct {
	Requirements       int            `json:"requirements"`
	WithoutDesignCount int            `json:"without_design_count"`
	WithoutDesign      []CoverageItem `json:"without_design"`
}

// ModelDetectedGroup is what the model pass did: the requirements it
// found (detected_by model, never counted as declared) and the statements it
// took away from the rules.
type ModelDetectedGroup struct {
	Requirements       int              `json:"requirements"`
	WithoutDesignCount int              `json:"without_design_count"`
	WithoutDesign      []CoverageItem   `json:"without_design"`
	Rejected           []ModelRejection `json:"rejected"`
}

// ModelRejection is a statement the rules read as a requirement and the model
// did not.
type ModelRejection struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// DanglingRef is an explicit edge end that no entity defines.
type DanglingRef struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Referrer string `json:"referrer"`
	Side     string `json:"side"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Mention  bool   `json:"mention"`
	// Reason is always undefined_id here (see Unresolved for the others).
	Reason     string          `json:"reason"`
	Origin     string          `json:"origin"`
	Phrase     string          `json:"phrase"`
	Confidence *float64        `json:"confidence,omitempty"`
	Evidence   *model.Evidence `json:"evidence,omitempty"`
}

// UnresolvedRef is a link whose target is a section the document does not
// have (unknown_section) or a URL (external_artifact).
type UnresolvedRef struct {
	Target     string          `json:"target"`
	Relation   string          `json:"relation"`
	Reason     string          `json:"reason"`
	Referrer   string          `json:"referrer"`
	Origin     string          `json:"origin"`
	Path       string          `json:"path"`
	Line       int             `json:"line"`
	Phrase     string          `json:"phrase"`
	Confidence *float64        `json:"confidence,omitempty"`
	Evidence   *model.Evidence `json:"evidence,omitempty"`
}

// DuplicateDef is a later definition of an ID already defined elsewhere.
type DuplicateDef struct {
	Key    string `json:"key"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Detail string `json:"detail"`
}

// KeyPair is two keys with where the first is declared.
type KeyPair struct {
	A    string `json:"a"`
	B    string `json:"b"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

// CoverageResult is the result of coverage. Candidates are suggestions from
// vector similarity, never conflicts; Conflicts are explicit conflicts_with
// pairs. CandidatesNote is non-empty when the candidate scan was skipped
// (on request, or above coverage.CandidateMaxVectors embedded chunks).
type CoverageResult struct {
	RequirementsWithoutDesign  []CoverageItem  `json:"requirements_without_design"`
	DesignsWithoutVerification []CoverageItem  `json:"designs_without_verification"`
	UnlinkedScenarios          []CoverageItem  `json:"unlinked_scenarios"`
	Dangling                   []DanglingRef   `json:"dangling"`
	Unresolved                 []UnresolvedRef `json:"unresolved"`
	Duplicates                 []DuplicateDef  `json:"duplicates"`
	Conflicts                  []KeyPair       `json:"conflicts"`
	Candidates                 []KeyPair       `json:"candidates"`
	CandidatesNote             string          `json:"candidates_note"`
	// DeclaredRequirements counts the requirements with an author ID; the
	// lists above (requirements_without_design) cover those only, unless
	// include_detected was asked for.
	DeclaredRequirements int               `json:"declared_requirements"`
	RuleDetected         RuleDetectedGroup `json:"rule_detected"`
	// ModelDetected is absent unless the model pass found or took away
	// something.
	ModelDetected *ModelDetectedGroup `json:"model_detected,omitempty"`
	// QualityFlags counts the entities carrying each quality flag (hints, see
	// search flag:NAME and show).
	QualityFlags map[string]int `json:"quality_flags"`
}

// CoverageOptions are the flags of coverage. Types is the configured prefix
// mapping (config.Config.Types).
type CoverageOptions struct {
	NoCandidates bool
	Types        map[string]string
	// IncludeDetected also lists requirements found by rule in
	// requirements_without_design (they are always reported in rule_detected).
	IncludeDetected bool
}

// Coverage reports the gaps in the indexed graph.
func Coverage(ctx context.Context, st *store.Store, o CoverageOptions) (CoverageResult, error) {
	started := time.Now()
	rep, err := coverage.Run(ctx, st, coverage.Options{NoCandidates: o.NoCandidates, Types: o.Types, IncludeDetected: o.IncludeDetected})
	if err != nil {
		return CoverageResult{}, err
	}
	items := func(in []coverage.Item) []CoverageItem {
		out := make([]CoverageItem, 0, len(in))
		for _, i := range in {
			out = append(out, CoverageItem{Key: i.Key, Type: i.Type, Title: i.Title, Path: i.Path, Line: i.Line, AuthorID: i.AuthorID, DetectedBy: i.DetectedBy})
		}
		return out
	}
	pairs := func(in []coverage.Pair) []KeyPair {
		out := make([]KeyPair, 0, len(in))
		for _, p := range in {
			out = append(out, KeyPair{A: p.A, B: p.B, Path: p.Path, Line: p.Line})
		}
		return out
	}
	r := CoverageResult{
		RequirementsWithoutDesign:  items(rep.RequirementsWithoutDesign),
		DesignsWithoutVerification: items(rep.DesignsWithoutVerification),
		UnlinkedScenarios:          items(rep.UnlinkedScenarios),
		Dangling:                   make([]DanglingRef, 0, len(rep.Dangling)),
		Unresolved:                 make([]UnresolvedRef, 0, len(rep.Unresolved)),
		Duplicates:                 make([]DuplicateDef, 0, len(rep.Duplicates)),
		Conflicts:                  pairs(rep.Conflicts),
		Candidates:                 pairs(rep.Candidates),
		CandidatesNote:             rep.CandidatesNote,
		DeclaredRequirements:       rep.DeclaredRequirements,
		QualityFlags:               rep.QualityFlags,
		RuleDetected: RuleDetectedGroup{Requirements: rep.RuleDetected.Requirements,
			WithoutDesignCount: len(rep.RuleDetected.WithoutDesign), WithoutDesign: items(rep.RuleDetected.WithoutDesign)},
	}
	if g := rep.ModelDetected; g != nil {
		m := &ModelDetectedGroup{Requirements: g.Requirements, WithoutDesignCount: len(g.WithoutDesign), WithoutDesign: items(g.WithoutDesign), Rejected: []ModelRejection{}}
		for _, x := range g.Rejected {
			m.Rejected = append(m.Rejected, ModelRejection{Path: x.Path, Line: x.Line, Text: x.Text})
		}
		r.ModelDetected = m
	}
	for _, d := range rep.Dangling {
		r.Dangling = append(r.Dangling, DanglingRef{ID: d.ID, Kind: d.Kind, Referrer: d.Referrer, Side: d.Side, Path: d.Path, Line: d.Line, Mention: d.Mention,
			Reason: "undefined_id", Origin: d.Origin, Phrase: d.Phrase, Confidence: d.Confidence, Evidence: d.Evidence})
	}
	for _, u := range rep.Unresolved {
		r.Unresolved = append(r.Unresolved, UnresolvedRef{Target: u.Target, Relation: u.Relation, Reason: u.Reason, Referrer: u.Referrer, Origin: u.Origin,
			Path: u.Path, Line: u.Line, Phrase: u.Phrase, Confidence: u.Confidence, Evidence: u.Evidence})
	}
	for _, d := range rep.Duplicates {
		r.Duplicates = append(r.Duplicates, DuplicateDef{Key: d.Key, Path: d.Path, Line: d.Line, Detail: d.Detail})
	}
	if rec, p := metrics.From(ctx), pendingOf(ctx); rec != nil && p != nil {
		// by hand, the report would have meant reading the indexed documents
		files, err := indexedDocuments(ctx, st, p.root)
		if err != nil {
			return r, nil // recording never fails the command
		}
		n := len(r.RequirementsWithoutDesign) + len(r.DesignsWithoutVerification) + len(r.UnlinkedScenarios) + len(r.Dangling) +
			len(r.Unresolved) + len(r.Duplicates) + len(r.Conflicts) + len(r.Candidates)
		baseB, baseC := metrics.Baseline(1, fileSizes(files))
		dur := time.Since(started)
		p.add(func(outB int64, by string) {
			rec.Command(metrics.Cmd{Op: "coverage", N: n, Dur: dur, Saving: metrics.Savings{OutB: outB, BaseB: baseB, BaseC: baseC, By: by}})
		})
	}
	return r, nil
}

// indexedDocuments are the source documents of the index, sorted by path.
func indexedDocuments(ctx context.Context, st *store.Store, root string) ([]rootedPath, error) {
	rows, err := st.DB().QueryContext(ctx, `SELECT path FROM documents ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rootedPath
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, rootedPath{root, p})
	}
	return out, rows.Err()
}
