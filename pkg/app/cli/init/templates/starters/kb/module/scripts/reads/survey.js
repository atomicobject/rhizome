// Searches claims and assertions from several angles at once. Prints one line per record, grouped by original file.
// rzm agent code execute --inline --input '{"angles":{"reversed":["changed our mind about the plan","redo finished work"]}}' < .rhizome/modules/kb/scripts/reads/survey.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs`).href);
const { lane, fallback, incomplete, warnings, hits, unreached } = await kb.survey(rzm, args);
const line = (...cells) => cells.map((cell) => cell ?? '').join(' | ');
// A claim often repeats the assertion it cites. One line covers both when it shows all that the assertion's own line would.
const byId = Map.groupBy(hits, (hit) => hit.kbId);
const twins = new Set();
for (const claim of hits) {
  for (const id of claim.evidenceIds ?? []) {
    const [twin, ...others] = byId.get(id) ?? [];
    if (!twin || others.length || ['raw', 'headline', 'at', 'speaker', 'standing'].some((field) => (twin[field] ?? '') !== (claim[field] ?? ''))) continue;
    if (twin.status && twin.status !== claim.status) continue;
    claim.angles = [...new Set([...claim.angles, ...twin.angles])];
    twins.add(twin);
  }
}
const files = {};
for (const hit of hits.filter((row) => !twins.has(row))) (files[hit.raw ?? 'no source recorded'] ??= []).push(hit);
const reasons = Object.groupBy(Object.keys(incomplete), (angle) => incomplete[angle]);
const shown = 15;
const rest = [...unreached].sort((a, b) => (b.recordedDate ?? '').localeCompare(a.recordedDate ?? ''));
return [
  `search: ${lane}${fallback ? ` (meaning search failed: ${fallback})` : ''}. ${Object.entries(reasons).map(([why, angles]) => `${why}: ${angles.join(', ')}`).join('. ') || 'every match shown'}`,
  ...(lane === 'text' ? ['Word search misses much of a Markdown assertion. Also grep assertions/ for the key terms.'] : []),
  ...warnings.map((warning) => JSON.stringify(warning)),
  'id | kind | status | speaker | headline | locator | angles',
  ...Object.entries(files).sort((a, b) => b[1].length - a[1].length).flatMap(([file, rows]) => [
    '', file, ...rows.map((h) => line(h.kbId, h.kind, h.standing && h.standing !== h.status ? `${h.standing} (recorded ${h.status ?? 'without a status'})` : h.status, h.speaker, h.headline, h.at?.split(' > ').pop(), h.angles.join('+'))),
  ]),
  '',
  `SOURCES NO HIT CITES: ${rest.length}${rest.length > shown ? `, newest ${shown} shown` : ''}`,
  ...rest.slice(0, shown).map((s) => line(s.recordedDate, s.path, s.headline)),
].join('\n');
