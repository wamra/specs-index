---
name: writing-gherkin-scenarios
description: Use when writing or reviewing Gherkin .feature scenarios for requirements with IDs (BRD-004, FDS-012, AC-007 and the like), when specs-index coverage lists requirements or designs without scenarios, or when asked to turn acceptance criteria into BDD scenarios.
---

# Writing Gherkin scenarios

## Overview

specs-index reads `.feature` files and never writes them. This skill writes them: it takes the gaps specs-index reports, writes scenarios that close them, and uses specs-index again to prove each gap is closed. A scenario is linked to a requirement only by a tag on it; a mention in a step or a comment links nothing.

## The loop

1. **Find the gaps.** Run specs-index `coverage`. Work from `designs_without_verification` and the requirements with no scenario (`search "type:requirement -has:scenario"`). Skip draft or rejected items unless asked.
2. **Read each one.** `show <ID>` for its text, status, acceptance criteria and links. `trace <ID>` for its parent requirement and design. Write scenarios from the acceptance criteria when there are any; otherwise from the requirement statement. Never invent behaviour the text does not state: list the question instead (see Open questions).
3. **Reuse steps.** Before writing a step, look for an existing one: `search` for the phrase in existing scenarios, and grep the step definitions. Reuse the exact wording of an existing step when it means the same thing.
4. **Write the file** (rules below).
5. **Prove it.** Run specs-index `index`, then `coverage` and `trace <ID>`. Each ID worked on must now show a `verified_by` link to the new scenario. A file listed as failed must be fixed before anything else.
6. **Report** one line per ID: closed, or open with the reason.

## How specs-index reads a feature file

- English keywords only. A `# language:` header other than `en` makes the file fail to index.
- A tag that is exactly an ID (`@BRD-004`) on a Feature, Rule, Scenario or Examples block links that ID to the scenarios under it (`verified_by`). Feature and Rule tags are inherited.
- `@id:SCN-101` sets the scenario's own key; keep keys stable so traces survive renames.
- Background steps belong to no scenario.
- A doc string that is never closed makes the whole file fail.

## Rules for scenarios

| Rule | Why |
|---|---|
| Tag every scenario with the IDs it verifies, at the narrowest level: Scenario before Rule before Feature | A Feature tag claims every scenario in the file verifies that ID |
| Give every scenario an `@id:` key, prefix agreed per project (`SCN-` by default), numbered without reuse | Stable keys keep traces and the identity ledger intact |
| One behaviour per scenario: one When, then its outcomes | A failure names one broken rule |
| Declarative steps in the domain's words (`When the member renews the pass`), not UI actions (`When I click "Renew"`) | Survives UI changes; reads as the requirement does |
| Given states the world, When is one action, Then checks an observable outcome | Steps stay reusable across scenarios |
| Parameters for data in steps (`Given a member with 3 overdue loans`) | One step definition serves many scenarios |
| Scenario Outline with Examples for the same behaviour over different data; tag Examples blocks with the IDs they cover | Boundaries and partitions without copied scenarios |
| Background only for setup every scenario in the file needs, three steps at most | Hidden setup makes failures hard to read |
| Group scenarios of one business rule under `Rule:` | Mirrors the requirement structure |
| Name the scenario after the outcome (`Expired pass is refused at the gate`) | The report reads as a list of behaviours |

## Parallel-safe scenarios

- Each scenario creates the data it needs; none depends on another having run first or on run order.
- Unique names per scenario (a scenario-scoped prefix or id) for anything stored, so two scenarios never touch the same record.
- No shared mutable state in step definitions: keep per-scenario state in the test runner's scenario context (World object, ScenarioContext, and the like), never in globals or statics.
- Clock, randomness and external services are controlled by Given steps, not read from the machine.
- A scenario that cannot be made independent (one shared external system) gets a tag such as `@serial` and the runner is configured to run those alone. Ask the project which tag it uses before adding one.

## Linking to tests

The step definitions are code: tag each step definition or hook that proves a requirement with `Verifies: <ID>` as the `linking-code-to-requirements` skill describes. The chain is then requirement → scenario (feature tag, specs-index) → step definition (`Verifies:`, code). Step definition code is not written by this skill unless asked.

## Open questions

When the requirement is ambiguous (no threshold, no error behaviour, an undefined term), write the scenarios that the text does support and list the rest as questions next to the ID in the report. Do not write a scenario with a guessed value. A scenario whose Then only restates its Given (`Given a page that meets AA ... Then no violations`) proves nothing: do not write it; report the ID as open with the question that would let a real scenario be written.

## Common mistakes

| Mistake | Instead |
|---|---|
| ID written in the scenario title or a step | Put it in a tag; titles and steps link nothing |
| `@BRD-4` when the document writes `BRD-004` | Copy the ID exactly as the document writes it |
| Several When/Then pairs in one scenario | Split into scenarios |
| UI selectors, URLs or SQL in steps | Move them into step definitions |
| New step wording for an existing step | Search and reuse the existing wording |
| Claiming a gap closed without re-indexing | Run `index` and `coverage`, read the result |
