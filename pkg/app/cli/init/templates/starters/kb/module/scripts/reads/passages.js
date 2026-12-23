// Opens the original words behind claims and assertions chosen by ID.
// rzm agent code execute --inline --input '{"ids":["clm-a","a-b"],"around":4}' < .rhizome/modules/kb/scripts/reads/passages.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs`).href);
const ids = [args.ids ?? []].flat();
if (!ids.length) throw new Error('Pass {"ids": ["<kbId>"]}. Find IDs with survey.js.');
const found = await kb.records(rzm, ids, args);
const shared = ids.filter((id) => found.filter((r) => r.kbId === id).length > 1);
return kb.tidy({ ...(shared.length ? { warning: `Several records share these IDs: ${shared.join(', ')}` } : {}), passages: await kb.passages(rzm, found, args), notInScope: ids.filter((id) => !found.some((r) => r.kbId === id)) });
