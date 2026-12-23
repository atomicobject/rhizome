// Lists Concepts that might overlap the named ones, or a proposed name, with the reason. Leads only, never a merge decision.
// rzm agent code execute --input '{"concepts":["concepts/a.md"],"names":["Proposed name"]}' < .rhizome/modules/kb/scripts/reads/concept-overlaps.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/stewardship.mjs`).href);
return kb.conceptOverlaps(rzm, args);
