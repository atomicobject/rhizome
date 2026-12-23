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
return kb.tidy(found);
