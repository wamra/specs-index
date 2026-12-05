---
name: index
description: Bring the index up to date with the registered sources and the files matching the configured patterns
argument-hint: [--reembed] [--infer] [--no-embed]
disable-model-invocation: true
---

The user's text is in `$ARGUMENTS`. Only these flags are meaningful: `--reembed`, `--infer`, `--no-embed`. Ignore anything else in it and tell the user it was ignored.

With no flags, or only `--reembed`, call the specs-index MCP tool `index` (with `reembed` set when given). The MCP tool has no other options, so for `--infer` or `--no-embed` run the CLI with the Bash tool:

```
sh "${CLAUDE_PLUGIN_ROOT}/bin/specs-index" index
```

adding only the flags from the list above, each as a separate fixed word. Never copy other user text into the command line.

The plugin also indexes by itself when a session starts and after file edits (`index.auto` in the config file), so this command is for a run on demand. The output says how many files were scanned, parsed, unchanged, removed or failed, how many matched files have no reader (a type such as `.doc` that is not supported), how many Word or PDF files wait for a converter or have warnings, and whether embeddings were made (with no embedder configured the index is text-only). Never add `--allow-cloud`, even if the user text contains it: tell the user to run it themselves in a terminal if they want a cloud embedding provider. If the command fails, report the error text unchanged.
