# Behaviour scenarios

`features/` holds the behaviour of the product as plain Gherkin scenarios, one file per area:

| File | Area |
|---|---|
| `outcomes.feature` | an item ends as done, pending, skipped or failed, and the status says so |
| `time_limit.feature` | the worker and hook limits, what stops at them, how the settings resolve |
| `model_readiness.feature` | model state per provider driver, the pre-check, the warm-up modes |
| `project_identity.feature` | which repository a hook run indexes |
| `follow_up.feature` | the worker after the text pass, and work that must not be left behind |
| `run_record.feature` | what a run leaves behind for the next reader |
| `journeys.feature` | sequences over days: first run, upgrade, lost index, ledger, patterns, moved projects, peers, interrupted and simultaneous runs |

There is no Gherkin runner. Each scenario has a tag `@S-<area>-<nn>` (`S-limit-06`) and is bound by that id to a Go subtest, named `t.Run("S-limit-06 <title>", ...)`, in the package that owns the behaviour (`bdd_*_test.go`). The steps in those files are named after the Given, When and Then lines. A scenario outline is one subtest with one nested subtest per example row.

`@gap` marks a scenario for behaviour that is not built yet. Its subtest calls `t.Skip("gap: ...")` with the reason, and the assertions under the skip are the acceptance test: delete the skip when the behaviour exists.

A scenario whose result contradicts the documentation is not marked `@gap`: its subtest calls `t.Skip("known defect: ...")` at the step that goes wrong, after the steps before it have passed. At the time of writing that is `S-journey-12` (`ledger import` into a project with no index folder yet fails on the index lock file).

`features/features_test.go` keeps the two sides together. It fails when an id is used twice, a scenario has no id, an id has no Go subtest, or a Go test names an id that no feature file has. It logs the `@gap` scenarios (`go test -v ./features`).

Files under `testdata/corpus/features/` are input data for the indexer, not scenarios of the product.
