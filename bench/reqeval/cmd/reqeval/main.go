// Command reqeval scores a requirement detector on a bad-document corpus and
// prints the table. Run it from the repository root:
//
//	go run ./bench/reqeval/cmd/reqeval                       # the v1.0.1 parser (baseline), in-repo corpus
//	go run ./bench/reqeval/cmd/reqeval -detector rules       # the rule-based detector
//	go run ./bench/reqeval/cmd/reqeval -detector model -model NAME -set untidy
//	                                                         # rules plus the model pass, asking a model installed in Ollama
//	go run ./bench/reqeval/cmd/reqeval -json FILE            # also write the numbers
//	go run ./bench/reqeval/cmd/reqeval -detector rules -format docx   # the corpus read as Word (or pdf)
//	go run ./bench/reqeval/cmd/reqeval -corpus DIR           # a corpus laid out as bench/README.md describes
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/wamra/specs-index/bench/reqeval"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/refine"
	"github.com/wamra/specs-index/internal/reqparse"
)

func main() {
	jsonOut := flag.String("json", "", "write the report as JSON to this file")
	name := flag.String("detector", "baseline", "baseline (the v1.0.1 parser), rules (the rule-based detector), model (rules plus the model pass) or oracle (the truth itself)")
	dir := flag.String("corpus", "", "score the corpus in this directory (truth.json, documents, edits/<edit name>/...) instead of the in-repo one")
	misses := flag.Bool("misses", false, "also list the false negatives and false positives (document, lines, rule, text) of detection, IDs, decoys and links")
	set := flag.String("set", "bad", "in-repo corpus: bad, gen, untidy (the model prompt was worked out on it) or untidyb (scored only afterwards)")
	modelName := flag.String("model", "", "with -detector model: a model installed in the local Ollama (never downloaded)")
	dump := flag.String("dump", "", "with -detector model: write every question and answer to this file")
	loops := flag.Int("loops", reqparse.DefaultLoops, "with -detector model: the most loops of the model pass (refine.max_loops): 1 is a single pass, the later loops verify what the model found and look for what it missed")
	rerun := flag.Bool("rerun", false, "with -detector model: ask every question a second time and count differing verdicts")
	format := flag.String("format", "md", "md, or docx or pdf: turn every document into that format with this repository's own writers, read it back and score the derived text")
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
	if *format != "md" {
		f, ok := map[string]reqeval.Format{"docx": reqeval.Word, "pdf": reqeval.PDF}[*format]
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown format %q\n", *format)
			os.Exit(2)
		}
		c := reqeval.Convert(f, docs)
		docs, source = c.Docs, source+", read as "+f.Name
		fmt.Printf("read as %s: %d documents, %d could not be read, %d labelled requirements not found as written\n", f.Name, len(c.Docs), len(c.Failed), len(c.Lost))
		for _, x := range append(c.Failed, c.Lost...) {
			fmt.Println("  " + x)
		}
	}
	var det reqeval.Factory
	var run *reqeval.ModelRun
	var effect *reqeval.ModelEffect
	switch *name {
	case "baseline":
		det = reqeval.Stateless(reqeval.Baseline)
	case "rules":
		det = reqeval.RulesFactory()
	case "model":
		m, note, err := refine.Connect(context.Background(), config.Config{Refine: config.Refine{Provider: config.Ollama, Model: *modelName}}, "")
		if *modelName == "" || err != nil || m == nil {
			fmt.Fprintln(os.Stderr, "no model: -model NAME of an installed model is needed;", note, err)
			os.Exit(2)
		}
		// load the model before anything is timed
		if _, err := m.Ask(context.Background(), `{"units":[{"n":1,"text":"The system shall start."}]}`); err != nil {
			fmt.Fprintln(os.Stderr, "no model:", err)
			os.Exit(2)
		}
		if *loops < 1 || *loops > reqparse.MaxLoopsLimit {
			fmt.Fprintf(os.Stderr, "-loops %d: want 1 to %d\n", *loops, reqparse.MaxLoopsLimit)
			os.Exit(2)
		}
		run = reqeval.NewModelRun(m)
		run.Loops = *loops
		defer run.Close()
		if *dump != "" {
			f, err := os.Create(*dump)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			defer f.Close()
			run.Dump = f
		}
		// the first read of every document, for what it costs
		e := run.Effect(docs)
		effect = &e
		det = run.Factory()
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
	var asked, differ int
	if run != nil {
		reqeval.WriteEffect(os.Stdout, *effect)
		fmt.Printf("questions in all, edit scenarios included: %d in %d requests, %.0f s\n", run.Calls, run.Requests, run.Took.Seconds())
		if *rerun {
			asked, differ = run.Rerun(docs)
			fmt.Printf("asked again: %d of %d blocks read differently\n", differ, asked)
		}
		if run.Err != nil {
			fmt.Fprintf(os.Stderr, "%d question(s) failed, the numbers are void: %v\n", run.Failed, run.Err)
			os.Exit(1)
		}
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
		switch {
		case *name == "rules":
			tr = reqeval.RulesDetailed
		case run != nil:
			tr = run.Detailed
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
			// of -detector model
			Model              string               `json:",omitempty"`
			Effect             *reqeval.ModelEffect `json:",omitempty"`
			Asked, ReadDiffers int                  `json:",omitempty"`
		}{*name, source, rep, rules, flags, modelOf(run), effect, asked, differ}, "", " ")
		if err == nil {
			err = os.WriteFile(*jsonOut, append(b, '\n'), 0o644)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

func modelOf(run *reqeval.ModelRun) string {
	if run == nil {
		return ""
	}
	return run.M.Identity
}
