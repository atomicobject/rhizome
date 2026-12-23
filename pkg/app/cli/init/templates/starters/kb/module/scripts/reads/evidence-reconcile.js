// Checks up to 12 records against their original words and whatever answers, opposes or replaces them.
// rzm agent code execute --input '{"ids":["clm-a","a-b"]}' < .rhizome/modules/kb/scripts/reads/evidence-reconcile.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/stewardship.mjs`).href);
return kb.reconcileEvidence(rzm, args);
