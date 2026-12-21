// Registers the specs-index tools and the /specs command, adds the guidance and the search hints.
// A tool call runs the bundled binary's `mcp` subcommand once, so arguments are checked, and
// results are worded, by the same code that serves any other MCP client.
import type { EngineInterface, Register, ToolSpec } from 'claude-code'

const DEFAULT_BIN = 'specs-index'

const ADD_SOURCE = 'mcp__specs-index__add_source'
const REMOVE_SOURCE = 'mcp__specs-index__remove_source'
const INDEX = 'mcp__specs-index__index'
const SEARCH = 'mcp__specs-index__search'
const SHOW = 'mcp__specs-index__show'
const TRACE = 'mcp__specs-index__trace'
const COVERAGE = 'mcp__specs-index__coverage'
const STATUS = 'mcp__specs-index__status'
const MAX_TEXT = 12000

// BEGIN generated from the server's initialize and tools/list answers. Do not edit; run
//   go test ./internal/mcp -run TestPluginModule -update
const INSTRUCTIONS: string = "specs-index searches, traces and checks coverage over the project's requirement and design documents (Markdown, Word, PDF) and Gherkin .feature files. Files matching the patterns of the user's config file (by default Markdown and .feature files, and .docx or .pdf files named BRD or FDS) are indexed automatically when a session starts and after edits; add_source registers further files or directories, or saves another pattern. Run index after sources or files change, or when results are marked stale. Use search to find an entity, show to read one with its edges, trace to follow links between requirements, designs and scenarios, coverage to list gaps. For a Word or PDF file, line numbers refer to the derived text named in text_file; read that file, and cite the page or paragraph given in location. Source files are never modified; the index lives under .index/ unless the user configured another place."

const SPECS: Record<'add_source' | 'coverage' | 'index' | 'remove_source' | 'search' | 'show' | 'status' | 'trace', Omit<ToolSpec, 'name'>> = {
  "add_source": {
    "description": "Register a file or directory of requirement/design documents (Markdown, .docx, .pdf) or Gherkin .feature files as a source of the index, or save a file-name pattern such as \"**/*BRD*.md\" for this project in the user's config file. A path must be inside the project root. Run index afterwards; sources are only read, never modified.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {
        "path": {
          "description": "File or directory to register, relative to the project root (or absolute, but inside it), for example \"docs\" or \"features\"; or a pattern relative to the project root: a glob, where ** matches any number of directories, or re: followed by a regular expression.",
          "type": "string"
        }
      },
      "required": [
        "path"
      ],
      "type": "object"
    }
  },
  "coverage": {
    "description": "List the gaps in the indexed graph: requirements with no design, designs with no verifying scenario, scenarios linked to nothing, dangling or duplicate IDs, and conflicts. Only links the author declared count (field lines, table columns, trace matrices, Gherkin tags): a link read from a sentence, a phrase or a mention is reported by show, trace and search with its evidence but marks nothing implemented or verified. Run index first so the result reflects the current files. dangling lists IDs referenced but never defined and unresolved lists links to a section or URL that cannot be resolved, each with its evidence. quality_flags counts the entities carrying each quality hint (find them with the search filter flag:NAME). requirements_without_design covers the requirements that carry an author ID (declared); requirements found only by a keyword or pattern are counted and listed apart in rule_detected, and join the main list only with include_detected. What the model pass found, and the statements it took away from the rules, are in model_detected, present only when it did either; its findings join the main list only with include_detected.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {
        "include_detected": {
          "description": "Also list requirements found by rule or by the model pass (no author ID) in requirements_without_design. Default false.",
          "type": "boolean"
        },
        "no_candidates": {
          "description": "Skip the candidate conflicts from vector similarity (they are skipped anyway above a limit of embedded chunks; the result's candidates_note says so). Default false.",
          "type": "boolean"
        }
      },
      "type": "object"
    }
  },
  "index": {
    "description": "Bring the index up to date with the registered sources and the files matching the configured patterns, and embed new text for semantic search when an embedder is configured. Run it after add_source or remove_source, and whenever search or show results are marked stale; without an embedder the index is text-only and the result says so.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {
        "reembed": {
          "description": "Discard every stored vector and embed all text again. Only needed after the embedding model changed; fails without touching vectors when no embedder answers. Default false.",
          "type": "boolean"
        }
      },
      "type": "object"
    }
  },
  "remove_source": {
    "description": "Unregister a source, or delete a pattern, added with add_source and drop the indexed documents that no remaining source or pattern covers. The files on disk are not touched.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {
        "path": {
          "description": "The source path to unregister, as listed by status or add_source (relative to the project root).",
          "type": "string"
        }
      },
      "required": [
        "path"
      ],
      "type": "object"
    }
  },
  "search": {
    "description": "Find requirements, designs and scenarios by text, meaning, entity key or filters. Use this first to locate an entity (for example \"login lockout\", \"BRD-001\", or \"type:requirement status:draft -has:scenario\"); use show to read a hit and trace to follow its links. Hits marked stale were indexed before their file changed: run index. A key that was renamed (an alias kept by the identity ledger) still hits its entity. Prose outside every entity is returned as hits of type section (key section:<path>:<line>; not an entity, so show and trace do not take it: read the file at start_line to end_line); filter them with type:section or -type:section. Each entity hit says how it was found: author_id (the ID the document wrote; empty for a requirement found only by a keyword such as shall or must), detected_by (declared, rule, or model for a finding of the model pass), rule, section_path and the span of the statement in the file.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {
        "k": {
          "description": "Maximum number of hits (default 10, at most 100).",
          "maximum": 100,
          "minimum": 1,
          "type": "integer"
        },
        "mode": {
          "description": "auto (default) uses meaning plus keywords when an embedder is configured and keywords alone otherwise; exact matches keys; fts is keyword search; vector and hybrid need an embedder.",
          "enum": [
            "auto",
            "exact",
            "fts",
            "vector",
            "hybrid"
          ],
          "type": "string"
        },
        "peers": {
          "description": "Also search the peer projects the config lists (read-only). Default false: this project only.",
          "type": "boolean"
        },
        "query": {
          "description": "Search text, an entity key such as BRD-001, or text with filters type: (requirement, design, acceptance, feature, scenario, section), status:, priority:, tag:, path:, detected:declared|rule|model, flag: (a quality hint: compound, dangling_ref, duplicate_id, escape_clause, missing_modal, no_verification, reused_id, tbd, tbr, vague), has:scenario, has:fds (each can be negated with a leading minus). Required.",
          "type": "string"
        }
      },
      "required": [
        "query"
      ],
      "type": "object"
    }
  },
  "show": {
    "description": "Read one entity by key (requirement ID, design ID, or scenario key): its source lines, metadata, and its direct incoming and outgoing links. It also returns how the entity was identified (author_id, id_source, detected_by, rule, section_path), the verbatim statement span (lines and bytes), and its attributes (status, priority, kind and others, each with the text as written, a normalised value that is empty when the text is not a known value, and whether the document states it or it was derived). Identity from the ledger: aliases (former keys and author IDs that still resolve to this entity), first_seen, last_changed and identity_status. A former key given as the key resolves to the current entity. Links carry evidence: each edge in outgoing and incoming has origin, confidence, phrase, target_kind and evidence (the verbatim source span and text), and unresolved_links lists the entity's links whose target the index cannot point at, with the reason (undefined_id, unknown_section, external_artifact). quality_flags lists hints about how the requirement is written and quality_flag_details gives each with its reason and evidence span; they are never errors and never change coverage. An unknown key returns near matches.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {
        "key": {
          "description": "Entity key, for example BRD-001, as returned by search. A former key (an alias) works too.",
          "type": "string"
        }
      },
      "required": [
        "key"
      ],
      "type": "object"
    }
  },
  "status": {
    "description": "Show the index state: the registered sources, document and entity counts, when it was last indexed, and the configured embedder. Use it to check that sources are registered and the index exists before searching.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {},
      "type": "object"
    }
  },
  "trace": {
    "description": "Follow explicit links from an entity to see what implements, verifies or depends on it: down from a requirement to designs and scenarios, up from a scenario to the requirements it verifies, or both. Each node says how the link that reached it is written: origin, confidence (1 for a field, column or tag, lower for a phrase in prose or a bare mention), phrase and the evidence span. Use it to judge impact or traceability; use coverage to find gaps across everything.",
    "inputSchema": {
      "additionalProperties": false,
      "properties": {
        "depth": {
          "description": "How many links to follow (default 5).",
          "maximum": 50,
          "minimum": 1,
          "type": "integer"
        },
        "direction": {
          "description": "down (default) follows links away from the key, up follows them back toward its parents, both does both.",
          "enum": [
            "down",
            "up",
            "both"
          ],
          "type": "string"
        },
        "include_inferred": {
          "description": "Also follow inferred links suggested by similarity (explicit=false). They never count as coverage. Default false.",
          "type": "boolean"
        },
        "key": {
          "description": "Entity key to start from, for example BRD-001.",
          "type": "string"
        },
        "kinds": {
          "description": "Edge kinds to follow; exactly this set is followed. Default parent_of, implements and verified_by.",
          "items": {
            "enum": [
              "parent_of",
              "implements",
              "verified_by",
              "depends_on",
              "conflicts_with",
              "references",
              "traces_to",
              "supersedes"
            ],
            "type": "string"
          },
          "type": "array"
        }
      },
      "required": [
        "key"
      ],
      "type": "object"
    }
  }
}
// END generated

export { INSTRUCTIONS, SPECS }

// The one section the mod adds to the system prompt, only for a session whose directory is in a project that has a specs
// index or will get one from the automatic run: the server's instructions.
export const GUIDANCE_ID = 'specs-index:guidance'
export const GUIDANCE_TEXT = INSTRUCTIONS

// The nudge: when the model calls Grep or Glob for what looks like one identifier, the call runs unchanged and the model reads
// one short line after its result (the `context` of the tool.call result). At most NUDGE_CAP_DEFAULT per session unless the
// nudge_cap option says otherwise.
export const NUDGE_CAP_DEFAULT = 3
const IDENT = '[A-Za-z_$][\\w$]{2,}'
const IDENT_RE = new RegExp(`^${IDENT}(?:(?:\\.|::|#)[A-Za-z_$][\\w$]*)*$`)
const DEFN_RE = new RegExp(`^(?:def|fn|func|function|class|struct|interface|type|enum|trait|const|let|var)\\s+(${IDENT})$`)

// The name a Grep pattern looks up, or undefined for a broad regex: a bare identifier (optionally dotted or qualified), with
// optional \b anchors or a trailing \( for a call, or a definition keyword followed by one.
export function grepName(pattern: unknown): string | undefined {
  if (typeof pattern !== 'string') return undefined
  let p = pattern.trim()
  if (p.length < 3 || p.length > 80) return undefined
  p = p.replace(/^\\b/, '').replace(/\\b$/, '').replace(/\\\($/, '')
  const d = DEFN_RE.exec(p)
  if (d) return d[1]
  return IDENT_RE.test(p) ? p : undefined
}

// The name a Glob pattern looks up: the file name part holds one identifier, with `*` around it and an optional extension
// ("**/UserService*.ts"). `*.md`, `src/**`, `**/*.{ts,tsx}` and the like name no identifier.
export function globName(pattern: unknown): string | undefined {
  if (typeof pattern !== 'string') return undefined
  const base = pattern.trim().split('/').pop() ?? ''
  const core = base.replace(/\.\w+$/, '').replace(/^\*+|\*+$/g, '')
  return base.length <= 80 && new RegExp(`^${IDENT}$`).test(core) && !core.endsWith('_') ? core : undefined
}

// ---- Bash searches ----------------------------------------------------------------------------------------------------
// Builds of Claude Code without Grep and Glob search through Bash, so a command line that is one identifier search gets the
// same hint. The parse is deliberately narrow: when anything is unclear (command substitution, a backslash outside quotes, an
// unknown flag, a pattern file, two patterns, a regex) there is no hint.
const OPS = new Set(['|', '||', '&&', ';', '&', '>', '>>', '<', '\n', '(', ')'])

// Words and operators of a command line, or undefined for anything not worth guessing at.
export function shellWords(cmd: string): { w: string; op: boolean }[] | undefined {
  if (cmd.includes('`') || cmd.includes('$(') || cmd.includes('${') || cmd.length > 2000) return undefined
  const out: { w: string; op: boolean }[] = []
  let cur = ''
  let has = false
  const flush = () => {
    if (has) out.push({ w: cur, op: false })
    cur = ''
    has = false
  }
  for (let i = 0; i < cmd.length; i++) {
    const c = cmd[i] as string
    if (c === "'") {
      const j = cmd.indexOf("'", i + 1)
      if (j < 0) return undefined
      cur += cmd.slice(i + 1, j)
      has = true
      i = j
    } else if (c === '"') {
      i++
      while (i < cmd.length && cmd[i] !== '"') {
        if (cmd[i] === '\\' && '"\\$`'.includes(cmd[i + 1] ?? 'x')) return undefined
        cur += cmd[i]
        i++
      }
      if (i >= cmd.length) return undefined
      has = true
    } else if (c === '\\') {
      return undefined
    } else if (c === ' ' || c === '\t') {
      flush()
    } else if ('|&;<>()\n'.includes(c)) {
      flush()
      const two = cmd.slice(i, i + 2)
      const op = two === '||' || two === '&&' || two === '>>' ? two : c
      out.push({ w: op, op: true })
      i += op.length - 1
    } else {
      cur += c
      has = true
    }
  }
  flush()
  return out
}

const NO_VALUE_SHORT = new Set('rRnNiIwlLcHhsvEFPoaqzuUSVxZ'.split(''))
const NO_VALUE_LONG = new Set([
  'recursive', 'line-number', 'ignore-case', 'word-regexp', 'files-with-matches', 'files-without-match', 'count', 'no-filename', 'with-filename',
  'fixed-strings', 'extended-regexp', 'perl-regexp', 'smart-case', 'case-sensitive', 'hidden', 'no-ignore', 'no-heading', 'heading', 'color=never',
  'no-index', 'cached', 'untracked', 'column', 'no-messages', 'binary', 'text', 'invert-match', 'only-matching', 'quiet', 'null', 'exclude-standard',
  'no-line-number', 'follow', 'no-color', 'color', 'literal', 'pcre2', 'multiline', 'ignore-case',
])
const VALUE_SHORT: Record<string, string> = { grep: 'ABCmdD', rg: 'ABCmgtTjdM', ag: 'ABCmGp', ack: 'ABCmG', git: 'ABCm' }
const VALUE_LONG = new Set([
  'after-context', 'before-context', 'context', 'max-count', 'include', 'exclude', 'exclude-dir', 'glob', 'iglob', 'type', 'type-not', 'max-depth',
  'depth', 'threads', 'max-columns', 'color', 'ignore', 'ignore-dir', 'colors',
])

// The identifier a grep-like command searches for, or undefined. words is the segment's words after the program name.
function grepLikePattern(tool: string, words: string[]): string | undefined {
  const vs = VALUE_SHORT[tool] ?? ''
  let pattern: string | undefined
  const rest: string[] = []
  for (let i = 0; i < words.length; i++) {
    const w = words[i] as string
    if (w === '--') {
      rest.push(...words.slice(i + 1))
      break
    }
    if (w.startsWith('--')) {
      const [name, val] = [w.slice(2).split('=')[0] as string, w.includes('=')]
      if (name === 'file' || name === 'files' || name === 'pre' || name === 'files-from') return undefined
      if (name === 'regexp') {
        if (pattern !== undefined) return undefined
        pattern = val ? w.slice(w.indexOf('=') + 1) : words[++i]
        if (pattern === undefined) return undefined
      } else if (VALUE_LONG.has(name)) {
        if (!val) i++
      } else if (!NO_VALUE_LONG.has(name)) return undefined
    } else if (w.startsWith('-') && w.length > 1) {
      for (let k = 1; k < w.length; k++) {
        const ch = w[k] as string
        if (ch === 'f') return undefined
        if (ch === 'e') {
          if (pattern !== undefined) return undefined
          pattern = k + 1 < w.length ? w.slice(k + 1) : words[++i]
          if (pattern === undefined) return undefined
          break
        }
        if (vs.includes(ch)) {
          if (k + 1 >= w.length) i++
          break
        }
        if (!NO_VALUE_SHORT.has(ch) && !/\d/.test(ch)) return undefined
      }
    } else rest.push(w)
  }
  if (pattern === undefined) pattern = rest.shift()
  return pattern === undefined || pattern.includes('$') ? undefined : grepName(pattern)
}

// find ... -name PATTERN: exactly one -name or -iname, a file name made of one identifier.
function findName(words: string[]): string | undefined {
  const at = words.flatMap((w, i) => (w === '-name' || w === '-iname' ? [i] : []))
  if (at.length !== 1) return undefined
  const p = words[(at[0] as number) + 1]
  return p === undefined || p.includes('$') || p.includes('/') ? undefined : globName(p)
}

// What a Bash command line searches for: its first command, or the first after `cd X &&`, when that is grep, rg, ag, ack,
// git grep or find -name with one identifier. Pipes after it are fine.
export function bashSearch(cmd: unknown): { kind: 'grep' | 'glob'; name: string } | undefined {
  if (typeof cmd !== 'string') return undefined
  const toks = shellWords(cmd)
  if (!toks) return undefined
  let i = 0
  for (;;) {
    let j = i
    while (j < toks.length && !(toks[j] as { op: boolean }).op) j++
    const seg = toks.slice(i, j).map((t) => t.w)
    if (seg.length === 2 && seg[0] === 'cd' && toks[j]?.w === '&&') {
      i = j + 1
      continue
    }
    const prog = seg[0]?.split('/').pop()
    if (prog === 'find') {
      const n = findName(seg.slice(1))
      return n ? { kind: 'glob', name: n } : undefined
    }
    const tool = prog === 'git' ? (seg[1] === 'grep' ? 'git' : undefined) : prog === 'grep' || prog === 'rg' || prog === 'ag' || prog === 'ack' ? prog : undefined
    if (!tool) return undefined
    const n = grepLikePattern(tool, seg.slice(tool === 'git' ? 2 : 1))
    return n ? { kind: 'grep', name: n } : undefined
  }
}

export const grepNudge = (name: string) =>
  `[specs-index hint: this project has a requirements index. To find the requirement, design or scenario about "${name}", ${SEARCH} answers from the index; Grep stays right for code and regexes.]`
export const globNudge = (name: string) =>
  `[specs-index hint: this project has a requirements index. To find requirements, designs or scenarios about "${name}", ${SEARCH} answers from the index.]`

const clip = (s: string, n: number) => (s.length > n ? `${s.slice(0, n)}\n[cut: ${s.length - n} more characters]` : s)

const LAUNCH = 'if [ -f "$0" ]; then exec sh "$0" "$@"; fi; exit 127'

// Without a "binary" option the plugin runs its bundled launcher (bin/ next to plugin.json) and
// falls back to specs-index on PATH when the launcher is absent (sh exits 127) or cannot start at
// all (for example there is no sh).
async function run($: EngineInterface, bin: string, argv: string[], cwd?: string, timeoutMs = 90_000, feed?: { env: Record<string, string>; stdin: string }) {
  try {
    const opts = { timeoutMs, ...(cwd ? { cwd } : {}), ...(feed ? { env: feed.env, stdin: feed.stdin } : {}) }
    let r
    if (bin === DEFAULT_BIN) {
      // The existence test is explicit: a missing script makes bash exit 127 but dash exit 2.
      r = await $.process.run(['sh', '-c', LAUNCH, `${$.plugin.root}/bin/specs-index`, ...argv], opts).catch(() => undefined)
      if (!r || r.exitCode === 127) r = await $.process.run([bin, ...argv], opts)
    } else {
      r = await $.process.run([bin, ...argv], opts)
    }
    if (r.exitCode !== 0) return { ok: false as const, text: clip(`specs-index exited ${r.exitCode}: ${r.stderr.trim() || r.stdout.trim()}`, MAX_TEXT) }
    return { ok: true as const, text: r.stdout }
  } catch (err) {
    return { ok: false as const, text: `Could not run '${bin}': ${String(err)}. Set the specs-index "binary" option to the executable's full path.` }
  }
}

// What the engine puts on a call's input beside the tool's own arguments.
const ENVELOPE = new Set(['tool', 'tool_use_id', 'agentId', 'requestMeta', 'consent'])

// The lines one call sends to the server; end of input follows, and the server then finishes
// the queued call and exits.
export function requests(name: string, input: Record<string, unknown>): string {
  const args = Object.fromEntries(Object.entries(input).filter(([k]) => !ENVELOPE.has(k)))
  return [
    { jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'specs-index-plugin', version: '0' } } },
    { jsonrpc: '2.0', method: 'notifications/initialized' },
    { jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name, arguments: args } },
  ]
    .map((m) => `${JSON.stringify(m)}\n`)
    .join('')
}

// The answer to the tools/call among what the server wrote.
export function answer(stdout: string): { ok: boolean; text: string } {
  for (const line of stdout.split('\n')) {
    let m: { id?: unknown; error?: { message?: string }; result?: { content?: { text?: string }[]; isError?: boolean } }
    try {
      m = JSON.parse(line)
    } catch {
      continue
    }
    if (m?.id !== 2) continue
    if (m.error) return { ok: false, text: m.error.message ?? 'specs-index: the server refused the call' }
    return { ok: !m.result?.isError, text: (m.result?.content ?? []).map((c) => c.text ?? '').join('\n') }
  }
  return { ok: false, text: 'specs-index gave no answer.' }
}

// Indexing gets a longer timeout than the other tools.
const INDEX_TIMEOUT_MS = 300_000

// One handler for the eight tools. CLAUDE_PROJECT_DIR is passed as the indexing hooks get it, so a tool reads what a hook indexed.
async function serve($: EngineInterface, bin: string, name: string, e: unknown, timeoutMs?: number) {
  // SPECS_INDEX_CALLER marks the call as the model's, for the savings ledger
  const env = { ...(await $.process.hookEnv()), SPECS_INDEX_CALLER: 'agent' }
  const r = await run($, bin, ['mcp'], env.CLAUDE_PROJECT_DIR, timeoutMs, { env, stdin: requests(name, e as Record<string, unknown>) })
  const a = r.ok ? answer(r.text) : r
  return { result: a.text.trim() || 'No output.', ...(a.ok ? {} : { isError: true as const }) } as never
}

const missing = (e: unknown, key: string) => {
  const v = (e as Record<string, unknown>)[key]
  return typeof v !== 'string' || v.trim() === ''
}

// `index --hook --probe` answers {"state":"indexed"|"will_index"|"none"}: it decides from config.json and the project, runs nothing and
// calls no model. Anything unreadable (a failed run, bad JSON) counts as "none". The plugin's hooks start the automatic runs, so
// "will_index" counts.
export function probeIndexed(stdout: string): boolean {
  try {
    const state = (JSON.parse(stdout) as { state?: string }).state
    return state === 'indexed' || state === 'will_index'
  } catch {
    return false
  }
}

// The per-session state the nudge shares with the guidance: the cached probe answer, the session directory, hints given so far.
type Session = { probe: Promise<boolean> | undefined; cwd: string | undefined; nudged: number }

const probeOnce = ($: EngineInterface, sess: Session, bin: string) =>
  (sess.probe ??= run($, bin, ['index', '--hook', '--probe'], sess.cwd, 10_000)
    .then((x) => x.ok && probeIndexed(x.text))
    .catch(() => false))

// The nudge. Grep and Glob run exactly as the model called them; after the result comes back, one hint line is added to its
// `context` (what the model reads after the result). A deny (the call never ran), a subagent's call (e.agentId is set in a
// subagent), an exhausted cap, a pattern that is not one identifier and a project the probe does not call indexed all return
// the result as it is. An error result (the tool ran and failed, as grep with no match does) gets the hint too: only `context`
// is appended, `isError`, `result` and `text` stay as they were. The probe is the session's cached one: no process per call.
async function nudgeCall(
  $: EngineInterface,
  e: unknown,
  next: (e: never) => Promise<unknown>,
  kind: 'grep' | 'glob' | 'bash',
  sess: Session,
  bin: string,
  enabled: boolean,
  cap: number,
) {
  const r = (await next(e as never)) as { deny?: string; isError?: boolean; context?: readonly string[] }
  try {
    if (!enabled || sess.nudged >= cap || r.deny) return r as never
    const i = e as { pattern?: unknown; command?: unknown; agentId?: string }
    if (i.agentId) return r as never
    const found = kind === 'bash' ? bashSearch(i.command) : { kind, name: kind === 'grep' ? grepName(i.pattern) : globName(i.pattern) }
    const name = found?.name
    if (!name || !(await probeOnce($, sess, bin)) || sess.nudged >= cap) return r as never
    sess.nudged++
    return { ...r, context: [...(r.context ?? []), found?.kind === 'glob' ? globNudge(name) : grepNudge(name)] } as never
  } catch {
    return r as never
  }
}

export const register: Register = (on, options) => {
  const bin = String((options as { binary?: string } | undefined)?.binary || DEFAULT_BIN)
  const guidance = (options as { guidance?: boolean } | undefined)?.guidance !== false
  const nudge = (options as { nudge?: boolean } | undefined)?.nudge !== false
  const capOpt = Number((options as { nudge_cap?: number } | undefined)?.nudge_cap)
  const nudgeCap = Number.isFinite(capOpt) && capOpt >= 0 ? Math.floor(capOpt) : NUDGE_CAP_DEFAULT
  // Asked once per session, by the first system prompt composed or the first nudge candidate, and answered from the cache afterwards.
  const sess: Session = { probe: undefined, cwd: undefined, nudged: 0 }

  on('session.start', async ($, e, next) => {
    sess.cwd = e.cwd
    sess.probe = undefined
    sess.nudged = 0
    await $.command.register({
      name: 'specs',
      description: 'Search the specs index: /specs <query>, /specs show <key>, /specs status, /specs index to (re)index this project, or /specs alone for index status',
      argumentHint: '[query | show <key> | status | index]',
    })
    await $.tool.register({ name: 'add_source', description: SPECS.add_source.description, inputSchema: SPECS.add_source.inputSchema, isDeferred: false })
    await $.tool.register({ name: 'remove_source', description: SPECS.remove_source.description, inputSchema: SPECS.remove_source.inputSchema, isDeferred: false })
    await $.tool.register({ name: 'index', description: SPECS.index.description, inputSchema: SPECS.index.inputSchema, isDeferred: false })
    await $.tool.register({ name: 'search', description: SPECS.search.description, inputSchema: SPECS.search.inputSchema, isDeferred: false })
    await $.tool.register({ name: 'show', description: SPECS.show.description, inputSchema: SPECS.show.inputSchema, isDeferred: false })
    await $.tool.register({ name: 'trace', description: SPECS.trace.description, inputSchema: SPECS.trace.inputSchema, isDeferred: false })
    await $.tool.register({ name: 'coverage', description: SPECS.coverage.description, inputSchema: SPECS.coverage.inputSchema, isDeferred: false })
    await $.tool.register({ name: 'status', description: SPECS.status.description, inputSchema: SPECS.status.inputSchema, isDeferred: false })
    return next(e)
  })

  // One short section for the sessions that have a specs index (or will get one). Nothing is added when the option is off, the
  // probe says no or failed, or the prompt is the one-line --bare prompt.
  on('prompt.compose', async ($, e, next) => {
    const r = await next(e)
    try {
      if (!guidance || e.traits.includes('bare')) return r
      if (!(await probeOnce($, sess, bin))) return r
      if (r.sections.some((x) => x.id === GUIDANCE_ID)) return r
      return { sections: [...r.sections, { id: GUIDANCE_ID, text: GUIDANCE_TEXT, scope: 'session' as const }] }
    } catch {
      return r
    }
  })

  on('tool.call', { tool: ADD_SOURCE }, async ($, e) => {
    if (missing(e, 'path')) return { deny: 'path is required.' }
    return serve($, bin, 'add_source', e)
  }).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))

  on('tool.call', { tool: REMOVE_SOURCE }, async ($, e) => {
    if (missing(e, 'path')) return { deny: 'path is required.' }
    return serve($, bin, 'remove_source', e)
  }).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))

  on('tool.call', { tool: INDEX }, async ($, e) => serve($, bin, 'index', e, INDEX_TIMEOUT_MS)).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))

  on('tool.call', { tool: SEARCH }, async ($, e) => {
    if (missing(e, 'query')) return { deny: 'query is required.' }
    return serve($, bin, 'search', e)
  }).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))

  on('tool.call', { tool: SHOW }, async ($, e) => {
    if (missing(e, 'key')) return { deny: 'key is required.' }
    return serve($, bin, 'show', e)
  }).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))

  on('tool.call', { tool: TRACE }, async ($, e) => {
    if (missing(e, 'key')) return { deny: 'key is required.' }
    return serve($, bin, 'trace', e)
  }).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))

  on('tool.call', { tool: COVERAGE }, async ($, e) => serve($, bin, 'coverage', e)).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))

  on('tool.call', { tool: STATUS }, async ($, e) => serve($, bin, 'status', e)).catch(() => ({ deny: 'specs-index failed unexpectedly; try the specs-index command in Bash.' }))


  // The nudge: see nudgeCall.
  on('tool.call', { tool: 'Grep' }, async ($, e, next) => nudgeCall($, e, next as never, 'grep', sess, bin, nudge, nudgeCap)).catch(($, e, next) => next(e))
  on('tool.call', { tool: 'Glob' }, async ($, e, next) => nudgeCall($, e, next as never, 'glob', sess, bin, nudge, nudgeCap)).catch(($, e, next) => next(e))
  on('tool.call', { tool: 'Bash' }, async ($, e, next) => nudgeCall($, e, next as never, 'bash', sess, bin, nudge, nudgeCap)).catch(($, e, next) => next(e))

  on('command.run', { command: 'specs' }, async ($, e) => {
    const args = e.args.trim()
    if (args === '' || args === 'status') {
      const r = await run($, bin, ['status'])
      return { text: clip(r.text.trim() || 'No output.', MAX_TEXT) }
    }
    if (args === 'index') {
      const r = await run($, bin, ['index'], undefined, 600_000)
      return { text: clip(r.text.trim() || 'No output.', MAX_TEXT) }
    }
    const m = /^show\s+(.+)$/.exec(args)
    if (m) {
      const r = await run($, bin, ['show', '--', m[1] ?? ''])
      return { text: clip(r.text.trim() || 'No such key.', MAX_TEXT) }
    }
    const r = await run($, bin, ['search', '--', args])
    return { text: clip(r.text.trim() || 'No results.', MAX_TEXT) }
  })
}
