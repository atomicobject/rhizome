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
const TRACEABLE = new Set(['KbClaim', 'Assertion', 'KbItem', 'KbRule']);
const FORWARD_EDGES = new Set(['supersededBy', 'resolvedBy', 'contradictedBy', 'refinedBy']);
const traceId = (row) => row?.kbId || (row?.notePath?.endsWith('.md') && kb.bareLink(row.notePath));
const candidates = [...(found.responses ?? []), ...(found.connections ?? []).filter((row) => FORWARD_EDGES.has(row.edge))]
  .filter((row) => row?.standing === 'superseded' && traceId(row) && (!row.__typename || TRACEABLE.has(row.__typename)));
if (!candidates.length) return kb.tidy(found);
const inForce = (row) => row && row.standing !== 'withdrawn' && kb.inForce(row);
const bareId = kb.bareLink;
const keysOf = (row) => {
  const keys = [];
  if (row?.kbId) keys.push(row.kbId);
  // A matching basename in another folder does not establish identity.
  if (row?.notePath?.endsWith('.md')) keys.push(bareId(row.notePath));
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
  if (found.incomplete?.[`${claim.kbId}.objects`] || !subjects.some((id) => visibleActive.has(bareId(id)))) continue;
  const bad = unresolvedObjects.get(claim.kbId);
  for (const id of claim.objectIds ?? []) {
    const key = bareId(id);
    if (!bad?.has(key)) addressed.add(key);
  }
}
// Preserve the same winning product alias as resolveReadScope, even when
// an empty primary selector shadows another supplied alias.
const products = args.kbProducts ?? args.products ?? args.aoProducts;
const scopeArgs = { product: args.product, kbProducts: products, audience: args.audience, first: args.first };
const seen = new Set();
const next = [];
for (const row of candidates) {
  const id = traceId(row);
  if (seen.has(id)) continue;
  const rowKeys = keysOf(row);
  if (rowKeys.some((key) => focusKeys.has(key) || addressed.has(key))) continue;
  seen.add(id);
  if (next.length === MAX_CONTINUATIONS) continue;
  next.push({
    action: 'trace',
    script: '.rhizome/modules/kb/scripts/reads/trace.js',
    input: { id, ...scopeArgs },
    reason: `${id} was superseded. Check the next correction without assuming it is resolved.`,
  });
}
if (next.length) found.next = next;
if (seen.size > next.length) found.incomplete = { ...found.incomplete, next: `first ${next.length} of ${seen.size}` };
return kb.tidy(found);
