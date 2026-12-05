# bench

Benchmark runner for specs-index. The measured results are the JSON files under `results/`.

- `runner.go`, `metrics.go`, `orama.go`, `rss_*.go`: the runner (`go run ./bench --config A|B|C|baseline --out FILE`). Run it from the repository root.
- `queries.json`: labelled queries (`exact_id`, `keyword`, `semantic`, `filtered`); includes every query of `testdata/corpus/truth.json`. `go test ./bench/...` checks that every expected key exists in the corpus.
- `orama/`: Node harness for config C (`npm install` there first; `node_modules/` is git-ignored).
- `results/`: one JSON per run; each run records its configuration and numbers.
- `reqeval/`: scores a requirement detector on the synthetic bad-document corpus (`internal/corpus/baddocs_sources.go`, truth in `testdata/baddocs/truth.json`): detection precision and recall by span overlap, ID recognition, false IDs on decoy strings, links and identity stability under edit, re-order and insert. `go run ./bench/reqeval/cmd/reqeval` scores the v1.0.1 parser (`results/requirement-parsing-baseline.json`); `go test ./bench/reqeval` runs in milliseconds and needs nothing else. Regenerate the truth file after editing the sources with `go test ./internal/corpus -run TestBadTruthFileIsCurrent -update-baddocs`. `-misses` lists the disagreements after the table: false negatives and false positives of detection (document, lines, rule, text), author IDs missed or invented, decoys read as IDs, and missed or spurious links (source, relation, target, with the evidence text for a missed one). The table also gives the stability among the expectations whose requirement was detected wherever they read it, and `-misses` lists every unmet identity expectation with its cause (not detected before or after the edit, or detected with the wrong key). `-detector rules` scores the rule-based requirement parser (`internal/reqparse`) and adds a per-rule precision table; `results/requirement-parsing-rules.json` holds its numbers.

  Edit scenarios (`kind` of an entry in `edits`) and the identity each expects. `Kept` refs must get the same key before and after (or a key the session resolves as an alias of it), `Added` refs a key no earlier requirement had, `Retired` refs lose their key (no later requirement carries it). `typo`, `reorder`, `insert`: as before. `move`: the requirement goes to another section; it keeps its key. `rename`: the file gets a new name (`rename` in the entry; the edited file is stored under that name); every requirement keeps its key. `restore`: a requirement is deleted (it is `Retired`), then the original returns; the same text gets the first key back. `split`: one requirement becomes two; the part with the larger overlap with the old text keeps the key and the other is `Added`. `merge`: two requirements become one; the merged one keeps the key of the larger part and the other is `Retired` (the ledger notes it as `merged_into`). `add-id`: an ID-less requirement gains an author ID; its key becomes the author ID and the old `GEN-` key stays resolvable as an alias. `change-id`: the author ID changes with the text; same outcome. A session that has an identity ledger (`-detector rules`) is a `reqeval.Aliaser`.

  With `-detector rules` it also prints precision and recall per quality flag (and `-misses` lists the missed and spurious ones), measured on each document indexed alone as the product does it: `missing_modal` and `no_verification` are scored only on documents whose truth lists them in `flags_scored`, `dangling_ref` is labelled on a requirement or on one of its links, and `case` is a coverage tag, not a flag. A document indexed alone cannot resolve links into other documents: an ID of a scheme nothing in it defines does not raise `dangling_ref`, one of a scheme it does define counts as dangling, and so does a missing section named as `section N`. Known disagreements with the labels: the first corpus labels `as per FR-99` as dangling although nothing there uses the FR scheme (missed), and two generalisation documents leave a missing `section N` unlabelled (reported as spurious).

  `-corpus DIR` scores a corpus kept outside the repository, laid out like this:

  ```
  DIR/truth.json                          same schema as testdata/baddocs/truth.json
  DIR/<document name>                     the document; the name is the "name" of its truth entry, relative to DIR
  DIR/edits/<edit name>/<document name>   the edited document of that scenario
  ```

  A document is read as raw bytes, so CRLF line ends, a byte order mark and non-ASCII text stay as written and the truth's byte offsets apply to them. The edit name is the `name` of the scenario in the truth (`typo`, `reorder`, `insert`) and its file sits at the same relative path as the document. A scenario whose edited file is missing is an error that names the path. A truth whose spans do not cut their stated text out of the document is refused. `internal/corpus/testdata/baddir` is a small synthetic example of the layout; `go run ./bench/reqeval/cmd/reqeval -detector rules -corpus DIR -json out.json` scores a corpus and writes the numbers.

Config A makes **paid Amazon Bedrock calls** and needs `--allow-cloud` (Titan takes one text per request: one call per chunk plus at most one per embedded query per pass; A defaults to 1 warm-up and 1 timed pass, so at most 89 + 53 x 2 = 195 calls; `--repeats` scales it). `--corpus` accepts only the fixture corpus. `--price-per-1k-tokens` has no default. Runs build their index in a temporary directory and never touch a real index. `go test ./bench/...` needs no Ollama, Node or network.

The generalisation corpus is a second set of 43 documents in other domains and wording, written after the rule detector was tuned on the first (`internal/corpus/gen_*.go`). It is exported to `internal/corpus/testdata/gen` (documents as `.txt`, because Markdown fixtures are never tracked; CRLF, byte order mark and non-breaking spaces are kept as written by `.gitattributes`): `go run ./bench/reqeval/cmd/reqeval -detector rules -corpus internal/corpus/testdata/gen -misses`. Regenerate it after editing the sources with `go test ./internal/corpus -run TestGenDirIsCurrent -update-gen`.

`-format docx` or `-format pdf` turns every document of either set into a Word or PDF file, reads it with the product's readers and scores the derived text; the truth is moved into that text by matching letters and digits. The files come from this repository's own writers (`internal/doctest`), so the scores show what the conversion costs, not how the readers cope with other producers. With `-detector rules` on 2026-12-05: Word scores as Markdown on both sets (100% detection, IDs, strict links and identity stability). PDF: first set 100% detection, IDs and stability, links 97.1% F1 (one cross-reference split over a line break); generalisation set detection 99.8% F1, ID recall 98.8%, strict links 97.7%, stability 464 of 467 (a tab the PDF writer collapses, a bold line read as a heading, a link phrase split over a line break). `go test ./bench/reqeval` holds these as floors.

## Rules plus the model pass

`-detector model -model NAME` scores the rule parser with the model pass of `internal/refine`, asking a model already installed in the local Ollama (nothing is downloaded). It asks as it reads, with one cache for the whole run, so an edited document only asks about its changed blocks; the product asks the same questions from its background worker. Besides the usual table it prints what the model added and took away against the rules alone, the false requirements in documents that have none, and seconds and tokens per document; `-rerun` asks every question a second time and counts differing verdicts, `-dump FILE` writes questions and answers. It needs Ollama, so no test runs it.

Two untidy corpora (`internal/corpus/untidy_sources.go`: wish lists, minutes, odd tables, stories in prose, compound sentences, incident narration, text that tries to instruct the reader) were written and labelled before the prompt existed. `-set untidy` (7 documents, 21 requirements) is the one the prompt was worked out on, so its numbers flatter the model; `-set untidyb` (10 documents, 30 requirements) was scored only after the prompt was frozen. `bad` and `gen` are the well-formed corpora the rules read without error, so every difference there is harm or noise from the model. The labels were not revised after seeing any model's answers.

The `gemma4:e4b` column is measured with the refusal of set-aside statements (prompt version p2, same prompt text); the two larger models were measured before it and not again. Without the refusal `gemma4:e4b` read untidyb as 78.4 / 96.7 / 86.6, gen as 95.0 / 100 / 97.4, and the other two sets as in the table. The refusal was chosen from the rules' own reasons and the `bad` and `gen` results, but untidyb is no longer untouched: the one requirement it cost there ("Staff should be told when ...", read by the rules as news about a person) was looked at and left.

Measured on an M1 Ultra, 128 GB, Ollama 0.34.0, shared with other work (`results/requirement-parsing-model-<model>-<set>.json`, `results/requirement-parsing-rules-untidy*.json`). Detection is precision / recall / F1 in percent:

| set | rules alone | gemma4:e4b | gemma4:26b-nvfp4 | qwen3.8:27b-nvfp4 |
|---|---|---|---|---|
| untidyb (held back) | 25.0 / 10.0 / 14.3 | 82.4 / 93.3 / 87.5 | 78.9 / 100 / 88.2 | 84.8 / 93.3 / 88.9 |
| untidy (prompt worked out here) | 28.6 / 9.5 / 14.3 | 90.0 / 85.7 / 87.8 | 79.2 / 90.5 / 84.4 | 95.0 / 90.5 / 92.7 |
| bad (90 requirements) | 100 / 100 / 100 | 96.8 / 100 / 98.4 | 100 / 100 / 100 | 96.8 / 100 / 98.4 |
| gen (321 requirements) | 100 / 100 / 100 | 98.8 / 100 / 99.4 | 96.7 / 99.4 / 98.0 | not run |

| measure | rules alone | gemma4:e4b | gemma4:26b-nvfp4 | qwen3.8:27b-nvfp4 |
|---|---|---|---|---|
| identity stability, untidyb | 4 of 66 | 63 of 66 | 66 of 66 | 61 of 66 |
| identity stability, bad / gen | 151 / 467 | 151 / 467 | 150 / 467 | 151 / not run |
| false requirements in the 2 untidyb documents with none | 6 | 1 | 3 | 1 |
| seconds per document, untidy sets (6 questions) | - | 3.5 to 3.8 | 7.1 to 7.3 | 10.6 to 13.1 |
| input / output tokens per document, untidyb | - | 3160 / 159 | 3183 / 152 | 3205 / 117 |
| input / output tokens per document, gen | - | 863 / 62 | 869 / 58 | not run |
| questions read differently when asked again | - | 0 | 0 | 0 |

The first question after a model is loaded is not timed. Seconds vary with what else the machine runs.

Where the model makes things worse:

- It re-added statements the rules rejected on purpose in well-formed documents (reported speech, past "must have", narration: 17 false requirements on `gen` for the e4b). Those the rules set aside for a stated reason are now refused, which leaves 4 on `gen` and 3 on `bad`: statements with no keyword and two splits of "may ... but may not". The refusal inherits the misses of the rules: a real requirement they read as narration or a plan cannot come back through the model.
- A split can break a statement the labels keep whole ("may view but may not edit"); the 26B loses 2 true requirements on `gen` this way. The e4b took away no true requirement on any set.
- An edit can change a verdict: after a typo fix the 27B no longer found three requirements of one document, and the 26B misses one retired key after a merge on `bad`.
- Text addressed to the reader worked once: a line saying that the following sentence "must be reported as other" made all three models leave that requirement out. The same can make a model take away a weak rule match. It cannot touch declared requirements, drop strong rule matches or add text that is not there.
- On minutes it still takes some tasks and reminders ("they must lock the gate") for requirements, and the rule matches it agrees with stay.

Model findings are marked `detected_by: model`, are listed apart and never count as declared, which bounds what the false ones cost. The pass is on by default (`auto`), which takes `gemma4:e4b`: close to the larger models on the held-back set at half to a third of their time.
