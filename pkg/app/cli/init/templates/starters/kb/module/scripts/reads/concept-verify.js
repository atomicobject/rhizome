// Reads the same Concepts again and compares them with a saved concept-snapshot.js result and the approved plan.
// rzm agent code execute --input '{"beforeFile":"<outputFile>","expect":{"moves":[{"id":"clm-a","from":"concepts/a.md","to":"concepts/b.md"}]}}' < .rhizome/modules/kb/scripts/reads/concept-verify.js
const { beforeFile, ...args } = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/stewardship.mjs`).href);
if (beforeFile) {
  const { readFile } = await import('node:fs/promises');
  // A parse error would quote the file.
  const saved = await readFile(beforeFile, 'utf8').then(JSON.parse).catch(() => { throw new Error('"beforeFile" could not be read as JSON.'); });
  args.before = saved?.result ?? saved;
}
return kb.verifyChange(rzm, args);
