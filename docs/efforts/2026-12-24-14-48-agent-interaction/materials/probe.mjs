// Disposable design experiment. Run from the Rhizome repo with Node 22+ and a local CLI build.
// Prints JSON and never selects a live vault. Search is off. The only mutation under test moves a synthetic note in this temporary folder.
import assert from 'node:assert/strict'
import { follow as followGraph } from './follow.mjs'
import { execFileSync, spawnSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'

assert(process.argv[2], 'Pass the path to a Rhizome CLI build')
const cli = resolve(process.argv[2])
const source = readFileSync('tests/integration/agent_code_progressive/skill_inquiry_test.go', 'utf8')
const fixture = source.split('func TestInstalledKBInquiryTracesEvidence(')[1].split('run("index")')[0]
let dir
function inFixture(trial) {
  dir = mkdtempSync(join(tmpdir(), 'rhizome-agent-probe-'))
  try {
    return trial()
  } finally {
    run(['stop'])
    rmSync(dir, { recursive: true, force: true })
  }
}
function run(args, input) {
  return execFileSync(cli, args, {
    cwd: dir,
    input,
    encoding: 'utf8',
    maxBuffer: 4 << 20,
    env: { ...process.env, RZM_SKIP_REPO_DELEGATE: '1' },
    stdio: ['pipe', 'pipe', 'pipe'],
  })
}
const read = (path) => readFileSync(join(dir, path), 'utf8')
function write(path, body) {
  assert(/^(model|assertions|sources|docs\/efforts)\/[\w./-]+$/.test(path) && !path.includes('..'))
  mkdirSync(dirname(join(dir, path)), { recursive: true })
  writeFileSync(join(dir, path), body)
}
function execute(script, args = null) {
  const e = JSON.parse(run(['agent', 'code', 'execute', '--inline', '--input', JSON.stringify(args)], script))
  assert.equal(e.ok, true, JSON.stringify(e.error))
  return e
}
// Agentic Engineering installation, no KB. Bind the second call to a row from the first.
// Keep this incomplete effort deliberate. Its valid section and errors must both survive.
function effortTrial() {
  run(['init', '--workflow', 'agentic-engineering', '--agents', 'shared', '--search', 'off', '--json'])
  run(['init', '--check', '--json'])
  write(
    'docs/efforts/2026-10-02-12-15-upgrade.md',
    `---
type: EffortNote
id: "EFF-2026-10-02-12-15"
name: "Upgrade the backlog"
created-at: "2026-10-02T16:15:00Z"
status: active
summary: "Pause until the team reviews open issues."
---

# Upgrade the backlog

## Execution Notes

The rollout is blocked pending QA sign-off.
`,
  )
  run(['index'])
  async function discover(rzm, methods) {
    const list = await rzm.queryRecipe({ op: 'list' })
    if (!list.ok) throw Error('recipe catalog unavailable')
    // Exact phrase search is sufficient for this demonstration. No new registry.
    const select = (words) => list.payload.recipes.find((x) => x.name.toLowerCase().includes(words))
    const open = select('open efforts')
    const detail = select('effort execution context')
    if (open.input.mode !== 'none' || detail.input.primaryInput !== 'path') throw Error('recipe changed')
    const first = { op: 'query_recipe', input: { op: 'run', id: open.id } }
    const call = (form) => rzm[methods[form.op]](form.input)
    const inventory = await call(first)
    if (!inventory.ok) throw Error('inventory failed')
    const { data, extensions } = inventory.payload.result
    if (extensions.typedRoots.effort.status !== 'complete' || data.effort.length !== 1) {
      throw Error('unexpected scope')
    }
    const row = data.effort[0]
    const next = {
      op: 'query_recipe',
      input: { op: 'run', id: detail.id, inputs: { [detail.input.primaryInput]: row.path } },
    }
    const result = await call(next)
    const { data: partial, errors } = result.payload.result
    return {
      first,
      next,
      ok: result.ok,
      ref: partial.note.ref.ref,
      execution: partial.note.executionNotes.content,
      errors,
    }
  }
  const methods = Object.fromEntries(
    JSON.parse(run(['agent', 'code', 'surface'])).operations.map((o) => [o.name, o.method]),
  )
  const evidence = execute('return await (' + discover.toString() + ')(rzm,input)', methods).result
  assert.equal(evidence.ok, false)
  assert.equal(evidence.execution, 'The rollout is blocked pending QA sign-off.')
  assert.equal(evidence.ref, evidence.next.input.inputs.path)
  assert.deepEqual(evidence.errors.map((e) => e.path[1]).sort(), ['plan', 'scope', 'statusSection'])
  return evidence
}

function installRecords() {
  for (const [, file, literal] of fixture.matchAll(/write\("([^"]+)", ("[^\n]*?"|`[^`]*`)\)/g)) {
    write(file, literal.startsWith('`') ? literal.slice(1, -1) : JSON.parse(literal))
  }
}
const follow = 'return await (' + followGraph.toString() + ')(rzm, input)'
const baseInput = { id: 'F06' }
const partial = inFixture(effortTrial)
const deeper = inFixture(() => {
  run(['init', '--workflow', 'none', '--addons', 'kb', '--agents', 'shared', '--search', 'off', '--json'])
  installRecords()
  write(
    'model/intake.yaml',
    read('model/intake.yaml').replace(
      'checks:',
      `  - {id: correction2, predicate: supersedes, subjects: [wrong-recipient], objects: [late]}
  - {id: wrong-recipient, status: active, headline: Alert went to the wrong team, provenance: {source: routing, locator: L2}}
checks:`,
    ),
  )
  write('sources/routing.md', '---\nid: src-4\npath: sources/_raw/routing.txt\n---\nDelivery log\n')
  write('sources/_raw/routing.txt', 'Review\nThe late alert went to Support. Finance never received it.\n')
  run(['index'])
  const installed = execute(read('.rhizome/modules/kb/scripts/reads/trace.js'), baseInput).result
  const extended = execute(follow, baseInput).result
  assert.equal(extended.frontier.total, 1)
  assert.equal(extended.frontier.groups[0].values[0][0], 'supersedes')
  assert.equal(extended.additional[0].at, 'sources/_raw/routing.txt:2')
  assert.equal(extended.additional[0].text, 'The late alert went to Support. Finance never received it.')
  return {
    installedStanding: installed.responses.find((c) => c.kbId === 'late')?.standing,
    installedPassages: installed.passages.map((r) => r.at),
    extended,
  }
})
inFixture(() => {
  run(['init', '--workflow', 'none', '--addons', 'kb', '--agents', 'shared', '--search', 'off', '--json'])
  run(['init', '--check', '--json'])
  installRecords()
  const notes = {
    'sources/decision.md': '# Decision\n\n## Intake\n\nCheck Finance.\n',
    'sources/links.md': '[[sources/decision#Intake]]\n',
  }
  for (const [file, body] of Object.entries(notes)) write(file, body)
  run(['index'])

  const surface = run(['agent', 'surface'])
  const code = run(['agent', 'code', 'surface'])
  const files = run(['agent', 'code', 'describe', '--operation', 'files'])
  const schema = run(['agent', 'ontology-query-schema'])
  const fragment = run(['agent', 'ontology-query-schema', '--type', 'KbItem'])
  const { name, example, effects, interpretation } = JSON.parse(files).operations[0]
  const exampleOnly = { op: name, example, effects, interpretation }
  const sizes = Object.fromEntries(
    Object.entries({ surface, code, files, schema, fragment, exampleOnly: JSON.stringify(exampleOnly) }).map((
      [k, v],
    ) => [k, Buffer.byteLength(v)]),
  )

  // Compare the domain ID, an address, an exact hit, and a true empty read.
  const query = (q, variables = {}) =>
    execute('return await rzm.ontologyQuery(input)', { query: q, variables }).result
  // Derive a callable lookup from this installation. The choice of KbItem and the
  // mapping from an authored YAML id to a business key are KB-specific in this probe.
  const type =
    query('{ontology{type(name:"KbItem"){fields{name sourcePath capability{indexedFilterOps}}}}}').payload.data
      .ontology.type
  const idField = type.fields.find((f) => f.sourcePath === 'id' && f.capability.indexedFilterOps.includes('eq'))
  assert.equal(idField.name, 'kbId')
  const root = JSON.parse(fragment).roots[0].name
  const form = {
    op: 'ontology_query',
    input: {
      query: 'query($key:String!){pick:' + root + '(filters:[{field:"' + idField.name +
        '",op:eq,value:$key}],first:2){kbId name ref{ref}}}',
      variables: { key: 'F06' },
    },
  }
  const method = JSON.parse(code).operations.find((o) => o.name === form.op).method
  const pick = execute('return await rzm[input.method](input.args)', { method, args: form.input }).result
  assert(pick.ok && pick.payload.extensions.typedRoots.pick.status === 'complete')
  const key = 'filters:[{field:"kbId",value:"F06"}]'
  const exact = 'exact:kbItem(' + key + ',first:2){kbId name ref{ref}}'
  const semantic = 'topic:kbItem(semantic:["intake alerts"],first:2){kbId name}'
  const miss = query('{node(ref:"F06"){title}}')
  assert.equal(miss.payload.data.node, null)
  const mixed = query('{' + exact + ' ' + semantic + '}')
  assert(!mixed.ok && !mixed.payload?.data?.exact)
  const resolved = query('{' + exact + '}').payload
  const ref = resolved.data.exact[0].ref.ref
  assert.equal(pick.payload.data.pick[0].ref.ref, ref)
  assert.equal(
    query('query($ref:String!){node(ref:$ref){...on KbItem{kbId}}}', { ref }).payload.data.node.kbId,
    'F06',
  )
  const oneHop = query(
    '{kbItem(' + key +
      ',first:2){kbId neighborhood(direction:INBOUND,first:4){truncated nodes{...on KbClaim{kbId status headline}}}}}',
  ).payload.data.kbItem[0]
  assert.equal(oneHop.neighborhood.truncated, false)
  assert.deepEqual(oneHop.neighborhood.nodes.map((n) => n.status), ['superseded'])

  // A known ID can go straight to the installed reader. Discovery must be skippable.
  const traceSource = read('.rhizome/modules/kb/scripts/reads/trace.js')
  const trace = execute(traceSource, { id: 'F06' }).result
  assert.equal(trace.focus.kbId, 'F06')
  assert.deepEqual(trace.passages.map((p) => p.text).sort(), [
    'The alert arrived late.',
    'We received no alert.',
  ])
  assert(trace.incoming.some((i) => i.predicate === 'supersedes' && i.subjectIds.includes('late')))
  assert(trace.checks.some((c) => c.kbId === 'verify-alert' && c.evalStatus === 'pending'))
  assert(trace.gaps.some((g) => g.unresolved.includes('ghost')))
  assert(execute(traceSource, { id: 'no-such-id' }).result.gap)

  const routed = execute(follow, baseInput).result
  assert.deepEqual(routed.fixed, deeper.extended.fixed)
  assert.equal(routed.frontier.total, 0)
  assert.deepEqual(routed.fixed.checks, [['check-report', 'pending'], ['verify-alert', 'pending']])
  assert.deepEqual(routed.fixed.unresolved, ['ghost'])
  for (const row of [routed, deeper.extended]) {
    assert.deepEqual(row.seen.slice(0, 2), ['start frontier', 'start passages'])
    assert.deepEqual(row.words.map((w) => w.text).sort(), trace.passages.map((p) => p.text).sort())
  }
  // Record current filter behavior for co-located records. Do not require a future bug fix to regress.
  const joins = {}
  for (const row of query('{kbItem(first:4){kbId ref{ref}}}').payload.data.kbItem) {
    const args = { key: row.kbId, ref: row.ref.ref }
    const q = query(
      `query($ref:String!,$key:String!){
      link:kbClaim(filters:[{field:"subjects",value:$ref}]){kbId}
      authored:kbClaim(filters:[{field:"subjectIds",value:$key}]){kbId}
      node(ref:$ref){neighborhood(direction:INBOUND,relation:"subjects",first:12){truncated nodes{...on KbClaim{kbId}}}}
    }`,
      args,
    )
    assert(q.ok && !q.payload.data.node.neighborhood.truncated)
    const { node, link, authored } = q.payload.data
    const ids = (arr) => arr.map((r) => r.kbId).filter(Boolean).sort()
    joins[row.kbId] = { link: ids(link), authored: ids(authored), inbound: ids(node.neighborhood.nodes) }
    assert.deepEqual(ids(authored), ids(node.neighborhood.nodes))
  }
  assert.deepEqual(joins.F06.inbound, ['gap-7'])
  assert.deepEqual(joins.F07.inbound, ['unrelated'])

  const bad = '{kbItem(first:1){kbID name}}'
  const masked = execute('return (await rzm.ontologyQuery(input)).payload?.data ?? []', { query: bad })
  assert.deepEqual(masked.result, [])
  // Prototype a second output channel. Capture facts before the script reduces the data.
  // This adapter covers these cases only. Production needs per-operation, policy-aware summaries.
  async function replay(rzm, input) {
    const evidence = []
    async function compact(label, method, args, project) {
      const step = { label }
      evidence.push(step)
      let o
      try {
        o = await rzm[method](args)
      } catch (e) {
        step.failure = e.message
        return null
      }
      const p = o.payload
      if (!o.ok || p?.errors?.length) {
        step.failure = p?.errors ?? o.diagnostic ?? o.stderr
        return null
      }
      if (p?.status === 'refused') {
        step.refused = true
        return null
      }
      if (p?.extensions?.typedRoots) step.roots = p.extensions.typedRoots
      if (method === 'files') {
        // Only explicit, distinct, vault-relative paths. Never diff glob patterns or expose hidden names.
        step.unreturned = args.inputs.filter((path) => !p.files.some((f) => f.path === path))
        step.clipped = p.files.filter((f) => f.contentTruncated || f.contentOmittedReason).map((f) => f.path)
      }
      return project(p)
    }
    const rows = (label, query) => compact(label, 'ontologyQuery', { query }, (p) => p.data)
    const results = await Promise.all([
      rows('typo', input.bad),
      rows('exact', '{' + input.exact + '}'),
      rows('optional', '{' + input.semantic + '}'),
      rows('empty', '{exact:kbItem(first:2,filters:[{field:"kbId",value:"F99"}]){kbId}}'),
      rows('first', '{steps:kbItem(first:1){kbId name}}'),
      compact('typo in files', 'files', { input: ['sources/interview.md'] }, (p) => p.count),
      compact('two paths', 'files', {
        inputs: ['sources/interview.md', 'sources/absent.md'],
        includeContent: true,
      }, (p) => p.count),
      compact(
        'module',
        'actionRun',
        { id: 'kb/read-evidence', input: { path: 'sources/_raw/interview.txt' } },
        (p) => p.status,
      ),
    ])
    const cursor = evidence.find((e) => e.label === 'first').roots.steps.nextOffset
    const second = await rows('second', '{steps:kbItem(first:1,offset:' + cursor + '){kbId name}}')
    return { results, second, evidence }
  }
  const trial = execute('return await (' + replay.toString() + ')(rzm,input)', { exact, semantic, bad }).result
  const event = (name) => trial.evidence.find((e) => e.label === name)
  assert(event('typo').failure.errors[0].message.includes('kbId'))
  assert.equal(trial.results[1].exact[0].kbId, 'F06')
  assert.match(event('optional').failure.error, /embeddings not enabled/)
  assert.deepEqual(trial.results[3].exact, [])
  assert.equal(event('empty').roots.exact.status, 'complete')
  assert.equal(event('first').roots.steps.status, 'capped')
  assert.equal(event('second').roots.steps.status, 'complete')
  assert.deepEqual([...trial.results[4].steps, ...trial.second.steps].map((s) => s.kbId).sort(), ['F06', 'F07'])
  assert.match(event('typo in files').failure, /inputs/)
  assert.deepEqual(event('two paths').unreturned, ['sources/absent.md'])
  assert(event('module').refused)

  const rename = { path: 'sources/decision.md', oldHeading: 'Intake', newHeading: 'Alerts' }
  const plan = execute('return await rzm.noteRenameHeading(input)', rename).result.payload
  assert.equal(plan.applied, false)
  assert.equal(plan.matchedReferences, 1)
  for (const [file, body] of Object.entries(notes)) assert.equal(read(file), body)
  // Force a script failure AFTER the host call, then inspect the actual postcondition.
  function failure(flags, script) {
    const p = spawnSync(cli, ['agent', 'code', 'execute', ...flags], {
      cwd: dir,
      input: script,
      encoding: 'utf8',
      env: { ...process.env, RZM_SKIP_REPO_DELEGATE: '1' },
    })
    assert.equal(p.status, 1, p.stderr)
    const e = JSON.parse(p.stdout)
    assert.equal(e.error.code, 'script_failed')
    return e.error
  }
  const sid = JSON.parse(run(['agent', 'start', '--intent', 'inspect a synthetic decision'])).sessionId
  assert(sid)
  const fileCall = 'await rzm.files({inputs:["sources/decision.md"],includeContent:true})'
  const afterRead = failure(
    ['--session-id', sid],
    'const r=' + fileCall +
      '; if (!r.ok || !r.payload.files[0].content.includes("Finance")) return r; throw Error("after read")',
  )
  const retry = JSON.parse(run(['agent', 'code', 'execute', '--session-id', sid], 'return ' + fileCall))
  const omitted = retry.result.payload.files[0].contentOmittedReason
  assert.equal(omitted, 'deduped')
  const reread = JSON.parse(
    run(
      ['agent', 'code', 'execute', '--session-id', sid],
      'return ' + fileCall.replace('true', 'true,dedupe:false'),
    ),
  )
  assert.equal(reread.result.payload.files[0].content, notes[rename.path])
  const afterWrite = failure(
    ['--read-write'],
    'const m=await rzm.noteMove({source:"sources/decision.md",target:"sources/renamed.md",updateBacklinks:true}); if(!m.ok) return m; throw Error("after move")',
  )
  assert.equal(read('sources/renamed.md'), notes[rename.path])
  assert.throws(() => read(rename.path), { code: 'ENOENT' })
  const inbound = read('sources/links.md').trim()
  assert.equal(inbound, '[[sources/renamed#Intake]]')
  console.log(
    JSON.stringify(
      {
        build: run(['version']).trim(),
        commands: JSON.parse(surface).commands.length,
        methods: JSON.parse(code).operations.length,
        sizes,
        exampleOnly,
        miss: miss.payload,
        mixed: mixed.diagnostic,
        oneHop,
        joins,
        routed,
        deeper,
        trace: { passages: trace.passages, checks: trace.checks, gaps: trace.gaps },
        masked,
        trial,
        partial,
        plan,
        form,
        afterRead,
        omitted,
        afterWrite,
        inbound,
      },
      null,
      2,
    ),
  )
})
