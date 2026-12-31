# Test matrices

Behaviour that depends on several conditions at once is tested as a matrix: the conditions and their levels are declared once with `internal/matrixtest`, and every combination runs as a subtest named `combo:dimension=level,...`. Each matrix has an oracle, a function or table from the combination to the documented result, written from the README and the doc comments. A combination that cannot occur is excluded with its reason.

`scripts/coverage.sh` runs the tests, counts the combinations that passed and writes one description per matrix under `.git/coverage/matrices/`. The matrix sections below are those files, in file-name order; regenerate this page from them after a matrix changes.

A combination whose result contradicts the documentation is not excluded: it is skipped inside the test with `known defect:` and its reason, and does not count as passed. At the time of writing those are six combinations of `commands-with-a-broken-config-or-root` (a config file that does not parse: `show`, `trace`, `sources`, `add` and `remove` do not name the config as the cause, and `ledger export` succeeds), one of `indexer-reindex-decision` (a renamed Word file is converted again although its content and the converter settings are the same), twenty-four of `api-vectors` (`--dims` above the size of the stored vectors panics instead of returning a result or an error), two of `api-savings-by-command` (`show` records no savings baseline although the README lists it among the commands that do), three of `pca-fit` (asked for more components than the points span, the fit returns components that are not orthogonal and explained variance ratios that add up to more than 1), four of `api-ledger-damaged-between-runs` (a `ledger.json` of a newer format with a backup beside it is reported as unreadable, the backup is used and the next index run overwrites the newer file; an unreadable or missing `ledger.json` is not rewritten by an index run that has nothing to parse, although the doctor says the next index run rewrites it) and one of `api-journey-edit-then-reindex` (after BRD-001 is renumbered BRD-004, a field line that still names BRD-001 reaches the requirement through the alias, so coverage reports neither the gap nor the dangling reference a clean run of the same files reports). Where no document says what the result should be, the oracle pins what the code does and says so in a comment ("pinned, not specified").

## Reusable steps

Set-up, actions and checks shared by the matrices and the plain tests of a package live in its `steps_test.go`, named `given...`, `when...` and `then...`. The table lists those used in more than one place.

| Package | Steps |
|---|---|
| `cmd/specs-index` | `whenCLI`, `thenExit`, `thenStreams`, `givenEmptyProject` |
| `internal/api` | `givenHome`, `whenConfigLoaded`, `givenProject`, `givenProjectIn`, `givenFile`, `givenIndexed`, `givenIndexedProject`, `whenOpenedReadOnly`, `treeState`, `thenTreeUnchanged`, `thenHitKeys`, `givenEmbedder`, `givenIndexedWith`, `givenVectorMap`, `givenBasisOf`, `whenSearched`, `thenChunksWithoutVectors`, `givenFaultyEmbedder` |
| `internal/convert` | `givenTempRoot`, `thenNothingLeft`, `givenConfig`, `givenConverter`, `exeName` |
| `internal/coverage` | `givenIndexOf`, `whenReported`, `thenListed` |
| `internal/doctest` | `whenReadDocx`, `whenReadPDF`, `thenLines`, `thenAbsent` |
| `internal/indexer` | `stubConverter.called`, `sampleFile`, `samplePath`, `givenProject`, `project.put`, `project.delete`, `project.rename`, `project.givenConverter`, `project.whenIndexed`, `project.thenKeys`, `project.thenDoc`, `project.thenTextFile`, `project.thenKeysAre` |
| `internal/provider` | `givenHTTPAnswer`, `converseText`, `givenConverse`, `whenGenerate` |
| `internal/quality` | `givenIndex`, `whenFlagsRead`, `thenCarriers` |
| `internal/readers/pdftext` | `assemblePDF`, `streamObj`, `onePage`, `textOf`, `thenKind` |
| `internal/readers` | `givenSource`, `whenReaderFor` |
| `internal/mcp` | `newRoot`, `indexed`, `serve`, `call`, `result`, `treeState` (in `server_test.go` and `readonly_test.go`, used by the tool matrix) |

## Matrices

### api-config-set

Test: `TestConfigSetMatrix`. Strategy: full factorial. Combinations run: 18 of 36 possible (18 after exclusions).

| Dimension | Levels |
|---|---|
| form | key_value, no_equals, empty_key |
| key | string, value_with_equals, unknown, bad_value |
| file | absent, present, broken |

| Excluded | Combinations removed |
|---|---|
| an argument without a well-formed KEY=VALUE is refused before its key or value is read, so one key level stands for all | 18 |

Combinations:

- form=key_value,key=string,file=absent
- form=key_value,key=string,file=present
- form=key_value,key=string,file=broken
- form=key_value,key=value_with_equals,file=absent
- form=key_value,key=value_with_equals,file=present
- form=key_value,key=value_with_equals,file=broken
- form=key_value,key=unknown,file=absent
- form=key_value,key=unknown,file=present
- form=key_value,key=unknown,file=broken
- form=key_value,key=bad_value,file=absent
- form=key_value,key=bad_value,file=present
- form=key_value,key=bad_value,file=broken
- form=no_equals,key=string,file=absent
- form=no_equals,key=string,file=present
- form=no_equals,key=string,file=broken
- form=empty_key,key=string,file=absent
- form=empty_key,key=string,file=present
- form=empty_key,key=string,file=broken

### api-embedder-answers-wrongly

Test: `TestEmbedderAnswersWronglyMatrix`. Strategy: full factorial. Combinations run: 26 of 32 possible (26 after exclusions).

| Dimension | Levels |
|---|---|
| answer | bad_json, wrong_count, wrong_dims, empty_vector, http_400, http_401, http_500, slow |
| operation | index, embed_step, search_auto, search_vector |

| Excluded | Combinations removed |
|---|---|
| a wrong number of vectors and an empty vector are the malformed-answer class of bad_json (provider.ErrMalformed), handled alike once the driver has refused them: they are kept at index, where the reason names each, and the other operations are the bad_json rows | 6 |

Combinations:

- answer=bad_json,operation=index
- answer=bad_json,operation=embed_step
- answer=bad_json,operation=search_auto
- answer=bad_json,operation=search_vector
- answer=wrong_count,operation=index
- answer=wrong_dims,operation=index
- answer=wrong_dims,operation=embed_step
- answer=wrong_dims,operation=search_auto
- answer=wrong_dims,operation=search_vector
- answer=empty_vector,operation=index
- answer=http_400,operation=index
- answer=http_400,operation=embed_step
- answer=http_400,operation=search_auto
- answer=http_400,operation=search_vector
- answer=http_401,operation=index
- answer=http_401,operation=embed_step
- answer=http_401,operation=search_auto
- answer=http_401,operation=search_vector
- answer=http_500,operation=index
- answer=http_500,operation=embed_step
- answer=http_500,operation=search_auto
- answer=http_500,operation=search_vector
- answer=slow,operation=index
- answer=slow,operation=embed_step
- answer=slow,operation=search_auto
- answer=slow,operation=search_vector

### api-journey-document-saved-oddly

Test: `TestOddInputJourneyMatrix`. Strategy: full factorial. Combinations run: 6 of 10 possible (6 after exclusions).

| Dimension | Levels |
|---|---|
| saved_as | emptied, latin1, crlf_bom, heading_only, upper_case_extension |
| reached_by | source, pattern |

| Excluded | Combinations removed |
|---|---|
| only the file name decides whether a pattern still reaches the file; for the other changes a source and a pattern read the same bytes (the reached_by=source rows) | 4 |

Combinations:

- saved_as=emptied,reached_by=source
- saved_as=latin1,reached_by=source
- saved_as=crlf_bom,reached_by=source
- saved_as=heading_only,reached_by=source
- saved_as=upper_case_extension,reached_by=source
- saved_as=upper_case_extension,reached_by=pattern

### api-journey-edit-then-reindex

Test: `TestEditJourneyMatrix`. Strategy: full factorial. Combinations run: 14 of 14 possible (14 after exclusions).

| Dimension | Levels |
|---|---|
| edit | design_deleted, design_moved, link_added, link_removed, none, requirement_deleted, requirement_moved, requirement_renumbered, requirement_reworded, rule_requirement_moved, scenario_deleted, scenario_moved_and_renamed, scenario_retagged, scenario_untagged |

Combinations:

- edit=design_deleted
- edit=design_moved
- edit=link_added
- edit=link_removed
- edit=none
- edit=requirement_deleted
- edit=requirement_moved
- edit=requirement_renumbered
- edit=requirement_reworded
- edit=rule_requirement_moved
- edit=scenario_deleted
- edit=scenario_moved_and_renamed
- edit=scenario_retagged
- edit=scenario_untagged

### api-journey-sources

Test: `TestSourcesJourneyMatrix`. Strategy: full factorial. Combinations run: 15 of 18 possible (15 after exclusions).

| Dimension | Levels |
|---|---|
| registered | folder, file, pattern |
| change | none, sibling_added, file_deleted, moved_into_ignored, folder_deleted, unregistered |

| Excluded | Combinations removed |
|---|---|
| a registered file that is no longer at its path is missing whatever moved or removed it (the change=file_deleted row) | 2 |
| a pattern registers no path, so a removed folder is only the removed file under it (the change=file_deleted row) | 1 |

Combinations:

- registered=folder,change=none
- registered=folder,change=sibling_added
- registered=folder,change=file_deleted
- registered=folder,change=moved_into_ignored
- registered=folder,change=folder_deleted
- registered=folder,change=unregistered
- registered=file,change=none
- registered=file,change=sibling_added
- registered=file,change=file_deleted
- registered=file,change=unregistered
- registered=pattern,change=none
- registered=pattern,change=sibling_added
- registered=pattern,change=file_deleted
- registered=pattern,change=moved_into_ignored
- registered=pattern,change=unregistered

### api-journey-stale-then-reindex

Test: `TestStaleJourneyMatrix`. Strategy: full factorial. Combinations run: 20 of 28 possible (20 after exclusions).

| Dimension | Levels |
|---|---|
| change | none, touched, edited_above, edited_same_size, edited_this, deleted, moved |
| read | search, show |
| reindexed | no, yes |

| Excluded | Combinations removed |
|---|---|
| after an index run an unchanged or only touched file reads as before any change (the change=none, reindexed=no rows) | 4 |
| after an index run a file edited to the same size reads as any edited one (the change=edited_this rows) | 2 |
| until the next index run a moved file is, for the index, a deleted one (the change=deleted rows) | 2 |

Combinations:

- change=none,read=search,reindexed=no
- change=none,read=show,reindexed=no
- change=touched,read=search,reindexed=no
- change=touched,read=show,reindexed=no
- change=edited_above,read=search,reindexed=no
- change=edited_above,read=search,reindexed=yes
- change=edited_above,read=show,reindexed=no
- change=edited_above,read=show,reindexed=yes
- change=edited_same_size,read=search,reindexed=no
- change=edited_same_size,read=show,reindexed=no
- change=edited_this,read=search,reindexed=no
- change=edited_this,read=search,reindexed=yes
- change=edited_this,read=show,reindexed=no
- change=edited_this,read=show,reindexed=yes
- change=deleted,read=search,reindexed=no
- change=deleted,read=search,reindexed=yes
- change=deleted,read=show,reindexed=no
- change=deleted,read=show,reindexed=yes
- change=moved,read=search,reindexed=yes
- change=moved,read=show,reindexed=yes

### api-ledger-damaged-between-runs

Test: `TestLedgerDamageMatrix`. Strategy: full factorial. Combinations run: 13 of 18 possible (13 after exclusions).

| Dimension | Levels |
|---|---|
| ledger | intact, main_unreadable, main_missing, both_unreadable, main_newer, main_newer_no_backup |
| then | doctor, index_after_an_edit, index_without_an_edit |

| Excluded | Combinations removed |
|---|---|
| a missing ledger.json with a good backup is read like an unreadable one; only the doctor's reason differs (the main_unreadable row) | 1 |
| an index run with nothing edited is asked only where the doctor promises that it rewrites ledger.json (a backup in use); elsewhere it does what the index_after_an_edit row does | 4 |

Combinations:

- ledger=intact,then=doctor
- ledger=intact,then=index_after_an_edit
- ledger=main_unreadable,then=doctor
- ledger=main_unreadable,then=index_after_an_edit
- ledger=main_unreadable,then=index_without_an_edit
- ledger=main_missing,then=doctor
- ledger=main_missing,then=index_without_an_edit
- ledger=both_unreadable,then=doctor
- ledger=both_unreadable,then=index_after_an_edit
- ledger=main_newer,then=doctor
- ledger=main_newer,then=index_after_an_edit
- ledger=main_newer_no_backup,then=doctor
- ledger=main_newer_no_backup,then=index_after_an_edit

### api-operation-by-embedder-state

Test: `TestOperationByEmbedderStateMatrix`. Strategy: full factorial. Combinations run: 15 of 15 possible (15 after exclusions).

| Dimension | Levels |
|---|---|
| operation | index, embed_step, doctor |
| embedder | none, ok, down, cloud_blocked, other_model |

Combinations:

- operation=index,embedder=none
- operation=index,embedder=ok
- operation=index,embedder=down
- operation=index,embedder=cloud_blocked
- operation=index,embedder=other_model
- operation=embed_step,embedder=none
- operation=embed_step,embedder=ok
- operation=embed_step,embedder=down
- operation=embed_step,embedder=cloud_blocked
- operation=embed_step,embedder=other_model
- operation=doctor,embedder=none
- operation=doctor,embedder=ok
- operation=doctor,embedder=down
- operation=doctor,embedder=cloud_blocked
- operation=doctor,embedder=other_model

### api-peer-search

Test: `TestPeerSearchMatrix`. Strategy: full factorial. Combinations run: 28 of 36 possible (28 after exclusions).

| Dimension | Levels |
|---|---|
| peers | none, one, many |
| peerindex | present, absent, unreadable |
| hits | local, peer, both, none |

| Excluded | Combinations removed |
|---|---|
| with no peer there is no peer index that could be absent or unreadable | 8 |

Combinations:

- peers=none,peerindex=present,hits=local
- peers=none,peerindex=present,hits=peer
- peers=none,peerindex=present,hits=both
- peers=none,peerindex=present,hits=none
- peers=one,peerindex=present,hits=local
- peers=one,peerindex=present,hits=peer
- peers=one,peerindex=present,hits=both
- peers=one,peerindex=present,hits=none
- peers=one,peerindex=absent,hits=local
- peers=one,peerindex=absent,hits=peer
- peers=one,peerindex=absent,hits=both
- peers=one,peerindex=absent,hits=none
- peers=one,peerindex=unreadable,hits=local
- peers=one,peerindex=unreadable,hits=peer
- peers=one,peerindex=unreadable,hits=both
- peers=one,peerindex=unreadable,hits=none
- peers=many,peerindex=present,hits=local
- peers=many,peerindex=present,hits=peer
- peers=many,peerindex=present,hits=both
- peers=many,peerindex=present,hits=none
- peers=many,peerindex=absent,hits=local
- peers=many,peerindex=absent,hits=peer
- peers=many,peerindex=absent,hits=both
- peers=many,peerindex=absent,hits=none
- peers=many,peerindex=unreadable,hits=local
- peers=many,peerindex=unreadable,hits=peer
- peers=many,peerindex=unreadable,hits=both
- peers=many,peerindex=unreadable,hits=none

### api-read-operation-by-index-state

Test: `TestReadOperationsNeverWriteMatrix`. Strategy: full factorial. Combinations run: 21 of 30 possible (21 after exclusions).

| Dimension | Levels |
|---|---|
| operation | search, show, trace, coverage, status, sources |
| index | absent, empty, populated, stale, locked |

| Excluded | Combinations removed |
|---|---|
| without an index the open fails before any operation runs: one row shows it | 5 |
| only a search hit and a shown entity say that their file changed (the Stale fields): the other operations answer as for the populated index | 4 |

Combinations:

- operation=search,index=absent
- operation=search,index=empty
- operation=search,index=populated
- operation=search,index=stale
- operation=search,index=locked
- operation=show,index=empty
- operation=show,index=populated
- operation=show,index=stale
- operation=show,index=locked
- operation=trace,index=empty
- operation=trace,index=populated
- operation=trace,index=locked
- operation=coverage,index=empty
- operation=coverage,index=populated
- operation=coverage,index=locked
- operation=status,index=empty
- operation=status,index=populated
- operation=status,index=locked
- operation=sources,index=empty
- operation=sources,index=populated
- operation=sources,index=locked

### api-running-jobs

Test: `TestRunningJobsMatrix`. Strategy: pairwise. Combinations run: 28 of 112 possible (112 after exclusions).

| Dimension | Levels |
|---|---|
| auto | absent, free, directory, held_no_state, held_running, held_running_no_start, held_finished |
| index | absent, free, directory, held |
| work | absent, free, directory, held |

Combinations:

- auto=absent,index=absent,work=absent
- auto=absent,index=free,work=free
- auto=absent,index=directory,work=directory
- auto=absent,index=held,work=held
- auto=free,index=absent,work=free
- auto=free,index=free,work=absent
- auto=free,index=directory,work=held
- auto=free,index=held,work=directory
- auto=directory,index=absent,work=directory
- auto=directory,index=free,work=held
- auto=directory,index=directory,work=absent
- auto=directory,index=held,work=free
- auto=held_no_state,index=absent,work=held
- auto=held_no_state,index=free,work=directory
- auto=held_no_state,index=directory,work=free
- auto=held_no_state,index=held,work=absent
- auto=held_running,index=absent,work=absent
- auto=held_running,index=free,work=free
- auto=held_running,index=directory,work=directory
- auto=held_running,index=held,work=held
- auto=held_running_no_start,index=absent,work=absent
- auto=held_running_no_start,index=free,work=free
- auto=held_running_no_start,index=directory,work=directory
- auto=held_running_no_start,index=held,work=held
- auto=held_finished,index=absent,work=absent
- auto=held_finished,index=free,work=free
- auto=held_finished,index=directory,work=directory
- auto=held_finished,index=held,work=held

### api-savings-by-command

Test: `TestSavingsByCommandMatrix`. Strategy: full factorial. Combinations run: 24 of 40 possible (24 after exclusions).

| Dimension | Levels |
|---|---|
| command | search, show, trace, coverage |
| context | none, recorder, pending_unflushed, pending_flushed, metrics_off |
| document | small, over_read_cap |

| Excluded | Combinations removed |
|---|---|
| the document size only enters the baseline, which only a flushed Pending writes | 16 |

Combinations:

- command=search,context=none,document=small
- command=search,context=recorder,document=small
- command=search,context=pending_unflushed,document=small
- command=search,context=pending_flushed,document=small
- command=search,context=pending_flushed,document=over_read_cap
- command=search,context=metrics_off,document=small
- command=show,context=none,document=small
- command=show,context=recorder,document=small
- command=show,context=pending_unflushed,document=small
- command=show,context=pending_flushed,document=small
- command=show,context=pending_flushed,document=over_read_cap
- command=show,context=metrics_off,document=small
- command=trace,context=none,document=small
- command=trace,context=recorder,document=small
- command=trace,context=pending_unflushed,document=small
- command=trace,context=pending_flushed,document=small
- command=trace,context=pending_flushed,document=over_read_cap
- command=trace,context=metrics_off,document=small
- command=coverage,context=none,document=small
- command=coverage,context=recorder,document=small
- command=coverage,context=pending_unflushed,document=small
- command=coverage,context=pending_flushed,document=small
- command=coverage,context=pending_flushed,document=over_read_cap
- command=coverage,context=metrics_off,document=small

### api-search-explain

Test: `TestSearchExplainedMatrix`. Strategy: full factorial. Combinations run: 67 of 96 possible (67 after exclusions).

| Dimension | Levels |
|---|---|
| mode | auto, fts, vector, hybrid |
| embedder | none, ok, down |
| query | words, key |
| extra | none, terms, map, stale_map |

| Excluded | Combinations removed |
|---|---|
| an index without vectors never gets a projection basis, so a vector map made first is the same as none | 16 |
| positions need an embedded query, so a stale map is the same as a fresh one when the vector leg cannot run | 13 |

Combinations:

- mode=auto,embedder=none,query=words,extra=none
- mode=auto,embedder=none,query=words,extra=terms
- mode=auto,embedder=none,query=key,extra=none
- mode=auto,embedder=none,query=key,extra=terms
- mode=auto,embedder=ok,query=words,extra=none
- mode=auto,embedder=ok,query=words,extra=terms
- mode=auto,embedder=ok,query=words,extra=map
- mode=auto,embedder=ok,query=words,extra=stale_map
- mode=auto,embedder=ok,query=key,extra=none
- mode=auto,embedder=ok,query=key,extra=terms
- mode=auto,embedder=ok,query=key,extra=map
- mode=auto,embedder=down,query=words,extra=none
- mode=auto,embedder=down,query=words,extra=terms
- mode=auto,embedder=down,query=words,extra=map
- mode=auto,embedder=down,query=key,extra=none
- mode=auto,embedder=down,query=key,extra=terms
- mode=auto,embedder=down,query=key,extra=map
- mode=fts,embedder=none,query=words,extra=none
- mode=fts,embedder=none,query=words,extra=terms
- mode=fts,embedder=none,query=key,extra=none
- mode=fts,embedder=none,query=key,extra=terms
- mode=fts,embedder=ok,query=words,extra=none
- mode=fts,embedder=ok,query=words,extra=terms
- mode=fts,embedder=ok,query=words,extra=map
- mode=fts,embedder=ok,query=key,extra=none
- mode=fts,embedder=ok,query=key,extra=terms
- mode=fts,embedder=ok,query=key,extra=map
- mode=fts,embedder=down,query=words,extra=none
- mode=fts,embedder=down,query=words,extra=terms
- mode=fts,embedder=down,query=words,extra=map
- mode=fts,embedder=down,query=key,extra=none
- mode=fts,embedder=down,query=key,extra=terms
- mode=fts,embedder=down,query=key,extra=map
- mode=vector,embedder=none,query=words,extra=none
- mode=vector,embedder=none,query=words,extra=terms
- mode=vector,embedder=none,query=key,extra=none
- mode=vector,embedder=none,query=key,extra=terms
- mode=vector,embedder=ok,query=words,extra=none
- mode=vector,embedder=ok,query=words,extra=terms
- mode=vector,embedder=ok,query=words,extra=map
- mode=vector,embedder=ok,query=words,extra=stale_map
- mode=vector,embedder=ok,query=key,extra=none
- mode=vector,embedder=ok,query=key,extra=terms
- mode=vector,embedder=ok,query=key,extra=map
- mode=vector,embedder=down,query=words,extra=none
- mode=vector,embedder=down,query=words,extra=terms
- mode=vector,embedder=down,query=words,extra=map
- mode=vector,embedder=down,query=key,extra=none
- mode=vector,embedder=down,query=key,extra=terms
- mode=vector,embedder=down,query=key,extra=map
- mode=hybrid,embedder=none,query=words,extra=none
- mode=hybrid,embedder=none,query=words,extra=terms
- mode=hybrid,embedder=none,query=key,extra=none
- mode=hybrid,embedder=none,query=key,extra=terms
- mode=hybrid,embedder=ok,query=words,extra=none
- mode=hybrid,embedder=ok,query=words,extra=terms
- mode=hybrid,embedder=ok,query=words,extra=map
- mode=hybrid,embedder=ok,query=words,extra=stale_map
- mode=hybrid,embedder=ok,query=key,extra=none
- mode=hybrid,embedder=ok,query=key,extra=terms
- mode=hybrid,embedder=ok,query=key,extra=map
- mode=hybrid,embedder=down,query=words,extra=none
- mode=hybrid,embedder=down,query=words,extra=terms
- mode=hybrid,embedder=down,query=words,extra=map
- mode=hybrid,embedder=down,query=key,extra=none
- mode=hybrid,embedder=down,query=key,extra=terms
- mode=hybrid,embedder=down,query=key,extra=map

### api-search-mode-by-embedder

Test: `TestSearchModeByEmbedderMatrix`. Strategy: full factorial. Combinations run: 20 of 20 possible (20 after exclusions).

| Dimension | Levels |
|---|---|
| mode | auto, fts, vector, hybrid |
| embedder | none, ok, down, other_model, not_embedded |

Combinations:

- mode=auto,embedder=none
- mode=auto,embedder=ok
- mode=auto,embedder=down
- mode=auto,embedder=other_model
- mode=auto,embedder=not_embedded
- mode=fts,embedder=none
- mode=fts,embedder=ok
- mode=fts,embedder=down
- mode=fts,embedder=other_model
- mode=fts,embedder=not_embedded
- mode=vector,embedder=none
- mode=vector,embedder=ok
- mode=vector,embedder=down
- mode=vector,embedder=other_model
- mode=vector,embedder=not_embedded
- mode=hybrid,embedder=none
- mode=hybrid,embedder=ok
- mode=hybrid,embedder=down
- mode=hybrid,embedder=other_model
- mode=hybrid,embedder=not_embedded

### api-vectors

Test: `TestVectorsMatrix`. Strategy: full factorial. Combinations run: 80 of 192 possible (80 after exclusions).

| Dimension | Levels |
|---|---|
| content | none, requirements, mixed |
| limit | default, one, part, over_max |
| dims | default, three, max, over_max |
| cache | absent, fresh, other_embedder, drifted |

| Excluded | Combinations removed |
|---|---|
| an index without vectors never gets a projection basis to cache | 48 |
| an index without vectors has no points for --limit and --dims to shape | 8 |
| options out of range are refused before the index or its basis is read | 56 |

Combinations:

- content=none,limit=default,dims=default,cache=absent
- content=requirements,limit=default,dims=default,cache=absent
- content=requirements,limit=default,dims=default,cache=fresh
- content=requirements,limit=default,dims=default,cache=other_embedder
- content=requirements,limit=default,dims=default,cache=drifted
- content=requirements,limit=default,dims=three,cache=absent
- content=requirements,limit=default,dims=three,cache=fresh
- content=requirements,limit=default,dims=three,cache=other_embedder
- content=requirements,limit=default,dims=three,cache=drifted
- content=requirements,limit=default,dims=max,cache=absent
- content=requirements,limit=default,dims=max,cache=fresh
- content=requirements,limit=default,dims=max,cache=other_embedder
- content=requirements,limit=default,dims=max,cache=drifted
- content=requirements,limit=default,dims=over_max,cache=absent
- content=requirements,limit=one,dims=default,cache=absent
- content=requirements,limit=one,dims=default,cache=fresh
- content=requirements,limit=one,dims=default,cache=other_embedder
- content=requirements,limit=one,dims=default,cache=drifted
- content=requirements,limit=one,dims=three,cache=absent
- content=requirements,limit=one,dims=three,cache=fresh
- content=requirements,limit=one,dims=three,cache=other_embedder
- content=requirements,limit=one,dims=three,cache=drifted
- content=requirements,limit=one,dims=max,cache=absent
- content=requirements,limit=one,dims=max,cache=fresh
- content=requirements,limit=one,dims=max,cache=other_embedder
- content=requirements,limit=one,dims=max,cache=drifted
- content=requirements,limit=one,dims=over_max,cache=absent
- content=requirements,limit=part,dims=default,cache=absent
- content=requirements,limit=part,dims=default,cache=fresh
- content=requirements,limit=part,dims=default,cache=other_embedder
- content=requirements,limit=part,dims=default,cache=drifted
- content=requirements,limit=part,dims=three,cache=absent
- content=requirements,limit=part,dims=three,cache=fresh
- content=requirements,limit=part,dims=three,cache=other_embedder
- content=requirements,limit=part,dims=three,cache=drifted
- content=requirements,limit=part,dims=max,cache=absent
- content=requirements,limit=part,dims=max,cache=fresh
- content=requirements,limit=part,dims=max,cache=other_embedder
- content=requirements,limit=part,dims=max,cache=drifted
- content=requirements,limit=part,dims=over_max,cache=absent
- content=requirements,limit=over_max,dims=default,cache=absent
- content=requirements,limit=over_max,dims=three,cache=absent
- content=requirements,limit=over_max,dims=max,cache=absent
- content=requirements,limit=over_max,dims=over_max,cache=absent
- content=mixed,limit=default,dims=default,cache=absent
- content=mixed,limit=default,dims=default,cache=fresh
- content=mixed,limit=default,dims=default,cache=other_embedder
- content=mixed,limit=default,dims=default,cache=drifted
- content=mixed,limit=default,dims=three,cache=absent
- content=mixed,limit=default,dims=three,cache=fresh
- content=mixed,limit=default,dims=three,cache=other_embedder
- content=mixed,limit=default,dims=three,cache=drifted
- content=mixed,limit=default,dims=max,cache=absent
- content=mixed,limit=default,dims=max,cache=fresh
- content=mixed,limit=default,dims=max,cache=other_embedder
- content=mixed,limit=default,dims=max,cache=drifted
- content=mixed,limit=one,dims=default,cache=absent
- content=mixed,limit=one,dims=default,cache=fresh
- content=mixed,limit=one,dims=default,cache=other_embedder
- content=mixed,limit=one,dims=default,cache=drifted
- content=mixed,limit=one,dims=three,cache=absent
- content=mixed,limit=one,dims=three,cache=fresh
- content=mixed,limit=one,dims=three,cache=other_embedder
- content=mixed,limit=one,dims=three,cache=drifted
- content=mixed,limit=one,dims=max,cache=absent
- content=mixed,limit=one,dims=max,cache=fresh
- content=mixed,limit=one,dims=max,cache=other_embedder
- content=mixed,limit=one,dims=max,cache=drifted
- content=mixed,limit=part,dims=default,cache=absent
- content=mixed,limit=part,dims=default,cache=fresh
- content=mixed,limit=part,dims=default,cache=other_embedder
- content=mixed,limit=part,dims=default,cache=drifted
- content=mixed,limit=part,dims=three,cache=absent
- content=mixed,limit=part,dims=three,cache=fresh
- content=mixed,limit=part,dims=three,cache=other_embedder
- content=mixed,limit=part,dims=three,cache=drifted
- content=mixed,limit=part,dims=max,cache=absent
- content=mixed,limit=part,dims=max,cache=fresh
- content=mixed,limit=part,dims=max,cache=other_embedder
- content=mixed,limit=part,dims=max,cache=drifted

### commands-with-a-broken-config-or-root

Test: `TestCommandsWithABrokenConfigOrRoot`. Strategy: full factorial. Combinations run: 26 of 26 possible (26 after exclusions).

| Dimension | Levels |
|---|---|
| command | config, status, coverage, index, search, show, trace, sources, add, remove, doctor, work, ledger_export |
| fault | bad_config, bad_root |

Combinations:

- command=config,fault=bad_config
- command=config,fault=bad_root
- command=status,fault=bad_config
- command=status,fault=bad_root
- command=coverage,fault=bad_config
- command=coverage,fault=bad_root
- command=index,fault=bad_config
- command=index,fault=bad_root
- command=search,fault=bad_config
- command=search,fault=bad_root
- command=show,fault=bad_config
- command=show,fault=bad_root
- command=trace,fault=bad_config
- command=trace,fault=bad_root
- command=sources,fault=bad_config
- command=sources,fault=bad_root
- command=add,fault=bad_config
- command=add,fault=bad_root
- command=remove,fault=bad_config
- command=remove,fault=bad_root
- command=doctor,fault=bad_config
- command=doctor,fault=bad_root
- command=work,fault=bad_config
- command=work,fault=bad_root
- command=ledger_export,fault=bad_config
- command=ledger_export,fault=bad_root

### config-set

Test: `TestSetMatrix`. Strategy: full factorial. Combinations run: 100 of 100 possible (100 after exclusions).

| Dimension | Levels |
|---|---|
| key | model, search.include_peers, refine.concurrency, index.auto, index.auto_steps |
| value | valid, other_form, invalid, invalid_edge, remove |
| file | absent, other_keys, same_value, would_not_load |

Combinations:

- key=model,value=valid,file=absent
- key=model,value=valid,file=other_keys
- key=model,value=valid,file=same_value
- key=model,value=valid,file=would_not_load
- key=model,value=other_form,file=absent
- key=model,value=other_form,file=other_keys
- key=model,value=other_form,file=same_value
- key=model,value=other_form,file=would_not_load
- key=model,value=invalid,file=absent
- key=model,value=invalid,file=other_keys
- key=model,value=invalid,file=same_value
- key=model,value=invalid,file=would_not_load
- key=model,value=invalid_edge,file=absent
- key=model,value=invalid_edge,file=other_keys
- key=model,value=invalid_edge,file=same_value
- key=model,value=invalid_edge,file=would_not_load
- key=model,value=remove,file=absent
- key=model,value=remove,file=other_keys
- key=model,value=remove,file=same_value
- key=model,value=remove,file=would_not_load
- key=search.include_peers,value=valid,file=absent
- key=search.include_peers,value=valid,file=other_keys
- key=search.include_peers,value=valid,file=same_value
- key=search.include_peers,value=valid,file=would_not_load
- key=search.include_peers,value=other_form,file=absent
- key=search.include_peers,value=other_form,file=other_keys
- key=search.include_peers,value=other_form,file=same_value
- key=search.include_peers,value=other_form,file=would_not_load
- key=search.include_peers,value=invalid,file=absent
- key=search.include_peers,value=invalid,file=other_keys
- key=search.include_peers,value=invalid,file=same_value
- key=search.include_peers,value=invalid,file=would_not_load
- key=search.include_peers,value=invalid_edge,file=absent
- key=search.include_peers,value=invalid_edge,file=other_keys
- key=search.include_peers,value=invalid_edge,file=same_value
- key=search.include_peers,value=invalid_edge,file=would_not_load
- key=search.include_peers,value=remove,file=absent
- key=search.include_peers,value=remove,file=other_keys
- key=search.include_peers,value=remove,file=same_value
- key=search.include_peers,value=remove,file=would_not_load
- key=refine.concurrency,value=valid,file=absent
- key=refine.concurrency,value=valid,file=other_keys
- key=refine.concurrency,value=valid,file=same_value
- key=refine.concurrency,value=valid,file=would_not_load
- key=refine.concurrency,value=other_form,file=absent
- key=refine.concurrency,value=other_form,file=other_keys
- key=refine.concurrency,value=other_form,file=same_value
- key=refine.concurrency,value=other_form,file=would_not_load
- key=refine.concurrency,value=invalid,file=absent
- key=refine.concurrency,value=invalid,file=other_keys
- key=refine.concurrency,value=invalid,file=same_value
- key=refine.concurrency,value=invalid,file=would_not_load
- key=refine.concurrency,value=invalid_edge,file=absent
- key=refine.concurrency,value=invalid_edge,file=other_keys
- key=refine.concurrency,value=invalid_edge,file=same_value
- key=refine.concurrency,value=invalid_edge,file=would_not_load
- key=refine.concurrency,value=remove,file=absent
- key=refine.concurrency,value=remove,file=other_keys
- key=refine.concurrency,value=remove,file=same_value
- key=refine.concurrency,value=remove,file=would_not_load
- key=index.auto,value=valid,file=absent
- key=index.auto,value=valid,file=other_keys
- key=index.auto,value=valid,file=same_value
- key=index.auto,value=valid,file=would_not_load
- key=index.auto,value=other_form,file=absent
- key=index.auto,value=other_form,file=other_keys
- key=index.auto,value=other_form,file=same_value
- key=index.auto,value=other_form,file=would_not_load
- key=index.auto,value=invalid,file=absent
- key=index.auto,value=invalid,file=other_keys
- key=index.auto,value=invalid,file=same_value
- key=index.auto,value=invalid,file=would_not_load
- key=index.auto,value=invalid_edge,file=absent
- key=index.auto,value=invalid_edge,file=other_keys
- key=index.auto,value=invalid_edge,file=same_value
- key=index.auto,value=invalid_edge,file=would_not_load
- key=index.auto,value=remove,file=absent
- key=index.auto,value=remove,file=other_keys
- key=index.auto,value=remove,file=same_value
- key=index.auto,value=remove,file=would_not_load
- key=index.auto_steps,value=valid,file=absent
- key=index.auto_steps,value=valid,file=other_keys
- key=index.auto_steps,value=valid,file=same_value
- key=index.auto_steps,value=valid,file=would_not_load
- key=index.auto_steps,value=other_form,file=absent
- key=index.auto_steps,value=other_form,file=other_keys
- key=index.auto_steps,value=other_form,file=same_value
- key=index.auto_steps,value=other_form,file=would_not_load
- key=index.auto_steps,value=invalid,file=absent
- key=index.auto_steps,value=invalid,file=other_keys
- key=index.auto_steps,value=invalid,file=same_value
- key=index.auto_steps,value=invalid,file=would_not_load
- key=index.auto_steps,value=invalid_edge,file=absent
- key=index.auto_steps,value=invalid_edge,file=other_keys
- key=index.auto_steps,value=invalid_edge,file=same_value
- key=index.auto_steps,value=invalid_edge,file=would_not_load
- key=index.auto_steps,value=remove,file=absent
- key=index.auto_steps,value=remove,file=other_keys
- key=index.auto_steps,value=remove,file=same_value
- key=index.auto_steps,value=remove,file=would_not_load

### convert-channel-outcome

Test: `TestConvertChannelOutcomeMatrix`. Strategy: full factorial. Combinations run: 21 of 21 possible (21 after exclusions).

| Dimension | Levels |
|---|---|
| channel | stdout, file, docling |
| outcome | markdown, empty, exit_failure, no_output, over_limit, timeout, cancelled |

Combinations:

- channel=stdout,outcome=markdown
- channel=stdout,outcome=empty
- channel=stdout,outcome=exit_failure
- channel=stdout,outcome=no_output
- channel=stdout,outcome=over_limit
- channel=stdout,outcome=timeout
- channel=stdout,outcome=cancelled
- channel=file,outcome=markdown
- channel=file,outcome=empty
- channel=file,outcome=exit_failure
- channel=file,outcome=no_output
- channel=file,outcome=over_limit
- channel=file,outcome=timeout
- channel=file,outcome=cancelled
- channel=docling,outcome=markdown
- channel=docling,outcome=empty
- channel=docling,outcome=exit_failure
- channel=docling,outcome=no_output
- channel=docling,outcome=over_limit
- channel=docling,outcome=timeout
- channel=docling,outcome=cancelled

### coverage-gaps

Test: `TestCoverageGapsMatrix`. Strategy: full factorial. Combinations run: 24 of 24 possible (24 after exclusions).

| Dimension | Levels |
|---|---|
| requirement | declared, rule |
| design | none, field, prose |
| scenario | none, untagged, tags_requirement, tags_design |

Combinations:

- requirement=declared,design=none,scenario=none
- requirement=declared,design=none,scenario=untagged
- requirement=declared,design=none,scenario=tags_requirement
- requirement=declared,design=none,scenario=tags_design
- requirement=declared,design=field,scenario=none
- requirement=declared,design=field,scenario=untagged
- requirement=declared,design=field,scenario=tags_requirement
- requirement=declared,design=field,scenario=tags_design
- requirement=declared,design=prose,scenario=none
- requirement=declared,design=prose,scenario=untagged
- requirement=declared,design=prose,scenario=tags_requirement
- requirement=declared,design=prose,scenario=tags_design
- requirement=rule,design=none,scenario=none
- requirement=rule,design=none,scenario=untagged
- requirement=rule,design=none,scenario=tags_requirement
- requirement=rule,design=none,scenario=tags_design
- requirement=rule,design=field,scenario=none
- requirement=rule,design=field,scenario=untagged
- requirement=rule,design=field,scenario=tags_requirement
- requirement=rule,design=field,scenario=tags_design
- requirement=rule,design=prose,scenario=none
- requirement=rule,design=prose,scenario=untagged
- requirement=rule,design=prose,scenario=tags_requirement
- requirement=rule,design=prose,scenario=tags_design

### docx-number-format-position

Test: `TestNumberFormatMatrix`. Strategy: full factorial. Combinations run: 18 of 18 possible (18 after exclusions).

| Dimension | Levels |
|---|---|
| format | decimal, decimalZero, lowerLetter, upperLetter, lowerRoman, upperRoman, bullet, none, unknown |
| item | first, third |

Combinations:

- format=decimal,item=first
- format=decimal,item=third
- format=decimalZero,item=first
- format=decimalZero,item=third
- format=lowerLetter,item=first
- format=lowerLetter,item=third
- format=upperLetter,item=first
- format=upperLetter,item=third
- format=lowerRoman,item=first
- format=lowerRoman,item=third
- format=upperRoman,item=first
- format=upperRoman,item=third
- format=bullet,item=first
- format=bullet,item=third
- format=none,item=first
- format=none,item=third
- format=unknown,item=first
- format=unknown,item=third

### embedder-query-provider-x-prefix

Test: `TestEmbedderQueryMatrix`. Strategy: full factorial. Combinations run: 4 of 4 possible (4 after exclusions).

| Dimension | Levels |
|---|---|
| provider | ollama, openai |
| prefix | known, explicit |

Combinations:

- provider=ollama,prefix=known
- provider=ollama,prefix=explicit
- provider=openai,prefix=known
- provider=openai,prefix=explicit

### generator-provider-x-answer

Test: `TestGeneratorAnswerMatrix`. Strategy: full factorial. Combinations run: 18 of 18 possible (18 after exclusions).

| Dimension | Levels |
|---|---|
| provider | ollama, openai, bedrock |
| answer | ok, auth, down, item, malformed, timeout |

Combinations:

- provider=ollama,answer=ok
- provider=ollama,answer=auth
- provider=ollama,answer=down
- provider=ollama,answer=item
- provider=ollama,answer=malformed
- provider=ollama,answer=timeout
- provider=openai,answer=ok
- provider=openai,answer=auth
- provider=openai,answer=down
- provider=openai,answer=item
- provider=openai,answer=malformed
- provider=openai,answer=timeout
- provider=bedrock,answer=ok
- provider=bedrock,answer=auth
- provider=bedrock,answer=down
- provider=bedrock,answer=item
- provider=bedrock,answer=malformed
- provider=bedrock,answer=timeout

### has-index-place-config

Test: `TestHasIndexMatrix`. Strategy: full factorial. Combinations run: 13 of 14 possible (13 after exclusions).

| Dimension | Levels |
|---|---|
| place | none, default, earlier_name, legacy_dir, last_seen, configured_place, directory_instead_of_file |
| paths_db | unset, configured |

| Excluded | Combinations removed |
|---|---|
| without paths.db there is no configured place a file could be at | 1 |

Combinations:

- place=none,paths_db=unset
- place=none,paths_db=configured
- place=default,paths_db=unset
- place=default,paths_db=configured
- place=earlier_name,paths_db=unset
- place=earlier_name,paths_db=configured
- place=legacy_dir,paths_db=unset
- place=legacy_dir,paths_db=configured
- place=last_seen,paths_db=unset
- place=last_seen,paths_db=configured
- place=configured_place,paths_db=configured
- place=directory_instead_of_file,paths_db=unset
- place=directory_instead_of_file,paths_db=configured

### hook-event-auto-setting-index-state

Test: `TestHookDecisionMatrix`. Strategy: full factorial. Combinations run: 16 of 30 possible (16 after exclusions).

| Dimension | Levels |
|---|---|
| event | session_start, edit_tool, read_tool, other_event, no_event_name |
| auto | edit, session, off |
| index | absent, present |

| Excluded | Combinations removed |
|---|---|
| an event that starts no run is refused before index.auto and the index are looked at: one row per event shows it | 10 |
| index.auto off starts no run whatever the index state: the row without an index shows that none is made | 3 |
| index.auto session starts no run for an edit whatever the index state: the row without an index shows that none is made | 1 |

Combinations:

- event=session_start,auto=edit,index=absent
- event=session_start,auto=edit,index=present
- event=session_start,auto=session,index=absent
- event=session_start,auto=session,index=present
- event=session_start,auto=off,index=absent
- event=edit_tool,auto=edit,index=absent
- event=edit_tool,auto=edit,index=present
- event=edit_tool,auto=session,index=absent
- event=edit_tool,auto=off,index=absent
- event=read_tool,auto=edit,index=absent
- event=other_event,auto=edit,index=absent
- event=no_event_name,auto=edit,index=absent
- event=no_event_name,auto=edit,index=present
- event=no_event_name,auto=session,index=absent
- event=no_event_name,auto=session,index=present
- event=no_event_name,auto=off,index=absent

### indexer-reindex-decision

Test: `TestReindexMatrix`. Strategy: full factorial. Combinations run: 18 of 24 possible (18 after exclusions).

| Dimension | Levels |
|---|---|
| change | unchanged, touched, edited, removed, renamed, added |
| kind | markdown, docx |
| converter | none, always |

| Excluded | Combinations removed |
|---|---|
| the converter of these tests reads Word and PDF files only: with a Markdown file it is never asked, so the run is the one without a converter | 6 |

Combinations:

- change=unchanged,kind=markdown,converter=none
- change=unchanged,kind=docx,converter=none
- change=unchanged,kind=docx,converter=always
- change=touched,kind=markdown,converter=none
- change=touched,kind=docx,converter=none
- change=touched,kind=docx,converter=always
- change=edited,kind=markdown,converter=none
- change=edited,kind=docx,converter=none
- change=edited,kind=docx,converter=always
- change=removed,kind=markdown,converter=none
- change=removed,kind=docx,converter=none
- change=removed,kind=docx,converter=always
- change=renamed,kind=markdown,converter=none
- change=renamed,kind=docx,converter=none
- change=renamed,kind=docx,converter=always
- change=added,kind=markdown,converter=none
- change=added,kind=docx,converter=none
- change=added,kind=docx,converter=always

### indexer-render-converter

Test: `TestRenderMatrix`. Strategy: full factorial. Combinations run: 31 of 72 possible (31 after exclusions).

| Dimension | Levels |
|---|---|
| kind | markdown, docx, pdf, feature |
| quality | good, corrupt, pictures |
| converter | none, unreadable, always |
| outcome | ok, fails |

| Excluded | Combinations removed |
|---|---|
| only the PDF reader reports a file of mostly pictures as incomplete (textdoc.Document.Incomplete is set in internal/readers/pdftext alone) | 18 |
| without a converter there is no converter outcome | 9 |
| the converter of these tests reads Word and PDF files only, so a Markdown or feature file is never handed to it: one row with it set to always shows that, and its outcome and the unreadable setting cannot differ | 12 |
| a converter for unreadable files is not asked about a file the built-in reader reads well, so its outcome cannot matter | 2 |

Combinations:

- kind=markdown,quality=good,converter=none,outcome=ok
- kind=markdown,quality=good,converter=always,outcome=ok
- kind=markdown,quality=corrupt,converter=none,outcome=ok
- kind=markdown,quality=corrupt,converter=always,outcome=ok
- kind=docx,quality=good,converter=none,outcome=ok
- kind=docx,quality=good,converter=unreadable,outcome=ok
- kind=docx,quality=good,converter=always,outcome=ok
- kind=docx,quality=good,converter=always,outcome=fails
- kind=docx,quality=corrupt,converter=none,outcome=ok
- kind=docx,quality=corrupt,converter=unreadable,outcome=ok
- kind=docx,quality=corrupt,converter=unreadable,outcome=fails
- kind=docx,quality=corrupt,converter=always,outcome=ok
- kind=docx,quality=corrupt,converter=always,outcome=fails
- kind=pdf,quality=good,converter=none,outcome=ok
- kind=pdf,quality=good,converter=unreadable,outcome=ok
- kind=pdf,quality=good,converter=always,outcome=ok
- kind=pdf,quality=good,converter=always,outcome=fails
- kind=pdf,quality=corrupt,converter=none,outcome=ok
- kind=pdf,quality=corrupt,converter=unreadable,outcome=ok
- kind=pdf,quality=corrupt,converter=unreadable,outcome=fails
- kind=pdf,quality=corrupt,converter=always,outcome=ok
- kind=pdf,quality=corrupt,converter=always,outcome=fails
- kind=pdf,quality=pictures,converter=none,outcome=ok
- kind=pdf,quality=pictures,converter=unreadable,outcome=ok
- kind=pdf,quality=pictures,converter=unreadable,outcome=fails
- kind=pdf,quality=pictures,converter=always,outcome=ok
- kind=pdf,quality=pictures,converter=always,outcome=fails
- kind=feature,quality=good,converter=none,outcome=ok
- kind=feature,quality=good,converter=always,outcome=ok
- kind=feature,quality=corrupt,converter=none,outcome=ok
- kind=feature,quality=corrupt,converter=always,outcome=ok

### infer-explicit-links

Test: `TestInferSkipsWhatIsAlreadyLinked`. Strategy: full factorial. Combinations run: 4 of 4 possible (4 after exclusions).

| Dimension | Levels |
|---|---|
| requirement | unlinked, linked |
| design | unlinked, linked |

Combinations:

- requirement=unlinked,design=unlinked
- requirement=unlinked,design=linked
- requirement=linked,design=unlinked
- requirement=linked,design=linked

### mcp-tool-arguments-by-index-state

Test: `TestToolArgumentsMatrix`. Strategy: full factorial. Combinations run: 56 of 64 possible (56 after exclusions).

| Dimension | Levels |
|---|---|
| tool | add_source, remove_source, index, search, show, trace, coverage, status |
| arguments | valid, missing_required, wrong_type, unknown_argument |
| index | absent, present |

| Excluded | Combinations removed |
|---|---|
| the tool has no required argument | 6 |
| status takes no argument, so none can have the wrong type | 2 |

Combinations:

- tool=add_source,arguments=valid,index=absent
- tool=add_source,arguments=valid,index=present
- tool=add_source,arguments=missing_required,index=absent
- tool=add_source,arguments=missing_required,index=present
- tool=add_source,arguments=wrong_type,index=absent
- tool=add_source,arguments=wrong_type,index=present
- tool=add_source,arguments=unknown_argument,index=absent
- tool=add_source,arguments=unknown_argument,index=present
- tool=remove_source,arguments=valid,index=absent
- tool=remove_source,arguments=valid,index=present
- tool=remove_source,arguments=missing_required,index=absent
- tool=remove_source,arguments=missing_required,index=present
- tool=remove_source,arguments=wrong_type,index=absent
- tool=remove_source,arguments=wrong_type,index=present
- tool=remove_source,arguments=unknown_argument,index=absent
- tool=remove_source,arguments=unknown_argument,index=present
- tool=index,arguments=valid,index=absent
- tool=index,arguments=valid,index=present
- tool=index,arguments=wrong_type,index=absent
- tool=index,arguments=wrong_type,index=present
- tool=index,arguments=unknown_argument,index=absent
- tool=index,arguments=unknown_argument,index=present
- tool=search,arguments=valid,index=absent
- tool=search,arguments=valid,index=present
- tool=search,arguments=missing_required,index=absent
- tool=search,arguments=missing_required,index=present
- tool=search,arguments=wrong_type,index=absent
- tool=search,arguments=wrong_type,index=present
- tool=search,arguments=unknown_argument,index=absent
- tool=search,arguments=unknown_argument,index=present
- tool=show,arguments=valid,index=absent
- tool=show,arguments=valid,index=present
- tool=show,arguments=missing_required,index=absent
- tool=show,arguments=missing_required,index=present
- tool=show,arguments=wrong_type,index=absent
- tool=show,arguments=wrong_type,index=present
- tool=show,arguments=unknown_argument,index=absent
- tool=show,arguments=unknown_argument,index=present
- tool=trace,arguments=valid,index=absent
- tool=trace,arguments=valid,index=present
- tool=trace,arguments=missing_required,index=absent
- tool=trace,arguments=missing_required,index=present
- tool=trace,arguments=wrong_type,index=absent
- tool=trace,arguments=wrong_type,index=present
- tool=trace,arguments=unknown_argument,index=absent
- tool=trace,arguments=unknown_argument,index=present
- tool=coverage,arguments=valid,index=absent
- tool=coverage,arguments=valid,index=present
- tool=coverage,arguments=wrong_type,index=absent
- tool=coverage,arguments=wrong_type,index=present
- tool=coverage,arguments=unknown_argument,index=absent
- tool=coverage,arguments=unknown_argument,index=present
- tool=status,arguments=valid,index=absent
- tool=status,arguments=valid,index=present
- tool=status,arguments=unknown_argument,index=absent
- tool=status,arguments=unknown_argument,index=present

### open-mode-database-state

Test: `TestOpenModeDatabaseStateMatrix`. Strategy: full factorial. Combinations run: 14 of 14 possible (14 after exclusions).

| Dimension | Levels |
|---|---|
| mode | read_write, read_only |
| state | absent, empty_file, current, older_schema, newer_schema, not_a_database, directory |

Combinations:

- mode=read_write,state=absent
- mode=read_write,state=empty_file
- mode=read_write,state=current
- mode=read_write,state=older_schema
- mode=read_write,state=newer_schema
- mode=read_write,state=not_a_database
- mode=read_write,state=directory
- mode=read_only,state=absent
- mode=read_only,state=empty_file
- mode=read_only,state=current
- mode=read_only,state=older_schema
- mode=read_only,state=newer_schema
- mode=read_only,state=not_a_database
- mode=read_only,state=directory

### pca-basis-fresh

Test: `TestFreshMatrix`. Strategy: full factorial. Combinations run: 9 of 24 possible (9 after exclusions).

| Dimension | Levels |
|---|---|
| embedder | same, other |
| dims | same, other |
| count | equal, ten_percent_below, ten_percent_above, beyond_below, beyond_above, fitted_at_zero |

| Excluded | Combinations removed |
|---|---|
| another embedder or vector size makes the basis stale whatever the count | 15 |

Combinations:

- embedder=same,dims=same,count=equal
- embedder=same,dims=same,count=ten_percent_below
- embedder=same,dims=same,count=ten_percent_above
- embedder=same,dims=same,count=beyond_below
- embedder=same,dims=same,count=beyond_above
- embedder=same,dims=same,count=fitted_at_zero
- embedder=same,dims=other,count=equal
- embedder=other,dims=same,count=equal
- embedder=other,dims=other,count=equal

### pca-fit

Test: `TestFitMatrix`. Strategy: full factorial. Combinations run: 12 of 12 possible (12 after exclusions).

| Dimension | Levels |
|---|---|
| points | two, five, many |
| components | zero, one, four, above_dims |

Combinations:

- points=two,components=zero
- points=two,components=one
- points=two,components=four
- points=two,components=above_dims
- points=five,components=zero
- points=five,components=one
- points=five,components=four
- points=five,components=above_dims
- points=many,components=zero
- points=many,components=one
- points=many,components=four
- points=many,components=above_dims

### quality-flag-by-input

Test: `TestFlagByInputMatrix`. Strategy: full factorial. Combinations run: 11 of 20 possible (11 after exclusions).

| Dimension | Levels |
|---|---|
| flag | compound, dangling_ref, duplicate_id, escape_clause, missing_modal, no_verification, reused_id, tbd, tbr, vague |
| input | passing, failing |

| Excluded | Combinations removed |
|---|---|
| the passing input is the same clean document for every flag: one row checks that nothing in it carries any of the flags | 9 |

Combinations:

- flag=compound,input=passing
- flag=compound,input=failing
- flag=dangling_ref,input=failing
- flag=duplicate_id,input=failing
- flag=escape_clause,input=failing
- flag=missing_modal,input=failing
- flag=no_verification,input=failing
- flag=reused_id,input=failing
- flag=tbd,input=failing
- flag=tbr,input=failing
- flag=vague,input=failing

### read-commands-exit-codes-and-streams

Test: `TestReadCommandsExitCodesAndStreams`. Strategy: full factorial. Combinations run: 48 of 96 possible (48 after exclusions).

| Dimension | Levels |
|---|---|
| command | search, show, trace, coverage, status, sources, doctor, config |
| form | text, json |
| args | valid, unknown_flag, wrong_positionals |
| index | present, absent |

| Excluded | Combinations removed |
|---|---|
| arguments that break the command's shape are refused with exit 2 whatever the output form and the index state: one row per command shows it | 48 |

Combinations:

- command=search,form=text,args=valid,index=present
- command=search,form=text,args=valid,index=absent
- command=search,form=text,args=unknown_flag,index=present
- command=search,form=text,args=wrong_positionals,index=present
- command=search,form=json,args=valid,index=present
- command=search,form=json,args=valid,index=absent
- command=show,form=text,args=valid,index=present
- command=show,form=text,args=valid,index=absent
- command=show,form=text,args=unknown_flag,index=present
- command=show,form=text,args=wrong_positionals,index=present
- command=show,form=json,args=valid,index=present
- command=show,form=json,args=valid,index=absent
- command=trace,form=text,args=valid,index=present
- command=trace,form=text,args=valid,index=absent
- command=trace,form=text,args=unknown_flag,index=present
- command=trace,form=text,args=wrong_positionals,index=present
- command=trace,form=json,args=valid,index=present
- command=trace,form=json,args=valid,index=absent
- command=coverage,form=text,args=valid,index=present
- command=coverage,form=text,args=valid,index=absent
- command=coverage,form=text,args=unknown_flag,index=present
- command=coverage,form=text,args=wrong_positionals,index=present
- command=coverage,form=json,args=valid,index=present
- command=coverage,form=json,args=valid,index=absent
- command=status,form=text,args=valid,index=present
- command=status,form=text,args=valid,index=absent
- command=status,form=text,args=unknown_flag,index=present
- command=status,form=text,args=wrong_positionals,index=present
- command=status,form=json,args=valid,index=present
- command=status,form=json,args=valid,index=absent
- command=sources,form=text,args=valid,index=present
- command=sources,form=text,args=valid,index=absent
- command=sources,form=text,args=unknown_flag,index=present
- command=sources,form=text,args=wrong_positionals,index=present
- command=sources,form=json,args=valid,index=present
- command=sources,form=json,args=valid,index=absent
- command=doctor,form=text,args=valid,index=present
- command=doctor,form=text,args=valid,index=absent
- command=doctor,form=text,args=unknown_flag,index=present
- command=doctor,form=text,args=wrong_positionals,index=present
- command=doctor,form=json,args=valid,index=present
- command=doctor,form=json,args=valid,index=absent
- command=config,form=text,args=valid,index=present
- command=config,form=text,args=valid,index=absent
- command=config,form=text,args=unknown_flag,index=present
- command=config,form=text,args=wrong_positionals,index=present
- command=config,form=json,args=valid,index=present
- command=config,form=json,args=valid,index=absent

### reader-kind-x-structure

Test: `TestReaderKindByStructureMatrix`. Strategy: full factorial. Combinations run: 14 of 16 possible (14 after exclusions).

| Dimension | Levels |
|---|---|
| kind | markdown, feature, docx, pdf |
| structure | headed, table, empty, corrupt |

| Excluded | Combinations removed |
|---|---|
| a text format has no corrupt form: any bytes are its text, and text without a heading, a table or a keyword is the empty row | 2 |

Combinations:

- kind=markdown,structure=headed
- kind=markdown,structure=table
- kind=markdown,structure=empty
- kind=feature,structure=headed
- kind=feature,structure=table
- kind=feature,structure=empty
- kind=docx,structure=headed
- kind=docx,structure=table
- kind=docx,structure=empty
- kind=docx,structure=corrupt
- kind=pdf,structure=headed
- kind=pdf,structure=table
- kind=pdf,structure=empty
- kind=pdf,structure=corrupt

### refine-configured

Test: `TestConfiguredMatrix`. Strategy: full factorial. Combinations run: 18 of 32 possible (18 after exclusions).

| Dimension | Levels |
|---|---|
| target | off, auto_local, auto_remote, ollama_local, ollama_remote, openai_local, openai_remote, bedrock |
| allowcloud | yes, no |
| model | named, unnamed |

| Excluded | Combinations removed |
|---|---|
| off is decided before allow_cloud and the model are looked at: one row shows it | 3 |
| allow_cloud is asked only for a model off this machine: for a local one the rows without it are the telling ones | 6 |
| without allow_cloud a model off this machine is refused before its name is looked at: one row per target shows it | 4 |
| auto refuses a model off this machine before its name is looked at: one row shows it | 1 |

Combinations:

- target=off,allowcloud=no,model=unnamed
- target=auto_local,allowcloud=no,model=named
- target=auto_local,allowcloud=no,model=unnamed
- target=auto_remote,allowcloud=yes,model=named
- target=auto_remote,allowcloud=no,model=named
- target=ollama_local,allowcloud=no,model=named
- target=ollama_local,allowcloud=no,model=unnamed
- target=ollama_remote,allowcloud=yes,model=named
- target=ollama_remote,allowcloud=yes,model=unnamed
- target=ollama_remote,allowcloud=no,model=named
- target=openai_local,allowcloud=no,model=named
- target=openai_local,allowcloud=no,model=unnamed
- target=openai_remote,allowcloud=yes,model=named
- target=openai_remote,allowcloud=yes,model=unnamed
- target=openai_remote,allowcloud=no,model=named
- target=bedrock,allowcloud=yes,model=named
- target=bedrock,allowcloud=yes,model=unnamed
- target=bedrock,allowcloud=no,model=named

### refine-connect

Test: `TestConnectMatrix`. Strategy: full factorial. Combinations run: 7 of 16 possible (7 after exclusions).

| Dimension | Levels |
|---|---|
| provider | auto, ollama |
| model | unnamed, installed, missing, hosted |
| allowcloud | yes, no |

| Excluded | Combinations removed |
|---|---|
| allow_cloud is asked only for a model the server runs elsewhere: for a model on this machine the row without it is the telling one | 6 |
| auto and ollama differ only for a model the server runs elsewhere (auto never uses one): the other models are shown for auto | 3 |

Combinations:

- provider=auto,model=unnamed,allowcloud=no
- provider=auto,model=installed,allowcloud=no
- provider=auto,model=missing,allowcloud=no
- provider=auto,model=hosted,allowcloud=yes
- provider=auto,model=hosted,allowcloud=no
- provider=ollama,model=hosted,allowcloud=yes
- provider=ollama,model=hosted,allowcloud=no

### reqparse-table-columns-by-row-shape

Test: `TestTableColumnsByRowShapeMatrix`. Strategy: full factorial. Combinations run: 18 of 20 possible (18 after exclusions).

| Dimension | Levels |
|---|---|
| columns | id_requirement, id_unknown_columns, id_attributes_unknown, id_only, id_decision |
| rows | normal, empty_statement, duplicate_id, not_an_id |

| Excluded | Combinations removed |
|---|---|
| a table with only an ID column, and the decision log, have no statement cell that could be empty | 2 |

Combinations:

- columns=id_requirement,rows=normal
- columns=id_requirement,rows=empty_statement
- columns=id_requirement,rows=duplicate_id
- columns=id_requirement,rows=not_an_id
- columns=id_unknown_columns,rows=normal
- columns=id_unknown_columns,rows=empty_statement
- columns=id_unknown_columns,rows=duplicate_id
- columns=id_unknown_columns,rows=not_an_id
- columns=id_attributes_unknown,rows=normal
- columns=id_attributes_unknown,rows=empty_statement
- columns=id_attributes_unknown,rows=duplicate_id
- columns=id_attributes_unknown,rows=not_an_id
- columns=id_only,rows=normal
- columns=id_only,rows=duplicate_id
- columns=id_only,rows=not_an_id
- columns=id_decision,rows=normal
- columns=id_decision,rows=duplicate_id
- columns=id_decision,rows=not_an_id
