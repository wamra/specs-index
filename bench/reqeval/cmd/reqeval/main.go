// Command reqeval scores a requirement detector on the bad-document corpus
// and prints the table. Run it from the repository root:
//
//	go run ./bench/reqeval/cmd/reqeval            # the v1.0.1 parser (baseline)
//	go run ./bench/reqeval/cmd/reqeval -json FILE # also write the numbers
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/wamra/specs-index/bench/reqeval"
)

func main() {
	jsonOut := flag.String("json", "", "write the report as JSON to this file")
	name := flag.String("detector", "baseline", "baseline (the v1.0.1 parser), rules (the rule-based detector) or oracle (the truth itself)")
	flag.Parse()
	var det reqeval.Factory
	switch *name {
	case "baseline":
		det = reqeval.Stateless(reqeval.Baseline)
	case "rules":
		det = reqeval.Stateless(reqeval.Rules)
	case "oracle":
		det = reqeval.Oracle()
	default:
		fmt.Fprintf(os.Stderr, "unknown detector %q\n", *name)
		os.Exit(2)
	}
	rep := reqeval.Score(det)
	reqeval.WriteTable(os.Stdout, *name, rep)
	if *jsonOut != "" {
		b, err := json.MarshalIndent(struct {
			Detector string
			Note     string
			Report   reqeval.Report
		}{*name, "synthetic corpus; see internal/corpus/baddocs_sources.go", rep}, "", " ")
		if err == nil {
			err = os.WriteFile(*jsonOut, append(b, '\n'), 0o644)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
