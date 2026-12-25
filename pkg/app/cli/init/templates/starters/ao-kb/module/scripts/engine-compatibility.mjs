// Read-only action: stdin {prepare?}, stdout one JSON report, exit 0 whenever a report is printed.
// It rehearses the selected scope with the pinned AO engine in a temporary copy: model export, render,
// combined schema, index, and typed-query verification. The KB, its index, and its bindings are never
// written; only `prepare` lets uv download the exact pinned package into its own cache.
import {copyFile, lstat, mkdir, mkdtemp, readdir, realpath, rm, writeFile} from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {adapter, readJSON, run, validateSDL} from '../bindings/runtime.mjs';
import {resolveEngine} from '../bindings/engine.mjs';
import {knowledge, siteInventory, notApplicable, MODEL_SCHEMA} from '../bindings/knowledge.mjs';
import {render, sourceType} from '../bindings/render.mjs';
import {verifyIndex, verifyKnowledgeIndex} from '../bindings/verify-index.mjs';

const BINDINGS = path.join(path.dirname(path.dirname(fileURLToPath(import.meta.url))), 'bindings');
const SELECTION = '.rhizome/modules/ao-kb/bindings/selection.json';
const MAX_FILES = 20000;
const MAX_BYTES = 512 * 1024 * 1024;
const PAGE = 500;
// The action runner stops actions at five minutes; the index gets what is left after a reserve for verification.
const BUDGET = 270000;
const RESERVE = 45000;
// What the compiler and the index read: KB inputs and every installed ontology. Raw evidence is never read.
const SCOPE = ['.rhizome/ontology', '.rhizome/source-ownership.yml', '.kb/config', '.kb/curation', 'assertions', 'sources', 'concepts', 'artifacts', 'products', 'MOCs', '_moc.md', '_improvements'];
const DEPENDENCY = new Set(['ao_dependency_missing', 'ao_dependency_unavailable', 'ao_python_dependency']);
const NEXT = {
  prepare: 'Rerun with prepare to let uv fetch the exact pinned engine into its cache.',
  'dependency-missing': 'Install the reported dependency, then rerun this check.',
  incompatible: 'Update Rhizome to a release whose AO KB starter supports this engine, or repair the input named above, then rerun this check.',
  failed: 'Fix the reported setup problem, then rerun this check.',
};

/** Copies the effective inputs within the scope bounds. A link would make the copy differ from what the KB reads, so it fails closed. */
async function copyScope(root, target) {
  const totals = {files: 0, bytes: 0};
  function requireInside(file, name) {
    const relative = path.relative(root, file);
    if (relative === '..' || relative.startsWith(`..${path.sep}`) || path.isAbsolute(relative)) throw new Error(`ao_input_escape: ${name}`);
  }
  async function copy(rel, recursive = true) {
    const source = path.resolve(root, rel);
    requireInside(source, rel);
    let stat;
    try { stat = await lstat(source); } catch (error) { if (error.code === 'ENOENT') return; throw error; }
    if (stat.isSymbolicLink()) throw new Error(`ao_compat_link_unsupported: ${rel} is a symbolic link; the check copies real files only, so replace it with the file or folder it names`);
    requireInside(await realpath(source), rel);
    if (stat.isDirectory()) {
      if (!recursive || /(^|\/)_raw$/.test(rel)) return;
      for (const name of (await readdir(source)).sort()) await copy(`${rel}/${name}`);
    } else if (stat.isFile()) {
      if (++totals.files > MAX_FILES || (totals.bytes += stat.size) > MAX_BYTES) throw new Error(`ao_compat_scope_exceeded: the check copies at most ${MAX_FILES} files and ${MAX_BYTES / 1048576} MiB of KB inputs`);
      await mkdir(path.dirname(path.join(target, rel)), {recursive: true});
      await copyFile(source, path.join(target, rel));
    }
  }
  let modules = [];
  try { modules = (await readdir(path.join(root, '.rhizome/modules'))).sort(); } catch (error) { if (error.code !== 'ENOENT') throw error; }
  for (const rel of [...SCOPE, ...modules.map(name => `.rhizome/modules/${name}/ontology`)]) await copy(rel);
  return {totals, copy};
}

/** Every indexed record of the rendered model types, with its outbound edges. */
async function indexedRecords(query, types) {
  const nodes = [];
  let pending = types.map((type, index) => ({type, alias: `t${index}`, offset: 0}));
  while (pending.length) {
    const response = await query(`{${pending.map(p => `${p.alias}: ${p.type[0].toLowerCase() + p.type.slice(1)}(first: ${PAGE}, offset: ${p.offset}) { notePath aoValue ref { fragment } out: neighborhood(direction: OUTBOUND, first: 500) { truncated edges { relation target { notePath fragment } } } }`).join('\n')}}`);
    if (response.errors?.length) throw new Error(`ao_index_query_failed: ${response.errors[0].message}`);
    const next = [];
    for (const page of pending) {
      const coverage = response.extensions?.typedRoots?.[page.alias];
      for (const row of response.data?.[page.alias] || []) {
        if (row.out.truncated) throw new Error(`ao_compat_scope_exceeded: ${row.notePath} ${row.aoValue ?? ''} has more than 500 outbound links`);
        // Root rows and edge targets spell node IDs differently; the note path and fragment name both alike.
        nodes.push({...row, type: page.type, id: `${row.notePath}#${row.ref.fragment}`});
      }
      if (coverage?.status !== 'complete') {
        if (!(coverage?.nextOffset > page.offset)) throw new Error(`ao_index_coverage_incomplete: ${page.type}`);
        next.push({...page, offset: coverage.nextOffset});
      }
    }
    pending = next;
  }
  return nodes;
}

/** Check authored IDs and expected links among list records. */
export function compareGraph(ir, nodes) {
  const sources = new Map(ir.sources.map(s => [`${s.kind}\0${s.path}`, s]));
  // Top-level list kinds keyed by `id` are the ones whose AO key a typed query reads back (`aoValue`); mapping keys are not fields.
  const keyed = new Set(ir.kinds.filter(k => !k.container && k.declaration.key === 'id' && typeof k.selector === 'string' && !k.selector.includes('{')).map(k => k.name));
  const place = (type, file, id) => `${type}\0${file}\0${id}`;
  const expected = new Map();
  for (const record of ir.records) {
    const source = sources.get(`${record.kind}\0${record.path}`);
    if (keyed.has(record.kind) && source) expected.set(place(sourceType(record.kind, source.compositionOrigin), record.path, record.key), `${record.kind}:${record.key}`);
  }
  const identity = new Map();
  const found = new Map();
  for (const node of nodes) {
    const name = expected.get(place(node.type, node.notePath, node.aoValue));
    if (!name) continue;
    if (found.has(name)) throw new Error(`ao_compat_identity_mismatch: ${name} is indexed twice (${found.get(name)}, ${node.id})`);
    found.set(name, node.id);
    identity.set(node.id, name);
  }
  const missing = [...expected.values()].filter(name => !found.has(name));
  if (missing.length) throw new Error(`ao_compat_identity_mismatch: ${missing.slice(0, 5).join(', ')} has no indexed record with its AO ID`);
  const linked = new Set(expected.values());
  const want = new Set(ir.oracle.edges.filter(e => linked.has(e.from) && linked.has(e.to)).map(e => `${e.from} ${e.rel} ${e.to}`));
  const target = edge => `${edge.target.notePath}#${edge.target.fragment}`;
  const have = new Set(nodes.flatMap(node => identity.has(node.id) ? node.out.edges
    .filter(edge => identity.has(target(edge))).map(edge => `${identity.get(node.id)} ${edge.relation} ${identity.get(target(edge))}`) : []));
  const absent = [...want].filter(edge => !have.has(edge));
  const extra = [...have].filter(edge => !want.has(edge));
  if (absent.length || extra.length) throw new Error(`ao_compat_link_mismatch: ${[...absent.map(e => `missing ${e}`), ...extra.map(e => `unexpected ${e}`)].slice(0, 5).join('; ')}`);
  return {identities: found.size, links: want.size};
}

export async function compatibility(root, {prepare = false, rzm = process.env.RZM || 'rzm'} = {}) {
  const deadline = Date.now() + BUDGET;
  root = await realpath(root);
  const report = {status: 'failed', canPrepare: false, engine: null, stage: 'resolve', checks: {}};
  const env = {...process.env, RZM_RUNTIME_AUTOSTART: '0'};
  let scratch;
  try {
    const selection = await readJSON(path.join(root, SELECTION)) || {formatVersion: 1, accountRoot: '.', product: null, toolkit: null};
    const {pin, pinned} = await resolveEngine(root, BINDINGS, selection.product);
    // An engine Rhizome has not verified is still checked; its revision is the commit AO's release tag names.
    report.engine = {version: pin.version, revision: pin.revision, pinned, verified: Boolean(pin.files)};
    report.stage = 'scope';
    scratch = await realpath(await mkdtemp(path.join(os.tmpdir(), 'aokb-compat-')));
    const {totals, copy} = await copyScope(root, scratch);
    report.checks.files = totals.files;
    // The report names the engine the copy pins, so a manifest edited during the copy cannot pass as another revision.
    const copied = (await resolveEngine(scratch, BINDINGS, selection.product)).pin;
    if (copied.version !== pin.version || copied.source !== pin.source) throw new Error('ao_input_changed: a site engine manifest changed while the check copied the KB; rerun the check');
    const ontology = path.join(scratch, '.rhizome/modules/ao-kb/ontology');
    await mkdir(ontology, {recursive: true});
    await mkdir(path.dirname(path.join(scratch, SELECTION)), {recursive: true});
    await writeFile(path.join(scratch, SELECTION), JSON.stringify(selection));
    report.stage = 'knowledge';
    // The compiler reads only its own directory; everything it writes lands in the copy.
    const scoped = await knowledge(scratch, BINDINGS, selection);
    if (scoped.schemaVersion < MODEL_SCHEMA) throw new Error(`ao_model_not_applicable: ${notApplicable(scoped.schemaVersion)}`);
    const notes = await siteInventory(scratch, selection.product);
    report.stage = 'export';
    let ir = await adapter(scratch, BINDINGS, selection, {offline: !prepare});
    // The adapter declares absent sources, including files a metamodel keeps outside the standard folders.
    const missing = new Set(ir.sources.filter(source => source.revision === null).map(source => source.path));
    for (const rel of missing) await copy(rel, false);
    if (totals.files !== report.checks.files) {
      report.checks.files = totals.files;
      ir = await adapter(scratch, BINDINGS, selection, {offline: true});
    }
    report.checks.records = ir.records.length;
    report.engine.revision = ir.toolkit?.revision ?? report.engine.revision;
    report.stage = 'render';
    const rendered = render(ir);
    report.stage = 'schema';
    await validateSDL(scratch, rendered.sdl, rzm, scoped.sdl);
    await writeFile(path.join(ontology, 'ao-knowledge.generated.graphql'), scoped.sdl);
    await writeFile(path.join(ontology, 'ao-model.generated.graphql'), rendered.sdl);
    // Exact includes: the site inventory and the model sources, with no provider, runtime, or shared database.
    const includes = [...new Set([...notes, ...ir.sources.map(s => s.path)])].sort();
    await writeFile(path.join(scratch, '.rhizome/config.yml'), `notes:\n  includes:\n${includes.map(p => `    - ${JSON.stringify(p)}\n`).join('')}noteEmbeddings:\n  enabled: false\ncodeEmbeddings:\n  enabled: false\nruntime:\n  autostart: false\n`);
    report.stage = 'index';
    const left = deadline - Date.now() - RESERVE;
    if (left < 10000) throw new Error('ao_compat_timeout: the export left no time to index within the action limit; rerun the check, or refresh bindings and index directly');
    run(rzm, ['index', '--in-process'], {cwd: scratch, env, timeout: left});
    report.stage = 'verify';
    const query = text => JSON.parse(run(rzm, ['ontology', 'query', '--query', text], {cwd: scratch, env}));
    await verifyIndex(scratch, ir, query);
    Object.assign(report.checks, compareGraph(ir, await indexedRecords(query, [...new Set(ir.sources.map(s => sourceType(s.kind, s.compositionOrigin)))])));
    report.stage = 'verify-knowledge';
    await verifyKnowledgeIndex(scratch, query);
    report.checks.knowledgeNotes = notes.length;
    return {...report, status: 'compatible', stage: 'verify',
      message: `kb-site@${pin.version}${pin.files ? '' : ', a release Rhizome has not verified,'} reads this KB's ${selection.product ? `${selection.product} product` : 'account'} scope: ${report.checks.records} model records, ${report.checks.identities} authored list-record IDs, ${report.checks.links} links between those records, and ${notes.length} knowledge notes verified in a temporary index`};
  } catch (error) {
    const reason = error.diagnostics?.find(d => d.severity === 'error')?.code || error.message.split(':')[0];
    const engine = ['export', 'render', 'schema', 'verify'].includes(report.stage) || (report.stage === 'resolve' && reason.startsWith('ao_toolkit_'));
    const status = DEPENDENCY.has(reason) ? 'dependency-missing' : engine ? 'incompatible' : 'failed';
    const message = error.diagnostics?.filter(d => d.severity === 'error').map(d => d.message).join('; ') || error.message;
    const canPrepare = reason === 'ao_dependency_unavailable' && !prepare;
    return {...report, status, reason, stage: DEPENDENCY.has(reason) ? 'dependency' : report.stage === 'verify-knowledge' ? 'verify' : report.stage, canPrepare,
      // A pin diagnostic already names its recovery.
      message: ['ao_toolkit_pin', 'ao_toolkit_denied'].includes(reason) ? message : `${message.replace(/\.?\s*$/, '.')} ${NEXT[canPrepare ? 'prepare' : status]}`};
  } finally {
    if (scratch) await rm(scratch, {recursive: true, force: true});
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  let report;
  try {
    let input = '';
    if (!process.stdin.isTTY) for await (const chunk of process.stdin) input += chunk;
    const options = JSON.parse(input.trim() || '{}');
    if (!options || typeof options !== 'object' || Array.isArray(options) || Object.keys(options).some(k => k !== 'prepare') || !['boolean', 'undefined'].includes(typeof options.prepare)) throw new Error('expected {"prepare": boolean}');
    report = await compatibility(process.cwd(), {prepare: options.prepare === true});
  } catch (error) {
    report = {status: 'failed', reason: 'ao_action_input', canPrepare: false, engine: null, stage: 'resolve', checks: {}, message: `ao_action_input: ${error.message}`};
  }
  // A nonzero exit is an action error, so every compatibility outcome is reported through `status`.
  process.stdout.write(JSON.stringify(report, null, 2) + '\n');
}
