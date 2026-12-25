// Building blocks for changing Concepts safely: find overlaps, record what links where, reconcile evidence, compare.
// concept-overlaps.js, concept-snapshot.js, evidence-reconcile.js and concept-verify.js run them as commands. Inline:
//   const kb = await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/stewardship.mjs").href);
// Read-only, for the team, in a KB that holds one product. Every read refuses a client audience or a shared KB.
// These compare records and links. They never decide whether two Concepts mean the same thing.
import { createHash, randomUUID } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { parseFrontmatterProducts } from '../../verify-quotes.mjs';
import { parseModelYaml } from '../../lib/model-yaml.mjs';
import { readEvidence } from '../../read-evidence.mjs';
import { linkReference, RAW_EVIDENCE_PATH } from '../../lib/locators-core.mjs';
import { passages, records, trace } from './evidence.mjs';
import { discoverProjectGraphTypes, queryError } from './kb-read.mjs';
import { projectionScope } from './scope.mjs';

export const LIMITS = { concepts: 20, names: 40, ids: 12, links: 200, members: 1000 };
const VERSION = 1;
const SPINE = ['Assertion', 'Source', 'Concept', 'Artifact', 'Area', 'Neighborhood'];
const SUMMARIES = ['Area', 'Neighborhood', 'Artifact'];
const CONCEPT_PATH = /^(?!.*\/\.\.?\/)concepts\/[^\n\r]{1,300}\.md$/;
// What a rewrite can lose without breaking a link. Claims get theirs from `records`.
const FIELDS = {
  KbClaim: 'statement subkind sensitivity products confidence attestation ownerIds decidedOn deciders due when closedOn reopeningCondition observed expected codeRefs',
  KbItem: 'name kind status mode owner parentIds conceptIds handledByIds dependsOnIds enforcesIds governedByIds automatesIds carriesIds codeRefs',
  KbRule: 'title ruleKind severity confirmationStatus condition action exception appliesToIds sourceSystemIds targetSystemIds codeRefs',
  KbAttribute: 'name summary dataType cardinality nullable keyRole ownerIds referencesEntityIds sourceColumns',
  KbTransition: 'name guard effect behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
  KbCheck: 'title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit subjectIds verifiesIds evidenceIds codeRefs',
};
const EVIDENCE = ['source', 'at', 'quoteHash', 'evidenceIds', 'standing', 'replacedBy', 'status', 'validFrom', 'validUntil'];
const CLAIM_FIELDS = ['kind', 'predicate', 'headline', 'speaker', 'subjectIds', 'objectIds', ...EVIDENCE];
const ASSERTION_LINKS = ['frontmatterContradicts', 'frontmatterSupersedes', 'frontmatterSupersededBy'];
const COMPARED = [...new Set(['notePath', ...ASSERTION_LINKS, 'connectionsHash', ...CLAIM_FIELDS, ...Object.values(FIELDS).flatMap((fields) => fields.split(' '))])];
const ancestor = (depth) => `path kbId title summarizedAt${depth ? ` parent { ${ancestor(depth - 1)} }` : ''}`;
const SUMMARY = { Area: ancestor(5), Neighborhood: 'path kbId title summarizedAt members', Artifact: 'path kbId title: name' };

const unique = (values) => [...new Set(values)];
const list = (value) => [value ?? []].flat();
const chunks = (values, size) => Array.from({ length: Math.ceil(values.length / size) }, (_, i) => values.slice(i * size, i * size + size));
const present = (row) => Object.fromEntries(Object.entries(row).filter(([, value]) => value != null && value !== '' && !(Array.isArray(value) && !value.length)));

/** One query. `incomplete` names every root the engine did not finish. */
async function ask(rzm, query, variables) {
  const r = await rzm.ontologyQuery({ query, variables });
  if (!r.ok || r.payload?.errors?.length) throw queryError(r.payload?.errors?.[0]?.message ?? r.stderr ?? 'query failed');
  const { typedRoots = {}, warnings = [] } = r.payload.extensions ?? {};
  const incomplete = Object.fromEntries(Object.entries(typedRoots).filter(([, root]) => root.hasMore || root.status !== 'complete')
    .map(([name, root]) => [name, root.hasMore ? 'more rows' : root.status]));
  return { data: r.payload.data, incomplete, warnings: warnings.map((warning) => warning.message ?? JSON.stringify(warning)), codes: warnings.map((warning) => warning.code) };
}

// The lightweight product scanner ignores indented keys. Require both parsers to agree
// before using Markdown with frontmatter. Unsupported syntax is never treated as shared.
function productHeader(text) {
  const header = /^\uFEFF?---[ \t]*\r?\n([\s\S]*?)\r?\n---[ \t]*(?:\r?\n|$)/.exec(text);
  if (!header) return /^\uFEFF?\s*---/.test(text) ? null : {};
  try {
    const parsed = parseModelYaml(header[1]);
    const check = parseFrontmatterProducts(header[1]);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed) || check.unreadable ||
        JSON.stringify(list(parsed.products)) !== JSON.stringify(check.products ?? [])) return null;
    return parsed;
  } catch {
    return null;
  }
}

// The inquiry reader already filters simple product declarations. Recheck only the raw
// Markdown attachments that would be quoted, once per file, without exposing rejected text.
async function checkAttachments(rows, kbProducts) {
  const checked = new Map();
  for (const row of rows) {
    if (!row.text) continue;
    const path = row.at?.replace(/:\d+(?:-\d+)?$/, '');
    if (!RAW_EVIDENCE_PATH.test(path) || !/\.md$/i.test(path)) continue;
    if (!checked.has(path)) {
      const header = await readEvidence(process.cwd(), path).then(({ content }) => productHeader(content), () => null);
      checked.set(path, !!header && list(header.products).every((p) => p === '*' || kbProducts.includes(p)));
    }
    if (!checked.get(path)) {
      delete row.text;
      row.gap = 'attachment product scope could not be confirmed';
    }
  }
}

/** Refuses anything but a team read of a one-product KB, using registry and indexed tags. Scope raw reads too. */
async function openTeamKb(rzm, { audience, product, products, kbProducts, aoProducts }) {
  if (![undefined, null, 'team', 'internal'].includes(audience)) throw new Error('This read is for the team only. For client work, follow the audience and product restrictions in references/inquire.md.');
  if (list([product, products, kbProducts, aoProducts].flat()).some(Boolean)) throw new Error('This read takes no product filter. It works only in a KB that holds one product. For team evidence, use trace.js with "kbProducts".');
  const shared = new Error('This KB holds more than one product, so this read is refused. For team evidence, use survey.js or trace.js with "kbProducts".');
  if ((await projectionScope()).kind !== 'single') throw shared;
  // projectionScope only recognizes simple lists. Registries may also use multiline YAML.
  const registry = await readFile('.kb/config/vault.md', 'utf8').catch((error) => {
    if (error.code !== 'ENOENT') throw shared;
    return '';
  });
  if (registry) {
    const header = productHeader(registry);
    if (!header || !/^\uFEFF?---/.test(registry) || list(header.products).length || header.productMode === 'multi') throw shared;
  }
  const { projectGraphSpecs: types } = await discoverProjectGraphTypes(rzm, new Set());
  if (!types.some((type) => type.name === 'KbClaim')) throw new Error('The KB record types could not be listed. Run rzm index and check that the kb schema is installed.');
  const tagged = [...SPINE, ...types.filter((type) => / products\b/.test(type.selection)).map((type) => type.name)];
  const { data } = await ask(rzm, `{ ${tagged.map((type) => `${type}: groupCounts(type: "${type}", by: [{field: "products"}]) { truncated groups { values } }`).join('\n')} }`);
  const slugs = new Set(Object.values(data).flatMap((counts) => counts.groups.flatMap((group) => group.values.flat())).filter((slug) => slug && slug !== '*'));
  if (slugs.size > 1 || Object.values(data).some((counts) => counts.truncated)) throw shared;
  // An empty selection disables filtering in the inquiry readers. With no indexed product,
  // select a fresh nonmatching key so that only untagged and shared attachments can pass.
  const selected = slugs.size ? [...slugs] : [randomUUID()];
  return { types: types.map((type) => ({ name: type.name, fields: FIELDS[type.name] ?? 'title' })), kbProducts: selected };
}

function conceptPaths(paths) {
  const wanted = unique(list(paths));
  const bad = wanted.some((path) => typeof path !== 'string' || !CONCEPT_PATH.test(path));
  if (!wanted.length || bad) throw new Error('Pass {"concepts": ["concepts/<slug>.md"]}. Each must be a note path under concepts/.');
  if (wanted.length > LIMITS.concepts) throw new Error(`Pass at most ${LIMITS.concepts} Concepts at a time.`);
  return wanted;
}

const inbound = (type, fields, first = LIMITS.links) => `${type}: neighborhood(direction: INBOUND, type: "${type}", first: ${first}) {
  truncated edges { relation target { ref } } nodes { __typename ref { ref } ... on ${type} { ${fields} } } }`;
const keyOf = (type, row) => `${type}:${row.kbId || row.path || row.ref?.ref}`;

/**
 * Records what each named Concept holds now, keyed by Concept path.
 * `links` are the Concept's direct references, one per type, ID and relation. `records` holds each linked record once.
 * `complete` is false when anything is missing, ambiguous, capped or unresolved. Take one before editing and pass it to `verifyChange`.
 */
export async function conceptSnapshot(rzm, { concepts, ...args }) {
  const paths = conceptPaths(concepts);
  return snapshot(rzm, await openTeamKb(rzm, args), paths);
}

async function snapshot(rzm, { types, kbProducts }, paths) {
  const takenAt = new Date().toISOString();
  const MEMBERS = `(first: ${LIMITS.members}) { path kbId confidence attestation sensitivity products ${ASSERTION_LINKS.join(' ')} }`;
  const found = await ask(rzm, `query Concepts($paths: [String!]!) {
    concept(first: ${paths.length}, filters: [{field: "notePath", op: in, values: $paths}]) {
      path kbId name headline aliases content
      linkedAssertions${MEMBERS} linkingAssertions${MEMBERS} linkedAssertionsCount linkingAssertionsCount
      ${types.map((type) => inbound(type.name, `kbId notePath ${type.fields}`)).join('\n')}
      ${SUMMARIES.map((type) => inbound(type, SUMMARY[type])).join('\n')}
      ${inbound('Concept', 'path kbId name')}
    } }`, { paths });
  const incomplete = { ...found.incomplete };
  const gaps = [...found.warnings];
  const ambiguous = [];
  const out = {};
  const held = {};
  const hold = (type, { __typename, ref, path, notePath, parent, ...row }) => {
    const key = keyOf(type, { ...row, path, ref });
    const record = present({ type, id: row.kbId || path || ref?.ref, notePath: notePath ?? path, ...row, parent: parent?.path });
    delete record.kbId;
    if (held[key] && held[key].notePath !== record.notePath) ambiguous.push(`${key} is in both ${held[key].notePath} and ${record.notePath}`);
    held[key] ??= record;
    if (parent) {
      if (type === 'Area') hold('Area', parent);
    } else if (type === 'Area' && parent === undefined) gaps.push(`${path} has more ancestors than were read`);
    return key;
  };
  for (const row of found.data.concept) {
    const links = [];
    for (const relation of ['linkedAssertions', 'linkingAssertions']) {
      for (const member of row[relation] ?? []) links.push({ record: hold('Assertion', member), relation });
      const omitted = row[`${relation}Count`] - (row[relation]?.length ?? 0);
      if (omitted) incomplete[`${row.path} ${relation}`] = `${omitted} not read`;
    }
    for (const type of [...types.map((each) => each.name), ...SUMMARIES, 'Concept']) {
      const nodes = new Map(row[type].nodes.map((node) => [node.ref.ref, node]));
      if (row[type].truncated) incomplete[`${row.path} ${type}`] = `more than ${LIMITS.links} references`;
      for (const { relation, target } of row[type].edges) {
        const node = nodes.get(target.ref);
        if (!node) gaps.push(`${row.path}: a ${type} ${relation} reference did not resolve to a record`);
        else if (node.path !== row.path) links.push({ record: hold(type, node), relation });
      }
    }
    out[row.path] = present({
      id: row.kbId, name: row.name, headline: row.headline, aliases: row.aliases,
      textHash: createHash('sha256').update(row.content ?? '').digest('hex'),
    });
    out[row.path].links = [...new Map(links.map((link) => [`${link.record} ${link.relation}`, link])).values()];
  }

  const known = Object.values(held);
  const members = known.filter((record) => record.type === 'Assertion').map((record) => record.notePath);
  const claims = known.filter((record) => ['Assertion', 'KbClaim'].includes(record.type));
  const ids = unique(claims.map((record) => record.id).filter((id) => id && !id.endsWith('.md')));
  const [evidence, twins, ...cited] = await Promise.all([
    ids.length ? records(rzm, ids, { kbProducts }) : [],
    found.data.concept.length ? ask(rzm, `query Twins($ids: [String!]!) {
      ids: concept(first: 200, filters: [{field: "kbId", op: in, values: $ids}]) { path kbId }
      ${found.data.concept.map((row, i) => `s${i}: concept(first: 20, filters: [{field: "notePath", op: contains, value: ${JSON.stringify(`/${linkReference(row.path)}.md`)}}]) { path kbId }`).join('\n')}
    }`, { ids: found.data.concept.map((row) => row.kbId).filter(Boolean) }) : { data: {}, incomplete: {} },
    ...chunks(members, 200).map((batch) => ask(rzm, `query Cited($paths: [String!]!) {
      cited: assertion(first: ${batch.length}, filters: [{field: "notePath", op: in, values: $paths}]) { path kbId connectionsSection { content } supersededBy(first: ${LIMITS.links + 1}) { notePath } ${SUMMARIES.map((type) => inbound(type, SUMMARY[type], 50)).join('\n')} }
    }`, { paths: batch })),
  ]);

  const rowsOf = Map.groupBy(evidence, (row) => row.kbId);
  for (const record of claims) {
    const rows = rowsOf.get(record.id) ?? [];
    const row = rows.find((each) => each.notePath === record.notePath);
    if (rows.length > 1) ambiguous.push(`${rows.length} records share the ID ${record.id}`);
    if (row) Object.assign(record, present(Object.fromEntries(CLAIM_FIELDS.map((field) => [field, row[field]]))));
    else gaps.push(`${record.notePath}: evidence not read, because ${record.type} ${record.id} has no unique authored ID`);
  }
  for (const row of found.data.concept) {
    const names = new Set([row.kbId, linkReference(row.path)].filter(Boolean));
    const same = unique(Object.values(twins.data).flat().filter((other) => other.path !== row.path && (names.has(other.kbId) || names.has(linkReference(other.path)))).map((other) => other.path));
    if (same.length) ambiguous.push(`${row.path} shares its ID or file name with ${same.join(', ')}`);
  }
  for (const { data, incomplete: short, warnings } of cited) {
    gaps.push(...warnings);
    for (const [name, why] of Object.entries(short)) incomplete[`citations (${name})`] = why;
    for (const row of data.cited) {
      // Inquiry can hide reverse links in its normalized row. Preserve the actual
      // links here in the team-only snapshot, independently of the inquiry display.
      const member = held[keyOf('Assertion', row)];
      if (row.connectionsSection?.content) member.connectionsHash = createHash('sha256').update(row.connectionsSection.content).digest('hex');
      const replacements = row.supersededBy ?? [];
      if (replacements.length > LIMITS.links) incomplete[`${row.path} replacements`] = `more than ${LIMITS.links}`;
      if (replacements.length) member.replacedBy = unique(replacements.map((section) => section.notePath));
      const citedBy = SUMMARIES.flatMap((type) => {
        if (row[type].truncated) incomplete[`${row.path} cited by ${type}`] = 'more than 50';
        return row[type].nodes.map((node) => hold(type, node));
      });
      if (citedBy.length) member.citedBy = unique(citedBy);
    }
  }
  gaps.push(...(twins.warnings ?? []));
  for (const [name, why] of Object.entries(twins.incomplete)) incomplete[`Concept identity (${name})`] = why;
  const missing = paths.filter((path) => !out[path]);
  return {
    version: VERSION, takenAt, requested: paths,
    complete: !(missing.length || ambiguous.length || gaps.length || Object.keys(incomplete).length),
    missing, ambiguous: unique(ambiguous), incomplete, gaps: unique(gaps), concepts: out, records: held,
  };
}

const plain = (name) => String(name).toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ').trim().split(' ').map((word) => (word.length > 3 ? word.replace(/s$/, '') : word)).join(' ');
/** `Return crate (RC)` is known as itself, `return crate` and `rc`. */
const spellings = (names) => unique(names.filter(Boolean).flatMap((name) => [name, ...String(name).split(/[()]/)]).map(plain).filter(Boolean));

/**
 * Lists Concepts that might overlap the named Concepts, or proposed `names`, with the reason for each.
 * Reasons are a shared or similar name, shared Assertions, shared claims, and nearby meaning where search has it.
 * These are leads. An empty list means none of these signals fired, not that no overlap exists.
 */
export async function conceptOverlaps(rzm, { concepts, names, ...args }) {
  await openTeamKb(rzm, args);
  return overlapsFor(rzm, concepts, names);
}

async function overlapsFor(rzm, concepts, names) {
  const paths = concepts === undefined && list(names).length ? [] : conceptPaths(concepts);
  if (list(names).length > LIMITS.names || list(names).some((name) => typeof name !== 'string' || !name.trim() || name.length > 300)) {
    throw new Error(`Pass up to ${LIMITS.names} names, each 1 to 300 characters.`);
  }
  const CARD = 'path kbId name aliases';
  const SHARED = `(first: ${LIMITS.links}) { path kbId memberConcepts { ${CARD} } }`;
  const start = paths.length ? await ask(rzm, `query Named($paths: [String!]!) {
    concept(first: ${paths.length}, filters: [{field: "notePath", op: in, values: $paths}]) { ${CARD} headline
      linkedAssertions${SHARED} linkingAssertions${SHARED} linkedAssertionsCount linkingAssertionsCount
      ${inbound('KbClaim', `kbId ${['subjects', 'objects'].map((field) => `${field}(first: 50) { ... on Concept { ${CARD} } }`).join(' ')} subjectIds objectIds`)}
    } }`, { paths }) : { data: { concept: [] }, incomplete: {}, warnings: [] };
  const incomplete = { ...start.incomplete };
  const subjects = [
    ...start.data.concept.map((row) => ({ of: row.path, names: [row.name, ...(row.aliases ?? []), linkReference(row.path)], meaning: [row.name, row.headline].filter(Boolean), row })),
    ...list(names).map((name) => ({ of: String(name), names: [String(name)], meaning: [String(name)] })),
  ].map((subject) => ({ ...subject, spelled: spellings(subject.names) }));
  // A shorter alias can be contained in a proposed name. Keep full spellings first
  // and compare leads against the complete name, so shared words alone do not match.
  const words = spellings(list(names)).flatMap((name) => name.split(' ')).filter((word) => word.length > 3);
  const searched = unique([...subjects.flatMap((subject) => subject.spelled), ...words]);
  if (searched.length > LIMITS.names) incomplete.names = `searched ${LIMITS.names} of ${searched.length} spellings`;
  const lanes = searched.slice(0, LIMITS.names).flatMap((name, i) => [['name', name], ['aliases', name], ['notePath', name.replaceAll(' ', '-')]]
    .map(([field, value]) => `${field}${i}: concept(first: 200, filters: [{field: "${field}", op: contains, value: ${JSON.stringify(value)}}]) { ${CARD} }`));
  const [named, near] = await Promise.all([
    lanes.length ? ask(rzm, `{ ${lanes.join('\n')} }`) : { data: {}, incomplete: {}, warnings: [] },
    subjects.length ? ask(rzm, `{ ${subjects.map((subject, i) => `m${i}: concept(semantic: ${JSON.stringify(subject.meaning)}, first: 6) { ${CARD} }`).join('\n')} }`).catch((error) => ({ data: {}, off: error.message })) : { data: {} },
  ]);
  for (const [alias, why] of Object.entries(named.incomplete)) incomplete[`name "${searched[/\d+$/.exec(alias)[0]]}"`] = why;
  // Every Concept any lane reached gets its names compared, so a shared abbreviation shows beside shared claims.
  const reached = [...Object.values(named.data).flat(), ...Object.values(near.data).flat(), ...start.data.concept.flatMap((row) => [
    ...[...row.linkedAssertions, ...row.linkingAssertions].flatMap((member) => member.memberConcepts ?? []),
    ...row.KbClaim.nodes.flatMap((claim) => [...(claim.subjects ?? []), ...(claim.objects ?? [])]),
  ])];
  const pool = [...new Map(reached.filter((row) => row?.path).map((row) => [row.path, row])).values()];

  const candidates = subjects.flatMap(({ of, spelled, row }, i) => {
    const leads = new Map();
    const lead = (other) => leads.get(other.path) ?? leads.set(other.path, { of, ...present({ path: other.path, id: other.kbId, name: other.name, aliases: other.aliases }) }).get(other.path);
    for (const other of pool) {
      const theirs = spellings([other.name, ...(other.aliases ?? []), linkReference(other.path)]);
      const same = spelled.filter((name) => theirs.includes(name));
      const similar = spelled.filter((name) => theirs.some((their) => name !== their && [[name, their], [their, name]].some(([short, long]) => short.length > 3 && ` ${long} `.includes(` ${short} `))));
      if (other.path === of || !(same.length || similar.length)) continue;
      Object.assign(lead(other), same.length ? { sameName: same } : { similarName: similar });
    }
    if (row) {
      const share = (reason, id, others) => {
        for (const other of others) {
          if (!other?.path || other.path === of) continue;
          const shared = (lead(other)[reason] ??= { count: 0, examples: [], seen: new Set() });
          if (shared.seen.has(id)) continue;
          shared.seen.add(id);
          shared.count += 1;
          if (shared.examples.length < 5) shared.examples.push(id);
        }
      };
      for (const relation of ['linkedAssertions', 'linkingAssertions']) {
        for (const member of row[relation]) share('sharedAssertions', member.kbId || member.path, member.memberConcepts ?? []);
        if (row[`${relation}Count`] > row[relation].length) incomplete[`${of} ${relation}`] = `${row[relation].length} of ${row[`${relation}Count`]} read`;
      }
      for (const claim of row.KbClaim.nodes) {
        share('sharedClaims', claim.kbId, [...(claim.subjects ?? []), ...(claim.objects ?? [])]);
        if (Math.max(claim.subjectIds?.length ?? 0, claim.objectIds?.length ?? 0) > 50) incomplete[`${claim.kbId}`] = 'first 50 endpoints read';
      }
      if (row.KbClaim.truncated) incomplete[`${of} claims`] = `more than ${LIMITS.links}`;
    }
    for (const [rank, other] of (near.data[`m${i}`] ?? []).filter((each) => each.path !== of).slice(0, 3).entries()) lead(other).nearbyMeaning = rank + 1;
    for (const found of leads.values()) for (const reason of ['sharedAssertions', 'sharedClaims']) delete found[reason]?.seen;
    const weight = (found) => (found.sameName ? 1000 : 0) + (found.sharedAssertions?.count ?? 0) + (found.sharedClaims?.count ?? 0) + (found.similarName ? 1 : 0);
    return [...leads.values()].sort((a, b) => weight(b) - weight(a));
  });
  const missing = paths.filter((path) => !start.data.concept.some((row) => row.path === path));
  return {
    complete: !(missing.length || Object.keys(incomplete).length || start.warnings.length || named.warnings.length),
    meaningSearch: near.off ? `unavailable: ${near.off}` : 'used', missing, incomplete, warnings: [...start.warnings, ...named.warnings], candidates,
  };
}

// One scope check per inline review. Never use a saved snapshot to select text to open.
export async function reviewConcepts(rzm, { concepts, select, ...args }) {
  const paths = conceptPaths(concepts);
  const scope = await openTeamKb(rzm, args);
  const [now, overlaps] = await Promise.all([snapshot(rzm, scope, paths), overlapsFor(rzm, paths)]);
  const claims = Object.values(now.records).filter((row) => ['Assertion', 'KbClaim'].includes(row.type));
  const picked = claims.filter(select);
  const selected = picked.slice(0, 5).map((row) => ({ ...row, kbId: row.id }));
  const evidence = await passages(rzm, selected, { kbProducts: scope.kbProducts, maxLines: 6, around: 0 });
  await checkAttachments(evidence, scope.kbProducts);
  return { now, overlaps, claims, picked, evidence };
}

// trace resolves all three endpoints on claims, but only evidence on nested responses.
async function checkResponseEndpoints(rzm, traced, first) {
  const uses = new Map();
  for (const entry of traced) {
    for (const claim of entry.responses ?? []) {
      if (claim.__typename !== 'KbClaim') continue;
      if (!uses.has(claim.kbId)) uses.set(claim.kbId, new Map());
      uses.get(claim.kbId).set(entry, claim);
    }
  }
  const fields = { subjects: 'subjectIds', objects: 'objectIds' };
  for (const ids of chunks([...uses.keys()], 100)) {
    const result = await ask(rzm, `query Endpoints($ids: [String!]!) {
      claims: kbClaim(first: ${ids.length}, filters: [{field: "kbId", op: in, values: $ids}]) {
        kbId notePath ${Object.keys(fields).map((field) => `${field}(first: ${first}) { kbId ... on NoteNode { path } }`).join(' ')}
      }
    }`, { ids });
    const byId = Map.groupBy(result.data.claims, (row) => row.kbId);
    for (const id of ids) for (const [entry, claim] of uses.get(id)) {
      Object.assign(entry.incomplete, result.incomplete);
      entry.warnings.push(...result.warnings);
      const rows = byId.get(id) ?? [];
      if (rows.length !== 1 || rows[0].notePath !== claim.notePath) {
        entry.incomplete[id] = 'missing or ambiguous claim endpoints';
        continue;
      }
      for (const [field, idField] of Object.entries(fields)) {
        const keys = list(claim[idField]);
        if (keys.length > first) entry.incomplete[`${id}.${field}`] = `first ${first} of ${keys.length}`;
        const targets = list(rows[0][field]);
        const unresolved = keys.filter((key) => targets.filter((r) => r.kbId === key || (r.path && linkReference(r.path) === key)).length !== 1);
        if (unresolved.length) entry.gaps.push({ record: id, field, unresolved });
      }
    }
  }
}

// A link alone does not establish what the source said. Open one hop of support
// for claims without their own passage, sharing the budget across all traces.
async function readSupport(rzm, traced, options) {
  const requests = traced.map((entry) => {
    const links = new Map();
    for (const row of [entry.focus, ...list(entry.claims), ...list(entry.incoming), ...list(entry.responses)]) {
      if (!row || row.source || row.kind === 'relation') continue;
      for (const id of list(row.evidenceIds)) {
        if (!links.has(id)) links.set(id, new Set());
        links.get(id).add(row.kbId);
      }
    }
    return links;
  });
  const ids = unique(requests.flatMap((links) => [...links.keys()])).slice(0, LIMITS.ids);
  if (!ids.length) return [];
  // A Markdown citation may use the filename even when the note has a different ID.
  // Resolve the actual edges before requesting the scoped records and their passages.
  const citing = new Map(ids.map((id) => [id, unique(requests.flatMap((links) => [...(links.get(id) ?? [])]))]));
  const parents = unique([...citing.values()].flat());
  const targets = new Map();
  for (const batch of chunks(parents, 100)) {
    const result = await ask(rzm, `query Support($ids: [String!]!) {
      claims: kbClaim(first: ${batch.length}, filters: [{field: "kbId", op: in, values: $ids}]) {
        kbId evidence(first: 100) { __typename kbId ... on NoteNode { path } }
      }
    }`, { ids: batch });
    // A malformed file hides records but leaves these links right. The trace already reports it.
    if (result.codes.some((code) => code !== 'malformed_source') || Object.keys(result.incomplete).length) continue;
    for (const [key, rows] of Map.groupBy(result.data.claims, (row) => row.kbId)) {
      if (rows.length === 1) targets.set(key, list(rows[0].evidence));
    }
  }
  const resolved = new Map();
  for (const [id, claimIds] of citing) {
    const endpoints = claimIds.map((key) => {
      const matches = (targets.get(key) ?? []).filter((end) => end.kbId === id || (end.path && linkReference(end.path) === id));
      if (matches.length === 1 && ['Assertion', 'KbClaim'].includes(matches[0].__typename)) return matches[0].kbId;
    });
    if (endpoints[0] && unique(endpoints).length === 1) resolved.set(id, endpoints[0]);
  }
  const keys = unique([...resolved.values()]);
  const found = Map.groupBy(keys.length ? await records(rzm, keys, options) : [], (row) => row.kbId);
  const selected = [...found.values()].filter((rows) => rows.length === 1).flat();
  const opened = await passages(rzm, selected, options);
  await checkAttachments(opened, options.kbProducts);
  const byId = new Map(opened.map(({ kbId, ...words }) => [kbId, words]));
  return requests.map((links) => [...links].map(([id, claims]) => ({
    id, claims: [...claims],
    words: byId.get(resolved.get(id)) ?? { gap: ids.includes(id) ? 'no unique in-scope claim or Assertion' : 'support limit reached' },
  })));
}

/**
 * Checks chosen records against their original words and against everything that answers, opposes or replaces them.
 * Runs `trace` on each ID and keeps what bears on that record, including challenges to a rule or claim it rests on.
 * `unresolved` says why a record is not settled evidence yet. Each passage is quoted once. Later uses give only `at`.
 */
export async function reconcileEvidence(rzm, { ids, maxLines = 40, around = 0, first = 50, ...args }) {
  const wanted = unique(list(ids));
  if (!wanted.length || wanted.some((id) => typeof id !== 'string' || !id)) throw new Error('Pass {"ids": ["<kbId>"]}. Find IDs with concept-snapshot.js or survey.js.');
  if (wanted.length > LIMITS.ids) throw new Error(`Pass at most ${LIMITS.ids} IDs at a time.`);
  const { kbProducts } = await openTeamKb(rzm, args);
  for (const [name, n, min, max] of [['first', first, 1, 100], ['maxLines', maxLines, 1, 100], ['around', around, 0, 10]]) {
    if (!Number.isInteger(n) || n < min || n > max) throw new Error(`${name} must be an integer from ${min} to ${max}.`);
  }
  const traced = [];
  for (const batch of chunks(wanted, 4)) traced.push(...await Promise.all(batch.map((id) => trace(rzm, { id, first, maxLines, around, kbProducts }))));
  await checkResponseEndpoints(rzm, traced, first);
  await checkAttachments(traced.flatMap((entry) => entry.passages ?? []), kbProducts);
  const support = await readSupport(rzm, traced, { kbProducts, maxLines, around });
  const quoted = new Set();
  const items = traced.map((found, i) => settle(wanted[i], found, quoted, support[i] ?? []));
  return { complete: items.every((item) => !item.unresolved), items };
}

function settle(id, traced, quoted, support) {
  const focus = Array.isArray(traced.focus) ? null : traced.focus;
  const unresolved = [];
  if (Array.isArray(traced.focus)) unresolved.push(`ambiguous: ${traced.focus.map((row) => row.notePath).join(', ')} share this ID`);
  else if (!focus) unresolved.push(traced.gap ?? 'missing: claims name this ID, but no claim, assertion, item or rule has it');
  for (const [name, why] of Object.entries(traced.incomplete ?? {})) unresolved.push(`${name}: ${why}`);
  for (const gap of traced.gaps ?? []) unresolved.push(`${gap.record ?? id} ${gap.field} did not resolve: ${gap.unresolved.join(', ')}`);
  unresolved.push(...(traced.warnings ?? []).map((warning) => warning.message ?? JSON.stringify(warning)));
  const quoteOnce = (passage) => {
    const { text, ...rest } = passage;
    if (!text || quoted.has(passage.at)) return rest;
    quoted.add(passage.at);
    return passage;
  };
  const words = (row) => {
    if ((row.type === 'claim' || row.type === 'assertion' || row.kind) && !['item', 'rule'].includes(row.type)
        && row.kind !== 'relation' && !row.source && !row.evidenceIds?.length) {
      unresolved.push(`${row.kbId}: no source or supporting evidence recorded`);
    }
    const { kbId, source, ...passage } = (traced.passages ?? []).find((each) => each.kbId === row.kbId && (each.source === undefined || each.source === row.source)) ?? {};
    if (!Object.keys(passage).length || (!row.source && row.evidenceIds?.length)) return null;
    return quoteOnce(passage);
  };
  const show = (relation, row) => present({ relation, id: row.kbId, notePath: row.notePath, headline: row.headline ?? row.title, status: row.status, standing: row.standing, validFrom: row.validFrom, from: row.subjectIds, words: words(row) });
  const own = focus && words(focus);
  if (own?.gap) unresolved.push(`original words: ${own.gap}`);
  if (own?.warning) unresolved.push(`original words: ${own.warning}`);
  if (own?.continuesTo) unresolved.push(`original words: clipped, continue to line ${own.continuesTo}`);
  const answers = [
    ...(traced.connections ?? []).map((row) => show(row.edge, row)),
    ...(['claim', 'assertion'].includes(focus?.type) ? traced.claims ?? [] : []).map((claim) => ({ ...show(`this ${claim.predicate ?? claim.kind}`, claim), to: claim.objectIds })),
    ...(traced.incoming ?? []).map((claim) => show(`${claim.predicate ?? claim.kind} ${claim.direct ? 'this' : list(claim.objectIds).join(', ')}`, claim)),
    ...(traced.responses ?? []).map((row) => show('behind an answer', row)),
  ];
  for (const item of support) {
    if (!item.words.text && !item.words.gap) item.words.gap = 'supporting passage is empty';
    item.words = quoteOnce(item.words);
  }
  for (const { id, words } of [...answers, ...support]) {
    if (words?.gap || words?.warning) unresolved.push(`${id} original words: ${words.gap ?? words.warning}`);
    if (words?.continuesTo) unresolved.push(`${id} original words: clipped, continue to line ${words.continuesTo}`);
  }
  return {
    id,
    ...(focus ? { record: present({ type: focus.type, notePath: focus.notePath, kind: focus.kind, headline: focus.headline ?? focus.title ?? focus.name, status: focus.status, standing: focus.standing, validFrom: focus.validFrom, validUntil: focus.validUntil, source: focus.source, evidenceIds: focus.evidenceIds }), words: own } : {}),
    answers, ...(support.length ? { support } : {}),
    related: unique([...(traced.claims ?? []), ...(traced.rules ?? []), ...(traced.dependents ?? []), ...(traced.checks ?? [])].map((row) => row.kbId)),
    ...(unresolved.length ? { unresolved: unique(unresolved) } : {}),
  };
}

/** Rejects a saved snapshot that has another shape. Its text is data from the caller, so errors never repeat it. */
function readSaved(saved) {
  const object = (value) => value && typeof value === 'object' && !Array.isArray(value);
  const strings = (value) => Array.isArray(value) && value.every((each) => typeof each === 'string');
  const ok = object(saved) && saved.version === VERSION && !Number.isNaN(Date.parse(saved.takenAt)) && typeof saved.complete === 'boolean'
    && strings(saved.requested) && saved.requested.length > 0 && saved.requested.length <= LIMITS.concepts && saved.requested.every((path) => CONCEPT_PATH.test(path))
    && strings(saved.missing) && saved.missing.every((path) => saved.requested.includes(path))
    && object(saved.concepts) && object(saved.records) && Object.values(saved.records).every((record) => object(record) && typeof record.type === 'string')
    && saved.requested.every((path) => saved.missing.includes(path) !== Object.hasOwn(saved.concepts, path))
    && Object.entries(saved.concepts).every(([path, concept]) => saved.requested.includes(path) && object(concept) && Array.isArray(concept.links)
      && concept.links.every((link) => object(link) && /^\w+$/.test(link.relation) && Object.hasOwn(saved.records, link.record)));
  if (!ok) throw new Error('"before" is not a snapshot from concept-snapshot.js. Pass its whole result, unedited.');
  return saved;
}

function readPlan(expect, requested) {
  const { moves = [], remove = [], add = [], change = [], concepts = [], ...unknown } = expect ?? {};
  if (Object.keys(unknown).length || ![moves, remove, add, change, concepts].every(Array.isArray)) throw new Error('"expect" takes only the lists moves, remove, add, change and concepts.');
  const paths = [...moves.flatMap((move) => [move.from, move.to]), ...remove.map((each) => each.from), ...add.map((each) => each.to), ...concepts.map((each) => each.path)];
  if (paths.some((path) => !requested.includes(path))) throw new Error('Every Concept in "expect" must be in the before snapshot. Take one that names every old and new Concept, even if a new one has no note yet.');
  if ([...moves, ...remove, ...add, ...change].some((each) => typeof each.id !== 'string' || !each.id)) throw new Error('Every move, remove, add and change needs an "id".');
  if ([...remove, ...change].some((each) => !each.why)) throw new Error('Every remove and change needs a "why", so an exception is never silent.');
  if (change.some(({ fields }) => !Array.isArray(fields) || !fields.length || fields.some((field) => !COMPARED.includes(field)))) {
    throw new Error('Every change needs an explicit list of compared "fields".');
  }
  if (concepts.some((each) => !['edit', 'create', 'retire'].includes(each.change))) throw new Error('A Concept change is "edit", "create" or "retire".');
  return { moves, remove, add, change, concepts };
}

/**
 * Compares two complete snapshots with the approved plan. Pure, so it also takes two snapshots you hold.
 * `status` is `incomplete` when either snapshot is, `differs` on any surprise, `unchanged` when nothing was planned
 * or changed, and `matches plan` otherwise. No status says the meaning is right. `recheck` lists the text to reread.
 * What comes only from `before` is named by ID and never quoted.
 */
export function compareSnapshots(before, after, expect = {}) {
  readSaved(before);
  readSaved(after);
  const plan = readPlan(expect, before.requested);
  const reasons = [];
  for (const [when, shot] of Object.entries({ before, after })) {
    const partial = Object.keys(shot.incomplete ?? {}).length + (shot.ambiguous ?? []).length + (shot.gaps ?? []).length;
    if (partial || (!shot.complete && !shot.missing.length)) reasons.push(`the ${when} snapshot has ${partial || 'unnamed'} incomplete, ambiguous or unresolved reads`);
  }
  if (Date.parse(after.takenAt) <= Date.parse(before.takenAt)) reasons.push('the after snapshot is not newer than the before snapshot');
  if (before.requested.some((path) => !after.requested.includes(path))) reasons.push('the after snapshot leaves out Concepts');
  if (before.missing.some((path) => after.missing.includes(path))) reasons.push('a requested Concept is in neither snapshot');

  const place = (shot) => Object.entries(shot.concepts).flatMap(([concept, { links }]) => links.map((link, i) => {
    const { type, id } = shot.records[link.record];
    return { concept, ...link, type, id, key: `${concept}\n${link.record}\n${link.relation}`, spot: `before.concepts["${concept}"].links[${i}]` };
  }));
  const old = place(before);
  const now = place(after);
  const oldKeys = new Set(old.map((link) => link.key));
  const nowKeys = new Set(now.map((link) => link.key));
  const fits = (entry, link) => link.id === entry.id && (!entry.relation || entry.relation === link.relation);
  // Which end of a Markdown link declares it can change in a move. A model reference has to keep its field.
  const same = (a, b) => a.record === b.record && (a.type === 'Assertion' || a.relation === b.relation);
  const planned = new Set();
  const moved = [];
  const notDone = [];
  for (const move of plan.moves) {
    const from = old.filter((link) => link.concept === move.from && fits(move, link));
    if (!from.length) notDone.push({ move, why: 'it was not linked to the old Concept' });
    for (const link of from) {
      const arrived = now.filter((each) => each.concept === move.to && same(link, each));
      if (nowKeys.has(link.key)) notDone.push({ move, relation: link.relation, why: 'it still links to the old Concept' });
      if (!arrived.length) notDone.push({ move, relation: link.relation, why: 'it does not link to the new Concept' });
      for (const each of arrived) planned.add(each.key);
      if (nowKeys.has(link.key) || !arrived.length) continue;
      planned.add(link.key);
      moved.push({ ...move, relation: link.relation });
    }
  }
  for (const entry of plan.remove) {
    const from = old.filter((link) => link.concept === entry.from && fits(entry, link));
    if (!from.length) notDone.push({ remove: entry, why: 'it was not linked before' });
    for (const link of from) nowKeys.has(link.key) ? notDone.push({ remove: entry, relation: link.relation, why: 'it is still linked' }) : planned.add(link.key);
  }
  for (const entry of plan.add) {
    const to = now.filter((link) => link.concept === entry.to && fits(entry, link) && !oldKeys.has(link.key));
    if (!to.length) notDone.push({ add: entry, why: 'no new link was found' });
    for (const link of to) planned.add(link.key);
  }

  // Text that only the old snapshot holds is not shown. An ID that does not look like one is pointed to instead.
  const slug = (id) => /^[\p{L}\p{N}_.:/@+-]{1,200}$/u.test(id);
  const name = (link) => ({ concept: link.concept, type: /^\w+$/.test(link.type) ? link.type : 'record', relation: link.relation, ...(slug(link.id) ? { id: link.id } : { see: link.spot }) });
  // An approved edit to a Concept's own text covers the links that text makes to the other Concepts.
  const edited = new Set(plan.concepts.map((each) => each.path));
  const own = (link, shot) => link.type === 'Concept' && edited.has(shot.records[link.record].notePath);
  const lostLinks = old.filter((link) => !nowKeys.has(link.key) && !planned.has(link.key) && !own(link, before))
    .map((link) => ({ ...name(link), nowOn: now.filter((each) => each.record === link.record).map((each) => `${each.concept} ${each.relation}`) }));
  const newLinks = now.filter((link) => !oldKeys.has(link.key) && !planned.has(link.key) && !own(link, after)).map(({ spot, ...link }) => ({ ...name(link), id: link.id }));

  // Only the actual Concept endpoints of this particular field are accounted for by links.
  // A KbItem owner may legitimately have the same ID as a Concept.
  const endpoints = (shot, links) => {
    const byField = new Map();
    for (const { concept, record, relation } of links) {
      const field = ({ subjects: 'subject', objects: 'object' })[relation] ?? relation;
      const key = record + ':' + field + 'Ids';
      if (!byField.has(key)) byField.set(key, new Set());
      const names = byField.get(key);
      names.add(linkReference(concept));
      if (shot.concepts[concept].id) names.add(shot.concepts[concept].id);
    }
    return byField;
  };
  const prior = endpoints(before, old);
  const current = endpoints(after, now);
  const value = (field, raw, ignored) => Array.isArray(raw) || /Ids$/.test(field)
    ? JSON.stringify(list(raw).filter((each) => !ignored?.has(each)).sort()) : JSON.stringify(raw ?? null);
  const changedRecords = [];
  const touched = new Set([...old, ...now].filter((link) => oldKeys.has(link.key) !== nowKeys.has(link.key)).map((link) => link.record));
  const allowed = new Set();
  for (const [key, record] of Object.entries(after.records)) {
    const was = before.records[key];
    if (!was || [...SUMMARIES, 'Concept'].includes(record.type)) continue;
    const fields = COMPARED.filter((field) => value(field, was[field], prior.get(key + ':' + field)) !== value(field, record[field], current.get(key + ':' + field)));
    if (!fields.length) continue;
    touched.add(key);
    const entries = plan.change.filter((entry) => entry.id === record.id);
    const rest = fields.filter((field) => !entries.some((entry) => entry.fields.includes(field)));
    for (const entry of entries) if (entry.fields.every((field) => fields.includes(field))) allowed.add(entry);
    if (rest.length) changedRecords.push(present({ id: record.id, type: record.type, fields: rest, evidenceLost: rest.filter((field) => EVIDENCE.includes(field) && list(was[field]).some((each) => !Array.isArray(was[field]) ? record[field] == null : !list(record[field]).includes(each))) }));
  }
  for (const entry of plan.change) if (!allowed.has(entry)) notDone.push({ change: entry, why: 'the record did not change that way, or is no longer linked' });

  const conceptChanges = before.requested.flatMap((path) => {
    const [was, is] = [before.concepts[path], after.concepts[path]];
    const change = !was && is ? 'create' : was && !is ? 'retire' : was && is && ['id', 'name', 'headline', 'aliases', 'textHash'].some((field) => value(field, was[field]) !== value(field, is[field])) ? 'edit' : null;
    return change ? [{ path, change }] : [];
  });
  const matches = (a) => (b) => a.path === b.path && a.change === b.change;
  for (const entry of plan.concepts) if (!conceptChanges.some(matches(entry))) notDone.push({ concept: { path: entry.path, change: entry.change }, why: 'the note did not change that way' });
  const unplannedConcepts = conceptChanges.filter((change) => !plan.concepts.some(matches(change)));

  const changedConcepts = new Set([...conceptChanges.map((change) => change.path), ...[...old, ...now].filter((link) => touched.has(link.record)).map((link) => link.concept)]);
  const recheck = new Map();
  const areaKeys = new Map([...Object.entries(before.records), ...Object.entries(after.records)]
    .filter(([, record]) => record.type === 'Area').map(([key, record]) => [record.notePath, key]));
  const reread = (key, why) => {
    // A summary that cited only a record that left is in the old snapshot alone.
    const summary = Object.hasOwn(after.records, key) ? after.records[key] : Object.hasOwn(before.records, key) ? before.records[key] : null;
    if (!SUMMARIES.includes(summary?.type)) return;
    const entry = recheck.get(key) ?? {
      type: summary.type, ...(slug(summary.notePath) || after.records[key] ? { path: summary.notePath } : { see: 'before.records' }), why: [],
      ...(summary.type === 'Artifact' || !after.records[key] ? {} : { rewritten: (before.records[key]?.summarizedAt ?? null) !== (summary.summarizedAt ?? null) }),
    };
    if (entry.why.includes(why)) return;
    entry.why.push(why);
    recheck.set(key, entry);
    for (const shot of [before, after]) {
      const parent = shot.records[key]?.parent;
      if (parent) reread(areaKeys.get(parent), `contains ${entry.path ?? 'a former child'}`);
    }
  };
  for (const link of [...old, ...now]) if (SUMMARIES.includes(link.type) && changedConcepts.has(link.concept)) reread(link.record, `covers ${link.concept}`);
  // A new definition can invalidate summaries of otherwise unchanged assertions.
  for (const link of [...old, ...now]) if (link.type === 'Assertion' && changedConcepts.has(link.concept)) {
    for (const shot of [before, after]) for (const key of list(shot.records[link.record]?.citedBy)) reread(key, `cites a member of ${link.concept}`);
  }
  for (const key of touched) {
    // A record that left every compared Concept is only in the old snapshot, so check who cited it then.
    const record = after.records[key];
    for (const summary of unique([...(record?.citedBy ?? []), ...list(before.records[key]?.citedBy)])) reread(summary, record ? `cites ${record.id}` : 'cited a record that is no longer linked');
    if (record) for (const [summary, { members }] of Object.entries(after.records)) if (list(members).includes(record.id)) reread(summary, `lists ${record.id}`);
  }

  const surprises = [notDone, lostLinks, newLinks, changedRecords, unplannedConcepts];
  const quiet = !surprises.some((each) => each.length) && !moved.length && !planned.size && !conceptChanges.length && !touched.size;
  return {
    status: reasons.length ? 'incomplete' : surprises.some((each) => each.length) ? 'differs' : quiet ? 'unchanged' : 'matches plan',
    ...(reasons.length ? { reasons } : {}),
    note: 'Compares records and links only. Reread each recheck entry, and try the counterexample, to judge the meaning.',
    moved, notDone, lostLinks, newLinks, changedRecords, unplannedConcepts, recheck: [...recheck.values()],
  };
}

/** Reads the same Concepts again and compares them with a saved `before` snapshot. The access check runs first and ignores `before`. */
export async function verifyChange(rzm, { before, expect, ...args }) {
  const scope = await openTeamKb(rzm, args);
  readPlan(expect, readSaved(before).requested);
  const after = await snapshot(rzm, scope, before.requested);
  const { missing, ambiguous, incomplete, gaps } = after;
  return { ...compareSnapshots(before, after, expect), after: { takenAt: after.takenAt, missing, ambiguous, incomplete, gaps } };
}
