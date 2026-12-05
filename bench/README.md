# bench

Benchmark runner for specs-index. The measured results are the JSON files under `results/`.

- `runner.go`, `metrics.go`, `orama.go`, `rss_*.go`: the runner (`go run ./bench --config A|B|C|baseline --out FILE`). Run it from the repository root.
- `queries.json`: labelled queries (`exact_id`, `keyword`, `semantic`, `filtered`); includes every query of `testdata/corpus/truth.json`. `go test ./bench/...` checks that every expected key exists in the corpus.
- `orama/`: Node harness for config C (`npm install` there first; `node_modules/` is git-ignored).
- `results/`: one JSON per run; each run records its configuration and numbers.
- `reqeval/`: scores a requirement detector on the synthetic bad-document corpus (`internal/corpus/baddocs_sources.go`, truth in `testdata/baddocs/truth.json`): detection precision and recall by span overlap, ID recognition, false IDs on decoy strings, links and identity stability under edit, re-order and insert. `go run ./bench/reqeval/cmd/reqeval` scores the v1.0.1 parser (`results/requirement-parsing-baseline.json`); `go test ./bench/reqeval` runs in milliseconds and needs nothing else. Regenerate the truth file after editing the sources with `go test ./internal/corpus -run TestBadTruthFileIsCurrent -update-baddocs`. `-misses` lists the disagreements after the table: false negatives and false positives of detection (document, lines, rule, text), author IDs missed or invented, decoys read as IDs, and missed or spurious links (source, relation, target, with the evidence text for a missed one). `-detector rules` scores the rule-based requirement parser (`internal/reqparse`) and adds a per-rule precision table; `results/requirement-parsing-rules.json` holds its numbers.

  `-corpus DIR` scores a corpus kept outside the repository, laid out like this:

  ```
  DIR/truth.json                          same schema as testdata/baddocs/truth.json
  DIR/<document name>                     the document; the name is the "name" of its truth entry, relative to DIR
  DIR/edits/<edit name>/<document name>   the edited document of that scenario
  ```

  A document is read as raw bytes, so CRLF line ends, a byte order mark and non-ASCII text stay as written and the truth's byte offsets apply to them. The edit name is the `name` of the scenario in the truth (`typo`, `reorder`, `insert`) and its file sits at the same relative path as the document. A scenario whose edited file is missing is an error that names the path. A truth whose spans do not cut their stated text out of the document is refused. `internal/corpus/testdata/baddir` is a small synthetic example of the layout; `go run ./bench/reqeval/cmd/reqeval -detector rules -corpus DIR -json out.json` scores a corpus and writes the numbers.

Config A makes **paid Amazon Bedrock calls** and needs `--allow-cloud` (Titan takes one text per request: one call per chunk plus at most one per embedded query per pass; A defaults to 1 warm-up and 1 timed pass, so at most 89 + 53 x 2 = 195 calls; `--repeats` scales it). `--corpus` accepts only the fixture corpus. `--price-per-1k-tokens` has no default. Runs build their index in a temporary directory and never touch a real index. `go test ./bench/...` needs no Ollama, Node or network.

The generalisation corpus is a second set of 24 documents in other domains and wording, written after the rule detector was tuned on the first (`internal/corpus/gen_sources.go`, `gen_edits.go`). It is exported to `internal/corpus/testdata/gen` (documents as `.txt`, because Markdown fixtures are never tracked; CRLF, byte order mark and non-breaking spaces are kept as written by `.gitattributes`): `go run ./bench/reqeval/cmd/reqeval -detector rules -corpus internal/corpus/testdata/gen -misses`. Regenerate it after editing the sources with `go test ./internal/corpus -run TestGenDirIsCurrent -update-gen`.
