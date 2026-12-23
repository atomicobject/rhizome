/**
 * `areas.mjs evolve`: one validated, idempotent batch of Area structure changes.
 *
 *   {"areas": [{"area": "areas/area-x.md", "title"?, "parent"?: "areas/area-y.md" | null,
 *               "addConcepts"?: [path], "removeConcepts"?: [path], "addDomains"?: [tag],
 *               "removeDomains"?: [tag], "audience"?: "client" | "team"}],
 *    "merge": [{"from": "areas/area-a.md", "into": "areas/area-b.md"}]}
 *
 * The current tree comes from the Area notes on disk, never the index, so a batch right after
 * another batch (or after new Concepts) needs no reindex. The index answers two questions: whether
 * a client area would be left holding only restricted claims, and whether a new file name is taken.
 */
import { randomBytes } from 'node:crypto';
import { chmodSync, mkdirSync, readFileSync, readdirSync, realpathSync, renameSync, rmSync, unlinkSync, writeFileSync } from 'node:fs';
import { dirname, join, posix, resolve } from 'node:path';
import {
  TARGET_KIND, assembleAndVerify, buildVaultNoteIndex, canonicalizeNotePath, conceptLink, extractLinks, inspectVaultFile, patchTopList,
  readRegisteredProducts, readVaultFile, resolveConceptEntry, resolveLink, scanSpans, scopesMatch, splitComment,
} from '../assertions.mjs';
import { includesAreas } from '../check.mjs';
import * as core from './areas-core.mjs';
import { resolveRecordProductScope } from './modeling-core.mjs';
import { assertWritableBySourceOwnership } from './source-ownership.mjs';

const AREA_PATH = /^areas\/.+\.md$/;
const NEW_STEM = /^area-[a-z0-9]+(?:-[a-z0-9]+)*$/;
const OP_KEYS = new Set(['area', 'title', 'parent', 'addConcepts', 'removeConcepts', 'addDomains', 'removeDomains', 'audience']);
/** Fields only a person sets on an Area note. */
const PERSON_KEYS = new Set(['pin', 'products']);
const MERGE_KEYS = new Set(['from', 'into']);
const LISTS = ['concepts', 'domains'];
/** Frontmatter the Area type defines, plus the note's own `type` and `title`; a merge loses the rest. */
const AREA_KEYS = new Set(['type', 'id', 'title', 'parent', 'concepts', 'domains', 'products', 'summarizedAt', 'rewrittenAt', 'patches', 'pin', 'audience']);
const EDITED_KEYS = ['title', 'parent', 'concepts', 'domains', 'patches'];

const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
const isText = (v) => typeof v === 'string' && v.trim() !== '' && !/[\r\n]/.test(v);
const stemOf = (path) => posix.basename(path, '.md').toLowerCase();
const tag = (v) => String(v).trim().replace(/^#/, '');
const listOf = (v) => (v == null || v === '' ? [] : typeof v === 'string' ? [v] : v);
const sameSet = (a, b) => a.size === b.size && [...a].every((v) => b.has(v));
const valuesOf = (area, key) => new Set(area[key].map((e) => e.value).filter(Boolean));

/** Writes through a temporary file, so a reader never sees half a note. */
export function writeAtomic(file, text, mode) {
  const tmp = `${file}.${process.pid}.${randomBytes(4).toString('hex')}.tmp`;
  try {
    writeFileSync(tmp, text);
    if (mode !== undefined) chmodSync(tmp, mode);
    renameSync(tmp, file);
  } catch (err) {
    rmSync(tmp, { force: true });
    throw err;
  }
}

/** Why Rhizome would not see a new Area note, or null. An Area nobody indexes is never refreshed, and
 * its topics look unplaced forever. */
export const areasUnindexed = (root, path) => (includesAreas(root, path) ? null
  : 'notes.includes in .rhizome/config.yml leaves out areas/, so Rhizome would never see an Area note; run `rzm config add-note-includes "areas/**/*.md"`, then `rzm index`');

export function areaPaths(realRoot) {
  let names;
  try { names = readdirSync(join(realRoot, 'areas'), { recursive: true }); } catch (err) { if (err.code === 'ENOENT') return []; throw err; }
  return names.map((n) => `areas/${n.replaceAll('\\', '/')}`).filter((p) => p.endsWith('.md') && !p.split('/').some((s) => s.startsWith('.'))).sort();
}

/** The note a `parent` link names. Rhizome falls back to the file name when a path matches nothing. */
function parentPath(link, from, idx) {
  const { path, candidates } = resolveLink(link, from, idx);
  const named = candidates.length ? [] : idx.byStem.get(stemOf(link.target)) ?? [];
  return path ?? (named.length === 1 ? named[0] : null);
}

/** One Area note as the batch sees it. List entries keep their original index, so an edit
 * touches only the entries it names. */
function readArea(file, idx) {
  const { fm, rel } = file;
  const parentLink = fm.parent == null || fm.parent === '' ? null : extractLinks(fm.parent);
  const parent = parentLink?.standalone ? parentPath(parentLink.links[0], rel, idx) : null;
  return {
    path: rel, file,
    title: typeof fm.title === 'string' ? fm.title : null,
    parent,
    badParent: parentLink && !parent ? String(fm.parent) : null,
    concepts: listOf(fm.concepts).map((raw, k) => ({ raw, k, value: resolveConceptEntry(raw, rel, idx).path })),
    domains: listOf(fm.domains).map((raw, k) => ({ raw, k, value: tag(raw) })),
    products: listOf(fm.products).map(String),
    audience: fm.audience === 'team' ? 'team' : 'client',
    summary: core.parseAreaBody(file.raw).summary,
    patches: Number.isInteger(fm.patches) ? fm.patches : 0,
  };
}

/** A frontmatter line's comment, whole. Quoted values are masked to find where it starts, so neither an
 * apostrophe in plain text nor a `#` in quotes misleads it. */
function commentOf(line) {
  const masked = line.replace(/(?<=^|[\s[,:{])(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*')/g, (q) => 'x'.repeat(q.length));
  const at = masked.search(/(?<=^|\s)#/);
  return at < 0 ? undefined : line.slice(at);
}

/** Markdown that `apply` never puts in a summary: headings, quotes, lists, tables, code, HTML. */
const MARKUP = /^\s*(?:[#>|<]|[-*+]\s|\d+[.)]\s|```|~~~|=+\s*$|-+\s*$|\[[^\]]+\]:)|^(?: {4}|\t)/;

/** Whether the note holds only what `evolve` and `apply` write: plain frontmatter, a prose summary
 * and one-line findings. A merge deletes nothing else, because the rest may be a person's. */
function onlyOurs(area) {
  const { parts } = area.file;
  if (!parts || parts.yaml.split(parts.eol).some(commentOf)) return false;
  const seen = [];
  return parts.body.split(/\r?\n/).every((line) => {
    if (line.trim() === '') return true;
    if (/^## (?:Summary|Findings)\s*$/.test(line)) { seen.push(line.trim()); return new Set(seen).size === seen.length; }
    if (line.includes('<!--')) return false;
    if (!seen.length) return line === `# ${area.title}`;
    return seen.at(-1) === '## Findings' ? /^- \S/.test(line) : !MARKUP.test(line);
  });
}

const LINKING_FILE = /\.(?:md|markdown|html?|ya?ml|canvas|base)$/i;

/** The other files naming each of `sources`, by source path, from one pass over the vault. Any mention
 * of the file name counts, so no way of writing a link is missed. An area whose only mention is its
 * `parent` is left out, because the merge rewrites it. */
function namingFiles(realRoot, sources, areas) {
  const out = new Map(sources.map((a) => [a.path, []]));
  if (!sources.length) return out;
  const plain = (text) => text.replace(/(?:%[0-9a-f]{2})+/gi, (m) => { try { return decodeURIComponent(m); } catch { return m; } }).replace(/\\([!-/:-@[-`{-~])/g, '$1').normalize('NFC');
  const names = sources.map((a) => [a.path, new RegExp(`(?<![\\p{L}\\p{N}-])${plain(stemOf(a.path)).replace(/[\\^$.*+?()[\]{}|/]/g, '\\$&')}(?![\\p{L}\\p{N}-])`, 'iu')]);
  const walk = (dir) => {
    for (const e of readdirSync(join(realRoot, dir), { withFileTypes: true })) {
      const path = dir ? `${dir}/${e.name}` : e.name;
      if (e.name.startsWith('.') || e.name === 'node_modules') continue;
      if (e.isDirectory()) walk(path);
      if (!e.isFile() || !LINKING_FILE.test(e.name)) continue;
      const text = plain(areas.has(path) ? withoutParent(areas.get(path).file) : readFileSync(join(realRoot, path), 'utf8'));
      for (const [source, name] of names) if (path !== source && name.test(text)) out.get(source).push(path);
    }
  };
  walk('');
  for (const files of out.values()) files.sort();
  return out;
}

function withoutParent({ raw, parts }) {
  if (!parts) return raw;
  const lines = parts.yaml.split(parts.eol);
  const at = scanSpans(lines, 0, lines.length).spans.find((e) => e.key === 'parent');
  if (at) lines.splice(at.start, at.end - at.start);
  return [...lines, parts.body].join('\n');
}

/** The note's next text; `keep` leaves removed entries in place. */
function render(area, keep = false) {
  if (!area.file) {
    const list = (key) => (area[key].length ? [`${key}:`, ...area[key].map((e) => `  - ${JSON.stringify(e.raw)}`)] : []);
    return { ok: true, nextText: ['---', `id: ${posix.basename(area.path, '.md')}`, `title: ${JSON.stringify(area.title)}`,
      ...(area.parent ? [`parent: ${JSON.stringify(conceptLink(area.parent))}`] : []), ...list('concepts'), ...list('domains'),
      ...(area.audience === 'team' ? ['audience: team'] : []),
      '---', '## Summary', '', '## Findings', ''].join('\n') };
  }
  const { file, before } = area;
  const lines = file.parts.empty ? [] : file.parts.yaml.split(file.parts.eol);
  const expected = structuredClone(file.fm);
  const setScalar = (key, value) => {
    const at = scanSpans(lines, 0, lines.length).spans.find((e) => e.key === key);
    const next = value === null ? [] : [`${at?.rawKey ?? key}: ${JSON.stringify(value)}${at ? splitComment(at.valueRaw).comment : ''}`];
    if (at) lines.splice(at.start, at.end - at.start, ...next);
    else lines.push(...next);
    if (value === null) delete expected[key]; else expected[key] = value;
  };
  if (area.title !== before.title) setScalar('title', area.title);
  if (area.parentSet) setScalar('parent', area.parent && conceptLink(area.parent));
  for (const key of LISTS) {
    const kept = new Set(area[key].map((e) => e.k));
    const removed = new Set(keep ? [] : before[key].map((e) => e.k).filter((k) => !kept.has(k)));
    const added = area[key].filter((e) => e.k === undefined).map((e) => e.raw);
    if (!removed.size && !added.length) continue;
    patchTopList(lines, key, file.fm[key], removed, added);
    expected[key] = [...before[key].filter((e) => !removed.has(e.k)).map((e) => e.raw), ...added];
  }
  if (area.patches !== before.patches) setScalar('patches', area.patches);
  // A comment is a person's: one that sat on a line this edit drops moves to its own line.
  const left = lines.map(commentOf);
  for (const note of file.parts.yaml.split(file.parts.eol).map(commentOf).filter(Boolean)) {
    const at = left.indexOf(note);
    if (at >= 0) left.splice(at, 1); else lines.push(note);
  }
  return assembleAndVerify(file, lines, expected, EDITED_KEYS);
}

/** Validates a batch and orders its file writes, touching nothing. Applying any prefix of `steps`
 * ({path, text, was} with `text: null` a deletion and `was` the bytes planned from) leaves every
 * concept and domain placed, and planning the batch again finishes the rest. */
export async function planEvolve(root, gql, batch) {
  const problems = [];
  const bad = (message) => { if (!problems.includes(message)) problems.push(message); };
  const refuse = () => ({ ok: false, refused: 'the batch breaks area structure rules; nothing was written', problems });
  if (!isObj(batch)) { bad('the batch must be a JSON object with "areas" and/or "merge"'); return refuse(); }
  for (const key of Object.keys(batch)) if (key !== 'areas' && key !== 'merge') bad(`unknown batch field "${key}"`);
  for (const key of ['areas', 'merge']) if (batch[key] !== undefined && !Array.isArray(batch[key])) bad(`"${key}" must be a list`);
  if (problems.length) return refuse();
  const ops = batch.areas ?? [];
  const merges = batch.merge ?? [];
  if (!ops.length && !merges.length) { bad('the batch has no "areas" and no "merge"'); return refuse(); }

  const realRoot = realpathSync.native(resolve(root));
  const products = readRegisteredProducts(realRoot);
  const idx = buildVaultNoteIndex(realRoot);
  const scopeOf = (path, tags) => resolveRecordProductScope({ notePath: path, products: tags }, products);
  const areas = new Map();
  for (const path of areaPaths(realRoot)) {
    const file = inspectVaultFile(realRoot, path);
    if (!file.ok) { bad(file.message); continue; }
    if (file.declaredType && file.declaredType !== 'area') continue;
    const shape = LISTS.find((key) => !listOf(file.fm[key]).every?.((v) => typeof v === 'string'));
    if (shape) { bad(`${path}: "${shape}" must be a list of quoted strings; fix the note by hand`); continue; }
    areas.set(path, readArea(file, idx));
  }
  for (const a of areas.values()) a.before = { ...a };
  const start = new Map(areas);

  /** The canonical path of an area reference: an existing note, or a safe new one. */
  const areaRef = (raw, what) => {
    const path = typeof raw === 'string' ? canonicalizeNotePath(raw, realRoot) : null;
    if (!path || !AREA_PATH.test(path)) { bad(`${what} ${JSON.stringify(raw ?? null)} is not an area path under areas/`); return null; }
    const file = readVaultFile(realRoot, path);
    if (file.ok) return file.rel;
    if (file.code !== 'not_found') { bad(file.message); return null; }
    return path;
  };
  const conceptRef = (raw, area, adding) => {
    const path = typeof raw === 'string' ? canonicalizeNotePath(raw, realRoot) : null;
    if (!path || !TARGET_KIND.concept.re.test(path)) { bad(`${area}: ${JSON.stringify(raw)} is not a concept path`); return null; }
    if (!adding) return path;
    const file = inspectVaultFile(realRoot, path);
    if (!file.ok || (file.declaredType && file.declaredType !== 'concept')) { bad(`${area}: no Concept note at ${path}`); return null; }
    return file.rel;
  };

  const mergedAway = new Set();
  const mergedInto = new Map();
  const mergeRefs = merges.flatMap((m) => {
    if (!isObj(m)) { bad('each "merge" entry must be {"from", "into"}'); return []; }
    for (const key of Object.keys(m)) if (!MERGE_KEYS.has(key)) bad(`unknown merge field "${key}"`);
    const from = areaRef(m.from, 'merge from');
    const into = areaRef(m.into, 'merge into');
    if (!from || !into) return [];
    if (from === into) { bad(`${from}: cannot merge an area into itself`); return []; }
    if (mergedAway.has(from)) { bad(`${from}: merged twice in one batch`); return []; }
    mergedAway.add(from);
    mergedInto.set(from, into);
    return [{ from, into }];
  });
  for (const m of mergeRefs) if (mergedAway.has(m.into)) bad(`${m.into}: is both merged away and merged into; merge straight into the area that stays`);

  const named = new Set(mergeRefs.map((m) => m.into));
  const seen = new Set();
  const created = [];
  for (const op of ops) {
    if (!isObj(op)) { bad('each "areas" entry must be an object'); continue; }
    const path = areaRef(op.area, 'area');
    if (!path) continue;
    if (seen.has(path)) { bad(`${path}: listed twice in "areas"; use one entry`); continue; }
    seen.add(path);
    named.add(path);
    if (mergedAway.has(path)) bad(`${path}: is both edited and merged away in one batch`);
    for (const key of Object.keys(op)) if (!OP_KEYS.has(key)) bad(PERSON_KEYS.has(key) ? `${path}: ${key} belongs to a person and evolve never sets it` : `${path}: unknown field "${key}"`);
    let area = areas.get(path);
    if (!area) {
      if (idx.byPath.has(path.slice(0, -3).toLowerCase())) { bad(`${path}: exists but is not a readable Area note`); continue; }
      const stem = posix.basename(path, '.md');
      if (!NEW_STEM.test(stem)) bad(`${path}: a new area's file name must be area-<slug>.md in lowercase letters, digits and hyphens`);
      // Rhizome ignores folders such as `vendor` and `build` by default, so an area in one is never seen.
      if (posix.dirname(path) !== 'areas') bad(`${path}: a new area goes directly under areas/; its parent field, not a folder, places it in the tree`);
      const sameStem = idx.byStem.get(stemOf(path)) ?? [];
      // A bare link falls back to an alias only while no file has the name.
      const aliased = sameStem.length ? [] : idx.byAlias.get(stemOf(path)) ?? [];
      if (aliased.length) bad(`${path}: its file name is an alias of ${aliased.join(', ')}, so links to that note would point here instead; pick another name`);
      const twin = created.find((a) => stemOf(a.path) === stemOf(path));
      if (sameStem.length || twin) bad(`${path}: shares its file name with ${twin?.path ?? sameStem.join(', ')}, which makes links to either ambiguous`);
      if (!isText(op.title)) bad(`${path}: a new area needs a title`);
      area = { path, file: null, title: null, parent: null, concepts: [], domains: [], products: [], audience: 'client', summary: null, patches: 0, before: null };
      areas.set(path, area);
      created.push(area);
    }
    if (op.title !== undefined) { if (isText(op.title)) area.title = op.title.trim(); else if (area.file) bad(`${path}: title must be one line of text`); }
    if (op.audience !== undefined) {
      if (op.audience !== 'client' && op.audience !== 'team') bad(`${path}: audience must be client or team`);
      else if (!area.file) area.audience = op.audience;
      else if (op.audience !== area.audience) bad(`${path}: audience is ${area.audience}; only a person changes an existing area's audience`);
    }
    if (op.parent !== undefined) {
      const asked = op.parent === null ? null : areaRef(op.parent, `${path}: parent`);
      // On a rerun the parent may already be merged away; it then means the area it went into.
      const parent = areas.has(asked) ? asked : mergedInto.get(asked) ?? asked;
      if (parent === path && parent !== asked) { /* the survivor already took its parent's place */ } else if (parent !== area.parent || area.badParent) Object.assign(area, { parent, parentSet: true, badParent: null });
    }
    for (const [key, addKey, removeKey] of [['concepts', 'addConcepts', 'removeConcepts'], ['domains', 'addDomains', 'removeDomains']]) {
      const refs = (field, adding) => {
        const list = op[field] ?? [];
        if (!Array.isArray(list)) { bad(`${path}: ${field} must be a list`); return []; }
        if (key === 'concepts') return list.map((raw) => conceptRef(raw, path, adding)).filter(Boolean);
        return list.flatMap((raw) => (typeof raw === 'string' && /^#?[^\s#]+$/.test(raw.trim()) ? [tag(raw)] : (bad(`${path}: ${JSON.stringify(raw)} is not a tag`), [])));
      };
      const removes = new Set(refs(removeKey, false));
      const adds = refs(addKey, true);
      for (const v of adds) if (removes.has(v)) bad(`${path}: ${v} is both added and removed`);
      // A link to a deleted concept resolves to nothing, so it is matched by the name it carries.
      const removed = (e) => {
        if (e.value) return removes.has(e.value);
        const name = canonicalizeNotePath(e.raw, realRoot);
        return [...removes].some((v) => v === name || posix.basename(v) === name);
      };
      area[key] = area[key].filter((e) => !removed(e));
      addAll(area, key, adds);
      area.removes = { ...area.removes, [key]: removes };
    }
  }

  const merged = [];
  const deletes = [];
  const namedIn = namingFiles(realRoot, mergeRefs.map((m) => start.get(m.from)).filter(Boolean), start);
  for (const { from, into } of mergeRefs) {
    const a = areas.get(from);
    const b = areas.get(into);
    if (!b) { bad(`${into}: merge target does not exist`); continue; }
    if (!a) continue;
    if (a.audience !== b.audience) bad(`${from}: cannot merge a ${a.audience} area into ${into}, a ${b.audience} area`);
    // The labels too: a product folder gives both the same scope whatever a person wrote on them.
    if (!sameSet(new Set(a.products), new Set(b.products)) || !sameSet(new Set(scopeOf(a.path, a.products).products), new Set(scopeOf(b.path, b.products).products))) bad(`${from}: cannot merge into ${into}, which has different products`);
    if (a.file.fm.pin != null) bad(`${from}: a person pinned it to the map; merge the other way or ask them`);
    const authored = Object.keys(a.file.fm).filter((key) => !AREA_KEYS.has(key));
    if (authored.length) bad(`${from}: has frontmatter an Area does not define (${authored.join(', ')}); move it before merging`);
    if (!onlyOurs(a)) bad(`${from}: holds more than a plain summary and one-line findings, such as a comment or another section, which a merge would delete; keep it, or have a person move that first`);
    const naming = namedIn.get(from);
    if (naming.length) bad(`${from}: named in ${naming.slice(0, 10).join(', ')}${naming.length > 10 ? ` and ${naming.length - 10} more` : ''}; a merge would break any link there, so change those first or keep this area`);
    for (const e of a.concepts) if (!e.value) bad(`${from}: concept link ${e.raw} does not resolve; fix or remove it before merging`);
    // What the batch removes from the surviving area stays off it, as it would when run again.
    for (const key of LISTS) addAll(b, key, [...valuesOf(a, key)].filter((v) => !b.removes?.[key].has(v)));
    for (const child of areas.values()) if (child.parent === from) Object.assign(child, { parent: child === b ? a.parent : into, parentSet: true });
    areas.delete(from);
    deletes.push(a);
    merged.push({ from, into });
  }

  const ending = [...areas.values()];
  const starting = [...start.values()].map((a) => a.before);
  const empty = (a, all) => !LISTS.some((key) => valuesOf(a, key).size) && !all.some((c) => c.parent === a.path);
  for (const a of ending) {
    if (a.badParent) bad(`${a.path}: parent ${a.badParent} does not resolve to a note; set its parent in this batch`);
    else if (a.parent && !areas.has(a.parent)) bad(`${a.path}: parent ${a.parent} is not an area`);
    const chain = [a.path];
    for (let p = a.parent; p && areas.has(p); p = areas.get(p).parent) {
      if (chain.includes(p)) { const loop = chain.slice(chain.indexOf(p)); if (loop[0] === [...loop].sort()[0]) bad(`parent cycle: ${[...loop, p].join(' -> ')}`); break; }
      chain.push(p);
    }
    if (empty(a, ending)) {
      if (!a.file) bad(`${a.path}: a new area needs at least one concept, domain or child area`);
      else if (!empty(a.before, starting)) bad(`${a.path}: would be left with no concept, domain or child area; merge it into another area instead`);
    }
    const scope = scopeOf(a.path, a.products);
    const parent = areas.get(a.parent);
    if (parent && (named.has(a.path) || named.has(parent.path))) {
      const theirs = scopeOf(parent.path, parent.products);
      if (!scopesMatch(scope, theirs)) bad(`${a.path}: belongs to ${scope.products.join(', ')}, outside its parent ${parent.path}'s products (${theirs.products.join(', ')})`);
    }
    if (!named.has(a.path)) continue;
    if (a.file && !a.file.parts) bad(`${a.path}: has no frontmatter`);
    else if (a.file?.parts.mixedEol) bad(`${a.path}: frontmatter has mixed line endings`);
    for (const c of valuesOf(a, 'concepts')) {
      const theirs = scopeOf(c, inspectVaultFile(realRoot, c).fm?.products);
      if (!scopesMatch(scope, theirs)) bad(`${a.path}: ${c} belongs to ${theirs.products.join(', ')}, outside this area's products (${scope.products.join(', ')})`);
    }
  }
  for (const key of LISTS) {
    const placed = (list) => new Set([...list].flatMap((a) => [...valuesOf(a, key)]));
    const after = placed(areas.values());
    for (const v of placed([...start.values()].map((a) => a.before))) if (!after.has(v)) bad(`${v}: would be left in no area; add it to another area in this batch`);
  }
  if (problems.length) return refuse();

  const treeOf = (all) => core.buildTree(all.map((a) => ({ path: a.path, id: a.path, parent: a.parent, concepts: [...valuesOf(a, 'concepts')], domains: [...valuesOf(a, 'domains')] })));
  const tree = treeOf(ending);
  const oldTree = treeOf(starting);
  for (const path of await onlyRestricted(gql, areas, tree, oldTree)) bad(`${path}: every claim it would hold, child areas included, is team-only or leadership, and a client area can't cite those; keep these topics under areas created with "audience": "team"`);
  if (created.length) {
    for (const a of created) { const unindexed = areasUnindexed(realRoot, a.path); if (unindexed) bad(unindexed); }
    // The disk scan above skips raw evidence and HTML, which bare links reach through the index.
    const names = await gql(`{ ${created.map((a, i) => `n${i}: resolve(ref: ${JSON.stringify(posix.basename(a.path, '.md'))}) { path candidates { notePath } }`).join(' ')} }`);
    created.forEach((a, i) => {
      const taken = [names[`n${i}`]?.path, ...(names[`n${i}`]?.candidates ?? []).map((c) => c.notePath)].filter((p) => p && p !== a.path);
      if (taken.length) bad(`${a.path}: links to its file name already open ${[...new Set(taken)].join(', ')}; pick another name`);
    });
  }
  if (problems.length) return refuse();

  // Membership changes age an area's text and every ancestor's, in the old tree and the new.
  const changed = new Set();
  for (const a of areas.values()) {
    const same = a.before && LISTS.every((key) => sameSet(valuesOf(a, key), valuesOf(a.before, key))) && sameSet(new Set(tree.children.get(a.path)), new Set(oldTree.children.get(a.path)));
    if (!same) for (const p of [a.path, ...tree.ancestors(a.path), ...(a.before ? oldTree.ancestors(a.path) : [])]) changed.add(p);
  }
  for (const p of changed) { const a = areas.get(p); if (a?.summary) a.patches = Math.max(a.patches, core.REWRITE_AFTER_PATCHES); }

  const writes = [];
  for (const a of areas.values()) {
    if (a.file && !a.file.parts) continue; // not named in the batch, or refused above
    const final = render(a);
    if (!final.ok) { bad(final.message); continue; }
    if (final.nextText === a.file?.raw) continue;
    const kept = a.file ? render(a, true) : final;
    if (!kept.ok) { bad(kept.message); continue; }
    writes.push({ area: a, final: final.nextText, kept: kept.nextText, gains: LISTS.some((key) => a[key].some((e) => e.k === undefined)) || a.parentSet });
  }
  for (const path of [...writes.map((w) => w.area.path), ...deletes.map((a) => a.path)]) try { assertWritableBySourceOwnership(realRoot, path); } catch (err) { bad(err.message); }
  if (problems.length) return refuse();

  // Stale marks, then new areas (parents first), then additions, then removals, then deletions.
  const step = (a, text, was = a.file?.bytes ?? null) => ({ path: a.path, text, was });
  const updates = writes.filter((w) => w.area.file);
  const losing = (w) => w.final !== w.kept;
  const steps = [
    ...updates.filter((w) => !w.gains && !losing(w)).map((w) => step(w.area, w.final)),
    ...writes.filter((w) => !w.area.file).sort((x, y) => tree.depth.get(x.area.path) - tree.depth.get(y.area.path)).map((w) => step(w.area, w.final)),
    ...updates.filter((w) => w.gains).map((w) => step(w.area, w.kept)),
    ...updates.filter(losing).map((w) => step(w.area, w.final, w.gains ? Buffer.from(w.kept) : undefined)),
    ...deletes.map((a) => step(a, null)),
  ];
  const due = new Set([...named, ...changed].flatMap((p) => (areas.has(p) ? [p, ...tree.ancestors(p)] : [])));
  return {
    ok: true, realRoot, steps,
    created: created.map((a) => a.path),
    updated: updates.map((w) => w.area.path),
    merged,
    refresh: [...due].filter((p) => !areas.get(p).summary || areas.get(p).patches >= core.REWRITE_AFTER_PATCHES)
      .sort((x, y) => tree.depth.get(y) - tree.depth.get(x) || (x < y ? -1 : 1)),
  };
}

function addAll(area, key, values) {
  const have = valuesOf(area, key);
  for (const value of values) if (!have.has(value)) { have.add(value); area[key] = [...area[key], { value, raw: key === 'concepts' ? conceptLink(value) : value }]; }
}

/** Client areas whose topics, child areas' included, the batch changes and whose live claims are
 * then all restricted. */
async function onlyRestricted(gql, areas, tree, oldTree) {
  const old = new Map(core.areaVariables(oldTree).areas.map((c) => [c.label, c.values.join('\n')]));
  const clients = core.areaVariables(tree).areas.filter((c) => c.values.length && areas.get(c.label).audience === 'client' && c.values.join('\n') !== old.get(c.label));
  if (!clients.length) return [];
  const { query, variables } = core.groupCountsQuery([core.groupCountsCall('held', [core.AREA, ...core.LIVE_KEYS])], { areas: clients });
  return [...core.liveCounts((await gql(query, variables)).held)].filter(([, n]) => n.restricted === n.claims).map(([path]) => path);
}

export async function evolve(root, gql, batch) {
  const plan = await planEvolve(root, gql, batch);
  if (!plan.ok) return plan;
  const { realRoot, steps, ...result } = plan;
  delete result.ok;
  const now = (path) => { const f = readVaultFile(realRoot, path); return f.ok ? f : null; };
  const first = new Map();
  for (const s of steps) if (!first.has(s.path)) first.set(s.path, s);
  const moved = [...first.values()].filter((s) => { const f = now(s.path); return f ? !s.was?.equals(f.bytes) : s.was !== null; });
  if (moved.length) return { ok: false, refused: 'files changed while the batch was being checked; nothing was written', problems: moved.map((s) => `${s.path}: changed on disk; run evolve again`) };
  for (const [i, s] of steps.entries()) {
    const file = join(realRoot, s.path);
    const f = now(s.path);
    if (f ? !s.was?.equals(f.bytes) : s.was !== null) return { ok: false, refused: `${s.path} changed while the batch was being written; ${i} of ${steps.length} changes were made and every topic still has a home`, problems: [`${s.path}: changed on disk; run rzm index, then evolve again with the same batch`] };
    if (s.text === null) { unlinkSync(file); continue; }
    mkdirSync(dirname(file), { recursive: true });
    writeAtomic(file, s.text, f?.mode);
  }
  return { ok: true, ...result };
}
