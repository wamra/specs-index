# specs-index

A Claude Code plugin that indexes a project's requirement and design documents (Markdown, Word, PDF) and Gherkin `.feature` files, keeps that index current as you edit, and lets Claude search them, trace a requirement to its designs and scenarios, and list coverage gaps.

- **No model needed.** Exact IDs, full-text search, filters, trace and coverage work offline. Embeddings for meaning search are optional, and a local model that reads the unclear passages again is used only if one is already installed.
- **Finds requirements with or without IDs.** Any ID prefix a document uses consistently counts (`REQ-001`, `SRS-4.2.1`, `req~login~3`); statements with `shall`, `must` or `should`, EARS, user stories and table rows count too, and each hit says how it was recognised and where its statement is. Requirements written on adjacent lines without blank lines are told apart when each line starts with an ID or states an obligation of its own; hard-wrapped sentences stay whole. Register prefixes and column names under `types` and `requirements` in the config file. Writing hints (vague wording, escape clauses, TBD, compound statements, duplicate or reused IDs, dangling references, missing verification) show up in `show`, `search flag:NAME` and `coverage`; they are never errors. A dangling reference is one that looks as if it should resolve and does not (an undefined ID of a scheme the project uses, a missing section in a document with numbered sections, or a missing `section N` named as such); references to schemes nothing defines and URLs are listed as unresolved links without the flag.
- **Searches the whole text.** Each requirement is indexed with its document title and headings, long ones in overlapping windows and long tables with the header row repeated, and prose that belongs to no requirement is searchable too, as hits of type `section` (they never count as requirements). Search still returns one hit per requirement. After an upgrade that changes how text is cut up, unchanged documents are read again and the stored vectors are replaced by the next index run, without any action on your part.
- **Coverage counts what the author declared.** Field lines, table columns, trace matrices and Gherkin tags mark a requirement implemented or verified. A link said in an ordinary sentence ("this satisfies BRD-4", a mention) is kept with its evidence for `show`, `search` and `trace`, and is not counted by `coverage`, the `has:` filters or the `no_verification` hint.
- **Every answer cites its source:** file and line numbers for each hit.
- **Read-only on your documents.** The only writes are `<project>/.index/`, one `.index/` line in `.git/info/exclude`, and the config file when you add a pattern.
- **One SQLite file per project,** with the binaries for macOS, Linux and Windows (amd64 and arm64) bundled in the plugin. Nothing to put on `PATH`.
- **Indexes by itself.** Hooks index a git repository when a session starts and after each edit; only changed files are parsed. Embedding and later steps run in a detached worker afterwards and pick up where they stopped. Files are chosen by wildcard or regular-expression pattern (`**/*.md`, `**/*.feature` by default); add your own with `/specs-index:add '**/*SRS*.md'` or `'re:(?i)srs.*\.md$'`. Word (`.docx`) and PDF files are matched by default when their name holds `BRD` or `FDS` in capitals.
- **Eight tools (`mcp__specs-index__<name>`), a `/specs` command, nine skills and two agents:** `/specs-index:add`, `index`, `search`, `trace`, `coverage`, `status`, the `specs-search` skill, the `linking-code-to-requirements` and `writing-gherkin-scenarios` skills and the `link-auditor` and `gherkin-author` agents (see below).

## Install

```sh
claude plugin marketplace add wamra/wammy-plugins
claude plugin install specs-index@wammy-plugins
```

Restart Claude Code, then ask about your requirements. `/specs-index:add docs features` registers folders outside the patterns and `/specs-index:index` runs an index by hand.

```sh
claude plugin update specs-index@wammy-plugins   # then restart
claude plugin disable specs-index
claude plugin uninstall specs-index
```

`claude plugin configure specs-index` sets the plugin's options: `binary` (command or path of the executable, default the bundled one), `guidance` (one short section of the system prompt, on by default), `nudge` (one hint line after a Grep, Glob or Bash search for a single identifier, on by default) and `nudge_cap` (hints per session, default 3). The guidance and the hints appear only in a project that has an index or will get one from the automatic run; with the default patterns that is any git repository holding a Markdown or `.feature` file.

`/specs <query>` searches, `/specs show <key>` opens one entry, `/specs index` indexes the project and `/specs status`, or `/specs` alone, shows the index.

`specs-index status --json` also carries the `index-status/1` form that the index-status plugin draws: `schema`, `plugin`, `version`, `taken` and `indexes`, with the pipeline stages from sources to embedded chunks, the coverage gaps and what needs attention with the command that fixes each. Every key the status JSON had is unchanged.

**Model and search statistics.** `status --json` also reports, per index, `models` and `search`. For each model (`embed`, and `refine` for the model pass) it says what the model made (done, waiting, failed; the questions of the model pass also per day) and, once a run was measured, how fast it ran: items, seconds and the tokens the provider reported. For search it reports which route answered (`exact`, `fts`, `vector`, `hybrid`, or `fts-fallback` when the embedder was down or did not match the index), how long searches and query embeddings took, how many searches found nothing, which legs found the results of searches that ran more than one (`exact`, `fts`, `vector`) and how many searches had a result opened with `show` or `trace` within 30 minutes. The measurements are kept in `specs-metrics.jsonl` in the index folder (beside the database, `.index/` by default): one line per run or search, with the mode, timings and hashed result ids, never the query or any content; the file is cut in half when it passes 4 MiB. `SPECS_INDEX_METRICS=off` turns the measuring off. A problem writing the file is noted once on stderr and never fails the command. An opened result is counted only when it is opened with `show` or `trace`, so that figure is a lower bound. A peer project searched with `--peer` is only read: its folder gets no file.

**Savings.** `search`, `show`, `trace` and `coverage` (and the plugin tools of the same names) also record what they wrote and what grepping and reading the files would have cost: `out_b` (bytes written to the output of the command, or the result text of a tool), `base_b` and `base_c` (baseline bytes and tool calls: one grep result of 2,298 bytes, plus the first file behind the answer capped at 3,513 bytes, per grep step; nothing when the answer is empty), `by` (who ran it: `SPECS_INDEX_CALLER` if it is `agent`, `human`, `lab` or `other`, else `agent` when `CLAUDECODE=1`, else `human` on a terminal, else `other`; the plugin sets `agent`) and `rv`, the version of the baseline rule. `trace` and `coverage` are logged as `call` events, so the search statistics above do not change. `status --json` reports the totals per day as a `savings` block beside `search`, left out until something was recorded. The same off-switch applies, and the log holds no query, path or content.

**Explaining a search.** `specs-index search QUERY --json --explain` adds an `explain` object (`search-explain/1`) beside the usual fields: the route and why it was taken, the stages in execution order with their time and row counts (`route`, `leg:exact`, `embed`, `leg:vector`, `leg:fts`, `fuse`, `filter`, `hydrate`) and the edges between them, the legs that ran with the rank and raw number each gave every hit (`bm25` or `cosine_distance`, lower is better), the candidates before the cut to `--k` (at most 200), whether the stored vectors are unit length (measured on a sample), and, when the query was embedded, the cosines between the query and the hits (`cosine`). `--explain-terms` also embeds each query word on its own. It needs `--json`, covers this project only (peers are not searched), changes no ranking and writes nothing to `specs-metrics.jsonl`. If the embedder is unusable the `notice` text is repeated in `reason`, and `embed` says why, and the vector parts are left out. Without `--explain` the output is unchanged.

**Vector map.** `specs-index vectors --json [--limit N] [--dims D]` prints a deterministic, evenly spread sample of the stored chunk vectors (default 20000, at most 200000) reduced by a principal component analysis written in Go (default 2 dimensions, at most 32): `groups` are the entity types, `kinds` the statuses, and each point carries its `key`, a label of at most 80 characters (what `search` prints for the hit), the coordinates `v` and the date of the last change. It only reads the database. The projection basis is kept in `<database>.pca`, one basis of up to 32 components, fitted once on a fixed-size deterministic sample whatever `--limit` and `--dims` are (they only choose how many points and how many of its first components are returned) and refitted only when the embedder changes or the vector count moves by more than 10% from the count it was fitted at, so coordinates stay stable while the index grows slowly; with it `search --explain` adds `xy` to the hits and `query_xy` to the query, in the same space as the points.

**Settings from a script.** `specs-index config --json` also carries `schema` (`config/1`), `effective` and `settable`: each key `config set` accepts, its type, allowed values, current value, default, `source` (`file`, `env` or `default`) and a line of help. `specs-index config set KEY=VALUE...` changes only those keys: `model`, `search.include_peers`, `paths.peers`, `index.include`, `index.ignore`, `index.auto`, `index.auto_debounce_ms`, `index.auto_deadline_s`, `index.auto_embed`, `index.auto_steps`, `index.auto_work_s`, `refine.model` and `refine.concurrency`. A list is comma-separated, or a JSON array when an entry holds a comma; an empty value removes the key. The result is loaded before it is written, the earlier file is kept as `config.json.bak`, an unknown key or a value that does not fit exits 2, and the file is rewritten with its keys sorted. Paths, `base_url`, `allow_cloud`, the providers, `api_key_env`, `region`, `profile`, `dims` and the converter command cannot be set this way. `SPECS_INDEX_CONFIG` names another config file for every command.

`status --json` lists, per index, `running`: the jobs that hold the project's lock files right now (`index`, `auto`, `work`; `since` when the automatic run's state file says when it started). It is read with non-blocking lock probes and is `[]` when nothing runs.

Run `specs-index config` in a Claude Code Bash session to see the effective settings, and `specs-index doctor` to check an index. Requirement identities live in their own file, `ledger.json`, beside the index database (with a `ledger.json.bak` copy): requirements keep their keys through edits, moves and file renames, and `specs-index ledger export` / `ledger import` back it up or move it to another machine. `specs-index config init` writes a commented config file (`~/.config/specs-index/config.json`, or the file `SPECS_INDEX_CONFIG` names; the only source of settings apart from `SPECS_INDEX_PEERS`): `paths.db` sets the name or location of the index database, `index.include` and `index.ignore` the file patterns, and `index.auto` (`off`, `session` or `edit`) the automatic runs, for all projects or one. `index.auto_steps` lists the follow-up steps the worker runs (`refine`, then `embed`; `index.auto_embed: false` takes embedding out). The questions to the model take at most three quarters of a worker run when embedding follows.

**Indexed projects.** `specs-index repos [--json]` lists every project indexed on this machine, from any directory: its root, its index database and the time of its last indexing run (`--json`: `{"schema":"repos/1","repos":[{"root","db","indexed_at"}]}`, sorted by root). Each successful indexing run (`index`, the automatic run, `work` and the plugin's `index` tool) writes one small file into `repos.d` beside the config file; a project whose database is gone is left out. Projects indexed with an earlier release appear after their next run.

## How reads open the index

Every command and plugin tool that only reads the index (`search`, `show`, `trace`, `coverage`, `status`, `sources`, `doctor`, `vectors`, and the plugin's `search`, `show`, `trace`, `coverage` and `status`) opens it read-only: SQLite `mode=ro` with `query_only`, no migration, no change to the journal, no directory or `.gitignore`, no move of an index from an earlier location and no owner claim. `search`, `show`, `trace` and `coverage` also append one line to the statistics file beside the database (see above), nothing else. Such a read leaves the database file byte for byte as it was and works while an index run holds a write transaction. Commands that write (`index`, `work`, `add`, `remove`, `embed` and the automatic index run) keep the read-write open, and they are the ones that migrate.

Two things a read no longer repairs, and says so instead: with no index a read says "no index" and creates nothing, and an index made by an older specs-index (for example right after a plugin update, before the first index run) is refused with a message to run `specs-index index`; the automatic index run at the next session start upgrades it too.

## Peers

`search` can also look in other projects, for example a platform repository next to the one you work in. The other projects are called peers. Their indexes are only read: a peer's index is never created, migrated, embedded or otherwise changed, and a peer you have not indexed yourself is skipped.

- `paths.peers` in the config file lists the peer project roots: absolute paths or `~/` paths. A relative path is an error, so that the file means the same from every directory. Only the top-level `paths` section reads it, not a `repos` entry. The environment variable `SPECS_INDEX_PEERS` (entries separated by the OS path-list separator, `:` or `;`) replaces the list.
- `search.include_peers` (default `false`) makes `search` look in the peers without being asked.
- `specs-index search --peers QUERY` also searches the configured peers; `--peers=false` switches `include_peers` off for one call. `--peer DIR` (repeatable) adds a project root for that call; there `~`, `~/x` and relative paths are accepted. The current project and repeated roots are dropped.
- The plugin's `search` tool takes a `peers` boolean (default `false`, or `search.include_peers` when that is on) and no directory: a peer can only come from the config file.

Each project is searched on its own and the lists are merged by rank: every project's best hit comes before every project's second, the current project first, then the peers in path order. Scores of different indexes are never compared. A hit carries `project` (a label made from the root's directory name, with parent names added where two share one), `project_root` and `project_score` (the score its own project gave it); `score` is then the merged-list score. Paths stay relative to the hit's own project, and a hit is `stale` when a file of that project changed since it was indexed. Text output ends a hit's location line with `(project: NAME)`.

The query is embedded once, with the current project's embedder. A peer embedded by another model, or not embedded yet, is searched without its meaning leg (`--mode vector` skips it). A peer that has no index, was made by another version (the index schema must be the same as this build's), or fails is skipped with one line on stderr, `search: peer NAME skipped: why`, and the search still succeeds; `--json` carries these lines as `peer_notes`.

## Upgrading from 1.x: new tool names

2.0 registers the eight tools from the plugin's hooks module instead of an MCP server declared in `.mcp.json`. The names change:

| 1.x | 2.0 |
|---|---|
| `mcp__plugin_specs-index_specs-index__<tool>` | `mcp__specs-index__<tool>` |

Replace the old names in deny rules (your settings and each project's `.claude/settings*.json`) and in the `tools:` list of your own agents and skills. Old rules match nothing, so a denied tool is no longer denied until its rule names the new one.

**Permissions:** like the code-index and session-index tools, the tools run without a permission prompt, in plan mode too, `index`, `add_source` and `remove_source` included, and only deny rules block them. Ask rules and `PreToolUse` hooks do not apply to them.

Other differences from 1.x:

- The module needs a Claude Code version that loads hooks modules. With `disableAllHooks` set the tools are absent.
- The tools' schemas are loaded at the start of a session, not on demand.
- The plugin reads at most 4 MiB of what a call prints; a larger answer is lost and the call reports that there was none.
- A call the server fails (no index yet, for example) reaches Claude as an ordinary result holding the error text, not one marked as an error.
- A call is stopped after 90 seconds, `index` after 5 minutes. For a longer run use `/specs index` (10 minutes) or the command line.
- Each call starts the bundled binary; no server process stays running.

The binary's `specs-index mcp` command stays, for other MCP clients.

## What stays on this machine

Document text and search queries leave the machine only when `allow_cloud` is true in the config file (or `--allow-cloud` is given to `index` or `doctor`, for embedding). That covers Bedrock, any base URL that is not a loopback address, and the models a local Ollama only forwards: names tagged `cloud` or ending `-cloud` (also through its OpenAI-compatible endpoint), and models it lists as remote under any name, which are looked up before the first text is sent. No default or automatic choice of a model ever takes a hosted one, whatever is allowed.

## Linking code to requirements

The plugin also ships a skill and an agent that tie code to the requirements you index. specs-index itself never reads your code; the coding session does the linking.

- **Skill `linking-code-to-requirements`:** when Claude writes or changes code in a project with requirement IDs, it adds one line to the comment of each changed symbol: `Implements: BRD-002, FDS-002` for code, `Verifies: AC-007` for tests, or `Implements: none (<reason>)` for code no requirement covers. If the code does something no requirement says, it adds the requirement to your document first and then tags the code. Its last message lists each changed symbol with its tag.
- **Agent `link-auditor`:** read-only. It reads requirement IDs (from specs-index when present, otherwise from the documents) and the tag lines in the code, and reports requirements with no code, code with no verifying test, tags naming an unknown ID and changed symbols with no tag. It uses the code-index tools when installed and falls back to `git` and `grep`.

## Writing Gherkin scenarios

specs-index reads `.feature` files and never writes them. The plugin ships a skill and an agent that do.

- **Skill `writing-gherkin-scenarios`:** takes the requirements and designs `coverage` lists without scenarios, reads each with `show` and `trace`, and writes scenarios tagged with the IDs they verify (`@BRD-004`) and a stable key (`@id:SCN-101`). Steps are declarative and reused before new ones are added; each scenario sets up its own data so scenarios can run in parallel. It re-runs `index` and `coverage` to prove each gap is closed, and lists what the requirement text leaves open instead of guessing values.
- **Agent `gherkin-author`:** writes only `.feature` files, never documents, step definitions or other code, and never runs git. It reports each ID as closed or open, the scenario keys it wrote and any new step wording.

## Word, PDF and scans

`.docx` and `.pdf` files are read by built-in readers, offline. Each is turned into a derived text (Markdown), and every line number, span and stale check of a hit refers to that text: `search`, `show` and `trace` give the place in the original (page, paragraph, table row) and the text file under `.index/` that the line numbers are of. A file that stops being readable (corrupt, password-protected, now a scan) is reported as failed, keeps the last version that could be read and never loses its requirement keys; removing the file retires them.

**Word** reads reliably: headings from styles and outline levels, list and heading numbering as Word shows it (including numbers that exist only in the numbering definitions), tables with merged cells and header rows, footnotes and endnotes, content controls and text boxes. Tracked changes are read as accepted, so deleted text is never indexed; comments, headers, footers and the table of contents are left out. Where authors format by hand there is less to go on: headings are guessed (bold and larger) only in a document that uses no heading style, and a file written without tables (macOS `textutil` writes each cell as a paragraph) has none. `.doc` is not read.

**PDF is a reconstruction.** A PDF holds positioned characters, not structure. Plain single-column text, headings set larger or bold, lists, tables whose columns line up (ruling lines are not looked at), running headers and footers and words hyphenated at a line end usually come out right. Expect mistakes with: tables whose cells wrap or merge, or that are set with loose line spacing (rows may split or run together), tables without clear columns, layouts with side bars or more than two columns, a short bold line (read as a heading), a reference split over a line break ("see" / "section 3.2" is not linked), a real hyphenated word broken at a line end (joined), headers or footers on a one-page file (kept), and text in pictures (not read). A PDF that needs a password, or whose fonts do not say which characters they hold, is reported as unreadable. Check important findings against the page given.

**Scans and complex layouts** need a converter, a program on your machine that writes Markdown. specs-index installs nothing, downloads nothing and calls no hosted service. By default (`provider: auto`) it uses [Docling](https://github.com/docling-project/docling) if `docling` is on `PATH`, for PDFs the built-in reader cannot read or mostly cannot (more than half the pages are pictures). In the config file:

```json
{"convert": {"provider": "docling", "artifacts_path": "~/.cache/docling/models", "when": "needed", "timeout_s": 300}}
{"convert": {"provider": "command", "command": ["my-converter", "{input}", "{output}"]}}
{"convert": {"provider": "off"}}
```

(three alternatives; use one). The command is run without a shell on a temporary copy of the file, with a time limit and output limits, and its output is treated as untrusted text. It is set only in your own config file, never by a repository. Docling is run with remote services and external plugins off and, unless `allow_model_downloads` is true, with `HF_HUB_OFFLINE=1`; fetch its models first (`docling-tools models download`). That variable covers Hugging Face only: check what your OCR engine downloads. Automatic runs leave files that need the converter to the background worker (`convert` step); `specs-index index` converts them at once and tries failed ones again. Results are cached per file content and converter settings. The Docling integration follows its documented command line and has been tested against a stand-in program, not against Docling itself.

Licences to check before installing a converter: Docling's code is MIT and its models have their own (the layout model `docling-layout-heron` is Apache-2.0, `docling-models` CDLA-Permissive-2.0 and Apache-2.0), as do the OCR engines it can use. Other converters differ; some restrict commercial use of their model weights.

## Model pass

The rules read requirements offline and always run. A model then looks again at the blocks they cannot decide well (lists, odd tables, user stories and prose with no strong keyword) and adds requirements they missed, takes away weak matches or splits compound ones. It is on by default and uses `gemma4:e4b` only if that is already installed in the local Ollama: nothing is ever downloaded, and without it there is no model pass and nothing to see but a skipped `refine` step in `status`. To switch it off, put this in the config file:

```json
{"refine": {"provider": "off"}}
```

With the model installed, the first worker run after an upgrade asks about the unclear blocks of every indexed document, a few seconds per untidy document on an M1 Ultra, and Ollama holds about 10 GB while it works and for five minutes after. A config file written by `config init` of an earlier release does not switch the pass off, although its `index.auto_steps` lists only `embed`. A model cannot add a statement whose keywords the rules set aside as reported speech, talk about the word itself, history or a timetable ("must have been ..."), what a person does or where they will be, or a plan or date.

`{"refine": {"provider": "auto"}}`, the default, only ever uses a model on this machine. `{"refine": {"provider": "ollama", "model": "NAME"}}` names another installed model, `openai` any OpenAI-compatible endpoint and `bedrock` a Bedrock model. Anything not on this machine needs one of these three with `"allow_cloud": true`, and receives the headings and the text of the blocks it is asked about.

The background worker asks the model (`specs-index work --status` runs it by hand), several neighbouring blocks of one document in one request: how many comes from the context window of the model (read from Ollama; `refine.context_tokens` gives it for other servers, default 4096, and caps it for Ollama), at most 8 unless `refine.batch_items` (1 to 64) says otherwise, so a small model gets small batches. A batch answer that is cut off, is not valid JSON, or misses or garbles an item is asked again for those items in halves, down to one block; every block is cached under its own key, so a run that is stopped loses nothing and a run with other settings reuses the answers. The worker starts with one request open and adds one while the answers per second grow by a clear margin, and takes one away on a timeout or when the time per request only grows with the requests (the server just queues them), so a server that answers one request at a time ends up with one; a timeout, a cut-off answer or many garbled items also make the batches smaller, and they grow back slowly. `refine.concurrency` (1 to 16) is the most requests open at once (0, the default, is automatic, up to 8). `specs-index work --status` reports the number of requests, the batch size and the number of requests at once the run settled on. Until the model has answered, and whenever the model is away or the pass is off, a block reads as the rules read it. Answers are cached by a hash of the block, its context, the prompt version and the model, so keys stay the same across runs and cached answers keep applying while the model is down. An edit to a block, its lead-in or a heading above it is a new question: until it is answered, also while the model is down, that block reads by the rules and its model findings are away; they come back under their keys. A model requirement is always a stretch of the source, never carries an ID, is marked `detected_by: model`, is reported apart in `coverage` (`model_detected`, with the statements it took away) and does not count as declared. Declared requirements are never sent for judgement or changed. Document text is passed as data and every answer is validated, but the text can still talk a model out of finding a statement, or into taking away a weak rule match (listed under `rejected`), so treat its answers as hints. With Ollama the model is asked with a context of at least 8192 tokens, raised toward what a batch needs (never above the window of the model, at most 32768) and kept the same for the whole run; it may reload a model another program loaded with a different one.

The model pass is a bounded review loop, `refine.max_loops` loops per document (1 to 10, default 5; 1 is a single pass, as before). Loop 1 asks the model to mark the requirements of the blocks the rules cannot decide. Each later loop puts two other questions, so the model never just repeats itself: a *verify* question gives an independent second opinion on every requirement only the model found (it sees the statement and its sentence, not the first answer, and answers a short checklist that the program turns into the decision), and a *gap* question shows the open statements of a list, table or section next to the requirements already accepted there and asks whether an open one is the same kind of thing; what gap promotes is verified in the next loop. A model-found requirement is kept when the label (or gap) and verify agree; accepted and rejected are final, a statement goes back to gap only when its neighbours changed, and the loop stops as soon as a loop would ask nothing new, so most documents stop after two or three loops and the later loops are much smaller than the first. Declared and rule requirements are never removed by the later loops, every answer is still an exact stretch of the source, and a statement gap promotes in the last allowed loop is not kept because nothing could verify it, so gap is not asked there. All loops go through the same queue, batches, consumers and cache as loop 1 (a question carries its role and, for gap, the neighbours it was shown, in its cache key), so a worker run that stops at its time limit keeps the loops it finished and the next run continues without asking anything twice. `specs-index work --status` and `status` report, per index, how many loops the documents used and why they stopped (settled, at the maximum, or waiting for the worker).

Document text stays on this machine unless you set `allow_cloud` (or pass `--allow-cloud`). That also covers Ollama's hosted models behind a local server: a model whose tag is `cloud` or ends in `-cloud` is refused without any request, and a model the server's list (`/api/tags`) reports with `remote_model` or `remote_host` is refused before any text is sent. This applies to `ollama` and to `openai` at a local address; indexing and automatic search then continue as full text only. If the model list cannot be read because the server fails, nothing is embedded. `status` makes no request, so it only marks the models recognised by name.

## What stays after uninstall

Uninstalling removes the plugin folder only. These remain until you delete them:

- `<project>/.index/specs.db` (or the database you configured) and its `-wal`, `-shm`, `.lock`, `.auto.*` and `.work.*` files in each project that was indexed (earlier releases used `.Wammy/`), and the `.index/` line in `.git/info/exclude`. `.index/` may also hold other tools' files; delete only the specs files if so.
- `~/.config/specs-index/config.json`, if you ran `specs-index config init` or added a pattern, and `locations.json` beside it, if you set a database location.
- `~/.config/specs-index/repos.d/`, one small file per indexed project, read by `specs-index repos` (beside the file `SPECS_INDEX_CONFIG` names, when that is set).

## License

MIT, see [LICENSE](LICENSE). Third-party licenses are listed in `THIRD_PARTY_LICENSES.txt`.
