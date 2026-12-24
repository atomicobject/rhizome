// Follows one record: claims about it, what answered or replaced them, rules, dependents, checks and original passages.
// rzm agent code execute --inline --input '{"id":"F06"}' < .rhizome/modules/kb/scripts/reads/trace.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs`).href);
const found = await kb.trace(rzm, args);
// A claim that only shares a target with this record gets one line and no passage, unless it could change the account.
const own = new Set([...(found.focus?.enforcesIds ?? []), ...(found.claims ?? []).map((claim) => claim.kbId)]);
const nearby = (found.incoming ?? []).filter((claim) => !claim.direct && ['annotates', 'refines', 'supports'].includes(claim.predicate) && !claim.objectIds?.some((id) => own.has(id)));
if (nearby.length) {
  found.incoming = found.incoming.filter((claim) => !nearby.includes(claim));
  const full = new Set([found.focus, ...found.claims, ...found.incoming, ...found.responses, ...found.connections].map((row) => row?.kbId));
  found.passages = found.passages.filter((passage) => full.has(passage.kbId));
  found.nearby = nearby.map(({ kbId, predicate, standing, status, headline, objectIds }) => [kbId, standing ?? status, `${predicate} ${objectIds}`, headline].join(' | '));
}
const MAX_CONTINUATIONS = 3;
const NOT_IN_FORCE = new Set(['draft', 'proposed', 'rejected', 'withdrawn', 'retracted']);
const TRACEABLE = new Set(['KbClaim', 'Assertion', 'KbItem', 'KbRule']);
const FORWARD_EDGES = new Set(['supersededBy', 'resolvedBy', 'contradictedBy', 'refinedBy']);
const inForce = (row) => row && row.standing !== 'withdrawn' && !NOT_IN_FORCE.has(String(row.status ?? '').toLowerCase());
const bareId = (ref) => String(ref).trim().replace(/^\[\[|\]\]$/g, '').replace(/[|#].*$/, '').replace(/\.md$/, '');
const keysOf = (row) => {
  const keys = [];
  if (row?.kbId) keys.push(row.kbId);
  if (row?.notePath?.endsWith('.md')) {
    const bare = row.notePath.slice(0, -3);
    keys.push(bare, bare.split('/').pop());
  }
  return keys;
};
const focus = Array.isArray(found.focus) ? null : found.focus;
const focusKeys = new Set(keysOf(focus));
const visibleActive = new Set(
  [focus, ...(found.claims ?? []), ...(found.incoming ?? []), ...(found.responses ?? []), ...(found.connections ?? [])]
    .filter(inForce)
    .flatMap(keysOf),
);
const unresolvedObjects = new Map();
for (const gap of found.gaps ?? []) {
  if (gap.field !== 'objects') continue;
  const set = unresolvedObjects.get(gap.record) ?? new Set();
  for (const id of gap.unresolved ?? []) set.add(bareId(id));
  unresolvedObjects.set(gap.record, set);
}
const addressed = new Set(
  (found.connections ?? []).filter((row) => row.edge === 'supersedes').flatMap(keysOf),
);
for (const claim of [...(found.claims ?? []), ...(found.incoming ?? [])]) {
  if (claim.predicate !== 'supersedes' || !inForce(claim)) continue;
  const subjects = claim.subjectIds ?? [];
  if (subjects.length && !subjects.some((id) => visibleActive.has(bareId(id)))) continue;
  const bad = unresolvedObjects.get(claim.kbId);
  for (const id of claim.objectIds ?? []) {
    const key = bareId(id);
    if (!bad?.has(key)) addressed.add(key);
  }
}
const scopeArgs = Object.fromEntries(
  ['kbProducts', 'products', 'aoProducts', 'product', 'audience']
    .filter((key) => (Array.isArray(args[key]) ? args[key].length > 0 : args[key] !== undefined && args[key] !== null && args[key] !== ''))
    .map((key) => [key, args[key]]),
);
const seen = new Set();
const next = [];
for (const row of [...(found.responses ?? []), ...(found.connections ?? []).filter((entry) => FORWARD_EDGES.has(entry.edge))]) {
  if (next.length >= MAX_CONTINUATIONS) break;
  if (row?.standing !== 'superseded' || !row.kbId) continue;
  if (row.__typename && !TRACEABLE.has(row.__typename)) continue;
  if (seen.has(row.kbId)) continue;
  const rowKeys = keysOf(row);
  if (rowKeys.some((key) => focusKeys.has(key) || addressed.has(key))) continue;
  seen.add(row.kbId);
  next.push({
    action: 'trace',
    script: '.rhizome/modules/kb/scripts/reads/trace.js',
    input: { id: row.kbId, ...scopeArgs },
    reason: `Visible response ${row.kbId} is marked superseded and has no superseding claim in this trace. Re-trace it to inspect any further in-scope correction without assuming it is resolved.`,
  });
}
if (next.length) found.next = next;
return kb.tidy(found);
