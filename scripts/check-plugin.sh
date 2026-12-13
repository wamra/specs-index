#!/usr/bin/env bash
# Gate for a staged plugin tree: CI runs it before publishing, so a bad build never replaces the
# good plugin branch. Usage: scripts/check-plugin.sh OUT [EXPECTED_VERSION_TEXT [TAG]]
set -euo pipefail
OUT="${1:?usage: check-plugin.sh OUT [EXPECTED_VERSION_TEXT]}"; WANT="${2:-}"; TAG="${3:-}"
fail() { echo "check-plugin: $*" >&2; exit 1; }
for t in darwin-amd64 darwin-arm64 linux-amd64 linux-arm64 windows-amd64.exe windows-arm64.exe; do
  f="$OUT/bin/specs-index-$t"; [ -f "$f" ] || fail "missing $f"
  [ "$(wc -c < "$f")" -gt 5000000 ] || fail "$f is smaller than 5 MB"
done
[ -f "$OUT/bin/specs-index" ] || fail "missing the launcher"
[ -z "$(find "$OUT/bin" -type f ! -perm -u+x)" ] || fail "a file in bin/ is not executable"
for a in link-auditor gherkin-author; do [ -s "$OUT/agents/$a.md" ] || fail "missing agents/$a.md"; done
[ ! -e "$OUT/.mcp.json" ] || fail ".mcp.json must not be shipped: the hooks module registers the tools"
for f in hooks.json register.ts; do [ -s "$OUT/hooks/$f" ] || fail "missing hooks/$f"; done
[ -z "$(find "$OUT" -name '*.test.ts')" ] || fail "test files must not be shipped"
! grep -rq "mcp__plugin_specs-index" "$OUT/agents" "$OUT/skills" "$OUT/hooks" || fail "the old tool names (mcp__plugin_specs-index...) are still named"
[ ! -e "$OUT/plugins" ] || fail "nested plugins/ must not be shipped"
[ -z "$(find "$OUT" -name plugin.json -not -path "$OUT/.claude-plugin/plugin.json")" ] || fail "more than one plugin.json: the tree must hold one plugin"
[ ! -e "$OUT/.claude-plugin/marketplace.json" ] || fail "the plugin tree must not hold marketplace.json"
for c in add index search trace coverage status specs-search linking-code-to-requirements writing-gherkin-scenarios; do
  [ -s "$OUT/skills/$c/SKILL.md" ] || fail "missing skills/$c/SKILL.md"
done
for f in LICENSE README.md THIRD_PARTY_LICENSES.txt; do
  [ -s "$OUT/$f" ] || fail "missing or empty $f"
done
grep -q "MIT License" "$OUT/LICENSE" || fail "LICENSE is not the MIT license text"
grep -q "Apache-2.0" "$OUT/THIRD_PARTY_LICENSES.txt" || fail "THIRD_PARTY_LICENSES.txt lists no Apache-2.0 modules"
! grep -q "UNKNOWN: no license file" "$OUT/THIRD_PARTY_LICENSES.txt" || fail "THIRD_PARTY_LICENSES.txt has a module without a license"
stray="$(find "$OUT" -name '*.md' ! -name README.md ! -name SKILL.md ! -path "$OUT/agents/*")"
[ -z "$stray" ] || fail "markdown files that do not belong in the plugin: $stray"
[ "$(du -sk "$OUT" | cut -f1)" -lt 120000 ] || fail "tree is larger than 120 MB"
# With no bundled binary the launcher must exit 127 with a clear message, not loop or hang.
iso="$(mktemp -d)"; cp "$OUT/bin/specs-index" "$iso/"; code=0
msg="$(PATH="$iso:/usr/bin:/bin" "$iso/specs-index" version 2>&1 >/dev/null)" || code=$?
rm -rf "$iso"
[ "$code" = 127 ] || fail "launcher without a binary exited $code, not 127"
case "$msg" in *"no bundled binary"*) ;; *) fail "launcher without a binary printed no clear message: $msg" ;; esac
got="$("$OUT/bin/specs-index" version)" || fail "launcher could not run the bundled binary"
[ -z "$WANT" ] || case "$got" in *"$WANT"*) ;; *) fail "version '$got' does not contain '$WANT'" ;; esac
proj="$(mktemp -d)"
# Settings come from the config file only, so the check runs under its own home.
mkdir -p "$proj/h/.config/specs-index"
echo '{"provider":{"embed":"none"},"refine":{"provider":"off"}}' > "$proj/h/.config/specs-index/config.json"
HOME="$proj/h" USERPROFILE="$proj/h" CLAUDE_PROJECT_DIR="$proj" TAG="$TAG" node - "$OUT" <<'JS' || { rm -rf "$proj"; fail "manifest or tool-name check failed"; }
const fs = require('fs'), path = require('path'), { spawnSync } = require('child_process')
const out = process.argv[2]
const read = (p) => JSON.parse(fs.readFileSync(path.join(out, p), 'utf8'))
const plugin = read('.claude-plugin/plugin.json')
const tag = process.env.TAG || ''
if (tag) {
  const m = /^v(\d+\.\d+\.\d+)$/.exec(tag)
  if (!m) throw new Error(`tag ${tag} is not vX.Y.Z`)
  if (plugin.version !== m[1]) throw new Error(`plugin.json version is ${JSON.stringify(plugin.version)}, want ${m[1]}`)
} else if ('version' in plugin) throw new Error('plugin.json pins a version without a tag')
if (plugin.name !== 'specs-index') throw new Error(`plugin name is ${plugin.name}, not specs-index`)
const options = plugin.userConfig || {}
for (const k of ['binary', 'guidance', 'nudge', 'nudge_cap']) if (!options[k]) throw new Error(`plugin.json has no userConfig ${k} option`)
const mod = fs.readFileSync(path.join(out, 'hooks/register.ts'), 'utf8')
if (!mod.includes("'prompt.compose'")) throw new Error('the module adds no guidance (prompt.compose)')
if (!mod.includes("'index', '--hook', '--probe'")) throw new Error('the module does not probe for an index')
const desc = plugin.description || ''
if (/on PATH/i.test(desc) || !/bundled/i.test(desc)) throw new Error('plugin.json description must say the binaries are bundled and must not ask for one on PATH')
// hooks: session start and file edits start an automatic run, in the background, through the bundled launcher.
const hp = path.join(out, 'hooks/hooks.json')
if (!fs.existsSync(hp)) throw new Error('hooks/hooks.json is missing')
{
  const h = JSON.parse(fs.readFileSync(hp, 'utf8'))
  if (JSON.stringify(h.modules) !== '["./register.ts"]') throw new Error('hooks.json must name the module ./register.ts')
  const cmds = Object.values(h.hooks || {}).flat().flatMap((g) => g.hooks.filter((x) => x.type === 'command').map((x) => x.command))
  for (const ev of ['SessionStart', 'PostToolUse']) if (!(h.hooks || {})[ev]) throw new Error(`hooks.json has no ${ev} hook`)
  const extra = Object.keys(h.hooks || {}).filter((e) => e !== 'SessionStart' && e !== 'PostToolUse')
  if (extra.length) throw new Error(`hooks.json hooks unexpected events: ${extra}`)
  for (const x of Object.values(h.hooks).flat().flatMap((g) => g.hooks)) {
    if (x.type !== 'command' || x.async !== true) throw new Error('every hook must be an async command hook, so that it never delays the session')
    if (!x.command.includes(' index --hook --stdin-hook ')) throw new Error(`hook command does not run index --hook --stdin-hook: ${x.command}`)
  }
  for (const c of cmds) if (!c.includes('"${CLAUDE_PLUGIN_ROOT}/bin/specs-index"') || !c.endsWith('|| true')) throw new Error(`hook command is not the quoted bundled launcher ending in "|| true": ${c}`)
}
// Tool names in the skills must match what the bundled server lists.
const input = [
  { jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'check-plugin', version: '0' } } },
  { jsonrpc: '2.0', method: 'notifications/initialized' },
  { jsonrpc: '2.0', id: 2, method: 'tools/list', params: {} },
].map((m) => JSON.stringify(m)).join('\n') + '\n'
const r = spawnSync('sh', [path.join(out, 'bin/specs-index'), 'mcp'], { input, encoding: 'utf8', timeout: 60000 })
const answers = r.stdout.split('\n').filter(Boolean).map((l) => JSON.parse(l))
const list = answers.find((m) => m.id === 2)
const tools = ((list && list.result && list.result.tools) || []).map((t) => t.name)
if (tools.length === 0) throw new Error('the bundled server listed no tools')
// The module registers what the bundled server lists: its generated block holds JSON after each "=".
const instr = /^const INSTRUCTIONS: string = (.*)$/m.exec(mod)
if (!instr || JSON.parse(instr[1]) !== answers.find((m) => m.id === 1).result.instructions) throw new Error('the instructions in hooks/register.ts differ from the bundled server')
const mark = "'name'>> = "
const specs = JSON.parse(mod.slice(mod.indexOf(mark) + mark.length, mod.indexOf('// END generated')))
const canon = (v) => JSON.stringify(v, (_, x) => (x && typeof x === 'object' && !Array.isArray(x) ? Object.fromEntries(Object.entries(x).sort()) : x))
const view = (t) => canon([t.description, t.inputSchema])
if (canon(Object.keys(specs).sort()) !== canon([...tools].sort())) throw new Error('hooks/register.ts does not hold the tools of the bundled server')
for (const t of list.result.tools) if (view(specs[t.name]) !== view(t)) throw new Error(`hooks/register.ts differs from the bundled server for ${t.name}`)
for (const t of tools) if (!mod.includes(`'mcp__specs-index__${t}'`)) throw new Error(`the module does not answer mcp__specs-index__${t}`)
// The probe: a project without an index and without documents gets none.
const bare = fs.mkdtempSync(path.join(process.env.CLAUDE_PROJECT_DIR, 'bare-'))
const probe = spawnSync('sh', [path.join(out, 'bin/specs-index'), 'index', '--hook', '--probe', bare], { encoding: 'utf8', timeout: 60000 })
if (probe.status !== 0 || JSON.parse(probe.stdout).state !== 'none') throw new Error(`index --hook --probe: ${probe.status} ${probe.stdout} ${probe.stderr}`)
const texts = [...fs.readdirSync(path.join(out, 'agents')).map((f) => `agents/${f}`), ...fs.readdirSync(path.join(out, 'skills')).map((d) => `skills/${d}/SKILL.md`)]
for (const f of texts) {
  for (const m of fs.readFileSync(path.join(out, f), 'utf8').matchAll(/mcp__specs-index__([a-z_]+)/g)) {
    if (!tools.includes(m[1])) throw new Error(`${f} names ${m[0]}, which is not a tool`)
  }
}
const skillText = (n) => fs.readFileSync(path.join(out, 'skills', n, 'SKILL.md'), 'utf8')
const main = skillText('specs-search')
for (const t of tools) if (!main.includes('`' + t + '`')) throw new Error(`skills/specs-search does not mention tool ${t}`)
for (const d of fs.readdirSync(path.join(out, 'skills'))) {
  for (const m of skillText(d).matchAll(/specs-index tool `([a-z_]+)`/g)) if (!tools.includes(m[1])) throw new Error(`skills/${d} names tool ${m[1]}, which the server does not list`)
}
const listed = main.match(/available as tools \(([^)]*)\)/)
if (!listed) throw new Error('skills/specs-search has no list of tools')
for (const m of listed[1].matchAll(/`([a-z_]+)`/g)) if (!tools.includes(m[1])) throw new Error(`skills/specs-search lists ${m[1]}, which the server does not list`)
JS
# The hook command must build the index from an edit event, print nothing and exit 0.
repo="$proj/repo"; mkdir -p "$repo/docs"
git -C "$repo" init -q 2>/dev/null || mkdir -p "$repo/.git"
printf '# BRD\n\n## BRD-001 Login\n\nUsers log in.\n' > "$repo/docs/brd.md"
cmd="$(node -e 'process.stdout.write(require(process.argv[1]).hooks.PostToolUse[0].hooks[0].command)' "$OUT/hooks/hooks.json")"
hout="$(printf '{"hook_event_name":"PostToolUse","cwd":"%s","tool_name":"Write","tool_input":{"file_path":"%s/docs/brd.md"}}' "$repo" "$repo" |
  HOME="$proj/h" USERPROFILE="$proj/h" CLAUDE_PROJECT_DIR="$repo" CLAUDE_PLUGIN_ROOT="$OUT" sh -c "$cmd")" || { rm -rf "$proj"; fail "the hook command failed"; }
[ -z "$hout" ] || { rm -rf "$proj"; fail "the hook command printed on stdout: $hout"; }
[ -f "$repo/.index/specs.db" ] || { rm -rf "$proj"; fail "the hook command built no index"; }
# The hook starts a detached worker for the follow-up steps: wait for its report.
i=0; while [ ! -f "$repo/.index/specs.db.work.json" ] && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i + 1)); done
[ -f "$repo/.index/specs.db.work.json" ] || { rm -rf "$proj"; fail "the detached worker left no report"; }
sleep 0.3 # let the worker release its lock before the directory goes
rm -rf "$proj"
echo "check-plugin: ok ($got)"
