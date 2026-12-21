// Run with `claude plugin test .` from the root of a plugin tree that holds this file.
import { expect, mock, test } from 'claude-code/testing'
import { bashSearch, grepName, GUIDANCE_ID, GUIDANCE_TEXT, probeIndexed, SPECS } from './register'

type On = Parameters<typeof mock.store>[0]
type Ran = { argv: readonly string[]; init?: { cwd?: string; stdin?: string; env?: Record<string, string>; timeoutMs?: number } }
type Out = { stdout?: string; stderr?: string; exitCode?: number }

const reply = (result: unknown) => `${JSON.stringify({ jsonrpc: '2.0', id: 1, result: {} })}\n${JSON.stringify({ jsonrpc: '2.0', id: 2, ...(result as object) })}\n`
const text = (t: string, isError?: true) => reply({ result: { content: [{ type: 'text', text: t }], isError } })

// The engine beneath the module: every process run and registration is kept, and `out` answers each run.
function world(on: On, out: (argv: readonly string[]) => Out) {
  const seen = { ran: [] as Ran[], tools: [] as Record<string, unknown>[], commands: [] as string[] }
  on('process.hookEnv', () => ({ value: { CLAUDE_PROJECT_DIR: '/work/repo' } }))
  on('process.run', (_, e) => {
    const r = e as unknown as Ran
    seen.ran.push(r)
    const o = out(r.argv)
    return { value: { exitCode: o.exitCode ?? 0, stdout: o.stdout ?? '', stderr: o.stderr ?? '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('tool.register', (_, e) => {
    seen.tools.push(e as never)
    return { value: { tool: 'x' } }
  })
  on('command.register', (_, e) => {
    seen.commands.push((e as unknown as { name: string }).name)
    return { value: { command: 'specs' } }
  })
  on('session.start', (_, e) => ({ cwd: e.cwd }))
  on('prompt.compose', () => ({ sections: [{ id: 'intro', text: 'x', scope: 'shared' as const }] }))
  on('tool.call', () => ({ result: 'found' }))
  return seen
}

const START = { cwd: '/work/repo', surface: null, isInteractive: false }
const COMPOSE = { model: 'm', promptModel: 'm', surfaces: [], tools: [], outputStyle: null, traits: [] }
const sent = (r: Ran) => (r.init?.stdin ?? '').trim().split('\n').map((l) => JSON.parse(l))
const args = { add_source: { path: 'docs' }, remove_source: { path: 'docs' }, search: { query: 'q' }, show: { key: 'BRD-001' }, trace: { key: 'BRD-001' } } as Record<string, object>

test('the eight tools are registered up front with the specs the server lists, and /specs', async ($, on) => {
  const seen = world(on, () => ({}))
  await $.session.start(START)
  expect(seen.tools.map((t) => t.name).sort()).toEqual(Object.keys(SPECS).sort())
  for (const t of seen.tools) {
    const spec = SPECS[t.name as keyof typeof SPECS]
    expect(t.description).toBe(spec.description)
    expect(t.inputSchema).toEqual(spec.inputSchema)
    expect(t.isDeferred).toBe(false)
  }
  expect(seen.commands).toEqual(['specs'])
})

test('a call runs the bundled server once for the project and passes only the arguments', async ($, on) => {
  const seen = world(on, () => ({ stdout: text('{\n  "hits": []\n}') }))
  await $.session.start(START)
  const out = await $.tool.call({ tool: 'mcp__specs-index__search', query: '-x; $(id)', k: 3, allow_cloud: true, agentId: 'a1' })
  expect((out as { result?: unknown }).result).toBe('{\n  "hits": []\n}')
  const r = seen.ran[0]!
  expect(r.argv.slice(0, 2)).toEqual(['sh', '-c'])
  expect(r.argv[3]).toMatch(/\/bin\/specs-index$/)
  expect(r.argv.slice(4)).toEqual(['mcp'])
  expect(r.init?.cwd).toBe('/work/repo')
  expect(r.init?.env?.CLAUDE_PROJECT_DIR).toBe('/work/repo')
  expect(r.init?.env?.SPECS_INDEX_CALLER).toBe('agent')
  const lines = sent(r)
  expect(lines.map((m) => m.method)).toEqual(['initialize', 'notifications/initialized', 'tools/call'])
  // an argument the tool does not declare still reaches the server, which refuses it
  expect(lines[2].params).toEqual({ name: 'search', arguments: { query: '-x; $(id)', k: 3, allow_cloud: true } })
})

test('search offers a peers boolean and no peer directory, and sends peers to the server as given', async ($, on) => {
  const seen = world(on, () => ({ stdout: text('ok') }))
  await $.session.start(START)
  const props = (seen.tools.find((t) => t.name === 'search')?.inputSchema as { properties: Record<string, { type?: string }> }).properties
  expect(props.peers?.type).toBe('boolean')
  expect(Object.keys(props).some((k) => k === 'peer')).toBe(false)
  await $.tool.call({ tool: 'mcp__specs-index__search', query: 'widget', peers: true })
  await $.tool.call({ tool: 'mcp__specs-index__search', query: 'widget' })
  // a value or directory the tool does not declare reaches the server, which refuses it
  await $.tool.call({ tool: 'mcp__specs-index__search', query: 'widget', peers: 'yes', peer: '/etc' })
  expect(seen.ran.map((r) => sent(r)[2].params.arguments)).toEqual([
    { query: 'widget', peers: true },
    { query: 'widget' },
    { query: 'widget', peers: 'yes', peer: '/etc' },
  ])
})

test('every tool calls the server tool of its own name; indexing gets longer', async ($, on) => {
  const seen = world(on, () => ({ stdout: text('ok') }))
  await $.session.start(START)
  for (const name of Object.keys(SPECS)) await $.tool.call({ tool: `mcp__specs-index__${name}`, ...(args[name] ?? {}) })
  expect(seen.ran.map((r) => sent(r)[2].params.name)).toEqual(Object.keys(SPECS))
  for (const r of seen.ran) expect(r.init?.timeoutMs).toBe(sent(r)[2].params.name === 'index' ? 300_000 : 90_000)
})

test('a missing required argument runs nothing', async ($, on) => {
  const seen = world(on, () => ({}))
  await $.session.start(START)
  for (const name of Object.keys(args)) {
    const key = Object.keys(args[name] as object)[0]!
    expect(JSON.stringify(await $.tool.call({ tool: `mcp__specs-index__${name}` }))).toContain(`${key} is required.`)
  }
  expect(seen.ran.length).toBe(0)
})

test('errors of the server, the launcher and the binary are error results', async ($, on) => {
  let out: Out = { stdout: text('no index for this project', true) }
  world(on, () => out)
  await $.session.start(START)
  const call = async () => (await $.tool.call({ tool: 'mcp__specs-index__status' })) as { result?: string; isError?: boolean }
  expect(await call()).toMatchObject({ result: 'no index for this project', isError: true })
  out = { stdout: reply({ error: { code: -32603, message: 'too many tool calls are queued' } }) }
  expect(await call()).toMatchObject({ result: 'too many tool calls are queued', isError: true })
  out = { exitCode: 1, stderr: 'config: bad' }
  expect(await call()).toMatchObject({ result: 'specs-index exited 1: config: bad', isError: true })
  out = { stdout: '' }
  expect(await call()).toMatchObject({ result: 'specs-index gave no answer.', isError: true })
})

test('a long result arrives whole and is still JSON', async ($, on) => {
  const long = JSON.stringify({ requirements_without_design: Array.from({ length: 1000 }, (_, i) => ({ key: `BRD-${i}`, title: `Rule ${i}`, path: 'docs/brd.md' })) }, null, 2)
  expect(long.length > 60_000).toBe(true)
  world(on, () => ({ stdout: text(long) }))
  await $.session.start(START)
  for (const name of Object.keys(SPECS)) {
    const out = (await $.tool.call({ tool: `mcp__specs-index__${name}`, ...(args[name] ?? {}) })) as { result?: string }
    expect(out.result).toBe(long)
    expect(JSON.parse(out.result!).requirements_without_design.length).toBe(1000)
  }
})

test('without the launcher the binary on PATH runs', async ($, on) => {
  const seen = world(on, (argv) => (argv[0] === 'sh' ? { exitCode: 127 } : { stdout: text('ok') }))
  await $.session.start(START)
  await $.tool.call({ tool: 'mcp__specs-index__status' })
  expect(seen.ran[1]!.argv).toEqual(['specs-index', 'mcp'])
})

for (const [state, on_] of [['indexed', true], ['will_index', true], ['none', false]] as const) {
  test(`the guidance and the search hint act only where the probe says there is an index: ${state}`, async ($, on) => {
    const seen = world(on, () => ({ stdout: JSON.stringify({ state }) }))
    await $.session.start(START)
    const r = await $.prompt.compose(COMPOSE)
    expect(r.sections.filter((s) => s.id === GUIDANCE_ID)).toEqual(on_ ? [{ id: GUIDANCE_ID, text: GUIDANCE_TEXT, scope: 'session' }] : [])
    expect((await $.prompt.compose({ ...COMPOSE, traits: ['bare'] })).sections.some((s) => s.id === GUIDANCE_ID)).toBe(false)
    const hit = (await $.tool.call({ tool: 'Grep', pattern: 'parseToken' })) as { result?: unknown; context?: string[] }
    expect(hit.result).toBe('found')
    expect((hit.context ?? []).some((c) => c.includes('mcp__specs-index__search'))).toBe(on_)
    expect(((await $.tool.call({ tool: 'Grep', pattern: 'parseToken', agentId: 'a1' })) as { context?: string[] }).context).toBe(undefined)
    expect(seen.ran.map((x) => x.argv.slice(4))).toEqual([['index', '--hook', '--probe']])
  })
}

test('hints stop at the cap', async ($, on) => {
  world(on, () => ({ stdout: '{"state":"indexed"}' }))
  await $.session.start(START)
  let hints = 0
  for (let i = 0; i < 5; i++) hints += ((await $.tool.call({ tool: 'Bash', command: 'grep -rn parseToken src' })) as { context?: string[] }).context?.length ?? 0
  expect(hints).toBe(3)
})

test('what counts as a lookup, and what the probe text means', () => {
  expect(grepName('parseToken')).toBe('parseToken')
  expect(grepName('BRD-001')).toBe(undefined)
  expect(bashSearch('cd x && rg -n parseToken')).toEqual({ kind: 'grep', name: 'parseToken' })
  expect(probeIndexed('not json')).toBe(false)
})

test('/specs runs the command line of the binary', async ($, on) => {
  const seen = world(on, () => ({ stdout: 'out' }))
  await $.session.start(START)
  for (const a of ['', 'status', 'index', 'show BRD-001', 'log in']) await $.command.run({ command: 'specs', args: a })
  expect(seen.ran.map((r) => r.argv.slice(4))).toEqual([['status'], ['status'], ['index'], ['show', '--', 'BRD-001'], ['search', '--', 'log in']])
})
