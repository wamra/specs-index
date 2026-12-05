# bench

Benchmark runner for specs-index. The measured results are the JSON files under `results/`.

- `runner.go`, `metrics.go`, `orama.go`, `rss_*.go`: the runner (`go run ./bench --config A|B|C|baseline --out FILE`). Run it from the repository root.
- `queries.json`: labelled queries (`exact_id`, `keyword`, `semantic`, `filtered`); includes every query of `testdata/corpus/truth.json`. `go test ./bench/...` checks that every expected key exists in the corpus.
- `orama/`: Node harness for config C (`npm install` there first; `node_modules/` is git-ignored).
- `results/`: one JSON per run; each run records its configuration and numbers.
- `reqeval/`: scores a requirement detector on the synthetic bad-document corpus (`internal/corpus/baddocs_sources.go`, truth in `testdata/baddocs/truth.json`): detection precision and recall by span overlap, ID recognition, false IDs on decoy strings, links and identity stability under edit, re-order and insert. `go run ./bench/reqeval/cmd/reqeval` scores the v1.0.1 parser (`results/requirement-parsing-baseline.json`); `go test ./bench/reqeval` runs in milliseconds and needs nothing else. Regenerate the truth file after editing the sources with `go test ./internal/corpus -run TestBadTruthFileIsCurrent -update-baddocs`.

Config A makes **paid Amazon Bedrock calls** and needs `--allow-cloud` (Titan takes one text per request: one call per chunk plus at most one per embedded query per pass; A defaults to 1 warm-up and 1 timed pass, so at most 88 + 53 x 2 = 194 calls; `--repeats` scales it). `--corpus` accepts only the fixture corpus. `--price-per-1k-tokens` has no default. Runs build their index in a temporary directory and never touch a real index. `go test ./bench/...` needs no Ollama, Node or network.
