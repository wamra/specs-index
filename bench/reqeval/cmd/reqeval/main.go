// Command reqeval scores a requirement detector on a bad-document corpus and
// prints the table. Run it from the repository root:
//
//	go run ./bench/reqeval/cmd/reqeval                       # the v1.0.1 parser (baseline), in-repo corpus
//	go run ./bench/reqeval/cmd/reqeval -detector rules       # the rule-based detector
//	go run ./bench/reqeval/cmd/reqeval -json FILE            # also write the numbers
//	go run ./bench/reqeval/cmd/reqeval -corpus DIR           # a corpus laid out as bench/README.md describes
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/wamra/specs-index/bench/reqeval"
	"github.com/wamra/specs-index/internal/corpus"
)

func main() {
	jsonOut := flag.String("json", "", "write the report as JSON to this file")
	name := flag.String("detector", "baseline", "baseline (the v1.0.1 parser), rules (the rule-based detector) or oracle (the truth itself)")
	dir := flag.String("corpus", "", "score the corpus in this directory (truth.json, documents, edits/<edit name>/...) instead of the in-repo one")
	misses := flag.Bool("misses", false, "also list the false negatives and false positives (document, lines, rule, text) of detection, IDs, decoys and links")
	set := flag.String("set", "bad", "in-repo corpus: bad, gen, untidy (the model prompt was worked out on it) or untidyb (scored only afterwards)")
	flag.Parse()
	sets := map[string]func() []corpus.BadDoc{"bad": corpus.BadDocs, "gen": corpus.GenDocs, "untidy": corpus.UntidyDevDocs, "untidyb": corpus.UntidyTestDocs}
	mk, ok := sets[*set]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown set %q\n", *set)
		os.Exit(2)
	}
	docs := mk()
	source := "synthetic in-repo corpus " + *set + "; see internal/corpus"
	if *dir != "" {
		var err error
		if docs, err = corpus.LoadBadDir(*dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		source = "external corpus " + *dir
	}
	var det reqeval.Factory
	switch *name {
	case "baseline":
		det = reqeval.Stateless(reqeval.Baseline)
	case "rules":
		det = reqeval.RulesFactory()
	case "oracle":
		det = reqeval.OracleFor(docs)
	default:
		fmt.Fprintf(os.Stderr, "unknown detector %q\n", *name)
		os.Exit(2)
	}
	rep := reqeval.ScoreDocs(det, docs)
	reqeval.WriteTable(os.Stdout, *name, rep)
	var rules []reqeval.RuleStat
	if *name == "rules" {
		rules = reqeval.RulePrecision(docs)
		reqeval.WriteRuleTable(os.Stdout, rules)
	}
	var flags []reqeval.FlagStat
	var flagMisses []reqeval.FlagMiss
	if *name == "rules" {
		var err error
		if flags, flagMisses, err = reqeval.ScoreFlags(docs); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		reqeval.WriteFlagTable(os.Stdout, flags)
	}
	if *misses {
		var tr reqeval.Traced
		if *name == "rules" {
			tr = reqeval.RulesDetailed
		}
		reqeval.WriteMisses(os.Stdout, reqeval.FindMisses(det, tr, docs))
		reqeval.WriteStabilityMisses(os.Stdout, rep)
		if *name == "rules" {
			reqeval.WriteFlagMisses(os.Stdout, flagMisses)
		}
	}
	if *jsonOut != "" {
		b, err := json.MarshalIndent(struct {
			Detector string
			Note     string
			Report   reqeval.Report
			Rules    []reqeval.RuleStat `json:",omitempty"`
			Flags    []reqeval.FlagStat `json:",omitempty"`
		}{*name, source, rep, rules, flags}, "", " ")
		if err == nil {
			err = os.WriteFile(*jsonOut, append(b, '\n'), 0o644)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
