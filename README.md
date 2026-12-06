# specs-index

A Claude Code plugin that indexes a project's Markdown requirement and design documents and Gherkin `.feature` files, keeps that index current as you edit, and lets Claude search them, trace a requirement to its designs and scenarios, and list coverage gaps.

- **No model needed.** Exact IDs, full-text search, filters, trace and coverage work offline. Embeddings for meaning search are optional.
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

The plugin declares no options, so `claude plugin configure specs-index` has nothing to set. Run `specs-index config` in a Claude Code Bash session to see the effective settings, and `specs-index doctor` to check an index. `specs-index config init` writes a commented config file (`~/.config/specs-index/config.json`, the only source of settings): `paths.db` sets the name or location of the index database, `index.include` and `index.ignore` the file patterns, and `index.auto` (`off`, `session` or `edit`) the automatic runs, for all projects or one. `index.auto_steps` lists the follow-up steps the worker runs (`embed` today; `index.auto_embed: false` takes it out).

Document text stays on this machine unless you set `allow_cloud` (or pass `--allow-cloud`). That also covers Ollama's hosted models behind a local server: a model whose tag is `cloud` or ends in `-cloud` is refused without any request, and a model the server's list (`/api/tags`) reports with `remote_model` or `remote_host` is refused before any text is sent. This applies to `ollama` and to `openai` at a local address; indexing and automatic search then continue as full text only. If the model list cannot be read because the server fails, nothing is embedded. `status` makes no request, so it only marks the models recognised by name.

## What stays after uninstall

Uninstalling removes the plugin folder only. These remain until you delete them:

- `<project>/.index/specs.db` (or the database you configured) and its `-wal`, `-shm`, `.lock`, `.auto.*` and `.work.*` files in each project that was indexed (earlier releases used `.Wammy/`), and the `.index/` line in `.git/info/exclude`. `.index/` may also hold other tools' files; delete only the specs files if so.
- `~/.config/specs-index/config.json`, if you ran `specs-index config init` or added a pattern, and `locations.json` beside it, if you set a database location.

## License

MIT, see [LICENSE](LICENSE). Third-party licenses are listed in `THIRD_PARTY_LICENSES.txt`.
