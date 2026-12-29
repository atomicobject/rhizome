// Building blocks for KB inquiry: search many angles, trace one record, open original passages.
// survey.js, trace.js and passages.js run them as commands. Inline code mode can import and combine them:
//   const { survey, trace, passages } = await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs").href);
// Team use only: results carry raw text and unredacted fields.
import { readEvidence } from '../../read-evidence.mjs';
import { RAW_EVIDENCE_PATH, linkReference, noteBody, resolvePassage, selectLocator, splitLines } from '../../lib/locators-core.mjs';
import { inSelectedProductScope, normalizeAudience } from '../../lib/modeling-core.mjs';
import { computeQuoteHash, parseFrontmatterProducts } from '../../verify-quotes.mjs';
import { isWithdrawn } from '../../../views/knowledge/lib/areas-core.mjs';
import { WORDS_ONLY, isSemanticUnavailable, paginateRoot, queryError } from './kb-read.mjs';
import { projectionScope, resolveReadScope } from './scope.mjs';

const PROVENANCE = 'source:provenanceSource quoteHash:provenanceQuoteHash speaker:provenanceSpeaker';
const CLAIM = `kbId notePath kind predicate headline status validFrom validUntil subjectIds objectIds evidenceIds ${PROVENANCE} at:passageLocator products`;
// Notes that replace a row, by their own word and by the row's. Symbols, so they are never printed: they can belong to another product.
const REPLACED_BY = Symbol('replacedBy');
const OWN_WORD = Symbol('ownWord');
// `links` is what to read of the note's Connections. A field selected twice in one query keeps only one selection.
const assertionWith = (links) => `kbId path kind headline status validFrom validUntil ${PROVENANCE} at:provenanceLocator attributedTo:speaker products
  withdrawnAt supersededBy { notePath } frontmatterSupersededBy connectionsSection { ${links} }
  sourcesSection { citations { recordedLink sources { path products } } }`;
const ASSERTION = assertionWith('content supersededBy { path }');
/** The name inside a link: no brackets, alias, heading, leading dots or extension. */
export const bareLink = (ref) => String(ref).trim().replace(/^\[\[|\]\]$/g, '').replace(/[|#].*$/, '').replace(/^(\.{1,2}\/)+/, '').replace(/\.md$/, '').trim();
const LINK = /\[\[[^\]]+\]\]/g;
/** Each typed line in a Connections section: the links it lists first, then any words after them. A link inside those words only explains. */
const typedLines = (content) => [...(content ?? '').matchAll(/^\s*[-*]\s*([a-z-]+)::(.*)$/gm)].map(([, name, line]) => {
  const [list] = /^(?:(?:[\s,;&]|and\b)*\[\[[^\]]+\]\])*/.exec(line);
  return { edge: name.replace(/-(\w)/g, (_, letter) => letter.toUpperCase()), refs: (list.match(LINK) ?? []).map(bareLink), words: line.slice(list.length).trim() };
});
const bullets = (content) => typedLines(content).flatMap(({ edge, refs }) => refs.map((ref) => [edge, ref]));
const CHECK = 'kbId notePath subjectIds verifiesIds codeRefs latestRun verifiedCommit evalStatus products';
const ITEM = 'kbId notePath kind name status dependsOnIds enforcesIds products';
const RULE = 'kbId notePath title ruleKind severity appliesToIds products';
const SOURCE = 'path kbId headline recordedDate sourcePaths products';
// Each connection an assertion can declare, and what it means from the other end.
const EDGES = { supersedes: 'supersededBy', contradicts: 'contradictedBy', refines: 'refinedBy', resolves: 'resolvedBy', supports: 'supportedBy' };
const INVERSE = { ...EDGES, ...Object.fromEntries(Object.entries(EDGES).map(([edge, back]) => [back, edge])), addressedBy: 'resolves' };
const inFrontmatter = (edge) => `frontmatter${edge[0].toUpperCase()}${edge.slice(1)}`;
const DECLARED = [...Object.keys(EDGES), 'supersededBy', 'resolvedBy', 'supportedBy'];
const PATHS = (edges) => edges.map((edge) => `${edge} { path }`).join(' ');
// References a record authors, and the field that resolves each.
const REFERENCES = { subjects: 'subjectIds', objects: 'objectIds', evidence: 'evidenceIds', dependsOn: 'dependsOnIds', enforces: 'enforcesIds', appliesTo: 'appliesToIds' };
const ENDPOINT = '__typename ... on KbEndpoint { kbId } ... on NoteNode { path } ... on KbClaim { notePath }';
const WITH_STATUS = ['KbClaim', 'KbItem', 'Assertion', 'Artifact', 'Source'];
// A record that proposes or once proposed a replacement has not made it.
const NOT_IN_FORCE = ['draft', 'proposed', 'rejected', 'withdrawn', 'retracted'];
export const inForce = (row) => !isWithdrawn(row) && !NOT_IN_FORCE.includes(String(row.status ?? '').toLowerCase());

/** `incomplete` names each list the engine did not finish and why, so a short list is never read as the whole. */
async function read(rzm, query, variables) {
  const r = await rzm.ontologyQuery({ query, variables });
  if (!r.ok || r.payload?.errors?.length) throw queryError(r.payload?.errors?.[0]?.message ?? r.stderr ?? 'query failed');
  const { typedRoots = {}, warnings = [] } = r.payload.extensions ?? {};
  const unavailable = new Set(warnings.filter((w) => w.code === 'source_unavailable' && w.path?.length === 1).map((w) => w.path[0]));
  const incomplete = Object.fromEntries(Object.entries(typedRoots).filter(([, root]) => root.hasMore || root.status !== 'complete')
    .map(([name, root]) => [name, root.hasMore ? 'more rows' : unavailable.has(name) ? 'source_unavailable' : root.status]));
  return { data: r.payload.data, warnings, incomplete };
}

/** One row shape for claims and assertions, whichever way the note records its speaker, source and lifecycle. */
function normalize(inScope, { path, attributedTo, speaker, sourcesSection, withdrawnAt, supersededBy, frontmatterSupersededBy, connectionsSection, ...row }) {
  const named = [...(connectionsSection?.supersededBy ?? []).map((end) => end.path), ...bullets(connectionsSection?.content).filter(([edge]) => edge === 'supersededBy').map(([, ref]) => ref), ...(frontmatterSupersededBy ?? []).map(bareLink)];
  const replaced = row.status === 'superseded' || named.length > 0;
  const standing = isWithdrawn({ ...row, withdrawnAt }) ? 'withdrawn' : replaced ? 'superseded' : null;
  const cited = sourcesSection?.citations?.[0];
  const source = row.source || cited?.sources?.find((end) => inScope({ notePath: end.path, products: end.products }))?.path || /\[\[([^\]|#]+)/.exec(cited?.recordedLink ?? '')?.[1];
  return {
    ...row,
    notePath: row.notePath ?? path,
    ...(speaker || attributedTo ? { speaker: speaker || attributedTo } : {}),
    ...(source ? { source } : {}),
    // Set when the record no longer stands, by its status or its links. The authored status can lag behind.
    ...(standing ? { standing } : {}),
    ...(standing === 'superseded' && row.status !== 'superseded' ? { [OWN_WORD]: named } : {}),
    ...(supersededBy?.length ? { [REPLACED_BY]: supersededBy.map((section) => section.notePath) } : {}),
  };
}

/** Selected products keep their own and shared records. Client audiences need inquire.js, which redacts. */
async function readScope({ audience, ...args }) {
  if (normalizeAudience(audience) === 'client') throw new Error('This read returns unredacted team records. For a client use inquire.js with "audience": "client".');
  const { selectedProducts, registeredProducts } = resolveReadScope(await projectionScope(), args);
  const inScope = (row) => inSelectedProductScope(row, selectedProducts, registeredProducts);
  const files = new Map();
  /** Reads an original file once. A missing file gives null, and one outside the selected products gives false. */
  const open = (path) => {
    if (!files.has(path)) files.set(path, readEvidence(process.cwd(), path).then(({ content }) => {
      const front = selectedProducts && /\.md$/i.test(path) ? /^\uFEFF?---[ \t]*\r?\n([\s\S]*?)(?:\r?\n(?:---|\.\.\.)[ \t]*(?:\r?\n|$)|$)/.exec(content)?.[1] ?? '' : '';
      const { present, products, unreadable } = parseFrontmatterProducts(front);
      // A `products` key the parser could not place or read keeps the file closed.
      const unsure = unreadable || (!present && /(?:^[ \t]*|[{,]\s*)["']?products["']?\s*:/m.test(front));
      return !unsure && inScope({ notePath: path }) && inScope({ notePath: path, products }) ? content : false;
    }, () => null));
    return files.get(path);
  };
  // A row read without its products cannot be placed, so a scoped read leaves it out.
  const keep = (rows) => rows.filter((row) => row && (!selectedProducts || 'products' in row)).map((row) => normalize(inScope, row)).filter(inScope);
  const tell = (warnings) => (selectedProducts && warnings.length ? [`${warnings.length} index warnings withheld, since they can name other products' records. Read without kbProducts to see them.`] : warnings);
  return { selectedProducts, inScope, open, keep, tell };
}

/** Notes a reference names. A path matches exactly. Otherwise an ID wins over a file name. Several matches are ambiguous. */
function matching(notes, ref) {
  const path = ref.replace(/\.md$/, '');
  for (const test of [
    (note) => note.path.replace(/\.md$/, '') === path || note.sourcePaths?.includes(ref),
    (note) => note.kbId === ref,
    (note) => ref.includes('/') && note.path.replace(/\.md$/, '').endsWith(`/${path}`),
    (note) => !ref.includes('/') && linkReference(note.path) === linkReference(ref),
  ]) {
    const found = notes.filter(test);
    if (found.length) return found;
  }
  return [];
}

/** Finds the notes that references name, without listing every note. */
async function lookup(rzm, root, refs, fields) {
  const found = new Map();
  const unique = [...new Set(refs)];
  for (let i = 0; i < unique.length; i += 40) {
    const batch = unique.slice(i, i + 40);
    const { data, incomplete } = await read(rzm, `query Lookup($refs: [String!]!) {
      ids: ${root}(first: 200, filters: [{field: "kbId", op: in, values: $refs}]) { ${fields} }
      ${root === 'source' ? `raw: source(first: 200, filters: [{field: "sourcePaths", op: in, values: $refs}]) { ${fields} }` : ''}
      ${batch.map((ref, n) => `n${n}: ${root}(first: 20, filters: [{field: "notePath", op: contains, value: ${JSON.stringify(ref.includes('/') ? `${ref.replace(/\.md$/, '')}.md` : `/${linkReference(ref)}.md`)}}]) { ${fields} }`).join('\n')}
    }`, { refs: batch });
    // More than 20 notes with one name is ambiguous whatever the rest are.
    if (incomplete.ids || incomplete.raw) throw new Error(`The ${root} lookup is incomplete: ${JSON.stringify(incomplete)}`);
    const rows = [...new Map(Object.values(data).flat().map((note) => [note.path, note])).values()];
    for (const ref of batch) found.set(ref, matching(rows, ref));
  }
  return found;
}

/**
 * Links that other assertions declare to these notes. The engine resolves a Connections link only when it is alone on its
 * line and names a file, and never resolves frontmatter. So links are read as written, then resolved by name or ID.
 */
async function declaredBy(rzm, paths, ids, edges, n = 0) {
  const [most, mentions] = [Math.max(200, n), Math.max(50, n)];
  const names = new Set([...ids, ...paths.map(linkReference)]);
  const byId = [...new Set(ids)];
  const authored = edges.filter((edge) => DECLARED.includes(edge));
  // For one note ask for its names, in one query, since many traces can run at once. For many notes read every link of the relation.
  const few = names.size <= 2;
  const lanes = few ? authored.flatMap((edge) => [...names].map((name) => [edge, name])) : authored.map((edge) => [edge]);
  const aliases = [
    ...(paths.length ? [`back: assertion(first: ${paths.length}, filters: [{field: "notePath", op: in, values: ${JSON.stringify(paths)}}]) {
      path backlinked(type: "Assertion", first: ${most}) { ... on Assertion { path connectionsSection { content } } } }`] : []),
    ...byId.map((id, i) => `i${i}: assertion(text: ${JSON.stringify(id)}, first: ${mentions}) { path connectionsSection { content } }`),
    ...(few ? lanes.map(([edge, name], i) => `f${i}: assertion(first: ${most}, filters: [{field: "${inFrontmatter(edge)}", op: contains, value: ${JSON.stringify(name)}}]) { path refs: ${inFrontmatter(edge)} }`) : []),
  ];
  const [named, ...pages] = await Promise.all([
    aliases.length ? read(rzm, `{ ${aliases.join('\n')} }`) : { data: {}, incomplete: {} },
    ...(few ? [] : lanes.map(([edge]) => paginateRoot(rzm, 'assertion', `path refs: ${inFrontmatter(edge)}`, { filterArg: `filters: [{field: "${inFrontmatter(edge)}", op: exists}]` }))),
  ]);
  const lists = few ? lanes.map((_, i) => ({ rows: named.data[`f${i}`], truncated: named.incomplete[`f${i}`], error: named.incomplete[`f${i}`] })) : pages;
  const links = [
    ...lists.flatMap(({ rows }, i) => rows.flatMap(({ path, refs }) => (refs ?? []).map((ref) => ({ edge: INVERSE[lanes[i][0]], path, ref: bareLink(ref) })))),
    ...[...new Map([...(named.data.back ?? []).flatMap((note) => note.backlinked), ...byId.flatMap((_, i) => named.data[`i${i}`])].map((row) => [row.path, row])).values()]
      .flatMap(({ path, connectionsSection }) => bullets(connectionsSection?.content).filter(([edge]) => edges.includes(edge)).map(([edge, ref]) => ({ edge: INVERSE[edge], path, ref }))),
  ].filter(({ ref }) => names.has(ref) || names.has(linkReference(ref)));
  const found = links.length ? await lookup(rzm, 'assertion', links.flatMap(({ path, ref }) => [path, ref]), ASSERTION) : new Map();
  const placed = links.map((link) => ({ ...link, row: found.get(link.path)[0], targets: found.get(link.ref) })).filter(({ row }) => row);
  return {
    links: placed.filter(({ targets }) => targets.length === 1).map((link) => ({ ...link, target: link.targets[0].path })),
    unclear: placed.filter(({ targets }) => targets.length > 1),
    incomplete: Object.fromEntries([
      ...lists.flatMap(({ truncated, error }, i) => (truncated ? [[INVERSE[lanes[i][0]], error ?? 'too many links']] : [])),
      ...(named.data.back ?? []).filter((note) => note.backlinked.length === most).map((note) => [`links to ${note.path}`, `first ${most}`]),
      ...byId.flatMap((id, i) => (named.incomplete[`i${i}`] ? [[`links to ${id}`, named.incomplete[`i${i}`] === 'more rows' ? `first ${mentions} mentions` : named.incomplete[`i${i}`]]] : [])),
    ]),
  };
}

/** Marks records that another record in scope replaced, when only the newer one says so. */
async function markReplaced(rzm, keep, rows, n = 0) {
  // A note can name its replacement while that is still a draft.
  const claimed = rows.filter((row) => row[OWN_WORD]);
  const named = claimed.length ? await lookup(rzm, 'assertion', claimed.flatMap((row) => row[OWN_WORD]), 'path kbId status withdrawnAt') : null;
  for (const row of claimed) if (row[OWN_WORD].every((ref) => named.get(ref).length === 1 && !inForce(named.get(ref)[0]))) delete row.standing;
  const open = rows.filter((row) => !row.standing && ('source' in row || 'at' in row));
  if (!open.length) return {};
  // One filter holds under 1,000 values, and each note adds eight spellings.
  if (open.length > 50) {
    const batches = Array.from({ length: Math.ceil(open.length / 50) }, (_, i) => markReplaced(rzm, keep, open.slice(i * 50, i * 50 + 50), n));
    return Object.assign({}, ...await Promise.all(batches));
  }
  const notes = open.filter((row) => row.notePath.endsWith('.md'));
  const ids = [...new Set(open.flatMap((row) => [row.kbId, row.notePath.endsWith('.md') && linkReference(row.notePath)]).filter(Boolean))];
  const owners = [...new Set(notes.flatMap((row) => row[REPLACED_BY] ?? []))];
  const [edges, declared, declaring] = await Promise.all([
    read(rzm, `query Replacing($ids: [String!]!) {
      replacing: kbClaim(first: ${Math.max(200, n)}, filters: [{field: "objectIds", op: in, values: $ids}, {field: "predicate", op: eq, value: "supersedes"}]) {
        kbId notePath status products subjectIds objectIds objects(first: 200) { ${ENDPOINT} }
        subjects(first: 20) { __typename ... on Assertion { withdrawnAt } ${WITH_STATUS.map((type) => `... on ${type} { status }`).join(' ')} } }
    }`, { ids }),
    declaredBy(rzm, notes.map((row) => row.notePath), notes.map((row) => row.kbId).filter(Boolean), ['supersedes'], n),
    owners.length ? read(rzm, `query Owners($paths: [String!]!) { owners: assertion(first: ${owners.length}, filters: [{field: "notePath", op: in, values: $paths}]) { path status withdrawnAt products } }`, { paths: owners }) : { data: { owners: [] }, incomplete: {} },
  ]);
  // Resolved endpoints, since one name can fit two notes. A replacement counts once it is in force.
  const key = (row) => (row.notePath.endsWith('.md') ? row.notePath : `${row.notePath} ${row.kbId}`);
  const made = (edge) => inForce(edge) && (!edge.subjectIds?.length || edge.subjects?.some(inForce));
  // One that names a replacement nobody recorded settles nothing, and the reader has to know.
  const lost = (edge) => inForce(edge) && !made(edge) && edge.subjectIds.length > (edge.subjects?.length ?? 0);
  const replacing = keep(edges.data.replacing);
  const replaced = new Set([
    ...replacing.filter(made).flatMap((edge) => edge.objects ?? []).map((end) => ({ ...end, notePath: end.notePath ?? end.path })).filter((end) => end.notePath).map(key),
    ...declared.links.filter(({ row }) => inForce(row) && keep([row]).length).map((link) => link.target),
  ]);
  const inScope = new Set(keep(declaring.data.owners.filter(inForce)).map((row) => row.notePath));
  for (const row of open) if (replaced.has(key(row)) || row[REPLACED_BY]?.some((path) => inScope.has(path))) row.standing = 'superseded';
  const long = Object.fromEntries(replacing.filter((edge) => edge.objectIds?.length > 200).map((edge) => [edge.kbId, `first 200 of ${edge.objectIds.length}`])
    .concat(replacing.filter(lost).map((edge) => [edge.kbId, `says ${edge.objectIds.join(', ')} was replaced, by a record that was not found`])));
  return Object.fromEntries(Object.entries({ ...edges.incomplete, ...declared.incomplete, ...declaring.incomplete, ...long }).map(([name, why]) => [`replacements (${name})`, why]));
}

const SEARCHED = [['kbClaim', CLAIM], ['assertion', ASSERTION]];
const COMMON = new Set('about after all and any are because been before but can could did does for from had has have how into its not our out over she should that the their them then there they this too was were what when where which who why will with would you your'.split(' '));
const wordsOf = (phrase) => {
  const words = phrase.toLowerCase().split(/\s+/).map((word) => word.replace(/^[^\p{L}\p{N}]+|[^\p{L}\p{N}]+$/gu, '')).filter((word) => word.length > 2 && !COMMON.has(word));
  return words.length ? words : [phrase];
};

/** Word search wants every word of its text in one record, which a phrase rarely meets. So each word is
 * searched alone, and an angle keeps the records that match most of its words, rare ones counting more. */
async function searchWords(rzm, named, perAngle, inScope) {
  const wanted = named.map(([, phrases]) => [...new Set(phrases.flatMap(wordsOf))]);
  const all = [...new Set(wanted.flat())];
  const { data, incomplete, warnings } = await read(rzm, `{ ${all.flatMap((word, i) => SEARCHED.map(([root, fields]) =>
    `w${i}_${root}: ${root}(text: ${JSON.stringify(word)}, first: ${perAngle}) { ${fields} }`)).join('\n')} }`);
  const out = { data: {}, incomplete: {}, warnings };
  for (const [i, words] of wanted.entries()) for (const [root] of SEARCHED) {
    const scored = new Map();
    for (const word of words) {
      const alias = `w${all.indexOf(word)}_${root}`;
      if (incomplete[alias]) out.incomplete[`a${i}_${root}`] = incomplete[alias];
      for (const row of data[alias].filter((row) => inScope({ ...row, notePath: row.notePath ?? row.path }))) {
        const key = `${row.notePath ?? row.path} ${row.kbId}`;
        scored.set(key, { row, score: (scored.get(key)?.score ?? 0) + 1 / data[alias].length });
      }
    }
    const best = [...scored.values()].sort((a, b) => b.score - a.score);
    if (best.length > perAngle) out.incomplete[`a${i}_${root}`] = 'more rows';
    out.data[`a${i}_${root}`] = best.slice(0, perAngle).map(({ row }) => row);
  }
  return out;
}

/**
 * Searches YAML claims and Markdown assertions from every angle at once.
 * `angles` maps a name to phrasings of one idea. A record found from several angles appears once and lists them.
 * Each hit's `raw` is its original file. `unreached` lists sources no hit cites, which are leads for another angle.
 */
export async function survey(rzm, { angles, perAngle = 8, ...args }) {
  const named = Object.entries(angles ?? {}).map(([name, phrases]) => [name, [phrases].flat()]);
  if (!named.length) throw new Error('Pass {"angles": {"<name>": ["<phrase>", "<other phrasing>"]}}');
  const { selectedProducts, inScope, keep, open, tell } = await readScope(args);
  const sources = paginateRoot(rzm, 'source', SOURCE);
  let lane = 'semantic';
  let fallback;
  const found = await read(rzm, `{ ${named.flatMap(([, phrases], i) => SEARCHED.map(([root, fields]) =>
    `a${i}_${root}: ${root}(semantic: ${JSON.stringify(phrases)}, first: ${Number(perAngle)}) { ${fields} }`)).join('\n')} }`).catch(({ message }) => {
    lane = 'text';
    fallback = isSemanticUnavailable(message) ? WORDS_ONLY : `meaning search failed: ${message}`;
    return searchWords(rzm, named, Number(perAngle), inScope);
  });
  const angleOf = (alias) => named[Number(/\d+/.exec(alias)[0])][0];
  const hits = new Map();
  for (const [alias, rows] of Object.entries(found.data)) {
    for (const row of keep(rows)) {
      const hit = hits.get(row.notePath + row.kbId) ?? { angles: [], ...row };
      if (!hit.angles.includes(angleOf(alias))) hit.angles.push(angleOf(alias));
      hits.set(row.notePath + row.kbId, hit);
    }
  }
  const [{ rows, truncated, error }, replacements] = await Promise.all([sources, markReplaced(rzm, keep, [...hits.values()])]);
  const kept = new Set(keep(rows).map((source) => source.notePath));
  const listed = rows.filter((source) => kept.has(source.path));
  const cited = new Set();
  const original = async ({ source, at }) => {
    if (!source) return {};
    const named = matching(rows, source);
    const matches = named.filter((note) => kept.has(note.path));
    for (const match of matches) cited.add(match);
    const isRaw = RAW_EVIDENCE_PATH.test(source);
    const paths = isRaw ? [source] : matches.length === 1 ? matches[0].sourcePaths ?? [] : [];
    const raw = selectLocator(paths, at ?? '').entry ?? paths[0] ?? source;
    const outside = selectedProducts && ((named.length && !matches.length) || !inScope({ notePath: raw }) || (/\.md$/i.test(raw) && RAW_EVIDENCE_PATH.test(raw) && typeof (await open(raw)) !== 'string'));
    return outside ? { source: undefined, at: undefined, raw: 'outside the selected products, or missing' } : { raw };
  };
  const incomplete = { ...replacements };
  for (const [alias, why] of Object.entries(found.incomplete)) incomplete[angleOf(alias)] = [...new Set([...(incomplete[angleOf(alias)]?.split(', ') ?? []), why])].sort().join(', ');
  if (truncated) incomplete['source list'] = error ?? 'too many sources';
  const placed = await Promise.all([...hits.values()].map(async (hit) => ({ ...hit, ...(await original(hit)) })));
  return {
    lane,
    ...(fallback ? { fallback } : {}),
    incomplete,
    warnings: tell(found.warnings),
    hits: placed,
    unreached: listed.filter((source) => !cited.has(source)),
  };
}

/** Opens the original words behind records that carry `source` and `at`. Each record returns text or a `gap`. */
export async function passages(rzm, records, { around = 2, maxLines = 20, ...args } = {}) {
  const { selectedProducts, inScope, keep, open } = await readScope(args);
  const refs = records.map((record) => record.source).filter((ref) => ref && (selectedProducts || !RAW_EVIDENCE_PATH.test(ref)));
  const found = await lookup(rzm, 'source', refs, SOURCE);
  const bodies = new Map();
  const body = (path) => {
    if (!bodies.has(path)) bodies.set(path, read(rzm, 'query Body($path: String!) { source(first: 1, filters: [{field: "notePath", op: eq, value: $path}]) { content } }', { path }).then(({ data }) => data.source[0]?.content ?? ''));
    return bodies.get(path);
  };
  return Promise.all(records.map(async (record) => {
    const { kbId, source, at, quoteHash } = record;
    const gap = (why) => ({ kbId, source, at, gap: why });
    if (!source) return gap('no source recorded');
    const matches = found.get(source) ?? [];
    const allowed = keep(matches);
    const isRaw = RAW_EVIDENCE_PATH.test(source);
    if (!inScope(record) || (isRaw && !inScope({ notePath: source })) || (matches.length && !allowed.length)) return gap('outside the selected products');
    if (!isRaw && allowed.length !== 1) return gap(allowed.length ? `${allowed.length} sources match` : 'no Source matches');
    const paths = isRaw ? [source] : allowed[0].sourcePaths ?? [];
    const chosen = selectLocator(paths, at ?? '');
    let path;
    let text = null;
    let above = 0;
    // An unqualified locator counts in the first file that exists, so another file cannot stand in for one outside the scope.
    for (path of chosen.entry ? [chosen.entry] : paths) if ((text = await open(path)) != null) break;
    if (text === false) return gap('outside the selected products');
    // The Source's locator_scheme is left out: line locators also appear in Sources that declare another scheme.
    let note = '';
    if (!paths.length) {
      // This Source keeps its text in the note. Locators count from the note's body.
      const content = await body(allowed[0].notePath);
      note = noteBody(content);
      above = splitLines(content).length - splitLines(note).length;
    }
    let hit = resolvePassage({ paths, body: note, path: allowed[0]?.notePath }, at ?? '', new Map(text == null ? [] : [[path, text]]));
    if (note) text = note;
    if (hit.status === 'unsupported' && (text ?? note)) hit = timestampPassage(chosen.span, path ?? allowed[0].notePath, text ?? note, quoteHash);
    if (hit.status !== 'resolved') return gap(hit.reason ?? hit.status);
    const lines = splitLines(text);
    const changed = quoteHash && computeQuoteHash(lines.slice(hit.startLine - 1, hit.endLine).join('\n')) !== quoteHash;
    const end = Math.min(hit.endLine, hit.startLine + maxLines - 1);
    return {
      kbId,
      at: `${hit.path}:${above + hit.startLine}${end > hit.startLine ? `-${above + end}` : ''}`,
      ...(end < hit.endLine ? { continuesTo: above + hit.endLine } : {}),
      ...(changed || hit.warning ? { warning: [changed && 'This text does not match the quote hash recorded with the claim', hit.warning].filter(Boolean).join('. ') } : {}),
      text: lines.slice(Math.max(0, hit.startLine - 1 - around), end + around).join('\n'),
    };
  }));
}

/** Finds the lines a time locator names. One time can sit on several lines, so the recorded hash decides when it can. */
function timestampPassage(span, path, text, quoteHash) {
  const lines = splitLines(text);
  // `0:19:22`, `00:19:22` and `19:22` are one time.
  const times = (text) => (text.match(/\d+(?::\d{2}){1,2}/g) ?? []).map((time) => time.split(':').reduce((sum, part) => sum * 60 + Number(part), 0));
  const [from, to] = times(span);
  const having = (time) => lines.flatMap((line, i) => (times(line).includes(time) ? [i] : []));
  // A line that opens with the time is spoken then. Other lines mention it, or are a caption that ends there.
  const opens = (i) => /^\W*\d+:\d{2}/.test(lines[i]) && times(lines[i])[0] === from;
  const starts = having(from).sort((a, b) => opens(b) - opens(a));
  if (!starts.length) return { status: 'unresolved', reason: 'that time is not in the file' };
  const found = (first, last, warning) => ({ status: 'resolved', path, startLine: first + 1, endLine: last + 1, ...(warning ? { warning } : {}) });
  const ends = to === undefined ? [] : having(to);
  if (quoteHash) {
    for (const first of starts) {
      // The quoted words end near the line with the end time, or soon after the start.
      const near = new Set([...Array(80).keys()].map((n) => first + n).concat(ends.flatMap((end) => [...Array(8).keys()].map((n) => end + n))));
      for (const last of near) if (last >= first && last < lines.length && computeQuoteHash(lines.slice(first, last + 1).join('\n')) === quoteHash) return found(first, last);
    }
  }
  const [first] = starts;
  const caption = lines[first].includes('-->');
  // The time a line is spoken at. Later turns are written like the first one, so `12:00 noon` on a wrapped line is not a turn after `[00:01]`.
  const shape = (line) => /^(\W*)\d+(?::\d{2}){1,2}(\W?)/.exec(line)?.slice(1).join('');
  const marked = (i) => (i < lines.length && (caption ? lines[i].includes('-->') : shape(lines[i]) !== undefined && shape(lines[i]) === shape(lines[first])) ? times(lines[i])[0] : null);
  // Turns run forward, so a time that later lines step back from was only mentioned.
  const spoken = (i) => {
    const time = marked(i);
    const steps = [...Array(10).keys()].map((n) => marked(i + 1 + n)).filter((next) => next !== null);
    return time !== null && steps.some((next) => next >= from && next < time) ? null : time;
  };
  // The span runs until someone speaks after its end. A time mentioned in speech does not end it.
  let last = first;
  let after;
  while (last + 1 < lines.length) {
    const next = spoken(last + 1);
    if (next !== null && (to === undefined || next < from || (caption ? next >= to : next > to))) { after = next; break; }
    last += 1;
  }
  while (last > first && !lines[last].trim()) last -= 1;
  const whole = to === undefined || ends.length > 0 || after > to;
  const unsure = !opens(first) || starts.filter(opens).length > 1 || after < from;
  return found(first, last, !whole ? 'Only the start time was found. Read on from this line' : unsure ? 'That time is on several lines, or only mentioned in one. Check that this is the passage' : '');
}

/** Reads claims and assertions by exact ID, ready for `passages`. */
export async function records(rzm, ids, args = {}) {
  if (ids.length > 400) return [...await records(rzm, ids.slice(0, 400), args), ...await records(rzm, ids.slice(400), args)];
  const { keep } = await readScope(args);
  const { data, incomplete } = await read(rzm, `query Records($ids: [String!]!, $n: Int!) {
    claims: kbClaim(first: $n, filters: [{field: "kbId", op: in, values: $ids}]) { ${CLAIM} }
    assertions: assertion(first: $n, filters: [{field: "kbId", op: in, values: $ids}]) { ${ASSERTION} }
  }`, { ids, n: ids.length * 2 });
  if (Object.keys(incomplete).length) throw new Error(`Record lookup is incomplete: ${JSON.stringify(incomplete)}`);
  return keep([...data.claims, ...data.assertions]);
}

/**
 * Follows one record: what it is, claims about it, what answered or replaced them, the rules and components it
 * touches, the checks on all of those, and the original passages.
 * An `incoming` claim is `direct` when it points at this record rather than at a claim or rule it touches.
 * `gaps` compares authored IDs with what resolved. `incomplete` names lists that have more rows. `first` widens them all.
 */
export async function trace(rzm, { id, first = 12, ...args }) {
  if (!id) throw new Error('Pass {"id": "<kbId>"}. Find IDs with survey.js.');
  const { keep, tell } = await readScope(args);
  const n = Number(first);
  const eq = `filters: [{field: "kbId", op: eq, value: $id}]`;
  const ends = (...fields) => fields.map((field) => `${field}(first: ${n}) { ${field === 'enforces' ? 'kbId' : ENDPOINT} }`).join(' ');
  // A Markdown assertion can be cited by its file name instead of an authored id.
  const NOTE = `${assertionWith(`content ${PATHS(Object.keys(INVERSE))} corroboratedBy { ${SOURCE} }`)} frontmatterCorroboratedBy
    ${Object.values(EDGES).map((edge) => `${edge} { notePath }`).join(' ')} ${DECLARED.map(inFrontmatter).join(' ')}`;
  const start = await read(rzm, `query Start($id: String!, $path: String!) {
    item: kbItem(first: 2, ${eq}) { ${ITEM} ${ends('dependsOn', 'enforces')} } rule: kbRule(first: 2, ${eq}) { ${RULE} ${ends('appliesTo')} }
    claim: kbClaim(first: 2, ${eq}) { ${CLAIM} ${ends('subjects', 'objects', 'evidence')} } assertion(first: 2, ${eq}) { ${NOTE} }
    named: assertion(first: 9, filters: [{field: "notePath", op: contains, value: $path}]) { ${NOTE} }
  }`, { id, path: `/${linkReference(id)}.md` });
  const roots = ['item', 'rule', 'claim', 'assertion'];
  // An ID wins over a file name.
  if (!roots.some((root) => keep(start.data[root]).length)) start.data.assertion = matching(start.data.named, id);
  const focus = roots.flatMap((root) => keep(start.data[root]).map((row) => ({ type: root, ...row })));
  if (focus.length > 1) {
    const which = focus.map(({ type, kbId, notePath, headline, status, standing }) => ({ type, kbId, notePath, headline, status, standing }));
    return { focus: which, gap: 'Several records share this ID', incomplete: start.incomplete, warnings: tell(start.warnings) };
  }
  const { ...subject } = focus[0] ?? {};
  const note = subject.type === 'assertion' ? start.data.assertion.find((row) => row.path === subject.notePath) : null;
  for (const edge of [...DECLARED, 'corroboratedBy']) delete subject[inFrontmatter(edge)];
  for (const edge of Object.values(EDGES)) delete subject[edge];
  const self = [...new Set([id, subject.kbId, note && linkReference(note.path)])].filter(Boolean);

  const about = await read(rzm, `query About($ids: [String!]!) {
    claims: kbClaim(first: ${n}, filters: [{field: "subjectIds", op: in, values: $ids}]) { ${CLAIM} ${ends('subjects', 'objects', 'evidence')} }
  }`, { ids: self });
  const linked = note ? await connections(rzm, keep, note, n) : { rows: [], gaps: [], incomplete: {} };
  const claims = keep(about.data.claims);
  if (!focus.length && !claims.length) {
    const incomplete = { ...start.incomplete, ...about.incomplete };
    const sure = !Object.keys(incomplete).length;
    return { gap: sure ? `No record in scope has the ID ${id}. Find it with survey.js.` : `The lookup of ${id} did not finish, so it may exist.`, incomplete, warnings: tell([...start.warnings, ...about.warnings]) };
  }

  const SUBJECT = `${ENDPOINT} ... on KbClaim { ${CLAIM} ${ends('evidence')} } ... on Assertion { ${ASSERTION} } ... on KbEvidence { products } ... on Artifact { status products } ... on Source { status } ... on KbItem { name status notePath products }
    ${['KbRule', 'KbAttribute', 'KbTransition', 'KbCheck'].map((type) => `... on ${type} { notePath products }`).join(' ')}`;
  const ids = [...new Set([...self, ...(subject.enforcesIds ?? []), ...(subject.objectIds ?? []), ...claims.flatMap((c) => [c.kbId, ...(c.objectIds ?? [])])])].filter(Boolean);
  const links = await read(rzm, `query Links($ids: [String!]!, $self: [String!]!) {
    incoming: kbClaim(first: ${n}, filters: [{field: "objectIds", op: in, values: $ids}]) { ${CLAIM} ${ends('evidence')} subjects(first: ${n}) { ${SUBJECT} } objects(first: 200) { ${ENDPOINT} } }
    dependents: kbItem(first: ${n}, filters: [{field: "dependsOnIds", op: in, values: $ids}]) { ${ITEM} }
    applicable: kbRule(first: ${n}, filters: [{field: "appliesToIds", op: in, values: $self}]) { ${RULE} }
    rules: kbRule(first: ${n}, filters: [{field: "kbId", op: in, values: $ids}]) { ${RULE} }
  }`, { ids, self });
  const known = new Set([...self, ...claims.map((c) => c.kbId)]);
  const incoming = keep(links.data.incoming).filter((c) => !known.has(c.kbId));
  const dependents = keep(links.data.dependents);
  const rules = [...new Map(keep([...links.data.rules, ...links.data.applicable]).map((r) => [r.kbId, r])).values()];
  const responses = [...new Map(keep(incoming.flatMap((c) => c.subjects ?? [])).filter((s) => !known.has(s.kbId)).map((s) => [s.notePath + s.kbId, s])).values()];

  const targets = [...new Set([...ids, ...incoming.flatMap((c) => [c.kbId, ...(c.subjectIds ?? [])]),
    ...dependents.flatMap((i) => [i.kbId, ...(i.enforcesIds ?? [])]), ...rules.map((r) => r.kbId)])].filter(Boolean);
  const proof = await read(rzm, `query Proof($ids: [String!]!) {
    about: kbCheck(first: ${n}, filters: [{field: "subjectIds", op: in, values: $ids}]) { ${CHECK} }
    verifying: kbCheck(first: ${n}, filters: [{field: "verifiesIds", op: in, values: $ids}]) { ${CHECK} }
  }`, { ids: targets });

  const incomplete = { ...start.incomplete, ...about.incomplete, ...linked.incomplete, ...links.incomplete };
  for (const [name, why] of Object.entries(proof.incomplete)) incomplete[`checks (${name})`] = why;
  const gaps = [...linked.gaps];
  // One name can fit two notes, so what an edge points at is what it resolved to.
  const isFocus = (end) => end.kbId === subject.kbId && (end.notePath ?? end.path ?? subject.notePath) === subject.notePath;
  for (const claim of incoming) if (focus[0] ? claim.objects?.some((end) => end && isFocus(end)) : claim.objectIds.includes(id)) claim.direct = true;
  for (const record of [subject, ...claims, ...incoming, ...responses]) {
    for (const [field, ids] of Object.entries(REFERENCES)) {
      if (!(field in record)) continue;
      const rows = (record[field] ?? []).filter(Boolean);
      const authored = record[ids] ?? [];
      const unresolved = authored.filter((key) => rows.filter((r) => r.kbId === key || linkReference(r.notePath ?? r.path ?? '') === key).length !== 1);
      if (authored.length > n && unresolved.length) incomplete[`${record.kbId}.${field}`] = `first ${rows.length} of ${authored.length}`;
      else if (unresolved.length) gaps.push({ record: record.kbId, field, unresolved });
      delete record[field];
    }
  }
  const related = keep(linked.rows);
  Object.assign(incomplete, await markReplaced(rzm, keep, [subject, ...claims, ...incoming, ...responses, ...related].filter((row) => row.notePath), n));
  // A claim that only links two records has no passage of its own.
  const quotable = [subject, ...claims, ...incoming, ...responses, ...related].filter((row) => row.source || (row.headline && !row.predicate && row.type !== 'item' && row.edge !== 'corroboratedBy'));
  return {
    ...(focus[0] ? {} : { gap: `No record in scope has the ID ${id}. These claims name it.` }),
    focus: focus[0] ? subject : null, connections: related, claims, incoming, responses, rules, dependents,
    checks: [...new Map(keep([...proof.data.about, ...proof.data.verifying]).map((c) => [c.notePath + c.kbId, c])).values()],
    passages: await passages(rzm, [...new Map(quotable.map((row) => [row.notePath + row.kbId, row])).values()], { around: 0, maxLines: 8, ...args }),
    gaps, incomplete,
    warnings: tell([...start.warnings, ...about.warnings, ...links.warnings, ...proof.warnings]),
  };
}

/**
 * Assertions linked to this note by the relations in EDGES, whichever end declares them, and Sources that corroborate it.
 * `edge` reads from this note: `supersededBy` means the row replaced it.
 */
async function connections(rzm, keep, note, n) {
  const section = note.connectionsSection ?? {};
  const authored = (edge) => (note[inFrontmatter(edge)] ?? []).map(bareLink);
  const label = (edge) => (edge === 'addressedBy' ? 'resolvedBy' : edge);
  // The section lists only links that resolved, so its text shows which did not.
  const loose = bullets(section.content).filter(([edge, ref]) => (edge in INVERSE || edge === 'corroboratedBy') && !matching(section[edge] ?? [], ref).length);
  const mine = [...DECLARED.flatMap((edge) => authored(edge).map((ref) => [edge, ref])), ...loose.filter(([edge]) => edge in INVERSE).map(([edge, ref]) => [label(edge), ref])];
  const witnesses = [...authored('corroboratedBy'), ...loose.filter(([edge]) => edge === 'corroboratedBy').map(([, ref]) => ref)];
  // Lines that are not only a list of links. They may name something the list does not.
  const unread = typedLines(section.content).filter(({ edge, refs, words }) => (edge in INVERSE || edge === 'corroboratedBy') && (refs.length ? words.includes('[[') : words));
  const explained = unread.flatMap(({ words }) => (words.match(LINK) ?? []).map(bareLink));
  const resolved = [
    ...Object.keys(INVERSE).flatMap((edge) => (section[edge] ?? []).map((row) => [label(edge), row.path])),
    ...Object.values(EDGES).flatMap((edge) => (note[edge] ?? []).map((row) => [edge, row.notePath])),
  ];
  const [found, declared, sources] = await Promise.all([
    lookup(rzm, 'assertion', [...[...mine, ...resolved].map(([, ref]) => ref), ...explained], ASSERTION),
    declaredBy(rzm, [note.path], [note.kbId].filter(Boolean), Object.keys(INVERSE), n),
    lookup(rzm, 'source', [...witnesses, ...explained], SOURCE),
  ]);
  const one = (rows) => (rows?.length === 1 ? rows[0] : null);
  const edges = [
    ...[...mine, ...resolved].map(([edge, ref]) => [edge, one(found.get(ref))]),
    ...declared.links.filter((link) => link.target === note.path).map((link) => [link.edge, link.row]),
    ...[...(section.corroboratedBy ?? []), ...witnesses.map((ref) => one(sources.get(ref)))].map((row) => ['corroboratedBy', row]),
  ].filter(([, row]) => row && row.path !== note.path);
  // The words of this note can name another product's note.
  const said = (words) => words.replace(LINK, (link) => {
    const named = [found, sources].flatMap((notes) => notes.get(bareLink(link)));
    return named.length && !keep(named).length ? '[[a note outside the selected products]]' : link;
  });
  const unresolved = [...unread.map(({ edge, words }) => [label(edge), said(words)]), ...mine.filter(([, ref]) => !one(found.get(ref))), ...witnesses.filter((ref) => !one(sources.get(ref))).map((ref) => ['corroboratedBy', ref])];
  return {
    rows: [...new Map(edges.map(([edge, row]) => [edge + row.path, { edge, ...row }])).values()],
    gaps: [
      ...unresolved.map(([field, ref]) => ({ record: note.kbId ?? note.path, field, unresolved: [ref] })),
      ...keep(declared.unclear.map(({ row, ref, edge }) => ({ ...row, ref, edge }))).map((row) => ({ record: row.kbId ?? row.notePath, field: INVERSE[row.edge], unresolved: [row.ref] })),
    ],
    incomplete: declared.incomplete,
  };
}

/** Drops empty fields and hashes so a result spends its bytes on content. Empty lists stay, since "none found" is an answer. */
export const tidy = (value) => JSON.parse(JSON.stringify(value, (key, v) => (v === null || v === '' || key === 'quoteHash' ? undefined : v)));
