# specs-index

A Claude Code plugin that indexes a project's Markdown requirement and design documents and Gherkin `.feature` files, so Claude can search them, trace a requirement to its designs and scenarios, and list coverage gaps.

- **No model needed.** Exact IDs, full-text search, filters, trace and coverage work offline. Embeddings for meaning search are optional.
- **Every answer cites its source:** file and line numbers for each hit.
- **Read-only on your documents.** The only writes are `<project>/.index/` and one `.index/` line in `.git/info/exclude`.
- **One SQLite file per project,** with the binaries for macOS, Linux and Windows (amd64 and arm64) bundled in the plugin. Nothing to put on `PATH`.
- **Eight MCP tools and seven skills:** `/specs-index:add`, `index`, `search`, `trace`, `coverage`, `status` and the `specs-search` skill.

## Install

```sh
claude plugin marketplace add wamra/wammy-plugins
claude plugin install specs-index@wammy-plugins
```

Restart Claude Code, then ask about your requirements or run `/specs-index:add docs features` and `/specs-index:index`.

```sh
claude plugin update specs-index@wammy-plugins   # then restart
claude plugin disable specs-index
claude plugin uninstall specs-index
```

The plugin declares no options, so `claude plugin configure specs-index` has nothing to set. Run `specs-index config` in a Claude Code Bash session to see the effective settings, and `specs-index doctor` to check an index. `specs-index config init` writes a commented config file, where `paths.db` sets the name or location of the index database (for all projects or one).

## What stays after uninstall

Uninstalling removes the plugin folder only. These remain until you delete them:

- `<project>/.index/specs.db` (or the database you configured) and its `-wal`, `-shm` and `.lock` files in each project you indexed (earlier releases used `.Wammy/`), and the `.index/` line in `.git/info/exclude`. `.index/` may also hold other tools' files; delete only the specs files if so.
- `~/.config/specs-index/config.json`, if you ran `specs-index config init`, and `locations.json` beside it, if you set a database location.

## License

MIT, see [LICENSE](LICENSE). Third-party licenses are listed in `THIRD_PARTY_LICENSES.txt`.
