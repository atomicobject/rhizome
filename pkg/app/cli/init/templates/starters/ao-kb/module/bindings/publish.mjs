import {readFile, rm} from 'node:fs/promises';
import path from 'node:path';
import {json, readJSON, hash, fingerprint, adapter, validateSDL, dependencies} from './runtime.mjs';
import {render, generatedView} from './render.mjs';
import {knowledge, indexSignature, schemaVersion, notApplicable, MODEL_SCHEMA} from './knowledge.mjs';
import {atomic, failure, manifestPath, publishSet, viewBaselines} from './generation.mjs';
import {liftStarterOwnership} from '../scripts/lib/bindings-check.mjs';
import {acquire} from './lock.mjs';
export {atomic} from './generation.mjs';

const OWNERSHIP = '.rhizome/source-ownership.yml';
const NATIVE_MODEL_REASON = 'Native Rhizome KB mode; AO toolkit YAML product-model bindings are not applicable.';
/** Lifts the starter's former read-only declaration from an installation that still carries
 * it, keeping every other owner's entry, and names the paths it covered. Converges: a second
 * run finds nothing left to lift. */
async function liftOwnership(root) {
  const file = path.join(root, OWNERSHIP);
  let text;
  try { text = await readFile(file, 'utf8'); }
  catch (error) { if (error.code === 'ENOENT') return []; throw error; }
  const lifted = liftStarterOwnership(text);
  if (!lifted.legacy.length) return [];
  if (lifted.text === null) await rm(file); else await atomic(file, lifted.text);
  return lifted.legacy;
}

// A manifest from before generated hashes were recorded is judged against what this compiler generates.
const generated = name => generatedView(path.basename(name));

const sdlPath = (directory, stage) => path.join(directory, `../ontology/ao-${stage}.generated.graphql`);
async function readSDL(directory, stage) {
  try { return await readFile(sdlPath(directory, stage), 'utf8'); }
  catch (error) { if (error.code === 'ENOENT') return ''; throw error; }
}
export async function refresh({root, directory, selection, knowledgeOnly = false, exportModel = adapter, validate = validateSDL, beforePublish = async () => {}, renameFile}) {
  const lock = await acquire(directory);
  let stage = 'knowledge';
  // A product switch must not leave the new knowledge scope beside the previous product's model.
  let switching = false;
  const previousKnowledge = {};
  try {
    const previousModel = await readJSON(manifestPath(directory, 'model'));
    switching = Boolean(previousModel?.sdlHash) && (previousModel.context?.product ?? null) !== (selection?.product ?? null);
    for (const name of ['../ontology/ao-knowledge.generated.graphql', 'selection.json', path.basename(manifestPath(directory, 'knowledge'))]) {
      try { previousKnowledge[name] = await readFile(path.resolve(directory, name)); }
      catch (error) { if (error.code !== 'ENOENT') throw error; previousKnowledge[name] = null; }
    }
    if (!selection || selection.formatVersion !== 1) throw new Error('ao_selection_required: refresh-bindings --product <slug> (or --single true)');
    const lifted = await liftOwnership(root);
    const scoped = await knowledge(root, directory, selection);
    if (knowledgeOnly && (!scoped.sharedMultiFlat || switching)) throw new Error('ao_knowledge_only_unavailable: complete model refresh to change the current product scope');
    if (lifted.length) scoped.notes.push({code: 'ao_ownership_lifted', severity: 'note', message: `ao_ownership_lifted: the starter's former read-only declaration no longer covers ${lifted.join(', ')}; Rhizome edits these AO KB files natively, and other owners' entries were kept`});
    await validate(root, selection.mode === 'native' ? '' : await readSDL(directory, 'model'), undefined, scoped.sdl);
    const verify = await knowledge(root, directory, selection);
    if (verify.fingerprint !== scoped.fingerprint) throw new Error('ao_input_changed: knowledge configuration changed during compilation');
    const savedKnowledge = await publishSet(directory, 'knowledge', {'../ontology/ao-knowledge.generated.graphql': scoped.sdl, 'selection.json': json(selection)},
      {formatVersion: 1, status: 'ready', context: scoped.context, artifactPhases: scoped.artifactPhases, fingerprint: scoped.fingerprint, inputs: scoped.inputs, sdlHash: hash(scoped.sdl), diagnostics: scoped.notes}, lock.directory, {renameFile});
    if (knowledgeOnly) return savedKnowledge;
    stage = 'model';
    if (selection.mode === 'native') {
      return await publishSet(directory, 'model', {},
        {formatVersion: 1, compilerVersion: '1', status: 'not applicable', reason: NATIVE_MODEL_REASON, context: scoped.context, diagnostics: []},
        lock.directory, {renameFile, baselines: viewBaselines({}, previousModel, generated)});
    }
    // Below schemaVersion 8 the model exporter never runs; any previous model generation is withdrawn.
    if (scoped.schemaVersion !== null && scoped.schemaVersion < MODEL_SCHEMA) {
      return await publishSet(directory, 'model', {},
        {formatVersion: 1, compilerVersion: '1', status: 'not applicable', reason: notApplicable(scoped.schemaVersion), context: scoped.context, diagnostics: []},
        lock.directory, {renameFile, baselines: viewBaselines({}, previousModel, generated)});
    }
    const ir = await exportModel(root, directory, selection);
    const snapshot = await fingerprint(root, directory, ir, selection);
    const result = render(ir);
    await validate(root, result.sdl, undefined, scoped.sdl);
    await beforePublish();
    const current = await exportModel(root, directory, selection);
    const checked = await fingerprint(root, directory, current, selection);
    const currentScope = await knowledge(root, directory, selection);
    if (currentScope.fingerprint !== scoped.fingerprint || checked.fingerprint !== snapshot.fingerprint || JSON.stringify(current) !== JSON.stringify(ir)) throw new Error('ao_input_changed: inputs changed during compilation');
    const views = Object.fromEntries(Object.entries(result.views).map(([name, bytes]) => [`../views/knowledge/${name}`, bytes]));
    const files = {'../ontology/ao-model.generated.graphql': result.sdl, ...views};
    const manifest = {formatVersion: 1, compilerVersion: '1', providerContract: ir.providerContract, status: 'ready',
      toolkit: ir.toolkit, context: ir.context, fingerprint: snapshot.fingerprint, inputs: snapshot.inputs,
      sdlHash: hash(result.sdl), sources: ir.sources, knowledgeSources: ir.knowledgeSources, typeMap: result.typeMap,
      diagnostics: result.diagnostics};
    return await publishSet(directory, 'model', files, manifest, lock.directory, {renameFile, baselines: viewBaselines(views, previousModel, generated)});
  } catch (error) {
    if (switching && stage === 'model') {
      for (const [name, bytes] of Object.entries(previousKnowledge)) {
        if (bytes === null) await rm(path.resolve(directory, name), {force: true}); else await atomic(path.resolve(directory, name), bytes);
      }
      error.message = `${error.message} (product switch not applied; the previous product's bindings remain)`;
    }
    await failure(directory, stage, error);
    error.knowledgeReady = stage === 'model';
    throw error;
  } finally { await lock.release(); }
}
// A failed check names its actual state: a missing dependency or duplicate source IDs is not staleness.
const STALE = new Set(['ao_bindings_stale', 'ao_knowledge_stale', 'ao_artifact_phases_stale', 'ao_input_changed']);
const DEPENDENCY = new Set(['ao_dependency_missing', 'ao_dependency_unavailable', 'ao_python_dependency']);
function state(diagnostics) {
  const codes = diagnostics.filter(d => d.severity === 'error').map(d => d.code);
  if (codes.some(code => DEPENDENCY.has(code))) return 'dependency missing';
  if (codes.includes('ao_duplicate_record')) return 'duplicate IDs';
  if (codes.includes('ao_selection_required')) return 'selection required';
  return codes.length && codes.every(code => STALE.has(code)) ? 'stale' : 'error';
}
async function vaultSchema(root) {
  try { return schemaVersion(await readFile(path.join(root, '.kb/config/vault.md'), 'utf8')); }
  catch (error) { if (error.code === 'ENOENT') return MODEL_SCHEMA; throw error; }
}
export async function check({root, directory, exportModel = adapter, checkDependencies = dependencies, capture = null}) {
  const selection = await readJSON(path.join(directory, 'selection.json'));
  const native = selection?.mode === 'native';
  const version = native ? null : await vaultSchema(root);
  // In native mode or below schemaVersion 8 the model is not applicable: no model dependency is required or looked up.
  const legacy = !native && version < MODEL_SCHEMA;
  const prerequisites = native || legacy ? {} : await checkDependencies();
  const result = {starterInstalled: true, bindingsReady: false, knowledgeReady: false, modelReady: false, indexReady: false, knowledgeIndexReady: false, sharedMultiFlat: false,
    bindings: {knowledge: {ready: false, status: 'missing'}, model: {ready: false, status: 'missing'}}, dependencies: prerequisites, diagnostics: [],
    next: 'rzm ao-kb refresh-bindings --product <slug> (or --single true, or --native true); node .rhizome/modules/ao-kb/bindings/cli.mjs index'};
  const manifest = await readJSON(manifestPath(directory, 'model'));
  const knowledgeManifest = await readJSON(manifestPath(directory, 'knowledge'));
  const receipt = await readJSON(path.join(directory, 'index-receipt.json'));
  try {
    const scoped = await knowledge(root, directory, selection);
    result.sharedMultiFlat = scoped.sharedMultiFlat;
    const saved = knowledgeManifest;
    if (saved && JSON.stringify(saved.artifactPhases) !== JSON.stringify(scoped.artifactPhases)) throw new Error(`ao_artifact_phases_stale: artifact phase folder inventory is missing or changed; previous ${JSON.stringify(saved.artifactPhases)}, current ${JSON.stringify(scoped.artifactPhases)}. Run rzm ao-kb refresh-bindings before indexing`);
    if (!saved || saved.status !== 'ready' || saved.fingerprint !== scoped.fingerprint || saved.sdlHash !== hash(await readSDL(directory, 'knowledge')) || saved.sdlHash !== hash(scoped.sdl)) throw new Error('ao_knowledge_stale: refresh-bindings is required');
    result.knowledgeReady = true;
    result.bindings.knowledge = {ready: true, status: 'ready', product: scoped.context.product, artifactPhases: scoped.artifactPhases};
  } catch (error) {
    result.bindings.knowledge.status = 'incomplete';
    result.diagnostics.push(...(error.diagnostics || [{code: error.message.split(':')[0], severity: 'error', message: error.message}]));
  }
  if (native || legacy) {
    result.bindings.model = {ready: false, status: 'not applicable', reason: native ? NATIVE_MODEL_REASON : notApplicable(version)};
    // Hash the vault only when the cheaper receipt checks already pass.
    const receiptMatches = result.knowledgeReady && receipt?.knowledgeFingerprint === knowledgeManifest?.fingerprint;
    const sig = receiptMatches ? await indexSignature(root, null, native ? null : selection?.product) : null;
    if (capture) capture.sourceSignature = sig;
    result.indexReady = receiptMatches && receipt?.sourceSignature === sig;
  } else try {
    if (!selection) throw new Error('ao_selection_required: run rzm ao-kb refresh-bindings --product <slug> (or --single true)');
    if (Object.values(prerequisites).some(p => !p.ready)) throw new Error('ao_dependency_missing: install the reported dependencies');
    const ir = await exportModel(root, directory, selection, {offline: true});
    if (capture) capture.ir = ir;
    // Compatibility is re-evaluated on every check, independent of freshness.
    const rendered = render(ir);
    const snapshot = await fingerprint(root, directory, ir, selection);
    if (!manifest || manifest.status !== 'ready' || manifest.fingerprint !== snapshot.fingerprint ||
        manifest.sdlHash !== hash(await readSDL(directory, 'model')) || manifest.sdlHash !== hash(rendered.sdl) ||
        await Promise.all(Object.entries(rendered.views).map(async ([name, bytes]) => {
          const baseline = manifest.generatedHashes?.[`../views/knowledge/${name}`];
          let actual;
          try { actual = hash(await readFile(path.join(directory, '../views/knowledge', name))); }
          catch (error) { if (error.code === 'ENOENT') return false; throw error; }
          // A view edited since refresh generated it is the author's, not stale output.
          return actual === hash(bytes) || (baseline !== undefined && actual !== baseline);
        })).then(values => values.some(value => !value))) throw new Error('ao_bindings_stale: refresh-bindings is required');
    result.modelReady = true;
    result.bindings.model = {ready: true, status: 'ready'};
    result.diagnostics.push(...manifest.diagnostics);
    const receiptMatches = result.knowledgeReady && receipt?.knowledgeFingerprint === knowledgeManifest?.fingerprint && receipt?.fingerprint === manifest.fingerprint && receipt?.sdlHash === manifest.sdlHash;
    const sig = receiptMatches ? await indexSignature(root, ir, selection.product) : null;
    if (capture) capture.sourceSignature = sig;
    result.indexReady = receiptMatches && receipt?.sourceSignature === sig;
  } catch (error) {
    const diagnostics = error.diagnostics || [{code: error.message.split(':')[0], severity: 'error', message: error.message}];
    result.bindings.model.status = error.diagnostics?.some(d => d.severity === 'error') ? 'incomplete' : state(diagnostics);
    result.diagnostics.push(...diagnostics);
  }
  const knowledgeReceiptMatches = !result.indexReady && result.sharedMultiFlat && result.knowledgeReady &&
    receipt?.knowledgeFingerprint === knowledgeManifest?.fingerprint;
  const knowledgeSig = knowledgeReceiptMatches ? await indexSignature(root, null) : null;
  if (capture && knowledgeSig) capture.knowledgeSourceSignature = knowledgeSig;
  result.knowledgeIndexReady = result.indexReady || (knowledgeReceiptMatches && receipt.knowledgeSourceSignature === knowledgeSig);
  result.bindingsReady = result.knowledgeReady && (result.modelReady || result.bindings.model.status === 'not applicable');
  result.status = result.bindingsReady ? 'ready' : state(result.diagnostics);
  if (result.bindingsReady && !result.indexReady) result.next = 'node .rhizome/modules/ao-kb/bindings/cli.mjs index';
  return result;
}
