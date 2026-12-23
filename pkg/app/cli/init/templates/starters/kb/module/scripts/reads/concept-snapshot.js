// Records what the named Concepts hold now: both directions of membership, model references by field, evidence and summaries.
// Take one before editing, naming every old and new Concept. Pass its output file to concept-verify.js afterwards.
// rzm agent code execute --input '{"concepts":["concepts/a.md","concepts/b.md"]}' < .rhizome/modules/kb/scripts/reads/concept-snapshot.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/stewardship.mjs`).href);
return kb.conceptSnapshot(rzm, args);
