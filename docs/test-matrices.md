# Test matrices

Behaviour that depends on several conditions at once is tested as a matrix: the conditions and their levels are declared once with `internal/matrixtest`, and every combination runs as a subtest named `combo:dimension=level,...`. Each matrix has an oracle, a function or table from the combination to the documented result, written from the README and the doc comments. A combination that cannot occur is excluded with its reason.

`scripts/coverage.sh` runs the tests, counts the combinations that passed and writes one description per matrix under `.git/coverage/matrices/`. The matrix sections below are those files, in file-name order; regenerate this page from them after a matrix changes.

A combination whose result contradicts the documentation is not excluded: it is skipped inside the test with `known defect:` and its reason, and does not count as passed. At the time of writing that is the `id_unknown_columns` level of `reqparse-table-columns-by-row-shape` (4 of its combinations).

## Reusable steps

Set-up, actions and checks shared by the matrices and the plain tests of a package live in its `steps_test.go`, named `given...`, `when...` and `then...`.

| Package | Steps |
|---|---|
| `cmd/specs-index` | `givenNoIndexWorkspace`, `whenCLI`, `thenExit`, `thenStdoutIsJSON`, `thenStreams`, `givenEmptyProject` |
| `internal/api` | `givenHome`, `whenConfigLoaded`, `givenProject`, `givenProjectIn`, `givenFile`, `givenEmptyIndex`, `givenIndexed`, `givenIndexedProject`, `whenOpenedReadOnly`, `treeState`, `thenTreeUnchanged`, `thenHitKeys`, `givenEmbedder`, `givenIndexedWith`, `filelockTry` |
| `internal/convert` | `givenTempRoot`, `thenNothingLeft`, `givenConfig`, `givenConverter`, `exeName` |
| `internal/coverage` | `givenIndexOf`, `whenReported`, `thenListed` |
| `internal/doctest` | `whenReadDocx`, `whenReadPDF`, `thenLines`, `thenAbsent` |
| `internal/indexer` | `stubConverter.Wants`, `stubConverter.Always`, `stubConverter.Fingerprint`, `stubConverter.Convert`, `stubConverter.called`, `sampleFile`, `samplePath`, `givenProject`, `project.put`, `project.delete`, `project.rename`, `project.givenConverter`, `project.whenIndexed`, `project.thenKeys`, `project.thenDoc`, `project.thenTextFile`, `project.touch`, `project.thenPaths`, `project.thenKeysAre`, `mustRead` |
| `internal/provider` | `givenHTTPAnswer`, `fakeConverse.Converse`, `converseText`, `givenConverse`, `whenGenerate`, `thenErrorClass` |
| `internal/quality` | `givenIndex`, `whenFlagsRead`, `thenCarriers` |
| `internal/readers/pdftext` | `assemblePDF`, `streamObj`, `onePage`, `textOf`, `thenKind` |
| `internal/readers` | `givenSource`, `whenReaderFor`, `whenRendered`, `thenHeadings`, `thenCount`, `thenEntityTypes` |
| `internal/mcp` | `newRoot`, `indexed`, `serve`, `call`, `result`, `treeState` (in `server_test.go` and `readonly_test.go`, used by the tool matrix) |

## Matrices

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

### refine-configured

Test: `TestConfiguredMatrix`. Strategy: full factorial. Combinations run: 36 of 40 possible (36 after exclusions).

| Dimension | Levels |
|---|---|
| provider | off, auto, ollama, openai, bedrock |
| endpoint | local, remote |
| allowcloud | yes, no |
| model | named, unnamed |

| Excluded | Combinations removed |
|---|---|
| bedrock has no base URL: the AWS SDK picks the regional endpoint, so local and remote do not exist | 4 |

Combinations:

- provider=off,endpoint=local,allowcloud=yes,model=named
- provider=off,endpoint=local,allowcloud=yes,model=unnamed
- provider=off,endpoint=local,allowcloud=no,model=named
- provider=off,endpoint=local,allowcloud=no,model=unnamed
- provider=off,endpoint=remote,allowcloud=yes,model=named
- provider=off,endpoint=remote,allowcloud=yes,model=unnamed
- provider=off,endpoint=remote,allowcloud=no,model=named
- provider=off,endpoint=remote,allowcloud=no,model=unnamed
- provider=auto,endpoint=local,allowcloud=yes,model=named
- provider=auto,endpoint=local,allowcloud=yes,model=unnamed
- provider=auto,endpoint=local,allowcloud=no,model=named
- provider=auto,endpoint=local,allowcloud=no,model=unnamed
- provider=auto,endpoint=remote,allowcloud=yes,model=named
- provider=auto,endpoint=remote,allowcloud=yes,model=unnamed
- provider=auto,endpoint=remote,allowcloud=no,model=named
- provider=auto,endpoint=remote,allowcloud=no,model=unnamed
- provider=ollama,endpoint=local,allowcloud=yes,model=named
- provider=ollama,endpoint=local,allowcloud=yes,model=unnamed
- provider=ollama,endpoint=local,allowcloud=no,model=named
- provider=ollama,endpoint=local,allowcloud=no,model=unnamed
- provider=ollama,endpoint=remote,allowcloud=yes,model=named
- provider=ollama,endpoint=remote,allowcloud=yes,model=unnamed
- provider=ollama,endpoint=remote,allowcloud=no,model=named
- provider=ollama,endpoint=remote,allowcloud=no,model=unnamed
- provider=openai,endpoint=local,allowcloud=yes,model=named
- provider=openai,endpoint=local,allowcloud=yes,model=unnamed
- provider=openai,endpoint=local,allowcloud=no,model=named
- provider=openai,endpoint=local,allowcloud=no,model=unnamed
- provider=openai,endpoint=remote,allowcloud=yes,model=named
- provider=openai,endpoint=remote,allowcloud=yes,model=unnamed
- provider=openai,endpoint=remote,allowcloud=no,model=named
- provider=openai,endpoint=remote,allowcloud=no,model=unnamed
- provider=bedrock,endpoint=local,allowcloud=yes,model=named
- provider=bedrock,endpoint=local,allowcloud=yes,model=unnamed
- provider=bedrock,endpoint=local,allowcloud=no,model=named
- provider=bedrock,endpoint=local,allowcloud=no,model=unnamed

### refine-connect

Test: `TestConnectMatrix`. Strategy: full factorial. Combinations run: 16 of 16 possible (16 after exclusions).

| Dimension | Levels |
|---|---|
| provider | auto, ollama |
| model | unnamed, installed, missing, hosted |
| allowcloud | yes, no |

Combinations:

- provider=auto,model=unnamed,allowcloud=yes
- provider=auto,model=unnamed,allowcloud=no
- provider=auto,model=installed,allowcloud=yes
- provider=auto,model=installed,allowcloud=no
- provider=auto,model=missing,allowcloud=yes
- provider=auto,model=missing,allowcloud=no
- provider=auto,model=hosted,allowcloud=yes
- provider=auto,model=hosted,allowcloud=no
- provider=ollama,model=unnamed,allowcloud=yes
- provider=ollama,model=unnamed,allowcloud=no
- provider=ollama,model=installed,allowcloud=yes
- provider=ollama,model=installed,allowcloud=no
- provider=ollama,model=missing,allowcloud=yes
- provider=ollama,model=missing,allowcloud=no
- provider=ollama,model=hosted,allowcloud=yes
- provider=ollama,model=hosted,allowcloud=no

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

Test: `TestCoverageGapsMatrix`. Strategy: full factorial. Combinations run: 13 of 24 possible (13 after exclusions).

| Dimension | Levels |
|---|---|
| requirement | declared, rule |
| design | none, field, prose |
| scenario | none, untagged, tags_requirement, tags_design |

| Excluded | Combinations removed |
|---|---|
| a requirement found by rule has no ID a design or a scenario tag could name | 10 |
| a scenario cannot tag a design that does not exist | 1 |

Combinations:

- requirement=declared,design=none,scenario=none
- requirement=declared,design=none,scenario=untagged
- requirement=declared,design=none,scenario=tags_requirement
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

### quality-flag-by-input

Test: `TestFlagByInputMatrix`. Strategy: full factorial. Combinations run: 20 of 20 possible (20 after exclusions).

| Dimension | Levels |
|---|---|
| flag | compound, dangling_ref, duplicate_id, escape_clause, missing_modal, no_verification, reused_id, tbd, tbr, vague |
| input | passing, failing |

Combinations:

- flag=compound,input=passing
- flag=compound,input=failing
- flag=dangling_ref,input=passing
- flag=dangling_ref,input=failing
- flag=duplicate_id,input=passing
- flag=duplicate_id,input=failing
- flag=escape_clause,input=passing
- flag=escape_clause,input=failing
- flag=missing_modal,input=passing
- flag=missing_modal,input=failing
- flag=no_verification,input=passing
- flag=no_verification,input=failing
- flag=reused_id,input=passing
- flag=reused_id,input=failing
- flag=tbd,input=passing
- flag=tbd,input=failing
- flag=tbr,input=passing
- flag=tbr,input=failing
- flag=vague,input=passing
- flag=vague,input=failing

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

Test: `TestHasIndexMatrix`. Strategy: full factorial. Combinations run: 12 of 12 possible (12 after exclusions).

| Dimension | Levels |
|---|---|
| place | none, default, earlier_name, legacy_dir, last_seen, directory_instead_of_file |
| paths_db | unset, configured |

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
- place=directory_instead_of_file,paths_db=unset
- place=directory_instead_of_file,paths_db=configured

### hook-event-auto-setting-index-state

Test: `TestHookDecisionMatrix`. Strategy: full factorial. Combinations run: 30 of 30 possible (30 after exclusions).

| Dimension | Levels |
|---|---|
| event | session_start, edit_tool, read_tool, other_event, no_event_name |
| auto | edit, session, off |
| index | absent, present |

Combinations:

- event=session_start,auto=edit,index=absent
- event=session_start,auto=edit,index=present
- event=session_start,auto=session,index=absent
- event=session_start,auto=session,index=present
- event=session_start,auto=off,index=absent
- event=session_start,auto=off,index=present
- event=edit_tool,auto=edit,index=absent
- event=edit_tool,auto=edit,index=present
- event=edit_tool,auto=session,index=absent
- event=edit_tool,auto=session,index=present
- event=edit_tool,auto=off,index=absent
- event=edit_tool,auto=off,index=present
- event=read_tool,auto=edit,index=absent
- event=read_tool,auto=edit,index=present
- event=read_tool,auto=session,index=absent
- event=read_tool,auto=session,index=present
- event=read_tool,auto=off,index=absent
- event=read_tool,auto=off,index=present
- event=other_event,auto=edit,index=absent
- event=other_event,auto=edit,index=present
- event=other_event,auto=session,index=absent
- event=other_event,auto=session,index=present
- event=other_event,auto=off,index=absent
- event=other_event,auto=off,index=present
- event=no_event_name,auto=edit,index=absent
- event=no_event_name,auto=edit,index=present
- event=no_event_name,auto=session,index=absent
- event=no_event_name,auto=session,index=present
- event=no_event_name,auto=off,index=absent
- event=no_event_name,auto=off,index=present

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

### read-commands-exit-codes-and-streams

Test: `TestReadCommandsExitCodesAndStreams`. Strategy: full factorial. Combinations run: 96 of 96 possible (96 after exclusions).

| Dimension | Levels |
|---|---|
| command | search, show, trace, coverage, status, sources, doctor, config |
| form | text, json |
| args | valid, unknown_flag, wrong_positionals |
| index | present, absent |

Combinations:

- command=search,form=text,args=valid,index=present
- command=search,form=text,args=valid,index=absent
- command=search,form=text,args=unknown_flag,index=present
- command=search,form=text,args=unknown_flag,index=absent
- command=search,form=text,args=wrong_positionals,index=present
- command=search,form=text,args=wrong_positionals,index=absent
- command=search,form=json,args=valid,index=present
- command=search,form=json,args=valid,index=absent
- command=search,form=json,args=unknown_flag,index=present
- command=search,form=json,args=unknown_flag,index=absent
- command=search,form=json,args=wrong_positionals,index=present
- command=search,form=json,args=wrong_positionals,index=absent
- command=show,form=text,args=valid,index=present
- command=show,form=text,args=valid,index=absent
- command=show,form=text,args=unknown_flag,index=present
- command=show,form=text,args=unknown_flag,index=absent
- command=show,form=text,args=wrong_positionals,index=present
- command=show,form=text,args=wrong_positionals,index=absent
- command=show,form=json,args=valid,index=present
- command=show,form=json,args=valid,index=absent
- command=show,form=json,args=unknown_flag,index=present
- command=show,form=json,args=unknown_flag,index=absent
- command=show,form=json,args=wrong_positionals,index=present
- command=show,form=json,args=wrong_positionals,index=absent
- command=trace,form=text,args=valid,index=present
- command=trace,form=text,args=valid,index=absent
- command=trace,form=text,args=unknown_flag,index=present
- command=trace,form=text,args=unknown_flag,index=absent
- command=trace,form=text,args=wrong_positionals,index=present
- command=trace,form=text,args=wrong_positionals,index=absent
- command=trace,form=json,args=valid,index=present
- command=trace,form=json,args=valid,index=absent
- command=trace,form=json,args=unknown_flag,index=present
- command=trace,form=json,args=unknown_flag,index=absent
- command=trace,form=json,args=wrong_positionals,index=present
- command=trace,form=json,args=wrong_positionals,index=absent
- command=coverage,form=text,args=valid,index=present
- command=coverage,form=text,args=valid,index=absent
- command=coverage,form=text,args=unknown_flag,index=present
- command=coverage,form=text,args=unknown_flag,index=absent
- command=coverage,form=text,args=wrong_positionals,index=present
- command=coverage,form=text,args=wrong_positionals,index=absent
- command=coverage,form=json,args=valid,index=present
- command=coverage,form=json,args=valid,index=absent
- command=coverage,form=json,args=unknown_flag,index=present
- command=coverage,form=json,args=unknown_flag,index=absent
- command=coverage,form=json,args=wrong_positionals,index=present
- command=coverage,form=json,args=wrong_positionals,index=absent
- command=status,form=text,args=valid,index=present
- command=status,form=text,args=valid,index=absent
- command=status,form=text,args=unknown_flag,index=present
- command=status,form=text,args=unknown_flag,index=absent
- command=status,form=text,args=wrong_positionals,index=present
- command=status,form=text,args=wrong_positionals,index=absent
- command=status,form=json,args=valid,index=present
- command=status,form=json,args=valid,index=absent
- command=status,form=json,args=unknown_flag,index=present
- command=status,form=json,args=unknown_flag,index=absent
- command=status,form=json,args=wrong_positionals,index=present
- command=status,form=json,args=wrong_positionals,index=absent
- command=sources,form=text,args=valid,index=present
- command=sources,form=text,args=valid,index=absent
- command=sources,form=text,args=unknown_flag,index=present
- command=sources,form=text,args=unknown_flag,index=absent
- command=sources,form=text,args=wrong_positionals,index=present
- command=sources,form=text,args=wrong_positionals,index=absent
- command=sources,form=json,args=valid,index=present
- command=sources,form=json,args=valid,index=absent
- command=sources,form=json,args=unknown_flag,index=present
- command=sources,form=json,args=unknown_flag,index=absent
- command=sources,form=json,args=wrong_positionals,index=present
- command=sources,form=json,args=wrong_positionals,index=absent
- command=doctor,form=text,args=valid,index=present
- command=doctor,form=text,args=valid,index=absent
- command=doctor,form=text,args=unknown_flag,index=present
- command=doctor,form=text,args=unknown_flag,index=absent
- command=doctor,form=text,args=wrong_positionals,index=present
- command=doctor,form=text,args=wrong_positionals,index=absent
- command=doctor,form=json,args=valid,index=present
- command=doctor,form=json,args=valid,index=absent
- command=doctor,form=json,args=unknown_flag,index=present
- command=doctor,form=json,args=unknown_flag,index=absent
- command=doctor,form=json,args=wrong_positionals,index=present
- command=doctor,form=json,args=wrong_positionals,index=absent
- command=config,form=text,args=valid,index=present
- command=config,form=text,args=valid,index=absent
- command=config,form=text,args=unknown_flag,index=present
- command=config,form=text,args=unknown_flag,index=absent
- command=config,form=text,args=wrong_positionals,index=present
- command=config,form=text,args=wrong_positionals,index=absent
- command=config,form=json,args=valid,index=present
- command=config,form=json,args=valid,index=absent
- command=config,form=json,args=unknown_flag,index=present
- command=config,form=json,args=unknown_flag,index=absent
- command=config,form=json,args=wrong_positionals,index=present
- command=config,form=json,args=wrong_positionals,index=absent

### api-read-operation-by-index-state

Test: `TestReadOperationsNeverWriteMatrix`. Strategy: full factorial. Combinations run: 30 of 30 possible (30 after exclusions).

| Dimension | Levels |
|---|---|
| operation | search, show, trace, coverage, status, sources |
| index | absent, empty, populated, stale, locked |

Combinations:

- operation=search,index=absent
- operation=search,index=empty
- operation=search,index=populated
- operation=search,index=stale
- operation=search,index=locked
- operation=show,index=absent
- operation=show,index=empty
- operation=show,index=populated
- operation=show,index=stale
- operation=show,index=locked
- operation=trace,index=absent
- operation=trace,index=empty
- operation=trace,index=populated
- operation=trace,index=stale
- operation=trace,index=locked
- operation=coverage,index=absent
- operation=coverage,index=empty
- operation=coverage,index=populated
- operation=coverage,index=stale
- operation=coverage,index=locked
- operation=status,index=absent
- operation=status,index=empty
- operation=status,index=populated
- operation=status,index=stale
- operation=status,index=locked
- operation=sources,index=absent
- operation=sources,index=empty
- operation=sources,index=populated
- operation=sources,index=stale
- operation=sources,index=locked

### reader-kind-x-structure

Test: `TestReaderKindByStructureMatrix`. Strategy: full factorial. Combinations run: 16 of 16 possible (16 after exclusions).

| Dimension | Levels |
|---|---|
| kind | markdown, feature, docx, pdf |
| structure | headed, table, empty, corrupt |

Combinations:

- kind=markdown,structure=headed
- kind=markdown,structure=table
- kind=markdown,structure=empty
- kind=markdown,structure=corrupt
- kind=feature,structure=headed
- kind=feature,structure=table
- kind=feature,structure=empty
- kind=feature,structure=corrupt
- kind=docx,structure=headed
- kind=docx,structure=table
- kind=docx,structure=empty
- kind=docx,structure=corrupt
- kind=pdf,structure=headed
- kind=pdf,structure=table
- kind=pdf,structure=empty
- kind=pdf,structure=corrupt

### indexer-reindex-decision

Test: `TestReindexMatrix`. Strategy: full factorial. Combinations run: 24 of 24 possible (24 after exclusions).

| Dimension | Levels |
|---|---|
| change | unchanged, touched, edited, removed, renamed, added |
| kind | markdown, docx |
| converter | none, always |

Combinations:

- change=unchanged,kind=markdown,converter=none
- change=unchanged,kind=markdown,converter=always
- change=unchanged,kind=docx,converter=none
- change=unchanged,kind=docx,converter=always
- change=touched,kind=markdown,converter=none
- change=touched,kind=markdown,converter=always
- change=touched,kind=docx,converter=none
- change=touched,kind=docx,converter=always
- change=edited,kind=markdown,converter=none
- change=edited,kind=markdown,converter=always
- change=edited,kind=docx,converter=none
- change=edited,kind=docx,converter=always
- change=removed,kind=markdown,converter=none
- change=removed,kind=markdown,converter=always
- change=removed,kind=docx,converter=none
- change=removed,kind=docx,converter=always
- change=renamed,kind=markdown,converter=none
- change=renamed,kind=markdown,converter=always
- change=renamed,kind=docx,converter=none
- change=renamed,kind=docx,converter=always
- change=added,kind=markdown,converter=none
- change=added,kind=markdown,converter=always
- change=added,kind=docx,converter=none
- change=added,kind=docx,converter=always

### indexer-render-converter

Test: `TestRenderMatrix`. Strategy: full factorial. Combinations run: 54 of 72 possible (54 after exclusions).

| Dimension | Levels |
|---|---|
| kind | markdown, docx, pdf, feature |
| quality | good, corrupt, pictures |
| converter | none, unreadable, always |
| outcome | ok, fails |

| Excluded | Combinations removed |
|---|---|
| only the PDF reader reports a file of mostly pictures as incomplete (textdoc.Document.Incomplete is set in internal/readers/pdftext alone) | 18 |

Combinations:

- kind=markdown,quality=good,converter=none,outcome=ok
- kind=markdown,quality=good,converter=none,outcome=fails
- kind=markdown,quality=good,converter=unreadable,outcome=ok
- kind=markdown,quality=good,converter=unreadable,outcome=fails
- kind=markdown,quality=good,converter=always,outcome=ok
- kind=markdown,quality=good,converter=always,outcome=fails
- kind=markdown,quality=corrupt,converter=none,outcome=ok
- kind=markdown,quality=corrupt,converter=none,outcome=fails
- kind=markdown,quality=corrupt,converter=unreadable,outcome=ok
- kind=markdown,quality=corrupt,converter=unreadable,outcome=fails
- kind=markdown,quality=corrupt,converter=always,outcome=ok
- kind=markdown,quality=corrupt,converter=always,outcome=fails
- kind=docx,quality=good,converter=none,outcome=ok
- kind=docx,quality=good,converter=none,outcome=fails
- kind=docx,quality=good,converter=unreadable,outcome=ok
- kind=docx,quality=good,converter=unreadable,outcome=fails
- kind=docx,quality=good,converter=always,outcome=ok
- kind=docx,quality=good,converter=always,outcome=fails
- kind=docx,quality=corrupt,converter=none,outcome=ok
- kind=docx,quality=corrupt,converter=none,outcome=fails
- kind=docx,quality=corrupt,converter=unreadable,outcome=ok
- kind=docx,quality=corrupt,converter=unreadable,outcome=fails
- kind=docx,quality=corrupt,converter=always,outcome=ok
- kind=docx,quality=corrupt,converter=always,outcome=fails
- kind=pdf,quality=good,converter=none,outcome=ok
- kind=pdf,quality=good,converter=none,outcome=fails
- kind=pdf,quality=good,converter=unreadable,outcome=ok
- kind=pdf,quality=good,converter=unreadable,outcome=fails
- kind=pdf,quality=good,converter=always,outcome=ok
- kind=pdf,quality=good,converter=always,outcome=fails
- kind=pdf,quality=corrupt,converter=none,outcome=ok
- kind=pdf,quality=corrupt,converter=none,outcome=fails
- kind=pdf,quality=corrupt,converter=unreadable,outcome=ok
- kind=pdf,quality=corrupt,converter=unreadable,outcome=fails
- kind=pdf,quality=corrupt,converter=always,outcome=ok
- kind=pdf,quality=corrupt,converter=always,outcome=fails
- kind=pdf,quality=pictures,converter=none,outcome=ok
- kind=pdf,quality=pictures,converter=none,outcome=fails
- kind=pdf,quality=pictures,converter=unreadable,outcome=ok
- kind=pdf,quality=pictures,converter=unreadable,outcome=fails
- kind=pdf,quality=pictures,converter=always,outcome=ok
- kind=pdf,quality=pictures,converter=always,outcome=fails
- kind=feature,quality=good,converter=none,outcome=ok
- kind=feature,quality=good,converter=none,outcome=fails
- kind=feature,quality=good,converter=unreadable,outcome=ok
- kind=feature,quality=good,converter=unreadable,outcome=fails
- kind=feature,quality=good,converter=always,outcome=ok
- kind=feature,quality=good,converter=always,outcome=fails
- kind=feature,quality=corrupt,converter=none,outcome=ok
- kind=feature,quality=corrupt,converter=none,outcome=fails
- kind=feature,quality=corrupt,converter=unreadable,outcome=ok
- kind=feature,quality=corrupt,converter=unreadable,outcome=fails
- kind=feature,quality=corrupt,converter=always,outcome=ok
- kind=feature,quality=corrupt,converter=always,outcome=fails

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

### reqparse-table-columns-by-row-shape

Test: `TestTableColumnsByRowShapeMatrix`. Strategy: full factorial. Combinations run: 22 of 24 possible (22 after exclusions).

| Dimension | Levels |
|---|---|
| columns | id_requirement, id_description, id_unknown_columns, id_attributes_unknown, id_only, id_decision |
| rows | normal, empty_statement, duplicate_id, not_an_id |

| Excluded | Combinations removed |
|---|---|
| a table with only an ID column, and the decision log, have no statement cell that could be empty | 2 |

Combinations:

- columns=id_requirement,rows=normal
- columns=id_requirement,rows=empty_statement
- columns=id_requirement,rows=duplicate_id
- columns=id_requirement,rows=not_an_id
- columns=id_description,rows=normal
- columns=id_description,rows=empty_statement
- columns=id_description,rows=duplicate_id
- columns=id_description,rows=not_an_id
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

### mcp-tool-arguments-by-index-state

Test: `TestToolArgumentsMatrix`. Strategy: pairwise. Combinations run: 28 of 64 possible (56 after exclusions).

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
- tool=add_source,arguments=missing_required,index=present
- tool=remove_source,arguments=valid,index=present
- tool=remove_source,arguments=missing_required,index=absent
- tool=index,arguments=wrong_type,index=absent
- tool=index,arguments=unknown_argument,index=present
- tool=search,arguments=wrong_type,index=present
- tool=search,arguments=unknown_argument,index=absent
- tool=show,arguments=valid,index=absent
- tool=show,arguments=missing_required,index=present
- tool=trace,arguments=valid,index=absent
- tool=trace,arguments=missing_required,index=present
- tool=coverage,arguments=valid,index=absent
- tool=coverage,arguments=wrong_type,index=present
- tool=status,arguments=valid,index=absent
- tool=status,arguments=unknown_argument,index=present
- tool=add_source,arguments=wrong_type,index=absent
- tool=add_source,arguments=unknown_argument,index=absent
- tool=remove_source,arguments=wrong_type,index=absent
- tool=remove_source,arguments=unknown_argument,index=absent
- tool=index,arguments=valid,index=absent
- tool=search,arguments=valid,index=absent
- tool=search,arguments=missing_required,index=absent
- tool=show,arguments=wrong_type,index=absent
- tool=show,arguments=unknown_argument,index=absent
- tool=trace,arguments=wrong_type,index=absent
- tool=trace,arguments=unknown_argument,index=absent
- tool=coverage,arguments=unknown_argument,index=absent

