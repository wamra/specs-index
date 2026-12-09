---
name: linking-code-to-requirements
description: Use when writing or changing code in a project that has requirement or design documents with IDs (BRD-004, FDS-012, AC-007 and the like), when finishing such a task, when you discover behaviour no requirement covers, or when code was written before its requirement.
---

# Linking code to requirements

## Overview

The session that writes the code is the only party that knows which requirement it serves. Write that down where it lasts: a tag in the symbol's own comment. The requirements index and the code index each stay in their own lane; the tag is the link, and a text search for an ID finds every symbol that carries it.

## The tag

One line in the doc comment of the symbol, in the comment syntax of the language:

```go
// Allow reports whether the client may make another request in this window.
//
// Implements: BRD-002, FDS-002
func (l *Limiter) Allow(key string) (ok bool, remaining int) {
```

| Symbol | Tag line |
|---|---|
| Function, method or type that realises a requirement or design | `Implements: <ID>, <ID>` |
| Test that proves one | `Verifies: <ID>, <ID>` |
| Code no requirement should cover (refactor, tooling, build glue) | `Implements: none (<reason in a few words>)` |

- IDs are written exactly as the document writes them, comma-separated, on one line.
- Tag every function, method and type you add or change. A type that gains a field, and a function whose body you edit, count as changed even when the edit is one line. A private helper needs no tag when every symbol that calls it, in the same file, is tagged.
- An edit that changes no behaviour (a rename, an updated call) still counts. If the symbol serves a requirement, tag it with that ID after looking it up; if you cannot tell which, write `Implements: none (<what the edit was>)`.
- A tag names only IDs that exist. Look each one up before you write it: the specs-index `show` or `search` tool when the project has it, otherwise search the documents.

## When no requirement covers what you built

The requirement comes first on paper, even when the code came first in time.

1. Add the requirement to the project's requirement document, in the table or section its neighbours use, with the next free ID of that scheme.
2. If the document maps designs to requirements, add or extend the design row the same way.
3. Tag the code with the new ID.
4. Say in your final message which IDs you added and why.

This covers behaviour you discovered while working (an unbounded cache you had to evict, an error case nobody specified) and code that already existed before anyone wrote its requirement.

## Before you say the work is done

List what you changed and fill this in. It goes in your final message.

| Changed symbol | File | Tag written |
|---|---|---|
| | | |

- Get the list from the code-index `impact` tool with `diff` set to `HEAD` when the project has a code index; otherwise from `git diff`.
- Every row has a tag: an ID list or `none (<reason>)`. A row with an empty third column means the work is not finished: write the tag, then finish.
- Below the table: `Requirements added:` followed by the new IDs, or `none`.

## Common mistakes

| Mistake | Instead |
|---|---|
| Mentioning an ID in passing prose ("the window length (FDS-002)") | A separate `Implements:` line; passing mentions are not counted as links |
| Tagging only the main function and leaving its test bare | `Verifies:` on every test that proves a requirement |
| Suggesting a new requirement in the final message and leaving the document as it was | Add the row, then tag |
| Tagging with an ID from memory | Look it up first |
| Leaving refactors untagged | `Implements: none (<reason>)`, so an audit can tell deliberate from forgotten |
