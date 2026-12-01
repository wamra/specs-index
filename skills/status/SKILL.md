---
name: status
description: Show the registered sources and patterns, index counts, the last automatic run with its follow-up steps, and the configured embedder
disable-model-invocation: true
---

Call the specs-index MCP tool `status`, or run the CLI with the Bash tool:

```
sh "${CLAUDE_PLUGIN_ROOT}/bin/specs-index" status
```

This command takes no arguments: ignore any text the user added. If the output says there is no index yet, suggest /specs-index:index (it indexes the files matching the configured patterns) and /specs-index:add for other folders.
