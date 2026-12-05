# specs-index

A Claude Code plugin that indexes a project's Markdown requirement and design documents and Gherkin `.feature` files, keeps that index current as you edit, and lets Claude search them, trace a requirement to its designs and scenarios, and list coverage gaps.

- **No model needed.** Exact IDs, full-text search, filters, trace and coverage work offline. Embeddings for meaning search are optional, and a local model that reads the unclear passages again is used only if one is already installed.
- **Finds requirements with or without IDs.** Any ID prefix a document uses consistently counts (`REQ-001`, `SRS-4.2.1`, `req~login~3`); statements with `shall`, `must` or `should`, EARS, user stories and table rows count too, and each hit says how it was recognised and where its statement is. Requirements written on adjacent lines without blank lines are told apart when each line starts with an ID or states an obligation of its own; hard-wrapped sentences stay whole. Register prefixes and column names under `types` and `requirements` in the config file. Writing hints (vague wording, escape clauses, TBD, compound statements, duplicate or reused IDs, dangling references, missing verification) show up in `show`, `search flag:NAME` and `coverage`; they are never errors. A dangling reference is one that looks as if it should resolve and does not (an undefined ID of a scheme the project uses, a missing section in a document with numbered sections, or a missing `section N` named as such); references to schemes nothing defines and URLs are listed as unresolved links without the flag.
- **Searches the whole text.** Each requirement is indexed with its document title and headings, long ones in overlapping windows and long tables with the header row repeated, and prose that belongs to no requirement is searchable too, as hits of type `section` (they never count as requirements). Search still returns one hit per requirement. After an upgrade that changes how text is cut up, unchanged documents are read again and the stored vectors are replaced by the next index run, without any action on your part.
- **Coverage counts what the author declared.** Field lines, table columns, trace matrices and Gherkin tags mark a requirement implemented or verified. A link said in an ordinary sentence ("this satisfies BRD-4", a mention) is kept with its evidence for `show`, `search` and `trace`, and is not counted by `coverage`, the `has:` filters or the `no_verification` hint.
- **Every answer cites its source:** file and line numbers for each hit.
- **Read-only on your documents.** The only writes are `<project>/.index/`, one `.index/` line in `.git/info/exclude`, and the config file when you add a pattern.
- **One SQLite file per project,** with the binaries for macOS, Linux and Windows (amd64 and arm64) bundled in the plugin. Nothing to put on `PATH`.
- **Indexes by itself.** Hooks index a git repository when a session starts and after each edit; only changed files are parsed. Embedding and later steps run in a detached worker afterwards and pick up where they stopped. Files are chosen by wildcard or regular-expression pattern (`**/*.md`, `**/*.feature` by default); add your own with `/specs-index:add '**/*SRS*.md'` or `'re:(?i)srs.*\.md$'`. Word and PDF files named `*BRD*` or `*FDS*` are matched and counted, but not read yet.
- **Eight MCP tools and seven skills:** `/specs-index:add`, `index`, `search`, `trace`, `coverage`, `status` and the `specs-search` skill.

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

The plugin declares no options, so `claude plugin configure specs-index` has nothing to set. Run `specs-index config` in a Claude Code Bash session to see the effective settings, and `specs-index doctor` to check an index. Requirement identities live in their own file, `ledger.json`, beside the index database (with a `ledger.json.bak` copy): requirements keep their keys through edits, moves and file renames, and `specs-index ledger export` / `ledger import` back it up or move it to another machine. `specs-index config init` writes a commented config file (`~/.config/specs-index/config.json`, the only source of settings): `paths.db` sets the name or location of the index database, `index.include` and `index.ignore` the file patterns, and `index.auto` (`off`, `session` or `edit`) the automatic runs, for all projects or one. `index.auto_steps` lists the follow-up steps the worker runs (`refine`, then `embed`; `index.auto_embed: false` takes embedding out). The questions to the model take at most three quarters of a worker run when embedding follows.

## What stays on this machine

Document text and search queries leave the machine only when `allow_cloud` is true in the config file (or `--allow-cloud` is given to `index` or `doctor`, for embedding). That covers Bedrock, any base URL that is not a loopback address, and the models a local Ollama only forwards: names tagged `cloud` or ending `-cloud` (also through its OpenAI-compatible endpoint), and models it lists as remote under any name, which are looked up before the first text is sent. No default or automatic choice of a model ever takes a hosted one, whatever is allowed.

## Model pass

The rules read requirements offline and always run. A model then looks again at the blocks they cannot decide well (lists, odd tables, user stories and prose with no strong keyword) and adds requirements they missed, takes away weak matches or splits compound ones. It is on by default and uses `gemma4:e4b` only if that is already installed in the local Ollama: nothing is ever downloaded, and without it there is no model pass and nothing to see but a skipped `refine` step in `status`. To switch it off, put this in the config file:

```json
{"refine": {"provider": "off"}}
```

With the model installed, the first worker run after an upgrade asks about the unclear blocks of every indexed document, a few seconds per untidy document on an M1 Ultra, and Ollama holds about 10 GB while it works and for five minutes after. A config file written by `config init` of an earlier release does not switch the pass off, although its `index.auto_steps` lists only `embed`. A model cannot add a statement whose keywords the rules set aside as reported speech, talk about the word itself, history or a timetable ("must have been ..."), what a person does or where they will be, or a plan or date.

`{"refine": {"provider": "auto"}}`, the default, only ever uses a model on this machine. `{"refine": {"provider": "ollama", "model": "NAME"}}` names another installed model, `openai` any OpenAI-compatible endpoint and `bedrock` a Bedrock model. Anything not on this machine needs one of these three with `"allow_cloud": true`, and receives the headings and the text of the blocks it is asked about.

The background worker asks the model (`specs-index work --status` runs it by hand); until it has answered, and whenever the model is away or the pass is off, a block reads as the rules read it. Answers are cached by a hash of the block, its context, the prompt version and the model, so keys stay the same across runs and cached answers keep applying while the model is down. An edit to a block, its lead-in or a heading above it is a new question: until it is answered, also while the model is down, that block reads by the rules and its model findings are away; they come back under their keys. A model requirement is always a stretch of the source, never carries an ID, is marked `detected_by: model`, is reported apart in `coverage` (`model_detected`, with the statements it took away) and does not count as declared. Declared requirements are never sent for judgement or changed. Document text is passed as data and every answer is validated, but the text can still talk a model out of finding a statement, or into taking away a weak rule match (listed under `rejected`), so treat its answers as hints. With Ollama the model is asked with a context of 8192 tokens, which may reload a model another program loaded with a different one.

## What stays after uninstall

Uninstalling removes the plugin folder only. These remain until you delete them:

- `<project>/.index/specs.db` (or the database you configured) and its `-wal`, `-shm`, `.lock`, `.auto.*` and `.work.*` files in each project that was indexed (earlier releases used `.Wammy/`), and the `.index/` line in `.git/info/exclude`. `.index/` may also hold other tools' files; delete only the specs files if so.
- `~/.config/specs-index/config.json`, if you ran `specs-index config init` or added a pattern, and `locations.json` beside it, if you set a database location.

## License

MIT, see [LICENSE](LICENSE). Third-party licenses are listed in `THIRD_PARTY_LICENSES.txt`.
